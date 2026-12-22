package main

import (
	"context"
	"time"
)

const coverSchema = `
CREATE TABLE IF NOT EXISTS cover_calls_seen (owner TEXT PRIMARY KEY, call_id INTEGER NOT NULL);
`

type coverCounts struct {
	Messages int `json:"messages"`
	Missed   int `json:"missed"`
}

type coverSnapshot struct {
	owner    string
	revision int64
	counts   coverCounts
}

// Polls also carry time-sensitive Signal and call state. Never wait for SQLite
// on their response path, even if the UI and the Hub card poll concurrently.
type statusRefresh struct {
	owner        string
	cover, calls bool
	requested    time.Time
}

func (a *account) runStatusRefresh() {
	defer a.wg.Done()
	var lastOwner string
	var lastRevision int64
	var lastRefresh time.Time
	for {
		select {
		case <-a.ctx.Done():
			return
		case r := <-a.statusRefresh:
			a.mu.Lock()
			s := a.state
			a.mu.Unlock()
			if s.Owner != r.owner || s.FileImport.Stage != "" || s.HistoryTransfer == "importing" || s.HistoryTransfer == "waiting" {
				continue
			}
			if s.Owner != lastOwner || s.Revision != lastRevision || time.Since(lastRefresh) >= 15*time.Second {
				var delayed bool
				err := a.snapshots.QueryRowContext(a.ctx, "SELECT EXISTS(SELECT 1 FROM pending_sent_transcript WHERE owner=? AND retry_at>0)", s.Owner).Scan(&delayed)
				receipts, known := a.readPolicy(a.ctx, s.Owner)
				a.mu.Lock()
				if a.state.Owner == s.Owner {
					if err == nil {
						a.state.SyncDelayed = delayed
					}
					if known {
						a.state.ReadReceipts = receipts
					}
				}
				a.mu.Unlock()
				lastOwner, lastRevision, lastRefresh = s.Owner, s.Revision, time.Now()
			}
			if r.calls && time.Since(r.requested) < 7*time.Second {
				a.seeMissedCalls(a.ctx, s.Owner)
			}
			if r.cover {
				if _, err := a.activeFrame(a.ctx, s.Owner, s.Revision); err != nil && a.ctx.Err() == nil {
					diagnose(a.ctx, "cover refresh failed error=%s", diagnosticError(err))
				}
			}
		}
	}
}

func (a *account) activeFrame(ctx context.Context, owner string, revision int64) (coverCounts, error) {
	a.mu.Lock()
	cached := a.cover
	a.mu.Unlock()
	if cached.owner == owner && cached.revision == revision {
		return cached.counts, nil
	}
	var counts coverCounts
	err := a.snapshots.QueryRowContext(ctx, `SELECT (SELECT coalesce(sum(total),0) FROM conversation_badge WHERE owner=?1) +
			(SELECT count(*) FROM hub_manual_unread u WHERE u.owner=?1 AND NOT EXISTS
			 (SELECT 1 FROM conversation_badge b WHERE b.owner=u.owner AND b.peer=u.peer AND b.total>0)),
		(SELECT count(*) FROM call_history c JOIN hub_item h
			ON h.owner=c.owner AND h.peer=c.peer||?2||c.call_id
			WHERE c.owner=?1 AND c.inbound AND c.outcome='missed' AND h.unread>0
				AND NOT EXISTS(SELECT 1 FROM hub_pending p WHERE p.owner=h.owner AND p.peer=h.peer AND p.remove_item=1)
				AND c.id>coalesce((SELECT call_id FROM cover_calls_seen WHERE owner=?1),0))`,
		owner, missedCallKey).Scan(&counts.Messages, &counts.Missed)
	if err == nil {
		a.mu.Lock()
		if a.state.Owner == owner && a.state.Revision >= revision {
			a.cover = coverSnapshot{owner: owner, revision: revision, counts: counts}
		}
		a.mu.Unlock()
	}
	return counts, err
}

func (a *account) seeMissedCalls(ctx context.Context, owner string) {
	result, err := a.db.ExecContext(ctx, `INSERT INTO cover_calls_seen(owner,call_id)
		SELECT ?1,max(id) FROM call_history WHERE owner=?1 AND inbound AND outcome='missed'
		HAVING max(id) IS NOT NULL
		ON CONFLICT(owner) DO UPDATE SET call_id=excluded.call_id WHERE excluded.call_id>cover_calls_seen.call_id`, owner)
	if err == nil {
		if rows, err := result.RowsAffected(); err == nil && rows != 0 {
			a.changed()
		}
	}
}
