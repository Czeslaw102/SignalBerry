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

func TestSentTranscriptRetriesOwnCopyAcrossRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	createArchiveTestDevice(t, a)
	first := &signalpb.SyncMessage_Sent{Timestamp: proto.Uint64(111), Message: &signalpb.DataMessage{
		Timestamp: proto.Uint64(111), Body: proto.String("first"), Attachments: []*signalpb.AttachmentPointer{{ContentType: proto.String("image/jpeg")}},
	}}
	second := &signalpb.SyncMessage_Sent{Timestamp: proto.Uint64(222), Message: &signalpb.DataMessage{Body: proto.String("second")}}
	for _, msg := range []*signalpb.SyncMessage_Sent{first, second} {
		if err := a.enqueueTranscript(backupTestOwner, "peer", msg); err != nil {
			a.close()
			t.Fatal(err)
		}
	}
	a.close()

	// Reopen the same on-disk queue without starting a real Signal account.
	db, err := sql.Open("sqlite3", filepath.Join(dir, "signal.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a = &account{ctx: ctx, db: db}
	flush := func(owner string, want *signalpb.SyncMessage_Sent, sendErr error) {
		t.Helper()
		called := false
		done, err := a.flushTranscript(ctx, owner, func(_ context.Context, got *signalpb.SyncMessage_Sent) error {
			called = true
			if !proto.Equal(got, want) {
				t.Fatalf("wrong transcript: %v", got)
			}
			return sendErr
		})
		if err != nil || called != (want != nil) || done != called {
			t.Fatalf("processed=%t called=%t err=%v", done, called, err)
		}
	}
	flush("other", nil, nil)
	flush(backupTestOwner, first, errors.New("HTTP 400"))
	flush(backupTestOwner, nil, nil) // backoff also holds this chat's later messages
	backupExec(t, db, "UPDATE pending_sent_transcript SET retry_at=0")
	flush(backupTestOwner, first, nil)
	flush(backupTestOwner, second, nil)
	flush(backupTestOwner, nil, nil)
	if err := a.enqueueTranscript(backupTestOwner, "peer", first); err != nil {
		t.Fatal(err)
	}
	backupExec(t, db, "UPDATE signalmeow_device SET password='new-link' WHERE aci_uuid=?", backupTestOwner)
	flush(backupTestOwner, nil, nil)
}
