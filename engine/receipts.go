package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/libsignalgo"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/events"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

const (
	deliverySent = iota + 1
	deliveryDelivered
	deliveryRead
)

const readBatch = 50

const receiptSchema = `
CREATE TABLE IF NOT EXISTS outgoing_receipt (
 owner TEXT NOT NULL, recipient TEXT NOT NULL, sent INTEGER NOT NULL, stage INTEGER NOT NULL,
 PRIMARY KEY(owner,recipient,sent));
CREATE INDEX IF NOT EXISTS outgoing_receipt_sent ON outgoing_receipt(owner,sent);
CREATE TABLE IF NOT EXISTS incoming_read (
 owner TEXT NOT NULL, sender TEXT NOT NULL, sent INTEGER NOT NULL, acknowledged INTEGER NOT NULL,
 PRIMARY KEY(owner,sender,sent));
CREATE INDEX IF NOT EXISTS pending_reads ON incoming_read(owner,acknowledged);
CREATE TABLE IF NOT EXISTS outgoing_receipt_time (
 owner TEXT NOT NULL, recipient TEXT NOT NULL, sent INTEGER NOT NULL, stage INTEGER NOT NULL, at INTEGER NOT NULL,
 PRIMARY KEY(owner,recipient,sent,stage));
CREATE INDEX IF NOT EXISTS outgoing_receipt_time_sent ON outgoing_receipt_time(owner,sent);
`

func validReceiptTime(sent uint64) bool {
	return sent > 0 && sent <= math.MaxInt64
}

// Store receipts by authenticated recipient and wire timestamp. A receipt may
// arrive before the local send result or a linked-device sync message.
func (a *account) recordReceipt(owner string, receipt *events.Receipt) (bool, error) {
	if receipt.Sender == uuid.Nil || receipt.Content == nil {
		return false, nil
	}
	var stage int
	switch receipt.Content.GetType() {
	case signalpb.ReceiptMessage_DELIVERY:
		stage = deliveryDelivered
	case signalpb.ReceiptMessage_READ:
		stage = deliveryRead
	default:
		return false, nil
	}
	tx, err := a.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var changed bool
	at := time.Now().UnixMilli()
	if timed, ok := any(receipt).(interface{ ReceiptServerTimestamp() uint64 }); ok {
		if server := timed.ReceiptServerTimestamp(); validReceiptTime(server) {
			at = int64(server)
		}
	}
	for _, sent := range receipt.Content.GetTimestamp() {
		if !validReceiptTime(sent) {
			continue
		}
		res, err := tx.Exec(`INSERT INTO outgoing_receipt VALUES(?,?,?,?)
			ON CONFLICT(owner,recipient,sent) DO UPDATE SET stage=excluded.stage
			WHERE excluded.stage>outgoing_receipt.stage`, owner, receipt.Sender.String(), sent, stage)
		if err != nil {
			return false, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return false, err
		}
		changed = changed || n > 0
		res, err = tx.Exec("INSERT OR IGNORE INTO outgoing_receipt_time VALUES(?,?,?,?,?)",
			owner, receipt.Sender.String(), sent, stage, at)
		if err != nil {
			return false, err
		}
		n, err = res.RowsAffected()
		if err != nil {
			return false, err
		}
		changed = changed || n > 0
	}
	return changed, tx.Commit()
}

type readStamp struct {
	sender uuid.UUID
	sent   uint64
}

// Only accept versions of incoming messages in the conversation actually displayed.
func (a *account) markVisibleRead(ctx context.Context, r command) (bool, error) {
	if !r.Visible || r.Through < 0 || (r.Through == 0 && (len(r.Read) == 0 || len(r.Read) > readBatch)) {
		return false, nil
	}
	// Discover unread rows on a WAL snapshot without holding the writer lock.
	// Recheck these IDs inside the write transaction in case an edit or deletion raced us.
	// Keep the short path cheap without building and serializing an unbounded
	// ID list when an imported conversation has many unread messages.
	const maxCandidates = 512
	var candidates []int64
	if r.Through > 0 {
		rows, err := a.snapshots.QueryContext(ctx, `SELECT m.id FROM conversation_unread u CROSS JOIN message m ON m.id=u.message
			WHERE u.owner=?1 AND u.peer=?2 AND m.sent>0 AND (m.timeline_at,m.id)<=
			(SELECT timeline_at,id FROM message WHERE owner=?1 AND peer=?2 AND id=?3) LIMIT ?4`,
			r.Owner, r.Peer, r.Through, maxCandidates+1)
		if err != nil {
			return false, err
		}
		candidates = []int64{}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return false, err
			}
			candidates = append(candidates, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return false, err
		}
		if r.affectedIDs != nil && len(candidates) <= maxDeltaKeys {
			*r.affectedIDs = candidates
		}
		if len(candidates) > maxCandidates {
			// Let INSERT ... SELECT stream the original, bounded time range.
			candidates = nil
		}
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if r.Through > 0 {
		changed, err := markConversationRead(ctx, tx, r.Owner, r.Peer, r.Through, 0, candidates)
		if err != nil {
			return false, err
		}
		return changed, tx.Commit()
	}
	var changed bool
	for _, sent := range r.Read {
		if !validReceiptTime(sent) {
			continue
		}
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO incoming_read(owner,sender,sent,acknowledged)
			SELECT m.owner,m.sender,?3,0 FROM live_message m
			WHERE m.owner=?1 AND m.peer=?2 AND m.sender<>m.owner AND
			  (m.sent=?3 OR EXISTS (SELECT 1 FROM message_edit e WHERE e.message=m.id AND e.sent=?3))`,
			r.Owner, r.Peer, sent)
		if err != nil {
			return false, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return false, err
		}
		changed = changed || n > 0
	}
	if changed {
		if err = enqueueHubRead(tx, r.Owner, r.Peer); err != nil {
			return false, err
		}
	}
	return changed, tx.Commit()
}

func markConversationRead(ctx context.Context, tx *sql.Tx, owner, peer string, through, cutoff int64, candidates []int64) (bool, error) {
	source := "live_message m"
	args := []any{owner, peer, through, cutoff}
	if candidates != nil {
		ids, err := json.Marshal(candidates)
		if err != nil {
			return false, err
		}
		// Drive the join by primary key even when a long conversation has no unread rows.
		source = "json_each(?5) ids CROSS JOIN live_message m ON m.id=ids.value"
		args = append(args, string(ids))
	}
	query := `INSERT OR IGNORE INTO incoming_read(owner,sender,sent,acknowledged)
		SELECT m.owner,m.sender,coalesce((SELECT max(e.sent) FROM message_edit e WHERE e.message=m.id),m.sent),0
		FROM ` + source + ` WHERE m.owner=?1 AND m.peer=?2 AND m.sender<>m.owner AND m.sent>0
		AND (?3=0 OR (m.timeline_at,m.id)<=(SELECT timeline_at,id FROM message
		 WHERE owner=?1 AND peer=?2 AND id=?3))
		AND (?4=0 OR m.timeline_at<=?4)`
	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM hub_manual_unread WHERE owner=?1 AND peer=?2
		AND (?3=0 OR EXISTS(SELECT 1 FROM message WHERE owner=?1 AND peer=?2 AND id=?3))`, owner, peer, through); err != nil {
		return false, err
	}
	if err = enqueueHubRead(tx, owner, peer); err != nil {
		return false, err
	}
	count, err := res.RowsAffected()
	return count > 0, err
}

func (a *account) recordReadSync(owner string, messages []*signalpb.SyncMessage_Read) error {
	stamps := make([]readStamp, 0, len(messages))
	for _, m := range messages {
		sender, err := signalmeow.ParseStringOrBinaryUUID(m.GetSenderAci(), m.GetSenderAciBinary())
		if err == nil && sender != uuid.Nil && validReceiptTime(m.GetTimestamp()) {
			stamps = append(stamps, readStamp{sender, m.GetTimestamp()})
		}
	}
	// Keep the sync even when the matching message is still in the Signal receive queue.
	if err := a.acknowledgeReads(a.ctx, owner, stamps, true); err != nil {
		return err
	}
	if len(stamps) > 0 {
		a.wakeHub()
	}
	return nil
}

func (a *account) acknowledgeReads(ctx context.Context, owner string, stamps []readStamp, syncHub bool) error {
	if len(stamps) == 0 {
		return nil
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, stamp := range stamps {
		if _, err = tx.ExecContext(ctx, `INSERT INTO incoming_read VALUES(?,?,?,1)
			ON CONFLICT(owner,sender,sent) DO UPDATE SET acknowledged=1
			WHERE incoming_read.acknowledged=0`, owner, stamp.sender.String(), stamp.sent); err != nil {
			return err
		}
		if syncHub {
			_, err = tx.ExecContext(ctx, `INSERT INTO hub_pending(owner,peer,revision,alert)
				SELECT m.owner,m.peer,1,0 FROM live_message m WHERE m.owner=?1 AND m.sender=?2
				AND (m.sent=?3 OR EXISTS(SELECT 1 FROM message_edit e WHERE e.message=m.id AND e.sent=?3))
				AND (EXISTS(SELECT 1 FROM hub_item h WHERE h.owner=m.owner AND h.peer=m.peer)
				  OR EXISTS(SELECT 1 FROM hub_pending h WHERE h.owner=m.owner AND h.peer=m.peer))
				ON CONFLICT(owner,peer) DO UPDATE SET revision=revision+1 WHERE hub_pending.remove_item=0`, owner, stamp.sender.String(), stamp.sent)
			if err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func (a *account) pendingReads(ctx context.Context, owner string) ([]readStamp, error) {
	rows, err := a.db.QueryContext(ctx, `WITH queued AS (
		SELECT sender,sent,rowid,row_number() OVER (PARTITION BY sender ORDER BY rowid) AS position
		FROM incoming_read WHERE owner=? AND acknowledged=0
	)
	SELECT sender,sent FROM queued WHERE position<=? ORDER BY position,rowid LIMIT ?`, owner, readBatch, 4*readBatch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []readStamp
	for rows.Next() {
		var stamp readStamp
		if err := rows.Scan(&stamp.sender, &stamp.sent); err != nil {
			return nil, err
		}
		out = append(out, stamp)
	}
	return out, rows.Err()
}

func readSyncContent(stamps []readStamp) *signalpb.Content {
	read := make([]*signalpb.SyncMessage_Read, len(stamps))
	for i, stamp := range stamps {
		read[i] = &signalpb.SyncMessage_Read{
			SenderAciBinary: stamp.sender[:], Timestamp: proto.Uint64(stamp.sent),
		}
	}
	return signalmeow.WrapSyncMessage(&signalpb.SyncMessage{Read: read})
}

type readWorker struct {
	wake chan struct{}
	send sync.Mutex
}

func (a *account) wakeReads() {
	select {
	case a.reads.wake <- struct{}{}:
	default:
	}
}

func (a *account) runReads() {
	defer a.wg.Done()
	timer := time.NewTicker(8 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-timer.C:
		case <-a.reads.wake:
		}
		a.flushReads()
	}
}

// Read the persisted storage-sync profile instead of the in-memory record, which
// Signal's storage loop can replace concurrently.
func (a *account) readPolicy(ctx context.Context, owner string) (enabled, known bool) {
	var raw []byte
	err := a.db.QueryRowContext(ctx, "SELECT account_record FROM signalmeow_device WHERE aci_uuid=?", owner).Scan(&raw)
	if err != nil || raw == nil {
		return false, false
	}
	record := &signalpb.AccountRecord{}
	if proto.Unmarshal(raw, record) != nil {
		return false, false
	}
	return record.GetReadReceipts(), true
}

func (a *account) flushReads() {
	a.reads.send.Lock()
	defer a.reads.send.Unlock()
	a.mu.Lock()
	s, cli := a.state, a.client
	a.mu.Unlock()
	if cli == nil || s.State != "online" || s.CatchingUp {
		return
	}
	ctx, cancel := context.WithTimeout(a.ctx, 12*time.Second)
	defer cancel()
	pending, err := a.pendingReads(ctx, s.Owner)
	if err != nil || len(pending) == 0 {
		return
	}
	// While the account preference is still syncing, keep queued read receipts local.
	enabled, known := a.readPolicy(ctx, s.Owner)
	if !known {
		return
	}
	if !enabled {
		res := cli.SendMessage(ctx, cli.Store.ACIServiceID(), readSyncContent(pending))
		if res.WasSuccessful {
			_ = a.acknowledgeReads(ctx, s.Owner, pending, false)
		}
		return
	}
	groups := make(map[uuid.UUID][]readStamp)
	var senders []uuid.UUID
	for _, stamp := range pending {
		if _, ok := groups[stamp.sender]; !ok {
			senders = append(senders, stamp.sender)
		}
		groups[stamp.sender] = append(groups[stamp.sender], stamp)
	}
	for _, sender := range senders {
		if ctx.Err() != nil {
			return
		}
		stamps := groups[sender]
		batchCtx, batchCancel := context.WithTimeout(ctx, 5*time.Second)
		timestamps := make([]uint64, 0, len(stamps))
		for _, stamp := range stamps {
			timestamps = append(timestamps, stamp.sent)
		}
		res := cli.SendMessage(batchCtx, libsignalgo.NewACIServiceID(sender), signalmeow.ReadReceptMessageForTimestamps(timestamps))
		batchCancel()
		if res.WasSuccessful {
			_ = a.acknowledgeReads(ctx, s.Owner, stamps, false)
		}
	}
}
