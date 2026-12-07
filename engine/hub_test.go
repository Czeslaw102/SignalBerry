package main

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

func TestHubQueuesConversationReadsThroughLoadedSnapshot(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	add := func(peer string, sent uint64) {
		t.Helper()
		if _, err := a.recordAt("me", peer, peer, &signalpb.DataMessage{Timestamp: proto.Uint64(sent), Body: proto.String("incoming")}, int64(sent)); err != nil {
			t.Fatal(err)
		}
	}
	for sent := uint64(1); sent <= 55; sent++ {
		add("chat", sent)
	}
	page, err := a.history(ctx, "me", "chat", 0)
	if err != nil || len(page) != 50 {
		t.Fatalf("page size=%d, %v", len(page), err)
	}
	snapshot := page[0].ID
	old, err := a.nextHubJob(ctx, "me")
	if err != nil || !old.alert || old.peer != "chat" {
		t.Fatalf("old Hub job = %+v, %v", old, err)
	}
	add("chat", 56)
	add("other", 57)
	changed, err := a.markVisibleRead(ctx, command{Owner: "me", Peer: "chat", Visible: true, Through: snapshot})
	if err != nil || !changed {
		t.Fatalf("reading snapshot: %v, %v", changed, err)
	}
	for _, peer := range []string{"chat", "other"} {
		unread, err := a.hubUnread(ctx, notification{owner: "me", peer: peer})
		if err != nil || unread != 1 {
			t.Fatalf("unread %s = %d, %v", peer, unread, err)
		}
	}
	if err = a.finishHubJob(ctx, old, true); err != nil {
		t.Fatal(err)
	}
	updated, err := a.nextHubJob(ctx, "me")
	if err != nil || updated.peer != "chat" || updated.revision <= old.revision {
		t.Fatalf("new work was lost: %+v, %v", updated, err)
	}
}

func TestHubMarkReadAndMarkPriorRead(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	owner := "aaaaaaaa-0000-4000-8000-000000000001"
	peer := "bbbbbbbb-0000-4000-8000-000000000001"
	pni := "PNI:bbbbbbbb-0000-4000-8000-000000000002"
	newer := "bbbbbbbb-0000-4000-8000-000000000003"
	a.mu.Lock()
	a.state.Owner = owner
	a.mu.Unlock()
	for i, p := range []string{peer, pni, newer} {
		sent := uint64(i + 1)
		m := &signalpb.DataMessage{Timestamp: proto.Uint64(sent), Body: proto.String("incoming")}
		if err := a.record(owner, p, peer, m); err != nil {
			t.Fatal(err)
		}
		if _, err := a.db.Exec("INSERT INTO hub_item VALUES(?,?,?,?,?,1)", owner, p, "Sender", "Message", sent*1000); err != nil {
			t.Fatal(err)
		}
	}
	check := func(p string, want int) {
		t.Helper()
		unread, err := a.hubUnread(ctx, notification{owner: owner, peer: p})
		if err != nil || unread != want {
			t.Fatalf("unread %s = %d, %v, want %d", p, unread, err, want)
		}
	}
	invoke := func(inv hubInvocation) {
		t.Helper()
		if err := a.handleHubAction(ctx, inv); err != nil {
			t.Fatal(err)
		}
	}
	mark := hubInvocation{action: hubMarkRead, mime: hubMIME,
		data: `{"id":"signalberry_chat_` + owner + `_pni_bbbbbbbb-0000-4000-8000-000000000002"}`}
	invoke(hubInvocation{action: hubMarkRead, mime: "text/plain", data: mark.data})
	check(pni, 1)
	invoke(mark)
	check(pni, 0)
	check(peer, 1)
	invoke(hubInvocation{action: hubMarkPriorRead, data: "1500\n"})
	check(peer, 0)
	check(newer, 1)
}

func TestHubRepairsPreviouslyPublishedItemsAndUnreadFallback(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	if _, err = a.db.Exec(`INSERT INTO message(owner,peer,sender,sent,body) VALUES('me','fallback','fallback',1,'new');
		INSERT INTO hub_item VALUES('me','published','Name','old',2,0)`); err != nil {
		t.Fatal(err)
	}
	if err = a.seedHub(ctx, "me"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		job, err := a.nextHubJob(ctx, "me")
		if err != nil || job.alert {
			t.Fatalf("repair should restore quietly: %+v, %v", job, err)
		}
		if err = a.finishHubJob(ctx, job, false); err != nil {
			t.Fatal(err)
		}
	}
	if err = a.seedHub(ctx, "me"); err != nil {
		t.Fatal(err)
	}
	if _, err = a.nextHubJob(ctx, "me"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("repair requeued after restart: %v", err)
	}
}

func TestHubDeleteOnlyRemovesTheNotification(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	owner := "aaaaaaaa-0000-4000-8000-000000000001"
	peer := "bbbbbbbb-0000-4000-8000-000000000001"
	start := func() *account {
		t.Helper()
		a, err := openAccount(ctx, dir, dir)
		if err != nil {
			t.Fatal(err)
		}
		a.mu.Lock()
		a.state.Owner = owner
		a.mu.Unlock()
		return a
	}
	a := start()
	t.Cleanup(func() {
		if a != nil {
			a.close()
		}
	})
	if err := a.record(owner, peer, peer, &signalpb.DataMessage{
		Timestamp: proto.Uint64(123), Body: proto.String("preserve this"),
	}); err != nil {
		t.Fatal(err)
	}
	publish, err := a.nextHubJob(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	inv := hubInvocation{action: hubDelete, mime: hubMIME, uri: "pim:signalberry_chat_" + owner + "_" + peer}
	for _, invalid := range []hubInvocation{
		{action: hubDelete, mime: "text/plain", uri: inv.uri},
		{action: hubDelete, mime: hubMIME, uri: "pim:signalberry_chat_cccccccc-0000-4000-8000-000000000001_" + peer},
	} {
		if err = a.handleHubAction(ctx, invalid); err != nil {
			t.Fatal(err)
		}
	}
	before, err := a.nextHubJob(ctx, owner)
	if err != nil || before.remove || before.revision != publish.revision {
		t.Fatalf("unrelated actions changed the queue: %+v, %v", before, err)
	}
	if err = a.handleHubAction(ctx, inv); err != nil {
		t.Fatal(err)
	}
	// A publication that was already in flight must leave the newer removal queued.
	if err = a.finishHubJob(ctx, publish, true); err != nil {
		t.Fatal(err)
	}
	a.close()
	a = nil
	a = start()
	remove, err := a.nextHubJob(ctx, owner)
	if err != nil || !remove.remove || remove.peer != peer {
		t.Fatalf("removal lost across restart: %+v, %v", remove, err)
	}
	if err = a.finishHubJob(ctx, remove, false); err != nil {
		t.Fatal(err)
	}
	var found int
	if err = a.db.QueryRowContext(ctx, "SELECT count(*) FROM hub_item WHERE owner=? AND peer=?", owner, peer).Scan(&found); err != nil || found != 0 {
		t.Fatalf("removed card is still tracked: %d, %v", found, err)
	}
	history, err := a.history(ctx, owner, peer, 0)
	if err != nil || len(history) != 1 || history[0].Text != "preserve this" || history[0].UnreadAt != 123 {
		t.Fatalf("deleting the card changed the chat: %+v, %v", history, err)
	}
	if _, err = a.markVisibleRead(ctx, command{Owner: owner, Peer: peer, Through: history[0].ID, Visible: true}); err != nil {
		t.Fatal(err)
	}
	if _, err = a.nextHubJob(ctx, owner); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("opening a chat requeued its deleted card: %v", err)
	}
	if err = a.record(owner, peer, peer, &signalpb.DataMessage{
		Timestamp: proto.Uint64(124), Body: proto.String("new message"),
	}); err != nil {
		t.Fatal(err)
	}
	fresh, err := a.nextHubJob(ctx, owner)
	if err != nil || fresh.remove || !fresh.alert {
		t.Fatalf("new message did not queue a new card: %+v, %v", fresh, err)
	}
}

func TestHubDeleteUpgradesExistingQueue(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := sql.Open("sqlite3", filepath.Join(dir, "signal.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE hub_pending (owner TEXT NOT NULL, peer TEXT NOT NULL, revision INTEGER NOT NULL,
		alert INTEGER NOT NULL, PRIMARY KEY(owner,peer));
		INSERT INTO hub_pending VALUES('me','chat',4,1)`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	job, err := a.nextHubJob(ctx, "me")
	if err != nil || job.peer != "chat" || job.revision != 4 || !job.alert || job.remove {
		t.Fatalf("existing queue changed: %+v, %v", job, err)
	}
}
