package main

import (
	"context"
	"strconv"
	"time"

	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
)

const callHistorySchema = `
CREATE TABLE IF NOT EXISTS call_history (
 id INTEGER PRIMARY KEY, owner TEXT NOT NULL, peer TEXT NOT NULL, call_id TEXT NOT NULL,
 sent INTEGER NOT NULL, inbound INTEGER NOT NULL, outcome TEXT NOT NULL, seconds INTEGER NOT NULL,
 UNIQUE(owner,peer,call_id,inbound));
CREATE INDEX IF NOT EXISTS call_history_timeline ON call_history(owner,peer,sent,id);
CREATE INDEX IF NOT EXISTS call_history_recent ON call_history(owner,sent DESC,id DESC);
`

type callHistoryEntry struct {
	ID      int64  `json:"id"`
	Peer    string `json:"peer"`
	Sent    int64  `json:"sent"`
	Inbound bool   `json:"inbound"`
	Outcome string `json:"outcome"`
	Seconds int64  `json:"seconds"`
}

func (a *account) recordCall(owner, peer string, id uint64, sent int64, inbound bool, outcome string, seconds int64) {
	inserted, err := a.insertCall(owner, peer, strconv.FormatUint(id, 10), sent, inbound, outcome, seconds)
	if err != nil {
		diagnose(a.ctx, "call history save error=%s", diagnosticError(err))
		return
	}
	if inserted {
		a.changed()
		if inbound && outcome == "missed" {
			a.wakeHub()
		}
	}
}

func (a *account) insertCall(owner, peer, id string, sent int64, inbound bool, outcome string, seconds int64) (bool, error) {
	tx, err := a.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	result, err := tx.Exec(`INSERT INTO call_history(owner,peer,call_id,sent,inbound,outcome,seconds)
		VALUES(?,?,?,?,?,?,?) ON CONFLICT(owner,peer,call_id,inbound) DO NOTHING`,
		owner, peer, id, sent, inbound, outcome, seconds)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	if err != nil || count == 0 {
		return false, err
	}
	if inbound && outcome == "missed" {
		if err = queueMissedCall(tx, owner, peer, id, sent); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

func (test *callTestSession) saveHistory(a *account, owner string, sent int64, result string, err error, canceled bool) {
	outcome := test.historyOutcome(result, err, canceled)
	var seconds int64
	if outcome == "completed" {
		seconds = max(0, int64(test.endedAt.Sub(test.answeredAt)/time.Second))
	}
	a.recordCall(owner, test.peer.String(), test.id, sent, test.offer != nil, outcome, seconds)
}

func (test *callTestSession) historyOutcome(result string, err error, canceled bool) string {
	if !test.answeredAt.IsZero() {
		return "completed"
	}
	if test.offer != nil {
		if test.declined.Load() {
			return "declined"
		}
		switch signalpb.CallMessage_Hangup_Type(test.remoteHangup.Load()) {
		case signalpb.CallMessage_Hangup_HANGUP_ACCEPTED:
			return "answeredElsewhere"
		case signalpb.CallMessage_Hangup_HANGUP_DECLINED:
			return "declined"
		}
		if err != nil && test.stage.Load() == "answering" {
			return "failed"
		}
		return "missed"
	}
	if test.remoteEnded.Load() {
		return "declined"
	}
	if canceled {
		return "canceled"
	}
	if result == "busy" {
		return "busy"
	}
	if result == "timeout" && test.stage.Load() == "ringing" {
		return "unanswered"
	}
	return "failed"
}

func (a *account) recentCalls(ctx context.Context, owner string, before int64) ([]callHistoryEntry, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT id,peer,sent,inbound,outcome,seconds FROM call_history
		WHERE owner=?1 AND (?2=0 OR (sent,id)<(SELECT sent,id FROM call_history WHERE owner=?1 AND id=?2))
		ORDER BY sent DESC,id DESC LIMIT 50`, owner, before)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	calls := []callHistoryEntry{}
	for rows.Next() {
		var entry callHistoryEntry
		if err = rows.Scan(&entry.ID, &entry.Peer, &entry.Sent, &entry.Inbound, &entry.Outcome, &entry.Seconds); err != nil {
			return nil, err
		}
		calls = append(calls, entry)
	}
	return calls, rows.Err()
}

func (a *account) addCallPreviews(ctx context.Context, owner string, byPeer map[string]contact, blocked map[string]bool) error {
	rows, err := a.db.QueryContext(ctx, `SELECT c.peer,c.sent,c.inbound,c.outcome FROM call_history c
		WHERE c.owner=? AND c.id=(SELECT newer.id FROM call_history newer
			WHERE newer.owner=c.owner AND newer.peer=c.peer ORDER BY sent DESC,id DESC LIMIT 1)`, owner)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var entry callHistoryEntry
		if err = rows.Scan(&entry.Peer, &entry.Sent, &entry.Inbound, &entry.Outcome); err != nil {
			return err
		}
		person := byPeer[entry.Peer]
		if blocked[entry.Peer] || person.Last >= entry.Sent {
			continue
		}
		if person.Peer == "" {
			person.Peer, person.Name = entry.Peer, entry.Peer
		}
		person.Last, person.LastCall = entry.Sent, &entry
		person.Preview, person.LastOwn, person.LastDelivery, person.LastFiles = "", false, 0, false
		byPeer[entry.Peer] = person
	}
	return rows.Err()
}
