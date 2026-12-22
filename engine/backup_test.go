package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

const backupTestOwner = "11111111-2222-4333-8444-555555555555"
const backupTestPeer = "22222222-2222-4333-8444-555555555555"

func backupAccount(t *testing.T, shared string) *account {
	t.Helper()
	a, err := openAccount(context.Background(), t.TempDir(), shared)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.close)
	return a
}

func backupExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func TestBackupFullAndTextRoundTrip(t *testing.T) {
	ctx := context.Background()
	shared := t.TempDir()
	origin := backupAccount(t, shared)
	body := strings.Repeat("Long text with Polish characters ąęź.", 3000)
	backupExec(t, origin.db, "INSERT INTO message VALUES(21,?,?,?,30,?,31,32)", backupTestOwner, backupTestPeer, backupTestOwner, body)
	backupExec(t, origin.db, "INSERT INTO message VALUES(22,?,?,?,40,'',41,42)", backupTestOwner, backupTestPeer, backupTestPeer)
	backupExec(t, origin.db, "INSERT INTO message VALUES(23,?,?,?,50,'deleted',51,52)", backupTestOwner, backupTestPeer, backupTestPeer)
	backupExec(t, origin.db, "INSERT INTO deleted_message VALUES(?,?,?,50)", backupTestOwner, backupTestPeer, backupTestPeer)
	backupExec(t, origin.db, "INSERT INTO message_edit VALUES(21,35,'edited')")

	backupExec(t, origin.db, "INSERT INTO call_history VALUES(8,?,?,'48',18,1,'missed',0)", backupTestOwner, backupTestPeer)
	backupExec(t, origin.db, "INSERT INTO outgoing_receipt VALUES(?,?,35,3)", backupTestOwner, backupTestPeer)
	backupExec(t, origin.db, "INSERT INTO backup_contact VALUES(?,?,'Test contact','+12025550123')", backupTestOwner, backupTestPeer)

	jpg := append([]byte{0xff, 0xd8, 0xff, 0xe0}, bytes.Repeat([]byte{0xab, 0xcc, 0xdd}, 50000)...)
	pointer := &signalpb.AttachmentPointer{
		ContentType: proto.String("image/jpeg"), FileName: proto.String("test.jpg"), Size: proto.Uint32(uint32(len(jpg))),
		Digest: bytes.Repeat([]byte{1}, 32), Key: bytes.Repeat([]byte{2}, 64),
	}
	raw, err := proto.Marshal(pointer)
	if err != nil {
		t.Fatal(err)
	}
	backupExec(t, origin.db, "INSERT INTO attachment VALUES(13,21,'test.jpg',?)", raw)
	pointer.Digest[0] = 5
	missing, err := proto.Marshal(pointer)
	if err != nil {
		t.Fatal(err)
	}
	backupExec(t, origin.db, "INSERT INTO attachment VALUES(14,22,'missing.jpg',?)", missing)
	cached := photoPath(origin.dir, 21, 13, photoToken(raw, "test.jpg"))
	if err = os.MkdirAll(filepath.Dir(cached), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(cached, jpg, 0600); err != nil {
		t.Fatal(err)
	}

	req := command{Op: "createBackup", Owner: backupTestOwner, Password: "a test-only password", Path: filepath.Join(shared, "full"), Full: true}
	result, err := origin.handleBackup(ctx, req, false)
	if err != nil || result != (backupResult{Messages: 2, Calls: 1, Files: 1, Missing: 1}) {
		t.Fatalf("full backup %+v, %v", result, err)
	}
	if _, err = origin.handleBackup(ctx, req, false); !errors.Is(err, errBackupExists) {
		t.Fatalf("overwrite result %v", err)
	}
	req.Op = "restoreBackup"
	req.Path += backupFileExtension
	final := backupAccount(t, shared)
	backupExec(t, final.db, "INSERT INTO message VALUES(21,?,?,?,100,'newer',100,100)", backupTestOwner, backupTestPeer, backupTestPeer)
	backupExec(t, final.db, "INSERT INTO outgoing_receipt VALUES(?,?,35,4)", backupTestOwner, backupTestPeer)
	for i := 0; i < 2; i++ {
		result, err = final.handleBackup(ctx, req, false)
		if err != nil || result != (backupResult{Messages: 2, Calls: 1, Files: 1, Missing: 1}) {
			t.Fatalf("restore attempt %d %+v, %v", i, result, err)
		}
	}
	var text string
	var message, attachment, stage int64
	if err = final.db.QueryRow("SELECT m.id,m.body,a.id FROM message m JOIN attachment a ON a.message=m.id WHERE m.sent=30").Scan(&message, &text, &attachment); err != nil || text != body || message == 21 {
		t.Fatalf("message mapping id=%d attachment=%d err=%v", message, attachment, err)
	}
	if err = final.db.QueryRow("SELECT stage FROM outgoing_receipt WHERE sent=35").Scan(&stage); err != nil || stage != 4 {
		t.Fatalf("existing delivery state %d, %v", stage, err)
	}
	published, err := final.photo(ctx, command{Owner: backupTestOwner, Peer: backupTestPeer, Attachment: attachment, Token: photoToken(raw, "test.jpg")}, false)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(published)
	if err != nil || !bytes.Equal(got, jpg) {
		t.Fatalf("restored photo differs, %v", err)
	}
	calls, err := final.recentCalls(ctx, backupTestOwner, 0)
	if err != nil || len(calls) != 1 || calls[0].Outcome != "missed" {
		t.Fatalf("restored calls %+v, %v", calls, err)
	}
	var count int
	if err = final.db.QueryRow("SELECT count(*) FROM message").Scan(&count); err != nil || count != 3 {
		t.Fatalf("restored messages %d, %v", count, err)
	}
	if err = final.db.QueryRow("SELECT body FROM live_message WHERE sent=30").Scan(&text); err != nil || text != "edited" {
		t.Fatalf("restored edit %q, %v", text, err)
	}

	req = command{Op: "createBackup", Owner: backupTestOwner, Password: "a test-only password", Path: filepath.Join(shared, "text.sbbackup")}
	result, err = origin.handleBackup(ctx, req, false)
	if err != nil || result != (backupResult{Messages: 1, Calls: 1}) {
		t.Fatalf("text backup %+v, %v", result, err)
	}
	req.Op = "restoreBackup"
	textOnly := backupAccount(t, shared)
	if result, err = textOnly.handleBackup(ctx, req, false); err != nil || result != (backupResult{Messages: 1, Calls: 1}) {
		t.Fatalf("text restore %+v, %v", result, err)
	}
	if err = textOnly.db.QueryRow("SELECT count(*) FROM attachment").Scan(&count); err != nil || count != 0 {
		t.Fatalf("text attachment count %d, %v", count, err)
	}
}

func TestBackupRejectsWrongAccountPasswordAndTruncatedFile(t *testing.T) {
	ctx := context.Background()
	shared := t.TempDir()
	origin := backupAccount(t, shared)
	backupExec(t, origin.db, "INSERT INTO message VALUES(1,?,?,?,30,'private body',31,32)", backupTestOwner, backupTestPeer, backupTestOwner)
	req := command{Op: "createBackup", Owner: backupTestOwner, Password: "a test-only password", Path: filepath.Join(shared, "test.sbbackup")}
	if _, err := origin.handleBackup(ctx, req, false); err != nil {
		t.Fatal(err)
	}
	ciphertext, err := os.ReadFile(req.Path)
	if err != nil || bytes.Contains(ciphertext, []byte("private body")) || bytes.Contains(ciphertext, []byte(backupTestPeer)) {
		t.Fatalf("archive confidentiality, %v", err)
	}
	req.Op = "restoreBackup"
	final := backupAccount(t, shared)
	wrong := req
	wrong.Owner = backupTestPeer
	if _, err := final.handleBackup(ctx, wrong, false); !errors.Is(err, errBackupAccount) {
		t.Fatalf("account error %v", err)
	}
	wrong = req
	wrong.Password = "incorrect password"
	if _, err := final.handleBackup(ctx, wrong, false); !errors.Is(err, errBackupInvalid) {
		t.Fatalf("password error %v", err)
	}
	if err = os.WriteFile(req.Path, ciphertext[:len(ciphertext)-1], 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := final.handleBackup(ctx, req, false); !errors.Is(err, errBackupInvalid) {
		t.Fatalf("truncate error %v", err)
	}
	var count int
	if err = final.db.QueryRow("SELECT count(*) FROM message").Scan(&count); err != nil || count != 0 {
		t.Fatalf("invalid copy modified history %d, %v", count, err)
	}
}
