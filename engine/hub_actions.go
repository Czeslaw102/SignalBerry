package main

import (
	"context"
	"database/sql"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"go.mau.fi/mautrix-signal/pkg/libsignalgo"
)

const (
	hubMarkRead      = "org.signalberry.client.MARKREAD"
	hubMarkUnread    = "org.signalberry.client.MARKUNREAD"
	hubSystemRead    = "bb.action.MARKREAD"
	hubSystemUnread  = "bb.action.MARKUNREAD"
	hubMarkPriorRead = "bb.action.MARKPRIORREAD"
	hubDelete        = "bb.action.DELETE"
	hubMIME          = "application/vnd.signalberry.chat"
)

type hubInvocation struct {
	action, mime, uri, data string
}

const hubUUID = "[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}"

var hubMissedCallSource = regexp.MustCompile(`\bsignalberry_call_(` + hubUUID + `)_(pni_)?(` + hubUUID + `)[.]missed[.]([0-9]{1,20})(?:$|[^\w.-])`)
var hubSource = regexp.MustCompile(`\bsignalberry_chat_(` + hubUUID + `)_(pni_)?(` + hubUUID + `)(?:$|[^\w-])`)
var hubGroupSource = regexp.MustCompile(`\bsignalberry_chat_(` + hubUUID + `)_group_([A-Za-z0-9_-]{43})(?:$|[^\w-])`)

func (i hubInvocation) peers(owner string) []string {
	uri, err := url.PathUnescape(i.uri)
	if err != nil {
		uri = i.uri
	}
	data, err := url.PathUnescape(i.data)
	if err != nil {
		data = i.data
	}
	payload := uri + " " + data
	var peers []string
	seen := make(map[string]bool)
	add := func(ownerID, peer string) {
		if strings.EqualFold(ownerID, owner) && !seen[peer] {
			seen[peer] = true
			peers = append(peers, peer)
		}
	}
	for _, m := range hubMissedCallSource.FindAllStringSubmatch(payload, -1) {
		add(m[1], hubPeer(m[2], m[3])+missedCallKey+m[4])
	}
	for _, m := range hubGroupSource.FindAllStringSubmatch(payload, -1) {
		peer := "group:" + m[2]
		if _, ok := groupID(peer); ok {
			add(m[1], peer)
		}
	}
	for _, m := range hubSource.FindAllStringSubmatch(payload, -1) {
		add(m[1], hubPeer(m[2], m[3]))
	}
	return peers
}

func hubPeer(pni, id string) string {
	if pni != "" {
		return "PNI:" + strings.ToLower(id)
	}
	return strings.ToLower(id)
}

func (a *account) handleMissedCallOpened(ctx context.Context, req command) error {
	peer, err := libsignalgo.ServiceIDFromString(req.Peer)
	if err != nil || peer.IsEmpty() {
		return nil
	}
	id, err := strconv.ParseUint(req.Token, 10, 64)
	if err != nil || id == 0 {
		return nil
	}
	n := notification{owner: req.Owner, peer: peer.String() + missedCallKey + strconv.FormatUint(id, 10)}
	return a.handleHubAction(ctx, hubInvocation{action: hubMarkRead, data: hubNotificationSource(n)})
}

func (a *account) runHubActions(in <-chan hubInvocation) {
	for {
		select {
		case <-a.ctx.Done():
			return
		case inv, ok := <-in:
			if !ok {
				return
			}
			if err := a.handleHubAction(a.ctx, inv); err != nil {
				diagnose(a.ctx, "hub action failed error=%s", diagnosticError(err))
			}
		}
	}
}

func (a *account) handleHubAction(ctx context.Context, inv hubInvocation) error {
	a.mu.Lock()
	owner := a.state.Owner
	a.mu.Unlock()
	if owner == "" {
		return nil
	}
	var peers []string
	var cutoff int64
	switch inv.action {
	case hubMarkRead, hubMarkUnread, hubSystemRead, hubSystemUnread, hubDelete:
		if inv.mime != "" && inv.mime != hubMIME {
			return nil
		}
		peers = inv.peers(owner)
		if len(peers) == 0 {
			diagnose(ctx, "hub item action ignored action=%s", inv.action)
			return nil
		}
	case hubMarkPriorRead:
		var err error
		cutoff, err = strconv.ParseInt(strings.TrimSpace(inv.data), 10, 64)
		if err != nil || cutoff <= 0 {
			diagnose(ctx, "hub mark prior read ignored invalid cutoff")
			return nil
		}
	default:
		return nil
	}

	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if cutoff > 0 {
		peers, err = hubUnreadBefore(ctx, tx, owner, cutoff)
		if err != nil {
			return err
		}
	}
	unread := inv.action == hubMarkUnread || inv.action == hubSystemUnread
	var changed bool
	for _, peer := range peers {
		if inv.action == hubDelete {
			if _, err = tx.ExecContext(ctx, enqueueHubRemovalSQL, owner, peer); err != nil {
				return err
			}
			continue
		}
		if cutoff == 0 {
			var exists bool
			if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM hub_item WHERE owner=? AND peer=?)",
				owner, peer).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				continue
			}
		}
		if strings.Contains(peer, missedCallKey) {
			if err = setMissedCallUnread(tx, owner, peer, unread); err != nil {
				return err
			}
		} else if unread {
			if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO hub_manual_unread(owner,peer) VALUES(?,?)", owner, peer); err != nil {
				return err
			}
			if err = enqueueHubRead(tx, owner, peer); err != nil {
				return err
			}
		} else {
			read, err := markConversationRead(ctx, tx, owner, peer, 0, cutoff, nil)
			if err != nil {
				return err
			}
			changed = changed || read
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if len(peers) > 0 {
		diagnose(ctx, "hub action queued action=%s items=%d", inv.action, len(peers))
		a.wakeHub()
	}
	if len(peers) > 0 {
		a.changed()
	}
	if changed {
		a.wakeReads()
	}
	return nil
}

func hubUnreadBefore(ctx context.Context, tx *sql.Tx, owner string, cutoff int64) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT h.peer FROM hub_item h WHERE h.owner=? AND h.sent<=?
		AND (h.unread>0 OR EXISTS(SELECT 1 FROM hub_manual_unread u WHERE u.owner=h.owner AND u.peer=h.peer))`, owner, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var peers []string
	for rows.Next() {
		var peer string
		if err = rows.Scan(&peer); err != nil {
			return nil, err
		}
		peers = append(peers, peer)
	}
	return peers, rows.Err()
}
