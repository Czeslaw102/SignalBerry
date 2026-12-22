package main

import (
	"context"
	"database/sql"
	"encoding/json"
)

type contactUpdates struct {
	Epoch    string    `json:"epoch"`
	Revision int64     `json:"revision"`
	Delta    bool      `json:"delta"`
	Peers    []string  `json:"peers,omitempty"`
	People   []contact `json:"people"`
}

// Both entry points use the same contact composition rules (including blocks,
// aliases and groups). Restrict every constituent query on incremental reads.
func (a *account) contactRows(ctx context.Context, query, peerFilter, owner string, peers []string) (*sql.Rows, error) {
	if len(peers) == 0 {
		return a.snapshots.QueryContext(ctx, query, owner)
	}
	raw, err := json.Marshal(peers)
	if err != nil {
		return nil, err
	}
	return a.snapshots.QueryContext(ctx, query+" AND "+peerFilter, owner, string(raw))
}

const selectedPeers = " IN (SELECT value FROM json_each(?2))"

// For a receipt without a chat address, only summaries whose latest message has
// that original or edited timestamp can have changed.
func (a *account) contactUpdates(ctx context.Context, r command) (contactUpdates, error) {
	a.mu.Lock()
	v := contactUpdates{Epoch: a.timelineEpoch, Revision: a.state.Revision}
	peers := map[string]bool{}
	var stamps []uint64
	if r.Epoch != "" && r.Epoch == v.Epoch && r.Cursor >= 0 && r.Cursor <= v.Revision && v.Revision-r.Cursor <= journalSize {
		v.Delta = true
		for i := r.Cursor + 1; i <= v.Revision; i++ {
			change := a.timelineJournal[i%journalSize]
			if change.revision != i || (change.peer == "" && len(change.stamps) == 0) {
				v.Delta = false
				break
			}
			if change.peer != "" {
				peers[change.peer] = true
			} else {
				stamps = append(stamps, change.stamps...)
			}
			if len(peers)+len(stamps) > maxDeltaKeys {
				v.Delta = false
				break
			}
		}
	}
	a.mu.Unlock()
	if v.Delta && len(stamps) > 0 {
		raw, err := json.Marshal(stamps)
		if err != nil {
			return v, err
		}
		rows, err := a.snapshots.QueryContext(ctx, `SELECT h.peer FROM message m JOIN conversation_head h ON h.id=m.id
		WHERE m.owner=?1 AND m.sent IN (SELECT value FROM json_each(?2))
		UNION SELECT h.peer FROM message_edit e JOIN conversation_head h ON h.id=e.message
		WHERE h.owner=?1 AND e.sent IN (SELECT value FROM json_each(?2)) LIMIT ?3`, r.Owner, string(raw), maxDeltaKeys+1)
		if err != nil {
			return v, err
		}
		for rows.Next() {
			var peer string
			if err = rows.Scan(&peer); err != nil {
				rows.Close()
				return v, err
			}
			peers[peer] = true
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return v, err
		}
		if len(peers) > maxDeltaKeys {
			v.Delta = false
		}
	}
	if v.Delta {
		for peer := range peers {
			v.Peers = append(v.Peers, peer)
		}
		if len(v.Peers) == 0 {
			return v, nil
		}
	}
	people, err := a.contacts(ctx, r.Owner, v.Peers...)
	v.People = people
	return v, err
}
