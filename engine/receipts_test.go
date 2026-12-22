package main

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/events"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

func TestOutgoingReceiptsSurviveRestartAndFollowEdits(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	open := func() *account {
		t.Helper()
		a, err := openAccount(ctx, dir, dir)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := open()
	peer, other := uuid.New(), uuid.New()
	const sent, otherSent, editSent = 1000, 1001, 1002

	add := func(owner, to, sender string, timestamp uint64) {
		t.Helper()
		if err := a.record(owner, to, sender, &signalpb.DataMessage{
			Timestamp: proto.Uint64(timestamp), Body: proto.String("oryginał"),
		}); err != nil {
			t.Fatal(err)
		}
	}
	receipt := func(from uuid.UUID, kind signalpb.ReceiptMessage_Type, changed bool, stamps ...uint64) {
		t.Helper()
		got, err := a.recordReceipt("owner", &events.Receipt{Sender: from, Content: &signalpb.ReceiptMessage{
			Type: kind.Enum(), Timestamp: stamps,
		}})
		if err != nil || got != changed {
			t.Fatalf("record receipt = %v, %v; want %v", got, err, changed)
		}
	}
	status := func(owner, chat string, timestamp int64, want int) {
		t.Helper()
		got, err := a.history(ctx, owner, chat, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, msg := range got {
			if msg.Sent == timestamp {
				if msg.Delivery != want {
					t.Fatalf("status for %s/%d = %d, want %d", chat, timestamp, msg.Delivery, want)
				}
				return
			}
		}
		t.Fatalf("missing message %d", timestamp)
	}

	// A delivery event can be dequeued before the message itself or before a local send returns.
	receipt(peer, signalpb.ReceiptMessage_DELIVERY, true, sent, 0)
	add("owner", peer.String(), "owner", sent)
	status("owner", peer.String(), sent, deliveryDelivered)
	add("owner", peer.String(), "owner", otherSent)
	status("owner", peer.String(), otherSent, deliverySent)
	receipt(other, signalpb.ReceiptMessage_READ, true, otherSent)
	status("owner", peer.String(), otherSent, deliverySent)

	receipt(peer, signalpb.ReceiptMessage_READ, true, sent, otherSent)
	receipt(peer, signalpb.ReceiptMessage_DELIVERY, true, sent, otherSent)
	receipt(peer, signalpb.ReceiptMessage_DELIVERY, false, sent, otherSent)
	receipt(peer, signalpb.ReceiptMessage_READ, false, otherSent)
	status("owner", peer.String(), sent, deliveryRead)
	add("another owner", peer.String(), "another owner", sent)
	status("another owner", peer.String(), sent, deliverySent)
	add("owner", peer.String(), peer.String(), 900)
	status("owner", peer.String(), 900, 0)

	if err := a.recordEdit("owner", peer.String(), "owner", &signalpb.EditMessage{
		TargetSentTimestamp: proto.Uint64(sent),
		DataMessage:         &signalpb.DataMessage{Timestamp: proto.Uint64(editSent), Body: proto.String("edycja")},
	}); err != nil {
		t.Fatal(err)
	}
	status("owner", peer.String(), sent, deliverySent)
	receipt(peer, signalpb.ReceiptMessage_DELIVERY, true, editSent)

	pni := "PNI:" + uuid.NewString()
	add("owner", pni, "owner", otherSent)
	got, err := a.historyRange(ctx, "owner", pni, peer.String(), 0, 0)
	if err != nil || len(got) != 1 || got[0].Delivery != deliveryRead {
		t.Fatalf("history of a verified PNI/ACI pair = %+v, %v", got, err)
	}

	a.close()
	a = open()
	defer a.close()
	status("owner", peer.String(), sent, deliveryDelivered)
	status("owner", peer.String(), otherSent, deliveryRead)
	messages, err := a.history(ctx, "owner", peer.String(), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range messages {
		info, err := a.messageInfo(ctx, "owner", peer.String(), peer.String(), message.ID)
		if err != nil || info.Sent != message.Sent || info.Own != message.Own {
			t.Fatalf("message info: %+v, %v", info, err)
		}
		if info.Own && (info.Delivered == 0 || info.Read == 0 || info.Received != 0) {
			t.Fatalf("outgoing times: %+v", info)
		}
		if !info.Own && (info.Received == 0 || info.Delivered != 0 || info.Read != 0) {
			t.Fatalf("incoming times: %+v", info)
		}
	}
}

func TestIncomingReadQueueScopesAndAcknowledgesReadVersions(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	peer, other := uuid.New(), uuid.New()
	incoming := &signalpb.DataMessage{Timestamp: proto.Uint64(1000), Body: proto.String("odebrana")}
	for _, from := range []uuid.UUID{peer, other} {
		if err := a.record("owner", from.String(), from.String(), incoming); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.record("owner", peer.String(), "owner", &signalpb.DataMessage{
		Timestamp: proto.Uint64(1001), Body: proto.String("wysłana"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.recordEdit("owner", peer.String(), peer.String(), &signalpb.EditMessage{
		TargetSentTimestamp: proto.Uint64(1000),
		DataMessage:         &signalpb.DataMessage{Timestamp: proto.Uint64(1002), Body: proto.String("poprawiona")},
	}); err != nil {
		t.Fatal(err)
	}

	r := command{Owner: "owner", Peer: peer.String(), Read: []uint64{1002, 1001, 1999}}
	item := notification{owner: r.Owner, peer: r.Peer}
	if unread, err := a.hubUnread(ctx, item); err != nil || unread != 1 {
		t.Fatalf("Hub unread count before opening chat = %d, %v", unread, err)
	}
	if changed, err := a.markVisibleRead(ctx, r); changed || err != nil {
		t.Fatalf("background read = %v, %v", changed, err)
	}
	r.Visible = true
	if changed, err := a.markVisibleRead(ctx, r); !changed || err != nil {
		t.Fatalf("foreground read = %v, %v", changed, err)
	}
	if unread, err := a.hubUnread(ctx, item); err != nil || unread != 0 {
		t.Fatalf("Hub unread count after opening chat = %d, %v", unread, err)
	}
	a.close()
	a, err = openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	pending, err := a.pendingReads(ctx, "owner")
	if err != nil || len(pending) != 1 || pending[0] != (readStamp{peer, 1002}) {
		t.Fatalf("queued read = %+v, %v", pending, err)
	}
	sync := readSyncContent(pending).GetSyncMessage().GetRead()
	if len(sync) != 1 || sync[0].GetTimestamp() != 1002 {
		t.Fatalf("read sync payload = %v", sync)
	}
	if err := a.recordReadSync("owner", sync); err != nil {
		t.Fatal(err)
	}
	if got, err := a.pendingReads(ctx, "owner"); err != nil || len(got) != 0 {
		t.Fatalf("queue after sync = %+v, %v", got, err)
	}
	if changed, err := a.markVisibleRead(ctx, r); changed || err != nil {
		t.Fatalf("duplicate read = %v, %v", changed, err)
	}
	history, err := a.history(ctx, "owner", other.String(), 0)
	if err != nil || len(history) != 1 || history[0].UnreadAt != 1000 {
		t.Fatalf("unrelated conversation's unread state = %+v, %v", history, err)
	}

	// A read from the primary can also arrive before the corresponding message.
	if err := a.recordReadSync("owner", []*signalpb.SyncMessage_Read{
		{SenderAci: proto.String(other.String()), Timestamp: proto.Uint64(2000)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.record("owner", other.String(), other.String(), &signalpb.DataMessage{
		Timestamp: proto.Uint64(2000), Body: proto.String("późniejsza"),
	}); err != nil {
		t.Fatal(err)
	}
	history, err = a.history(ctx, "owner", other.String(), 0)
	if err != nil || len(history) != 2 || history[0].UnreadAt != 0 {
		t.Fatalf("history after an early read sync = %+v, %v", history, err)
	}
}

func TestReadPolicyUsesSyncedAccountPreference(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	owner := uuid.NewString()
	if enabled, known := a.readPolicy(ctx, owner); enabled || known {
		t.Fatal("unsynced account preference must be unknown")
	}
	if _, err := a.db.Exec(`INSERT INTO signalmeow_device(aci_uuid,aci_identity_key_pair,registration_id,
		pni_uuid,pni_identity_key_pair,pni_registration_id,device_id) VALUES(?,x'',0,?,x'',0,2)`, owner, uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	for _, preference := range []bool{false, true} {
		raw, err := proto.Marshal(&signalpb.AccountRecord{ReadReceipts: preference, ProfileKey: make([]byte, 32)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.db.Exec("UPDATE signalmeow_device SET account_record=? WHERE aci_uuid=?", raw, owner); err != nil {
			t.Fatal(err)
		}
		if enabled, known := a.readPolicy(ctx, owner); !known || enabled != preference {
			t.Fatalf("read policy = %v, %v; want %v, true", enabled, known, preference)
		}
	}
}

func TestMarkLargeUnreadRangeKeepsNewerMessagesUnread(t *testing.T) {
	ctx := context.Background()
	a := backupAccount(t, t.TempDir())
	_, err := a.db.Exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<801)
		INSERT INTO message(id,owner,peer,sender,sent,timeline_at,body)
		SELECT i,'o','p','p',i,i,'test' FROM n`)
	if err != nil {
		t.Fatal(err)
	}
	changed, err := a.markVisibleRead(ctx, command{Owner: "o", Peer: "p", Visible: true, Through: 800})
	if !changed || err != nil {
		t.Fatalf("mark range: %t %v", changed, err)
	}
	var count, latest int
	if err = a.db.QueryRow("SELECT count(*),max(sent) FROM incoming_read WHERE owner='o'").Scan(&count, &latest); err != nil || count != 800 || latest != 800 {
		t.Fatalf("read count=%d latest=%d err=%v", count, latest, err)
	}
}
