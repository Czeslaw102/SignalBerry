package main

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/events"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/web"
	"google.golang.org/protobuf/proto"
)

func TestSyncedOutgoingPhotoSurvivesRestartAndDownloads(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	photos := filepath.Join(dir, "photos")
	if err := os.Mkdir(photos, 0755); err != nil {
		t.Fatal(err)
	}
	album := filepath.Join(photos, "SignalBerry")
	open := func() *account {
		t.Helper()
		a, err := openAccount(ctx, dir, dir)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := open()
	owner := uuid.New()
	peer := uuid.New()
	var fixture bytes.Buffer
	if err := jpeg.Encode(&fixture, image.NewRGBA(image.Rect(0, 0, 7, 11)), nil); err != nil {
		t.Fatal(err)
	}
	photo := fixture.Bytes()
	var encrypted bytes.Buffer
	pointer, ciphertextLength, err := encryptAttachment(ctx, &encrypted, bytes.NewReader(photo), int64(len(photo)), maxPhoto, false)
	if err != nil {
		a.close()
		t.Fatal(err)
	}
	pointer.CdnNumber = proto.Uint32(3)
	pointer.AttachmentIdentifier = &signalpb.AttachmentPointer_CdnKey{CdnKey: "fixture"}
	pointer.ContentType = proto.String("image/jpeg")

	// The reply arrives first in the backlog, before the sent transcript.
	if !a.recordChatEvent(owner.String(), &events.ChatEvent{
		Info:  events.MessageInfo{Sender: peer, ChatID: peer.String(), ServerTimestamp: 1200},
		Event: &signalpb.DataMessage{Timestamp: proto.Uint64(1000), Body: proto.String("Reply")},
	}, 5000) {
		a.close()
		t.Fatal("could not save the queued reply")
	}
	transcript := &events.ChatEvent{
		Info: events.MessageInfo{Sender: owner, ChatID: peer.String(), ServerTimestamp: 1300},
		Event: &signalpb.DataMessage{
			Timestamp: proto.Uint64(1100), Attachments: []*signalpb.AttachmentPointer{pointer},
		},
	}
	for _, received := range []int64{5001, 5002} {
		if !a.recordChatEvent(owner.String(), transcript, received) {
			a.close()
			t.Fatal("could not save the queued photo")
		}
	}
	// Existing installations stored this fallback without an extension.
	if _, err := a.db.Exec("UPDATE attachment SET name='zalacznik'"); err != nil {
		a.close()
		t.Fatal(err)
	}
	a.close()
	a = open()
	defer a.close()

	history, err := a.history(ctx, owner.String(), peer.String(), 0)
	if err != nil || len(history) != 2 || history[0].Text != "Reply" || history[0].DisplayAt != 1200 ||
		!history[1].Own || history[1].DisplayAt != 1100 || len(history[1].Files) != 1 || history[1].UnreadAt != 0 {
		t.Fatalf("history after restart = %+v, %v", history, err)
	}
	file := history[1].Files[0]
	if file.Photo == "" || file.Name != "zalacznik.jpg" {
		t.Fatalf("expected a photo preview, got %+v", file)
	}
	oldClient := web.SignalHTTPClient
	t.Cleanup(func() { web.SignalHTTPClient = oldClient })
	web.SignalHTTPClient = &http.Client{Transport: attachmentTestTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "cdn3.signal.org" || req.URL.Path != "/attachments/fixture" {
			t.Errorf("unexpected photo endpoint: %s", req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, ContentLength: ciphertextLength,
			Body: io.NopCloser(bytes.NewReader(encrypted.Bytes())), Request: req}, nil
	})}
	req := command{Owner: owner.String(), Peer: peer.String(), Attachment: file.ID, Token: file.Photo}
	checkExport := func(req command, online bool, name string) {
		t.Helper()
		export, err := a.download(ctx, owner.String(), req, online)
		if err != nil || export.Folder != "photos" || export.Name != name {
			t.Fatalf("download = %+v, %v", export, err)
		}
		path := filepath.Join(album, export.Name)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0644 {
			t.Fatalf("export is not readable by the system: %v", info.Mode())
		}
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, photo) {
			t.Fatalf("export differs from original, size %d, error %v", len(got), err)
		}
		decoded, err := jpeg.Decode(bytes.NewReader(got))
		if err != nil || decoded.Bounds().Size() != image.Pt(7, 11) {
			t.Fatalf("exported JPEG could not be decoded with expected dimensions: %v", err)
		}
	}
	checkExport(req, true, "zalacznik.jpg")
	if info, err := os.Stat(album); err != nil || info.Mode().Perm() != 0755 {
		t.Fatalf("photo album = %v, %v", info, err)
	}
	path, err := a.photo(ctx, req, true)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, photo) {
		t.Fatalf("cached photo = %q, %v", got, err)
	}
	checkExport(req, false, "zalacznik (2).jpg")
	req.Path = filepath.Join(album, "zalacznik.jpg")
	if _, err := a.download(ctx, owner.String(), req, false); err == nil {
		t.Fatal("explicit save overwrote an existing attachment")
	}
}

func TestExportAttachmentUsesActualImageFormatAndRejectsIncompleteFiles(t *testing.T) {
	root := t.TempDir()
	photos := filepath.Join(root, "photos")
	if err := os.Mkdir(photos, 0755); err != nil {
		t.Fatal(err)
	}
	a := account{shared: root}
	var fixture bytes.Buffer
	if err := png.Encode(&fixture, image.NewRGBA(image.Rect(0, 0, 6, 8))); err != nil {
		t.Fatal(err)
	}
	pointer := &signalpb.AttachmentPointer{
		FileName: proto.String("photo.jpg"), ContentType: proto.String("image/jpeg"), Size: proto.Uint32(uint32(fixture.Len())),
	}
	got, err := a.exportAttachment(command{}, pointer, bytes.NewReader(fixture.Bytes()))
	if err != nil || got != (savedAttachment{Name: "photo.png", Folder: "photos"}) {
		t.Fatalf("export = %+v, %v", got, err)
	}
	pointer.Size = proto.Uint32(pointer.GetSize() + 1)
	if _, err := a.exportAttachment(command{}, pointer, bytes.NewReader(fixture.Bytes())); err == nil {
		t.Fatal("exported an incomplete photo")
	}
	entries, err := os.ReadDir(filepath.Join(photos, "SignalBerry"))
	if err != nil || len(entries) != 1 || entries[0].Name() != "photo.png" {
		t.Fatalf("unexpected files after failed export: %v, %v", entries, err)
	}
}

func TestSyncedTranscriptRestoresMissingPhotoWithoutDuplicates(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	message := &signalpb.DataMessage{Timestamp: proto.Uint64(100), Body: proto.String("Caption")}
	if _, err = a.recordAt("owner", "peer", "owner", message, 100); err != nil {
		t.Fatal(err)
	}
	message.Attachments = []*signalpb.AttachmentPointer{{FileName: proto.String("android.jpg")}}
	for _, want := range []bool{true, false} {
		got, err := a.recordWithServerTime("owner", "peer", "owner", message, 500, 110)
		if err != nil || got != want {
			t.Fatalf("attachment change = %t, want %t, error %v", got, want, err)
		}
	}
	history, err := a.history(ctx, "owner", "peer", 0)
	if err != nil || len(history) != 1 || len(history[0].Files) != 1 || history[0].Files[0].Name != "android.jpg" {
		t.Fatalf("history = %+v, %v", history, err)
	}
}
