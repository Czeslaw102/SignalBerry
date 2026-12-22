package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"
)

func TestConversationIndexUpgradeAndMaintenance(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite3", t.TempDir()+"/old.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &account{ctx: ctx, db: db, snapshots: db}
	backupExec(t, db, "CREATE TABLE signalmeow_device(aci_uuid TEXT PRIMARY KEY,password TEXT)")
	backupExec(t, db, "CREATE TABLE signalmeow_recipients(account_id TEXT,aci_uuid TEXT,pni_uuid TEXT)")
	backupExec(t, db, schema)
	if err = a.upgradeTimeline(); err != nil {
		t.Fatal(err)
	}
	backupExec(t, db, `INSERT INTO message VALUES(1,'a','p','p',1,'before',1,1),(2,'a','p','a',2,'mine',2,2),(3,'z','p','p',9,'other',9,9);
	INSERT INTO outgoing_receipt VALUES('a','p',2,3);
	INSERT INTO message_edit VALUES(1,10,'edited');
	INSERT INTO incoming_read VALUES('a','p',10,1);
	INSERT INTO attachment(message,name,pointer) VALUES(2,'sample',X'');
	INSERT INTO call_history VALUES(1,'a','p','42',3,1,'missed',0)`)
	if err = a.installConversationIndex(); err != nil {
		t.Fatal(err)
	}
	check := func(id int, preview string, delivery, files, unread int) {
		t.Helper()
		var gotID, gotDelivery, gotFiles, gotUnread int
		var gotPreview string
		err := db.QueryRow(`SELECT id,preview,delivery,files,coalesce((SELECT total FROM conversation_badge WHERE owner='a' AND peer='p'),0)
		FROM conversation_head WHERE owner='a' AND peer='p'`).Scan(&gotID, &gotPreview, &gotDelivery, &gotFiles, &gotUnread)
		if err != nil || gotID != id || gotPreview != preview || gotDelivery != delivery || gotFiles != files || gotUnread != unread {
			t.Fatalf("head=(%d %q %d %d), unread=%d err=%v", gotID, gotPreview, gotDelivery, gotFiles, gotUnread, err)
		}
	}
	check(2, "mine", 3, 1, 0)
	backupExec(t, db, "INSERT INTO deleted_message VALUES('a','p','a',2)")
	check(1, "edited", 0, 0, 0)
	backupExec(t, db, "INSERT INTO message_edit VALUES(1,11,'later')")
	check(1, "later", 0, 0, 1)
	backupExec(t, db, "INSERT INTO incoming_read VALUES('a','p',11,1)")
	check(1, "later", 0, 0, 0)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = beginConversationRebuild(ctx, tx); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec("DELETE FROM message WHERE owner='a'"); err != nil {
		t.Fatal(err)
	}
	if err = finishConversationRebuild(ctx, tx, "a"); err != nil {
		t.Fatal(err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	check(1, "later", 0, 0, 0)
	if err = a.installConversationIndex(); err != nil {
		t.Fatal(err)
	}
	var other int
	if err = db.QueryRow("SELECT total FROM conversation_badge WHERE owner='z'").Scan(&other); err != nil || other != 1 {
		t.Fatalf("other owner %d: %v", other, err)
	}
}

func TestIncrementalTimelineAndInbox(t *testing.T) {
	ctx := context.Background()
	a := backupAccount(t, t.TempDir())
	const owner, peer = "A", "P"
	r := command{Owner: owner, Peer: peer}
	stamp := func() { r.Cursor = a.state.Revision; r.Epoch = a.timelineEpoch }
	stamp()
	backupExec(t, a.db, `INSERT INTO message VALUES(1,'A','P','A',100,'first',100,100),
	(2,'A','X','A',100,'another chat',100,100),(3,'B','P','B',100,'another owner',100,100)`)
	a.changedStamp(peer, 100)
	check := func(count int, delta bool) timelineReply {
		t.Helper()
		v, err := a.timeline(ctx, r, peer)
		if err != nil || v.Delta != delta || len(v.Messages) != count {
			t.Fatalf("delta=%t rows=%d want=%d error=%v", v.Delta, len(v.Messages), count, err)
		}
		return v
	}
	v := check(1, true)
	if v.Messages[0].ID != 1 {
		t.Fatal("crossed chat boundary")
	}
	list, err := a.contactUpdates(ctx, r)
	if err != nil || !list.Delta || len(list.People) != 1 || list.People[0].Preview != "first" {
		t.Fatalf("inbox %+v %v", list, err)
	}
	stamp()
	backupExec(t, a.db, "INSERT INTO outgoing_receipt VALUES('A','P',100,3)")
	a.changedReceipts([]uint64{100})
	if check(1, true).Messages[0].Delivery != 3 {
		t.Fatal("lost read receipt")
	}
	list, err = a.contactUpdates(ctx, r)
	if err != nil || !list.Delta || len(list.People) != 2 {
		t.Fatalf("receipt peers %+v %v", list, err)
	}
	stamp()
	backupExec(t, a.db, "INSERT INTO deleted_message VALUES('A','P','A',100)")
	a.recordTimelineChange(timelineChange{peer: peer, ids: []int64{1}})
	v = check(0, true)
	if len(v.IDs) != 1 || v.IDs[0] != 1 {
		t.Fatal("missing removal")
	}
	r.Epoch = "previous service"
	check(0, false)
	stamp()
	for i := 0; i <= journalSize; i++ {
		a.changedStamp("X", 100)
	}
	check(0, false)
	stamp()
	a.changed() // unscoped contact/group information may affect all rows
	check(0, false)
}

func TestLongHistoryUsesOneRowForIncomingMessage(t *testing.T) {
	a := backupAccount(t, t.TempDir())
	ctx := context.Background()
	backupExec(t, a.db, `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<100000)
	INSERT INTO message(id,owner,peer,sender,sent,timeline_at,body) SELECT i,'A','P','P',i,i,'test' FROM n`)
	r := command{Owner: "A", Peer: "P", Floor: 1, Epoch: a.timelineEpoch, Cursor: a.state.Revision}
	a.changedStamp("P", 100000)
	planRows, err := a.snapshots.QueryContext(ctx, "EXPLAIN QUERY PLAN "+changedMessageIDs, "A", "P", "[100000]", maxDeltaKeys+1)
	if err != nil {
		t.Fatal(err)
	}
	var plan string
	for planRows.Next() {
		var id, parent, unused int
		var detail string
		if err := planRows.Scan(&id, &parent, &unused, &detail); err != nil {
			planRows.Close()
			t.Fatal(err)
		}
		plan += detail + "\n"
	}
	planRows.Close()
	if err := planRows.Err(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan, "message_by_stamp (owner=? AND sent=? AND peer=?)") ||
		!strings.Contains(plan, "edit_by_stamp (sent=?)") {
		t.Fatalf("lookup did not seek directly to changed timestamps:\n%s", plan)
	}
	start := time.Now()
	v, err := a.timeline(ctx, r, "P")
	if err != nil || !v.Delta || len(v.Messages) != 1 || v.Messages[0].ID != 100000 {
		t.Fatalf("single refresh rows=%d err=%v", len(v.Messages), err)
	}
	t.Logf("100000 stored, one changed row returned in %s", time.Since(start))
	r.Epoch = "lost cursor"
	v, err = a.timeline(ctx, r, "P")
	if err != nil || v.Delta || !v.Truncated || len(v.Messages) != maxRecoveryRows || v.Messages[0].ID != 100000 {
		t.Fatalf("recovery rows=%d err=%v", len(v.Messages), err)
	}
}

func TestTimelineWatchWakesBothWindows(t *testing.T) {
	a := &account{timelineEpoch: "run"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var readers []net.Conn
	for i := 0; i < 2; i++ {
		server, reader := net.Pipe()
		defer reader.Close()
		readers = append(readers, reader)
		go func() {
			defer server.Close()
			a.watchTimeline(ctx, server, json.NewEncoder(server), command{Epoch: "run"})
		}()
	}
	a.changedStamp("peer", 1)
	for _, reader := range readers {
		reader.SetReadDeadline(time.Now().Add(time.Second))
		var event timelineNotice
		if err := json.NewDecoder(reader).Decode(&event); err != nil || !event.Changed ||
			event.Peer != "peer" || event.Revision != 1 || event.Epoch != "run" {
			t.Fatalf("notification %v %v", event, err)
		}
	}
}

func TestTimelineNoticeCoversEveryChangeSinceLastWake(t *testing.T) {
	a := &account{timelineEpoch: "run"}
	a.changedStamp("A", 1)
	a.changedStamp("A", 2)
	if n := a.noticeSince(0); n.Peer != "A" || n.Revision != 2 {
		t.Fatalf("same chat: %+v", n)
	}
	a.changedStamp("B", 3)
	if n := a.noticeSince(0); n.Peer != "" || n.Revision != 3 {
		t.Fatalf("mixed chats: %+v", n)
	}
	a.changedReceipts([]uint64{1})
	if n := a.noticeSince(3); n.Peer != "" {
		t.Fatalf("unscoped receipt: %+v", n)
	}
	a.changed()
	if n := a.noticeSince(4); n.Peer != "" {
		t.Fatalf("unrecorded change: %+v", n)
	}
	for i := 0; i <= journalSize; i++ {
		a.changedStamp("B", uint64(i+1))
	}
	if n := a.noticeSince(4); n.Peer != "" {
		t.Fatalf("journal overflow: %+v", n)
	}
}
