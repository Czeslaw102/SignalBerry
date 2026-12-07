package main

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const (
	hubMarkRead      = "org.signalberry.client.MARKREAD"
	hubMarkPriorRead = "bb.action.MARKPRIORREAD"
	hubDelete        = "bb.action.DELETE"
	hubMIME          = "application/vnd.signalberry.chat"
)

type hubInvocation struct {
	action, mime, uri, data string
}

const hubUUID = "[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}"

var hubSource = regexp.MustCompile(`(?:^|[^\w])signalberry_chat_(` + hubUUID + `)_(pni_)?(` + hubUUID + `)(?:$|[^\w-])`)

func (i hubInvocation) conversation() (owner, peer string) {
	uri, err := url.PathUnescape(i.uri)
	if err != nil {
		uri = i.uri
	}
	m := hubSource.FindStringSubmatch(uri + " " + i.data)
	if m == nil {
		return "", ""
	}
	peer = strings.ToLower(m[3])
	if m[2] != "" {
		peer = "PNI:" + peer
	}
	return strings.ToLower(m[1]), peer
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
	var peer string
	var cutoff int64
	switch inv.action {
	case hubMarkRead, hubDelete:
		if inv.mime != "" && inv.mime != hubMIME {
			return nil
		}
		actionOwner, actionPeer := inv.conversation()
		if actionOwner != owner || actionPeer == "" {
			return nil
		}
		if inv.action == hubDelete {
			return a.queueHubRemoval(ctx, owner, actionPeer)
		}
		peer = actionPeer
	case hubMarkPriorRead:
		var err error
		cutoff, err = strconv.ParseInt(strings.TrimSpace(inv.data), 10, 64)
		if err != nil || cutoff <= 0 {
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
	rows, err := tx.QueryContext(ctx, `SELECT peer FROM hub_item WHERE owner=?1
		AND ((?2<>'' AND peer=?2) OR (?2='' AND sent<=?3 AND unread>0))`, owner, peer, cutoff)
	if err != nil {
		return err
	}
	var peers []string
	for rows.Next() {
		var item string
		if err = rows.Scan(&item); err != nil {
			rows.Close()
			return err
		}
		peers = append(peers, item)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	var changed bool
	for _, item := range peers {
		read, err := markConversationRead(ctx, tx, owner, item, 0)
		if err != nil {
			return err
		}
		changed = changed || read
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if len(peers) > 0 {
		a.wakeHub()
	}
	if changed {
		a.changed()
		a.wakeReads()
	}
	return nil
}
