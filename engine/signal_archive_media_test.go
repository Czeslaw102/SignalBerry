package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/backuppb"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/web"
	"google.golang.org/protobuf/proto"
)

func TestTransferMediaRecoversLocatorAndOpensPhoto(t *testing.T) {
	ctx := context.Background()
	a := backupAccount(t, t.TempDir())
	if err := os.WriteFile(filepath.Join(filepath.Dir(a.dir), "signalberry-settings.ini"), []byte("[General]\ncollectLogs=true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(a.shared, "downloads"), 0755); err != nil {
		t.Fatal(err)
	}
	logs := &serviceDiagnostics{dataDir: a.dir, shared: a.shared}
	t.Cleanup(logs.close)
	ctx = context.WithValue(ctx, diagnosticsKey{}, logs)
	plain := []byte{0xff, 0xd8, 0xff, 0xe0, 1, 2, 3, 4, 5}
	var sealed bytes.Buffer
	pointer, sealedSize, err := encryptAttachment(ctx, &sealed, bytes.NewReader(plain), int64(len(plain)), maxPhoto, false)
	if err != nil {
		t.Fatal(err)
	}
	locator := &backuppb.FilePointer_LocatorInfo{Key: pointer.Key, Size: uint32(len(plain))}
	hash := sha256.Sum256(plain)
	locator.IntegrityCheck = &backuppb.FilePointer_LocatorInfo_PlaintextHash{PlaintextHash: hash[:]}
	fp := &backuppb.FilePointer{LocatorInfo: locator, ContentType: proto.String("image/jpeg"), FileName: proto.String("test.jpg")}
	when := uint64(time.Now().Add(-time.Hour).UnixMilli())
	syncMedia := func(sent uint64) signalHistoryResult {
		t.Helper()
		peer := uuid.MustParse(backupTestPeer)
		frames := []*backuppb.Frame{
			{Item: &backuppb.Frame_Recipient{Recipient: &backuppb.Recipient{Id: 1,
				Destination: &backuppb.Recipient_Contact{Contact: &backuppb.Contact{Aci: peer[:]}}}}},
			{Item: &backuppb.Frame_Chat{Chat: &backuppb.Chat{Id: 1, RecipientId: 1}}},
			{Item: &backuppb.Frame_ChatItem{ChatItem: &backuppb.ChatItem{ChatId: 1, AuthorId: 1, DateSent: sent,
				DirectionalDetails: &backuppb.ChatItem_Incoming{Incoming: &backuppb.ChatItem_IncomingMessageDetails{DateReceived: sent}},
				Item: &backuppb.ChatItem_StandardMessage{StandardMessage: &backuppb.StandardMessage{
					Attachments: []*backuppb.MessageAttachment{{Pointer: fp}},
				}},
			}}},
		}
		result, err := a.mergeSignalHistory(ctx, backupTestOwner, func(visit func(*backuppb.Frame) error) error {
			for _, frame := range frames {
				if err := visit(frame); err != nil {
					return err
				}
			}
			return nil
		}, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	if result := syncMedia(when); result.Missing != 1 || result.media.noLocator != 1 {
		t.Fatalf("missing locator was not recorded: %+v", result)
	}
	var id int64
	var raw []byte
	if err := a.db.QueryRow("SELECT id,pointer FROM attachment").Scan(&id, &raw); err != nil {
		t.Fatal(err)
	}
	request := command{Owner: backupTestOwner, Peer: backupTestPeer, Attachment: id, Token: photoToken(raw, "test.jpg")}
	if _, err := a.photo(ctx, request, true); !errors.Is(err, errAttachmentUnavailable) {
		t.Fatalf("missing file returned %v", err)
	}
	locator.TransitCdnKey, locator.TransitCdnNumber = proto.String("fixture-key"), proto.Uint32(3)
	if result := syncMedia(when); result.Files != 1 || result.media.transit != 1 {
		t.Fatalf("new locator was not recovered: %+v", result)
	}
	original := web.SignalHTTPClient
	t.Cleanup(func() { web.SignalHTTPClient = original })
	web.SignalHTTPClient = &http.Client{Transport: attachmentTestTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != web.CDN3Hostname || r.URL.Path != "/attachments/fixture-key" {
			t.Errorf("unexpected CDN target %s", r.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, ContentLength: sealedSize,
			Body: io.NopCloser(bytes.NewReader(sealed.Bytes())), Header: make(http.Header), Request: r}, nil
	})}
	path, err := a.photo(ctx, request, true)
	if err != nil {
		t.Fatalf("open imported photo: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, plain) {
		t.Fatalf("photo cache bytes do not match: %v", err)
	}

	// A frame with an encrypted digest uses the normal Signal download and has
	// the same result as the plaintext-hash frame exported by Android.
	locator.IntegrityCheck = &backuppb.FilePointer_LocatorInfo_EncryptedDigest{EncryptedDigest: pointer.Digest}
	syncMedia(when + 1000)
	if err := a.db.QueryRow("SELECT id,pointer FROM attachment ORDER BY id DESC LIMIT 1").Scan(&id, &raw); err != nil {
		t.Fatal(err)
	}
	var second signalpb.AttachmentPointer
	if err := proto.Unmarshal(raw, &second); err != nil {
		t.Fatal(err)
	}
	if archivePlainDigest(&second) || attachmentMarker(&second, archiveAttachmentSourceTag) != archiveSourceLinked {
		t.Fatal("encrypted digest classified as plaintext")
	}
	request.Attachment, request.Token = id, photoToken(raw, "test.jpg")
	path, err = a.photo(ctx, request, true)
	if err != nil {
		t.Fatalf("open photo with encrypted digest: %v", err)
	}
	if data, err = os.ReadFile(path); err != nil || !bytes.Equal(data, plain) {
		t.Fatalf("encrypted digest photo does not match: %v", err)
	}

	// A 404 must surface as a readable unavailable-file error.
	requests := 0
	web.SignalHTTPClient.Transport = attachmentTestTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		return &http.Response{StatusCode: http.StatusNotFound, ContentLength: 0,
			Body: http.NoBody, Header: make(http.Header), Request: r}, nil
	})
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err = a.photo(ctx, request, true); !errors.Is(err, errAttachmentUnavailable) {
		t.Fatalf("expired CDN file returned %v", err)
	}
	if _, err = a.photo(ctx, request, true); !errors.Is(err, errAttachmentUnavailable) || requests != 1 {
		t.Fatalf("opening an unavailable file again used %d CDN requests: %v", requests, err)
	}
	page, err := a.history(ctx, backupTestOwner, backupTestPeer, 0)
	if err != nil || len(page) != 2 || len(page[0].Files) != 1 || !page[0].Files[0].Unavailable ||
		len(page[1].Files) != 1 || page[1].Files[0].Unavailable {
		t.Fatalf("history failed to distinguish the unavailable file from the cached photo: %+v, %v", page, err)
	}
	if files, _ := filepath.Glob(filepath.Join(a.dir, "photos", ".download-*")); len(files) != 0 {
		t.Fatal("failed downloads left temporary files")
	}
	report, err := os.ReadFile(filepath.Join(a.shared, "downloads", "SignalBerry", serviceLogName))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range []string{"has_transit=false", "status=200", "check=plaintext", "status=404", "result=cdn_not_found"} {
		if !strings.Contains(string(report), entry) {
			t.Errorf("attachment log missing %q", entry)
		}
	}
	for _, private := range []string{"fixture-key", "test.jpg", backupTestPeer} {
		if strings.Contains(string(report), private) {
			t.Errorf("attachment log contains private data %q", private)
		}
	}
}

// A status poll and the Hub card must stay responsive even when the import
// holds the only available database connection for its transaction.
func TestHistoryImportProgressAvailableWithDatabaseBusy(t *testing.T) {
	a := backupAccount(t, t.TempDir())
	a.db.SetMaxOpenConns(1)
	tx, err := a.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	p := historyImportProgress{Stage: "importing", Done: 480, Total: 1024, Chats: 5, Items: 34}
	a.mu.Lock()
	a.state.Owner = backupTestOwner
	a.state.HistoryTransfer, a.state.HistoryProgress = "importing", p
	a.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for _, op := range []string{"status", "openHubChat"} {
		result, err := a.handle(ctx, command{Op: op, Owner: backupTestOwner, Peer: backupTestPeer, HubCard: true, Visible: true, CallsVisible: true, Cover: true})
		if err != nil || ctx.Err() != nil {
			t.Fatalf("%s waited for import transaction: %v, %v", op, err, ctx.Err())
		}
		var got status
		switch data := result.(type) {
		case status:
			got = data
		case hubChatOpening:
			got = data.Session
			if data.Person.Peer != "" || len(data.History) != 0 {
				t.Fatal("Hub card opened partial history")
			}
		default:
			t.Fatalf("unexpected result %T", result)
		}
		if got.HistoryProgress != p || got.HistoryTransfer != "importing" {
			t.Fatalf("%s progress = %+v", op, got)
		}
	}
}

func TestFileImportStatusDuringRestore(t *testing.T) {
	a := backupAccount(t, t.TempDir())
	a.mu.Lock()
	a.state.Owner = backupTestOwner
	a.mu.Unlock()
	a.db.SetMaxOpenConns(1)
	tx, err := a.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	meter := a.startFileImport(backupTestOwner, true)
	meter.Items = 4
	meter.report("importing", 80, 160)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	req := command{Op: "openHubChat", Owner: backupTestOwner, Peer: backupTestPeer, HubCard: true}
	data, err := a.handle(ctx, req)
	if err != nil || ctx.Err() != nil {
		t.Fatalf("open card during file import: %v, %v", err, ctx.Err())
	}
	card := data.(hubChatOpening)
	if card.Person.Peer != "" || card.Session.FileImport != meter.historyImportProgress {
		t.Fatalf("card did not show the file import: %+v", card)
	}
	meter.publish(historyImportProgress{})
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state.FileImport.Stage != "" || a.state.Revision <= card.Session.Revision {
		t.Fatal("file import did not unlock and refresh the conversation list")
	}
}

func TestImportMessageIDsForNewDuplicateAndDeletedRows(t *testing.T) {
	a := backupAccount(t, t.TempDir())
	ctx := context.Background()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	q := newHistoryImportSQL(ctx, tx)
	insert := func(sent int64) int64 {
		t.Helper()
		id, err := q.messageID(backupTestOwner, backupTestPeer, backupTestPeer, sent, "text", sent, sent)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	first, second := insert(1), insert(2)
	if first == 0 || second == first || insert(1) != first {
		t.Fatal("incorrect ID for existing message after another insert")
	}
	for _, sent := range []int64{1, 3} {
		if err := q.exec("INSERT INTO deleted_message VALUES(?,?,?,?)", backupTestOwner, backupTestPeer, backupTestPeer, sent); err != nil {
			t.Fatal(err)
		}
		if id := insert(sent); id != 0 {
			t.Fatalf("deleted message %d restored as %d", sent, id)
		}
	}
}
