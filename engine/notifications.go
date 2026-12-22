package main

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/types"
)

type notification struct {
	owner, peer string
	sender      uuid.UUID
	title, body string
	sent        uint64
	unread      int
	callID      string
}

func previewLine(text string, limit int) string {
	var out strings.Builder
	count, space := 0, false
	for _, r := range text {
		if unicode.IsSpace(r) {
			space = count > 0
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		if space && count < limit {
			out.WriteByte(' ')
			count++
		}
		if count == limit {
			return strings.TrimRight(out.String(), " ") + "…"
		}
		out.WriteRune(r)
		count++
		space = false
	}
	return out.String()
}

func messageNotificationBody(message *signalpb.DataMessage, lang language) string {
	if body := previewLine(message.GetBody(), 160); body != "" {
		return body
	}
	for _, file := range message.GetAttachments() {
		if file == nil {
			continue
		}
		if file.GetFlags()&uint32(signalpb.AttachmentPointer_VOICE_MESSAGE) != 0 {
			return lang.text("Wiadomość głosowa")
		}
		mime := strings.ToLower(file.GetContentType())
		switch {
		case strings.HasPrefix(mime, "image/"):
			return lang.text("Zdjęcie")
		case strings.HasPrefix(mime, "video/"):
			return lang.text("Film")
		case strings.HasPrefix(mime, "audio/"):
			return lang.text("Nagranie audio")
		default:
			return lang.text("Załącznik")
		}
	}
	return lang.text("Nowa wiadomość")
}

func (a *account) nameNotification(cli *signalmeow.Client, n *notification) bool {
	if n.title == "" {
		n.title = "SignalBerry"
	}
	if cli == nil || n.sender == uuid.Nil {
		return true
	}
	loader, ok := cli.Store.RecipientStore.(interface {
		LoadRecipientByACI(context.Context, uuid.UUID) (*types.Recipient, error)
	})
	if !ok {
		return true
	}
	ctx, cancel := context.WithTimeout(a.ctx, time.Second)
	defer cancel()
	person, err := loader.LoadRecipientByACI(ctx, n.sender)
	if err != nil || person == nil {
		return true
	}
	if person.Blocked {
		return false
	}
	if name := previewLine(contactName(person, ""), 64); name != "" {
		n.title = name
	}
	return true
}

func (a *account) wakeHub() {
	select {
	case a.hubWake <- struct{}{}:
	default:
		// Pending entries are already durable in SQLite.
	}
}

func (a *account) setVisible(r command) {
	const visibilityLease = 7 * time.Second
	a.mu.Lock()
	defer a.mu.Unlock()
	peer, until := &a.visiblePeer, &a.visibleUntil
	if r.HubCard {
		peer, until = &a.cardPeer, &a.cardUntil
	}
	if r.Visible && r.Owner != "" && a.state.Owner == r.Owner {
		now := time.Now()
		resumed := !a.lastForeground.IsZero() && now.Sub(a.lastForeground) > visibilityLease
		firstOfflinePoll := a.lastForeground.IsZero() && a.state.State == "offline"
		if resumed || firstOfflinePoll {
			select {
			case a.resumeCheck <- r.Owner:
			default:
			}
		}
		a.lastForeground = now
		*peer = r.Peer
		*until = now.Add(visibilityLease)
	} else {
		*peer = ""
		*until = time.Time{}
	}
}

func (a *account) runNotifications() {
	defer a.wg.Done()
	hub := newHubClient(a.dir)
	if hub == nil {
		return
	}
	var registered string
	var registeredLanguage language
	var legacyCleared bool
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	var deadline <-chan time.Time
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-a.hubWake:
			if deadline == nil {
				timer.Reset(400 * time.Millisecond)
				deadline = timer.C
			}
		case <-deadline:
			deadline = nil
			a.mu.Lock()
			owner, cli := a.state.Owner, a.client
			a.mu.Unlock()
			if owner == "" {
				registered = ""
				continue
			}
			if !legacyCleared {
				legacyCleared = a.clearLegacyAlertsOutsideCalls()
			}
			var err error
			lang := hubLanguage(a.dir)
			if owner != registered || lang != registeredLanguage {
				err = a.seedHub(a.ctx, owner)
				if err == nil {
					err = hub.send(a.ctx, "register", notification{owner: owner}, false)
				}
				if err == nil {
					registered = owner
					registeredLanguage = lang
				}
			}
			if err == nil {
				err = a.publishNextHubJob(hub, owner, cli)
			}
			switch {
			case errors.Is(err, sql.ErrNoRows):
				continue
			case err != nil:
				diagnose(a.ctx, "hub pending retry error=%s", diagnosticError(err))
				timer.Reset(5 * time.Second)
			default:
				// The Hub can hang if a large batch is written without a pause.
				timer.Reset(250 * time.Millisecond)
			}
			deadline = timer.C
		}
	}
}

func (a *account) publishNextHubJob(hub *hubClient, owner string, cli *signalmeow.Client) error {
	job, err := a.nextHubJob(a.ctx, owner)
	if err != nil {
		return err
	}
	n := &job.notification
	if job.remove {
		if err = hub.send(a.ctx, "remove", *n, false); err != nil {
			return err
		}
		if err = a.finishHubJob(a.ctx, job, false); err != nil {
			return err
		}
		diagnose(a.ctx, "hub removal complete")
		a.clearHubAlertIfIdle(owner)
		return nil
	}
	lang := hubLanguage(a.dir)
	if peer, _, missed := strings.Cut(n.peer, missedCallKey); missed {
		err = a.db.QueryRowContext(a.ctx, "SELECT sent,unread FROM hub_item WHERE owner=? AND peer=?",
			n.owner, n.peer).Scan(&n.sent, &n.unread)
		if errors.Is(err, sql.ErrNoRows) {
			return a.finishHubJob(a.ctx, job, false)
		}
		if err != nil {
			return err
		}
		n.sender, _ = uuid.Parse(strings.TrimPrefix(peer, "PNI:"))
		n.title, n.body = lang.text("Nieznany rozmówca"), lang.text("Nieodebrane połączenie głosowe")
		if !a.nameNotification(cli, n) {
			return a.queueHubRemoval(a.ctx, n.owner, n.peer)
		}
		// The incoming call already alerted. The missed-call card stays in the Hub.
		if err = hub.send(a.ctx, "post", *n, false); err != nil {
			return err
		}
		a.clearHubAlertIfIdle(owner)
		return a.finishHubJob(a.ctx, job, true)
	}
	if err = a.hubPreview(a.ctx, n, lang); errors.Is(err, sql.ErrNoRows) {
		return a.finishHubJob(a.ctx, job, false)
	}
	if err != nil {
		return err
	}
	if !a.nameNotification(cli, n) {
		return a.finishHubJob(a.ctx, job, false)
	}
	if _, group := groupID(n.peer); group {
		var title string
		_ = a.db.QueryRowContext(a.ctx, "SELECT title FROM signalberry_group WHERE owner=? AND peer=?", n.owner, n.peer).Scan(&title)
		if title = previewLine(title, 64); title != "" {
			n.body = previewLine(n.title+" · "+n.body, 155)
			n.title = title
		}
	}
	n.unread, err = a.hubUnread(a.ctx, *n)
	if err != nil {
		return err
	}
	var lastSent uint64
	var lastUnread int
	err = a.db.QueryRowContext(a.ctx, "SELECT sent,unread FROM hub_item WHERE owner=? AND peer=?",
		n.owner, n.peer).Scan(&lastSent, &lastUnread)
	published := err == nil
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		return err
	}
	a.mu.Lock()
	current := a.state.Owner == owner
	now := time.Now()
	visible := (a.visiblePeer == n.peer && now.Before(a.visibleUntil)) ||
		(a.cardPeer == n.peer && now.Before(a.cardUntil))
	a.mu.Unlock()
	if !current {
		return sql.ErrNoRows
	}
	prefs := a.preferences()
	*n = prefs.notification(*n, lang)
	mode := "add"
	if published {
		mode = "post"
	}
	alert := job.alert && prefs.Alerts && !visible && n.unread > 0 && (!published || n.sent != lastSent)
	err = hub.send(a.ctx, mode, *n, alert)
	if job.alert {
		diagnose(a.ctx, "message hub mode=%s alert=%t visible=%t enabled=%t unread=%t error=%s",
			mode, alert, visible, prefs.Alerts, n.unread > 0, diagnosticError(err))
	}
	if err != nil {
		return err
	}
	if err = a.finishHubJob(a.ctx, job, true); err != nil {
		return err
	}
	if alert {
		a.wg.Go(func() { hub.checkMessageWake(a.ctx, *n) })
	}
	if n.unread == 0 && lastUnread > 0 {
		a.clearHubAlertIfIdle(owner)
	}
	return nil
}

func (a *account) clearHubAlertIfIdle(owner string) {
	var idle bool
	if a.db.QueryRowContext(a.ctx, `SELECT NOT EXISTS(SELECT 1 FROM hub_item WHERE owner=?1 AND unread>0)
		AND NOT EXISTS(SELECT 1 FROM hub_pending WHERE owner=?1 AND alert>0)`, owner).Scan(&idle) == nil && idle {
		a.clearLegacyAlertsOutsideCalls()
	}
}

func (a *account) clearLegacyAlertsOutsideCalls() bool {
	a.hubAlertMu.Lock()
	defer a.hubAlertMu.Unlock()
	// This bulk operation can cancel effects while a live call is alerting.
	return a.callHubAlerts == 0 && clearLegacyAlerts()
}
