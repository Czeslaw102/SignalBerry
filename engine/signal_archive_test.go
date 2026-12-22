package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/libsignalgo"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/store"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/types"
	"google.golang.org/protobuf/proto"
)

func TestOfficialSignalArchiveRoundTrip(t *testing.T) {
	ctx := context.Background()
	shared := t.TempDir()
	origin := backupAccount(t, shared)
	sent := time.Now().Add(-time.Hour).UnixMilli()
	key := strings.Repeat("o0a9", 16)
	cli := &signalmeow.Client{Store: &store.Device{DeviceData: store.DeviceData{
		ACI: uuid.MustParse(backupTestOwner), AccountEntropyPool: libsignalgo.AccountEntropyPool(key),
		MediaRootBackupKey: libsignalgo.BytesToBackupKey(bytes.Repeat([]byte{5}, 32)),
		AccountRecord:      &signalpb.AccountRecord{ProfileKey: bytes.Repeat([]byte{6}, 32)},
	}}}
	backupExec(t, origin.db, "INSERT INTO message VALUES(1,?,?,?,?,?,?,?)",
		backupTestOwner, backupTestPeer, backupTestOwner, sent, "hello ą", sent+10, sent)
	backupExec(t, origin.db, "INSERT INTO message VALUES(2,?,?,?,?,?,?,?)",
		backupTestOwner, backupTestPeer, backupTestPeer, sent+101, "incoming", sent+110, sent+101)
	backupExec(t, origin.db, "INSERT INTO outgoing_receipt VALUES(?,?,?,3)", backupTestOwner, backupTestPeer, sent)
	backupExec(t, origin.db, "INSERT INTO message_edit VALUES(1,?,'hello, revised')", sent+40)
	backupExec(t, origin.db, "INSERT INTO call_history VALUES(1,?,?,'1234',?,1,'missed',0)", backupTestOwner, backupTestPeer, sent+202)
	backupExec(t, origin.db, "INSERT INTO call_history VALUES(2,?,?,'1235',?,0,'answered',20)", backupTestOwner, backupTestPeer, sent+404)
	var groupKey libsignalgo.GroupMasterKey
	groupKey[0] = 7
	groupID, err := groupKey.GroupIdentifier()
	if err != nil {
		t.Fatal(err)
	}
	gid := types.BytesToGroupIdentifier(groupID)
	peer := groupPeer(gid)
	createArchiveTestDevice(t, origin)
	backupExec(t, origin.db, "INSERT INTO signalmeow_groups(account_id,group_identifier,master_key) VALUES(?,?,?)",
		backupTestOwner, gid, base64.StdEncoding.EncodeToString(groupKey[:]))
	backupExec(t, origin.db, "INSERT INTO signalberry_group(owner,peer,title,joined,seen,revision,admin) VALUES(?,?,?,'member',0,1,1)",
		backupTestOwner, peer, "Example group")
	backupExec(t, origin.db, "INSERT INTO signalberry_group_member(owner,peer,member) VALUES(?,?,?),(?,?,?)",
		backupTestOwner, peer, backupTestOwner, backupTestOwner, peer, backupTestPeer)
	backupExec(t, origin.db, "INSERT INTO message VALUES(3,?,?,?,?,?,?,?)",
		backupTestOwner, peer, backupTestPeer, sent+305, "group chat", sent+400, sent+305)
	media := append([]byte{0xff, 0xd8, 0xff, 0xe0}, bytes.Repeat([]byte{0xab, 0xcd}, 10000)...)
	pointer := &signalpb.AttachmentPointer{
		ContentType: proto.String("image/jpeg"), FileName: proto.String("example.jpg"),
		Size: proto.Uint32(uint32(len(media))), Key: bytes.Repeat([]byte{3}, 64),
		Digest: bytes.Repeat([]byte{4}, 32),
	}
	raw, err := proto.Marshal(pointer)
	if err != nil {
		t.Fatal(err)
	}
	backupExec(t, origin.db, "INSERT INTO attachment VALUES(10,2,'example.jpg',?)", raw)
	cached := photoPath(origin.dir, 2, 10, photoToken(raw, "example.jpg"))
	if err = os.MkdirAll(filepath.Dir(cached), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(cached, media, 0600); err != nil {
		t.Fatal(err)
	}
	request := command{Owner: backupTestOwner, Path: filepath.Join(shared, "SignalBackups")}
	result, err := origin.exportSignalBackup(ctx, cli, request, false)
	if err != nil || result.Messages != 3 || result.Calls != 2 || result.Files != 1 || result.RecoveryKey != key {
		t.Fatalf("export counts %v, error %v", result.signalHistoryResult, err)
	}
	matches, err := filepath.Glob(filepath.Join(result.Folder, signalSnapshotPrefix+"*", "main"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("find snapshot: %v, found %d", err, len(matches))
	}
	destination := backupAccount(t, shared)
	createArchiveTestDevice(t, destination)
	request.Path, request.Password = matches[0], strings.Repeat("b", 64)
	if _, err = destination.importSignalBackup(ctx, cli, request); !errors.Is(err, errBackupInvalid) {
		t.Fatalf("wrong key accepted: %v", err)
	}
	request.Password = key
	for attempt := 0; attempt < 2; attempt++ {
		restore, err := destination.importSignalBackup(ctx, cli, request)
		if err != nil || restore.Messages != 3 || (attempt == 0 && restore.Calls != 2) || restore.Files != 1 {
			t.Fatalf("restore attempt %d: %+v, error %v", attempt, restore, err)
		}
	}
	var messages, calls, files int
	if err = destination.db.QueryRow("SELECT (SELECT count(*) FROM message),(SELECT count(*) FROM call_history),(SELECT count(*) FROM attachment)").Scan(&messages, &calls, &files); err != nil || messages != 3 || calls != 2 || files != 1 {
		t.Fatalf("duplicates after reimport: %d messages, %d calls, %d attachments, err %v", messages, calls, files, err)
	}
	var message, attachment int64
	var restoredPointer []byte
	if err = destination.db.QueryRow("SELECT message,id,pointer FROM attachment").Scan(&message, &attachment, &restoredPointer); err != nil {
		t.Fatal(err)
	}
	var restored signalpb.AttachmentPointer
	if err = proto.Unmarshal(restoredPointer, &restored); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(restoredAttachmentPath(destination.dir, message, attachment, &restored))
	if err != nil || !bytes.Equal(data, media) {
		t.Fatalf("attachment round trip: %d bytes, error %v", len(data), err)
	}
}

func createArchiveTestDevice(t *testing.T, a *account) {
	t.Helper()
	backupExec(t, a.db, `INSERT INTO signalmeow_device(aci_uuid,aci_identity_key_pair,registration_id,pni_uuid,pni_identity_key_pair,pni_registration_id,device_id)
		VALUES(?,x'',1,'33333333-2222-4333-8444-555555555555',x'',1,2)`, backupTestOwner)
}
