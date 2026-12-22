package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

func TestHistorySurvivesRestartAndSeparatesOwners(t *testing.T) {
	dir := t.TempDir()
	open := func() *account {
		t.Helper()
		a, err := openAccount(context.Background(), dir, dir)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := open()
	m := &signalpb.DataMessage{Timestamp: proto.Uint64(40), Body: proto.String("cześć"), Attachments: []*signalpb.AttachmentPointer{
		{FileName: proto.String("../../zdjęcie.jpg")}, {FileName: proto.String("film.mp4")}}}
	for _, owner := range []string{"A", "A", "B"} {
		if err := a.record(owner, "P", "P", m); err != nil {
			t.Fatal(err)
		}
	}
	a.close()
	a = open()
	defer a.close()
	got, err := a.history(context.Background(), "A", "P", 0)
	if err != nil || len(got) != 1 || got[0].Text != "cześć" || len(got[0].Files) != 2 || got[0].Files[0].Name != "zdjęcie.jpg" {
		t.Fatalf("history = %+v, %v", got, err)
	}
	del := &signalpb.DataMessage{Delete: &signalpb.DataMessage_Delete{TargetSentTimestamp: m.Timestamp}}
	if err = a.record("A", "P", "P", del); err != nil {
		t.Fatal(err)
	}
	for owner, want := range map[string]int{"A": 0, "B": 1} {
		got, err = a.history(context.Background(), owner, "P", 0)
		if err != nil || len(got) != want {
			t.Fatal(owner, got, err)
		}
	}
}

func TestPrivateMediaAndTransientMessages(t *testing.T) {
	dir := t.TempDir()
	shared := filepath.Join(dir, "shared")
	if err := os.Mkdir(shared, 0700); err != nil {
		t.Fatal(err)
	}
	a, err := openAccount(context.Background(), dir, shared)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	for _, m := range []*signalpb.DataMessage{
		{Timestamp: proto.Uint64(1), Body: proto.String("raz"), IsViewOnce: proto.Bool(true)},
		{Timestamp: proto.Uint64(2), Body: proto.String("chwilowa"), ExpireTimer: proto.Uint32(120)},
	} {
		if err := a.record("A", "P", "P", m); err != nil {
			t.Fatal(err)
		}
	}
	got, err := a.history(context.Background(), "A", "P", 0)
	if err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	link := filepath.Join(shared, "photo")
	if err := os.Symlink(filepath.Join(dir, "signal.db"), link); err != nil {
		t.Fatal(err)
	}
	if _, err := a.sharedPath(link, true); err == nil {
		t.Fatal("private database accepted as a shared attachment")
	}
	if _, err := a.sharedPath(filepath.Join(shared, "new.jpg"), false); err != nil {
		t.Fatal(err)
	}
}

func TestLinkStateAndCommandsWithoutSession(t *testing.T) {
	dir := t.TempDir()
	a, err := openAccount(context.Background(), dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	res, err := a.handle(context.Background(), command{Op: "status"})
	if err != nil || res.(status).State != "unlinked" {
		t.Fatal(res, err)
	}
	if _, err := a.handle(context.Background(), command{Op: "send", Text: "hej"}); err == nil {
		t.Fatal("accepted without session")
	}
}

func TestConversationPreviewUsesLatestTimestampWithinAccount(t *testing.T) {
	dir := t.TempDir()
	a, err := openAccount(context.Background(), dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	add := func(owner, peer, sender string, sent uint64, text string, files ...*signalpb.AttachmentPointer) {
		t.Helper()
		if err := a.record(owner, peer, sender, &signalpb.DataMessage{
			Timestamp: proto.Uint64(sent), Body: proto.String(text), Attachments: files,
		}); err != nil {
			t.Fatal(err)
		}
	}
	add("A", "P", "P", 50, "pierwsza z tej samej chwili")
	add("A", "P", "A", 50, "", &signalpb.AttachmentPointer{FileName: proto.String("zdjęcie.jpg")})
	add("A", "P", "P", 25, "starsza odebrana później")
	add("B", "P", "B", 75, "wiadomość innego konta")
	add("A", "X", "X", 60, "ukryty kontakt")

	people := map[string]contact{"P": {Name: "Patryk", Phone: "+48000000000", Peer: "P"}}
	if err := a.addConversationPreviews(context.Background(), "A", people, map[string]bool{"X": true}); err != nil {
		t.Fatal(err)
	}
	got := people["P"]
	if len(people) != 1 || got.Name != "Patryk" || got.Phone != "+48000000000" ||
		got.Last != 50 || got.Preview != "" || !got.LastOwn || !got.LastFiles || got.LastDelivery != deliverySent {
		t.Fatalf("unexpected conversation preview: %+v", people)
	}
	if _, err := a.db.Exec("INSERT INTO outgoing_receipt VALUES(?,?,?,?),(?,?,?,?)",
		"A", "P", 50, deliveryDelivered, "B", "P", 50, deliveryRead); err != nil {
		t.Fatal(err)
	}
	if err := a.addConversationPreviews(context.Background(), "A", people, nil); err != nil || people["P"].LastDelivery != deliveryDelivered {
		t.Fatalf("delivery preview = %+v, %v", people["P"], err)
	}
	add("A", "P", "P", 51, "nowsza odebrana")
	if err := a.addConversationPreviews(context.Background(), "A", people, nil); err != nil || people["P"].LastDelivery != 0 {
		t.Fatalf("incoming preview = %+v, %v", people["P"], err)
	}
}

func TestHistoryUsesSignalTimeForOutOfOrderBacklogAcrossPages(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	add := func(sender string, sent, server uint64, received int64, body string) {
		t.Helper()
		ok, err := a.recordWithServerTime("A", "P", sender, &signalpb.DataMessage{
			Timestamp: proto.Uint64(sent), Body: proto.String(body),
		}, received, server)
		if err != nil || !ok {
			t.Fatalf("record %s: %v", body, err)
		}
	}
	add("P", 100, 100, 900, "starsza")
	add("P", 170, 185, 901, "zaraz")
	// Android sends the question at 180, but its transcript arrives much
	// later. The peer's clock is also out of step with the server.
	add("A", 180, 250, 902, "pytanie")
	add("P", 220, 190, 903, "z zegarem do przodu")
	for i := range 48 {
		at := 300 + i
		add("P", uint64(at), uint64(at), int64(at)+900, fmt.Sprint(at))
	}

	newest, err := a.history(ctx, "A", "P", 0)
	if err != nil || len(newest) != 50 {
		t.Fatalf("newest page has %d messages: %v", len(newest), err)
	}
	future, answer := newest[48], newest[49]
	if answer.Text != "zaraz" || answer.DisplayAt != 185 ||
		future.Sent != 220 || future.DisplayAt != 190 || future.UnreadAt != 220 {
		t.Fatalf("incorrect ordering or timestamps: %+v %+v", future, answer)
	}
	older, err := a.history(ctx, "A", "P", answer.ID)
	if err != nil || len(older) != 2 || older[0].Text != "pytanie" || older[0].DisplayAt != 180 {
		t.Fatalf("older page = %+v, %v", older, err)
	}
	floor := older[0].ID
	refreshed, err := a.historyRange(ctx, "A", "P", "P", 0, floor)
	if err != nil || len(refreshed) != 51 || refreshed[50].ID != floor {
		t.Fatalf("refreshed page has %d messages: %v", len(refreshed), err)
	}
}

func TestTimelineUpgradeKeepsLegacyMessages(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := sql.Open("sqlite3", filepath.Join(dir, "signal.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`
		CREATE TABLE message(id INTEGER PRIMARY KEY, owner TEXT NOT NULL, peer TEXT NOT NULL,
			sender TEXT NOT NULL, sent INTEGER NOT NULL, body TEXT NOT NULL, UNIQUE(owner,peer,sender,sent));
		CREATE VIEW live_message AS SELECT id,owner,peer,sender,sent,body,0 AS edited FROM message;
		INSERT INTO message VALUES (1,'A','P','A',180,'pytanie'),(2,'A','P','P',170,'zaraz');`)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	got, err := a.history(ctx, "A", "P", 0)
	if err != nil || len(got) != 2 || got[0].ID != 1 || got[1].ID != 2 || got[0].DisplayAt != 180 {
		t.Fatalf("legacy history = %+v, %v", got, err)
	}
}

func TestSendTimeUsesTheUIAction(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	queued := now.Add(-3 * time.Second).UnixMilli()
	if got := (command{QueuedAt: queued}).sendTime(now); got != uint64(queued) {
		t.Fatalf("timestamp = %d, want %d", got, queued)
	}
	for _, invalid := range []int64{0, now.Add(time.Millisecond).UnixMilli(), now.Add(-2 * time.Minute).UnixMilli()} {
		if got := (command{QueuedAt: invalid}).sendTime(now); got != uint64(now.UnixMilli()) {
			t.Fatalf("fallback timestamp = %d", got)
		}
	}
}
func TestChatSearchPagesAndJumpsWithinConversation(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	for i := int64(1); i <= 125; i++ {
		if _, err := a.recordAt("A", "P", "A", &signalpb.DataMessage{
			Timestamp: proto.Uint64(uint64(i)), Body: proto.String("Żółta wiadomość"),
		}, i); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.recordAt("A", "another", "A", &signalpb.DataMessage{
		Timestamp: proto.Uint64(126), Body: proto.String("Żółta wiadomość"),
	}, 126); err != nil {
		t.Fatal(err)
	}
	first, err := a.searchMessages(ctx, "A", "P", " żÓŁTA ", 0)
	if err != nil || len(first.IDs) != 100 || !first.More {
		t.Fatalf("first results: %v, %v", first, err)
	}
	next, err := a.searchMessages(ctx, "A", "P", "żółta", first.IDs[99])
	if err != nil || len(next.IDs) != 25 || next.More || next.IDs[0] == first.IDs[99] {
		t.Fatalf("older results: %v, %v", next, err)
	}
	after := next.IDs[0]
	window, err := a.historyWindow(ctx, "A", "P", "P", 0, 0, after)
	if err != nil || len(window) != 36 || window[11].ID != after {
		t.Fatalf("search jump: %d rows, %v", len(window), err)
	}
}

func TestHistorySnapshotDoesNotBlockSendTransaction(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	snapshot, err := a.snapshots.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Rollback()
	var count int
	if err := snapshot.QueryRowContext(ctx, "SELECT count(*) FROM message").Scan(&count); err != nil {
		t.Fatal(err)
	}
	writer, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback()
	if _, err := writer.ExecContext(ctx, "INSERT INTO message(owner,peer,sender,sent,body) VALUES('A','B','A',1,'hello')"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := snapshot.QueryRowContext(ctx, "SELECT count(*) FROM message").Scan(&count); err != nil || count != 0 {
		t.Fatalf("unstable history snapshot: count=%d err=%v", count, err)
	}
}

func TestLargeImportedChatPreviewAndRead(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	_, err = a.db.Exec(`WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<100000)
		INSERT INTO message(owner,peer,sender,sent,timeline_at,body) SELECT 'A','P','P',n,n,'message '||n FROM seq;
		INSERT INTO incoming_read(owner,sender,sent,acknowledged) SELECT owner,sender,sent,1 FROM message WHERE sent<100000`)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	people := map[string]contact{}
	if err := a.addConversationPreviews(ctx, "A", people, nil); err != nil || people["P"].Preview != "message 100000" {
		t.Fatalf("newest = %+v, err=%v", people["P"], err)
	}
	t.Logf("preview of 100000 messages: %v", time.Since(start))
	r := command{Owner: "A", Peer: "P", Visible: true, Through: 100000}
	for _, want := range []bool{true, false} {
		start = time.Now()
		if changed, err := a.markVisibleRead(ctx, r); err != nil || changed != want {
			t.Fatalf("read changed=%v err=%v", changed, err)
		}
		t.Logf("read changed=%v: %v", want, time.Since(start))
	}
}
