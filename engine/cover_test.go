package main

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

func TestActiveFrameUnreadAndMissed(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	const owner, peer = "account", "peer"
	a.state.Owner = owner
	record := func(sender string, timestamp uint64) {
		t.Helper()
		if err := a.record(owner, peer, sender, &signalpb.DataMessage{Timestamp: proto.Uint64(timestamp), Body: proto.String("Message")}); err != nil {
			t.Fatal(err)
		}
		a.changed()
	}
	check := func(messages, missed int) {
		t.Helper()
		got, err := a.activeFrame(ctx, owner, a.state.Revision)
		if err != nil || got != (coverCounts{Messages: messages, Missed: missed}) {
			t.Fatalf("counts %v, %v, want %d messages and %d calls", got, err, messages, missed)
		}
	}
	record(peer, 10)
	record(peer, 20)
	record(owner, 30)
	a.recordCall(owner, peer, 1, 40, true, "missed", 0)
	a.recordCall(owner, peer, 2, 50, true, "completed", 8)
	a.recordCall("other account", peer, 3, 60, true, "missed", 0)
	check(2, 1)
	if changed, err := a.markVisibleRead(ctx, command{Owner: owner, Peer: peer, Visible: true, Read: []uint64{10, 20}}); err != nil || !changed {
		t.Fatalf("mark read = %t, %v", changed, err)
	}
	a.changed()
	a.seeMissedCalls(ctx, owner)
	check(0, 0)
	a.recordCall(owner, peer, 4, 70, true, "missed", 0)
	check(0, 1)
}

func TestHubCardAndMainWindowVisibilityAreIndependent(t *testing.T) {
	a := &account{state: status{Owner: "account", State: "online"}}
	a.setVisible(command{Owner: "account", Peer: "card-chat", HubCard: true, Visible: true})
	a.setVisible(command{Owner: "account", Peer: "main-chat", Visible: true})
	a.setVisible(command{Owner: "account"})
	if a.visiblePeer != "" || a.cardPeer != "card-chat" || !a.cardUntil.After(time.Now()) {
		t.Fatalf("main window changed the card lease: %q, %q, %v", a.visiblePeer, a.cardPeer, a.cardUntil)
	}
	a.setVisible(command{HubCard: true})
	if a.cardPeer != "" || !a.cardUntil.IsZero() {
		t.Fatal("closing the Hub card retained its visible chat")
	}
}

func TestStatusRespondsWhileBothDatabasePoolsAreBusy(t *testing.T) {
	ctx := context.Background()
	a := backupAccount(t, t.TempDir())
	a.db.SetMaxOpenConns(1)
	a.snapshots.SetMaxOpenConns(1)
	for _, pool := range []*sql.DB{a.db, a.snapshots} {
		conn, err := pool.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
	}
	a.mu.Lock()
	a.state.Owner, a.state.State = backupTestOwner, "online"
	a.mu.Unlock()
	deadline, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	v, err := a.handle(deadline, command{Op: "status", Owner: backupTestOwner, Cover: true, Visible: true, CallsVisible: true})
	if err != nil || deadline.Err() != nil || v.(status).State != "online" {
		t.Fatalf("status with busy database: %v / %v", err, deadline.Err())
	}
}

func TestIndependentChatRevisions(t *testing.T) {
	a := &account{state: status{Owner: "owner", Revision: 1}}
	observe := func(peer string, card bool, want int64) {
		t.Helper()
		s := a.state
		a.observeChat(&s, command{Owner: "owner", Peer: peer, HubCard: card})
		if s.ChatPeer != peer || s.ChatRevision != want {
			t.Fatalf("peer %s revision %d, want %d", s.ChatPeer, s.ChatRevision, want)
		}
	}
	observe("a", false, 1)
	observe("b", true, 1)
	a.changedChat("b")
	observe("a", false, 1)
	observe("b", true, 2)
	a.changed()
	a.changedChat("c")
	observe("a", false, 3)
	observe("b", true, 3)
	observe("c", false, 4)
}
