package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

func TestVersionTwoHistoryMigrationAndActions(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := sql.Open("sqlite3", filepath.Join(dir, "signal.db"))
	if err != nil {
		t.Fatal(err)
	}
	// The previous BAR stored only the base messages and attachment pointers.
	_, err = db.Exec(`CREATE TABLE message (
		id INTEGER PRIMARY KEY, owner TEXT NOT NULL, peer TEXT NOT NULL, sender TEXT NOT NULL,
		sent INTEGER NOT NULL, body TEXT NOT NULL, UNIQUE(owner,peer,sender,sent));
		INSERT INTO message(id,owner,peer,sender,sent,body) VALUES(1,'owner','peer','peer',100,'wersja pierwsza')`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	read := func(want string, edited bool) {
		t.Helper()
		got, err := a.history(ctx, "owner", "peer", 0)
		if err != nil || len(got) != 1 || got[0].ID != 1 || got[0].Text != want || got[0].Edited != edited {
			t.Fatalf("history = %+v, %v, want %q, edited = %v", got, err, want, edited)
		}
	}
	edit := func(sender string, target, timestamp uint64, body string) {
		t.Helper()
		if err := a.recordEdit("owner", "peer", sender, &signalpb.EditMessage{
			TargetSentTimestamp: proto.Uint64(target),
			DataMessage:         &signalpb.DataMessage{Timestamp: proto.Uint64(timestamp), Body: proto.String(body)},
		}); err != nil {
			t.Fatal(err)
		}
	}
	read("wersja pierwsza", false)
	edit("someone else", 100, 101, "obcy nadawca")
	read("wersja pierwsza", false)
	edit("peer", 100, 110, "poprawka")
	edit("peer", 110, 120, "druga poprawka")
	edit("peer", 100, 105, "spóźniona poprawka")
	edit("peer", 110, 120, "powtórzona poprawka")
	read("druga poprawka", true)

	remove := &signalpb.DataMessage{Delete: &signalpb.DataMessage_Delete{TargetSentTimestamp: proto.Uint64(120)}}
	if err := a.record("owner", "peer", "peer", remove); err != nil {
		t.Fatal(err)
	}
	inserted, err := a.recordIncoming("owner", "peer", "peer", &signalpb.DataMessage{
		Timestamp: proto.Uint64(100), Body: proto.String("powtórzona wiadomość"),
	})
	if err != nil || inserted {
		t.Fatalf("deleted message replay = %v, %v", inserted, err)
	}
	edit("peer", 100, 130, "spóźniona poprawka usuniętej wiadomości")
	got, err := a.history(ctx, "owner", "peer", 0)
	if err != nil || len(got) != 0 {
		t.Fatalf("history after deletion = %+v, %v", got, err)
	}
}

func TestCachedPhotoIsPrivateAndDeletedWithMessage(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	const owner = "00000000-0000-0000-0000-000000000001"
	const peer = "00000000-0000-0000-0000-000000000002"
	const sent = 123
	ptr := &signalpb.AttachmentPointer{
		FileName: proto.String("signal-1.png"), ContentType: proto.String("image/png"),
		Size: proto.Uint32(64), Digest: make([]byte, 32), Key: make([]byte, 64),
	}
	m := &signalpb.DataMessage{Timestamp: proto.Uint64(sent), Attachments: []*signalpb.AttachmentPointer{ptr}}
	inserted, err := a.recordIncoming(owner, peer, peer, m)
	if !inserted || err != nil {
		t.Fatalf("initial record = %v, %v", inserted, err)
	}
	if inserted, err = a.recordIncoming(owner, peer, peer, m); inserted || err != nil {
		t.Fatalf("duplicate record = %v, %v", inserted, err)
	}
	history, err := a.history(ctx, owner, peer, 0)
	if err != nil || len(history) != 1 || len(history[0].Files) != 1 {
		t.Fatalf("history = %+v, %v", history, err)
	}
	msg, file := history[0], history[0].Files[0]
	if file.Photo == "" {
		t.Fatal("missing photo token")
	}
	path := photoPath(dir, msg.ID, file.ID, file.Photo)
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("cached"), 0600); err != nil {
		t.Fatal(err)
	}
	r := command{Owner: owner, Peer: peer, Attachment: file.ID, Token: file.Photo}
	if got, err := a.photo(ctx, r, false); err != nil || got != path {
		t.Fatalf("offline preview = %q, %v", got, err)
	}
	r.Owner = "other"
	if _, err := a.photo(ctx, r, false); err == nil {
		t.Fatal("found photo from another account")
	}
	r.Owner, r.Op, r.Message = owner, "deleteLocal", msg.ID
	if err := a.messageAction(ctx, nil, r); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("deleted attachment cache survived", err)
	}
	if _, err := a.photo(ctx, r, false); err == nil {
		t.Fatal("deleted attachment is still available")
	}
}

func TestVisibleChatLease(t *testing.T) {
	a := &account{state: status{Owner: "A"}, hubWake: make(chan struct{}, 1)}
	a.setVisible(command{Owner: "A", Peer: "P", Visible: true})
	a.setVisible(command{Owner: "A", Peer: "P", Visible: true})
	if a.visiblePeer != "P" || time.Now().After(a.visibleUntil) || len(a.hubWake) != 0 {
		t.Fatalf("unexpected visibility: peer=%s, until=%v, hub wake=%d", a.visiblePeer, a.visibleUntil, len(a.hubWake))
	}
	a.setVisible(command{Owner: "A", Peer: "P", Visible: false})
	if a.visiblePeer != "" || !a.visibleUntil.IsZero() {
		t.Fatal("background chat still marked visible")
	}
}

func TestReturnToForegroundRequestsOneHealthCheck(t *testing.T) {
	a := &account{state: status{Owner: "A", State: "online"}, resumeCheck: make(chan string, 1)}
	foreground := command{Owner: "A", Visible: true}
	a.setVisible(foreground)
	if len(a.resumeCheck) != 0 {
		t.Fatal("first poll requested a connection check")
	}
	a.lastForeground = time.Now().Add(-time.Minute)
	a.setVisible(command{Owner: "A"})
	if len(a.resumeCheck) != 0 {
		t.Fatal("background poll requested a connection check")
	}
	a.setVisible(foreground)
	select {
	case owner := <-a.resumeCheck:
		if owner != "A" {
			t.Fatalf("health check owner = %q", owner)
		}
	default:
		t.Fatal("no check requested after returning to the foreground")
	}
	a.setVisible(foreground)
	if len(a.resumeCheck) != 0 {
		t.Fatal("regular poll requested another connection check")
	}
}

func TestForegroundAdvancesAnOfflineReceiveLoop(t *testing.T) {
	a := &account{state: status{Owner: "A", State: "offline"}, resumeCheck: make(chan string, 1)}
	foreground := command{Owner: "A", Visible: true}
	for _, last := range []time.Time{{}, time.Now().Add(-time.Hour)} {
		a.lastForeground = last
		a.setVisible(foreground)
		select {
		case owner := <-a.resumeCheck:
			if owner != "A" {
				t.Fatalf("retry owner = %q", owner)
			}
		default:
			t.Fatal("foreground did not request an earlier retry while offline")
		}
		a.setVisible(foreground)
		if len(a.resumeCheck) != 0 {
			t.Fatal("regular foreground polling requested another retry")
		}
	}
}

func TestQueueDrainRefreshesConversations(t *testing.T) {
	a := &account{state: status{Owner: "A", State: "offline", CatchingUp: true, Revision: 5}}
	a.finishCatchUp("old account")
	if !a.state.CatchingUp || a.state.Revision != 5 {
		t.Fatalf("stale queue drain changed state: %+v", a.state)
	}
	// The authenticated socket may finish its queue before the secondary socket connects.
	a.finishCatchUp("A")
	a.finishCatchUp("A")
	if a.state.CatchingUp || a.state.Revision != 6 {
		t.Fatalf("queue drain did not refresh once: %+v", a.state)
	}
}
