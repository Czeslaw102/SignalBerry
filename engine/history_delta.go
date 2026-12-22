package main

import (
	"context"
	"encoding/json"
	"net"
	"time"

	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
)

// One bounded journal serves both UI processes. Store only identifiers, never
// bodies, attachments or receipt payloads. Unrecorded revisions require a snapshot.
const journalSize = 96
const maxDeltaKeys = 64
const maxRecoveryRows = 200

type timelineChange struct {
	revision int64
	peer     string // empty for multi-conversation delivery/read receipts
	ids      []int64
	stamps   []uint64
}

type timelineReply struct {
	Truncated bool      `json:"truncated,omitempty"`
	Revision  int64     `json:"revision"`
	Epoch     string    `json:"epoch"`
	Delta     bool      `json:"delta"`
	IDs       []int64   `json:"ids,omitempty"`
	Messages  []message `json:"messages"`
}

func dataStamp(m *signalpb.DataMessage) uint64 {
	switch {
	case m.GetPollVote() != nil:
		return m.GetPollVote().GetTargetSentTimestamp()
	case m.GetPollTerminate() != nil:
		return m.GetPollTerminate().GetTargetSentTimestamp()
	case m.GetReaction() != nil:
		return m.GetReaction().GetTargetSentTimestamp()
	case m.GetPinMessage() != nil:
		return m.GetPinMessage().GetTargetSentTimestamp()
	case m.GetUnpinMessage() != nil:
		return m.GetUnpinMessage().GetTargetSentTimestamp()
	case m.GetDelete() != nil:
		return 0 // deletion can discard earlier edit timestamps
	default:
		return m.GetTimestamp()
	}
}

func (a *account) changedStamp(peer string, stamp uint64) {
	if !validReceiptTime(stamp) {
		a.changedChat(peer)
		return
	}
	a.recordTimelineChange(timelineChange{peer: peer, stamps: []uint64{stamp}})
}

func (a *account) changedReceipts(stamps []uint64) {
	change := timelineChange{}
	if len(stamps) <= maxDeltaKeys {
		change.stamps = append([]uint64(nil), stamps...)
	}
	a.recordTimelineChange(change)
}

func (a *account) timelineChanges(peer, epoch string, since int64) (timelineReply, []uint64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	v := timelineReply{Epoch: a.timelineEpoch, Revision: a.state.Revision}
	if epoch == "" || epoch != v.Epoch || since < 0 || since > v.Revision || v.Revision-since > journalSize {
		return v, nil
	}
	var stamps []uint64
	for i := since + 1; i <= v.Revision; i++ {
		change := &a.timelineJournal[i%journalSize]
		if change.revision != i {
			return timelineReply{Epoch: v.Epoch, Revision: v.Revision}, nil
		}
		if change.peer != "" && change.peer != peer {
			continue
		}
		if len(change.ids)+len(change.stamps) == 0 || len(stamps)+len(v.IDs)+len(change.stamps)+len(change.ids) > maxDeltaKeys {
			return timelineReply{Epoch: v.Epoch, Revision: v.Revision}, nil
		}
		stamps = append(stamps, change.stamps...)
		v.IDs = append(v.IDs, change.ids...)
	}
	v.Delta = true
	return v, stamps
}

// Start with the small set of changed timestamps. In a long conversation
// SQLite can otherwise walk its history index to satisfy UNION/LIMIT ordering.
const changedMessageIDs = `WITH stamps AS MATERIALIZED (SELECT value AS sent FROM json_each(?3))
	SELECT m.id FROM stamps s CROSS JOIN message m INDEXED BY message_by_stamp
	WHERE m.owner=?1 AND m.sent=s.sent AND m.peer=?2
	UNION SELECT m.id FROM stamps s CROSS JOIN message_edit e INDEXED BY edit_by_stamp
	CROSS JOIN message m ON m.id=e.message
	WHERE e.sent=s.sent AND m.owner=?1 AND m.peer=?2 LIMIT ?4`

func (a *account) timeline(ctx context.Context, r command, receiptPeer string) (timelineReply, error) {
	v, stamps := a.timelineChanges(r.Peer, r.Epoch, r.Cursor)
	if !v.Delta || r.Before != 0 || r.Around != 0 {
		v.Delta = false
		v.IDs = nil
		err := a.readTimelineBatch(ctx, r, receiptPeer, &v)
		return v, err
	}
	if len(stamps) > 0 {
		raw, err := json.Marshal(stamps)
		if err != nil {
			return v, err
		}
		rows, err := a.snapshots.QueryContext(ctx, changedMessageIDs, r.Owner, r.Peer, string(raw), maxDeltaKeys+1)
		if err != nil {
			return v, err
		}
		for rows.Next() {
			var id int64
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return v, err
			}
			v.IDs = append(v.IDs, id)
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return v, err
		}
	}
	if len(v.IDs) > maxDeltaKeys {
		v.Delta = false
		v.IDs = nil
	}
	if !v.Delta || len(v.IDs) > 0 {
		err := a.readTimelineBatch(ctx, r, receiptPeer, &v)
		return v, err
	}
	v.Messages = []message{}
	return v, nil
}

// A missing anchor or a long disconnect must not turn recovery into a single
// unbounded IPC response. Older pages can still be read using the new oldest ID.
func (a *account) readTimelineBatch(ctx context.Context, r command, receiptPeer string, v *timelineReply) error {
	rows, err := a.readHistoryRows(ctx, r.Owner, r.Peer, receiptPeer, r.Before, r.Floor, r.Around, v.IDs, maxRecoveryRows+1)
	if err != nil {
		return err
	}
	if len(rows) > maxRecoveryRows {
		v.Truncated = true
		rows = rows[:maxRecoveryRows]
	}
	v.Messages = rows
	return nil
}

type timelineNotice struct {
	Changed  bool   `json:"changed"`
	Epoch    string `json:"epoch"`
	Revision int64  `json:"revision"`
	Peer     string `json:"peer,omitempty"`
}

// A batch may be narrowed to one conversation only if every intervening
// revision is known and belongs to that peer. An empty peer wakes either view.
// Called with a.mu held.
func (a *account) noticeSince(last int64) timelineNotice {
	n := timelineNotice{Changed: true, Epoch: a.timelineEpoch, Revision: a.state.Revision}
	if last < 0 || last >= n.Revision || n.Revision-last > journalSize {
		return n
	}
	for i := last + 1; i <= n.Revision; i++ {
		c := a.timelineJournal[i%journalSize]
		if c.revision != i || c.peer == "" || (n.Peer != "" && n.Peer != c.peer) {
			n.Peer = ""
			break
		}
		n.Peer = c.peer
	}
	return n
}

// The normal status poll also reconnects this optional socket after service
// restart. Slow consumers never hold a database connection or a writer lock.
func (a *account) watchTimeline(ctx context.Context, conn net.Conn, writer *json.Encoder, r command) {
	last := r.Cursor
	for ctx.Err() == nil {
		a.mu.Lock()
		epoch, revision := a.timelineEpoch, a.state.Revision
		if a.timelineWake == nil {
			a.timelineWake = make(chan struct{})
		}
		wake := a.timelineWake
		var notice timelineNotice
		if revision != last {
			notice = a.noticeSince(last)
		}
		a.mu.Unlock()
		if epoch != r.Epoch {
			return
		}
		if revision != last {
			conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
			if err := writer.Encode(notice); err != nil {
				return
			}
			last = revision
			select {
			case <-ctx.Done():
				return
			case <-time.After(180 * time.Millisecond):
			}
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
		}
	}
}
