package main

import (
	"context"
	"path/filepath"
	"testing"

	"go.mau.fi/mautrix-signal/pkg/signalmeow"
)

func TestOpenHubChatReturnsLocalHistoryAndPeerInOneRequest(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := openAccount(ctx, dir, filepath.Join(dir, "shared"))
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	owner := "11111111-2222-4333-8444-555555555555"
	peer := "22222222-2222-4333-8444-555555555555"
	a.mu.Lock()
	// The opener only uses the local database when the linked device is offline.
	a.client = &signalmeow.Client{}
	a.state = status{Owner: owner, State: "offline", Revision: 17}
	a.mu.Unlock()
	for _, seed := range []struct {
		query string
		args  []any
	}{
		{"INSERT INTO backup_contact VALUES(?,?,?,?)", []any{owner, peer, "Test contact", "+12025550123"}},
		{"INSERT INTO message VALUES(1,?,?,?,30,?,31,32)", []any{owner, peer, peer, "Latest chat message"}},
		{"INSERT INTO message VALUES(2,?,?,?,50,?,51,52)", []any{owner, owner, owner, "Different chat"}},
		{"INSERT INTO call_history VALUES(1,?,?,'7',28,1,'missed',0)", []any{owner, peer}},
	} {
		if _, err = a.db.Exec(seed.query, seed.args...); err != nil {
			t.Fatal(err)
		}
	}
	req := command{Op: "openHubChat", Owner: owner, Peer: peer, HubCard: true}
	data, err := a.handle(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	opening := data.(hubChatOpening)
	if opening.Session.State != "offline" || opening.Session.Revision != 17 || opening.Person.Peer != peer ||
		opening.Person.Name != "Test contact" || len(opening.History) != 2 ||
		opening.History[0].Text != "Latest chat message" || opening.History[1].Call == nil {
		t.Fatalf("unexpected opening: %+v", opening)
	}

	req.Owner = peer
	data, err = a.handle(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if refused := data.(hubChatOpening); refused.Person.Peer != "" || len(refused.History) != 0 {
		t.Fatalf("different account received chat data: %+v", refused)
	}

	group := "group:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	if _, err = a.db.Exec(`INSERT INTO signalberry_group(owner,peer,title,joined,avatar,seen,admin)
		VALUES(?,?,?,?,?,?,?)`, owner, group, "Test group", "member", "/avatar", 42, true); err != nil {
		t.Fatal(err)
	}
	person, err := a.hubChatPerson(ctx, owner, group)
	if err != nil || !person.Group || !person.GroupAdmin || person.GroupState != "member" || person.Name != "Test group" {
		t.Fatalf("group lookup: %+v, %v", person, err)
	}
}
