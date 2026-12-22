package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/libsignalgo"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/events"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/types"
	"google.golang.org/protobuf/proto"
)

func TestSignalGroupInviteRoundTrip(t *testing.T) {
	secret := bytes.Repeat([]byte{0xfe}, 32)
	password := bytes.Repeat([]byte{0xfd}, 16)
	pass := signalmeow.InviteLinkPasswordFromBytes(password)
	g := signalmeow.Group{GroupMasterKey: types.SerializedGroupMasterKey(base64.StdEncoding.EncodeToString(secret)), InviteLinkPassword: &pass}
	link, err := g.GetInviteLink()
	if err != nil {
		t.Fatal(err)
	}
	key, got, err := decodeGroupInvite(link)
	if err != nil || !bytes.Equal(key[:], secret) || !bytes.Equal(got, password) {
		t.Fatal("could not decode Signal invite", err)
	}
	id, err := key.GroupIdentifier()
	if err != nil {
		t.Fatal(err)
	}
	native := types.BytesToGroupIdentifier(id)
	peer := groupPeer(native)
	if parsed, ok := groupID(peer); !ok || parsed != native {
		t.Fatalf("group routing failed for %q", peer)
	}
	if _, _, err = decodeGroupInvite("https://signal.group.example/#" + base64.StdEncoding.EncodeToString(secret)); err == nil {
		t.Fatal("accepted a non-Signal group link")
	}
	inv := hubInvocation{uri: "pim:signalberry_chat_aaaaaaaa-0000-4000-8000-000000000001_group_" + peer[len("group:"):]}
	if targets := inv.peers("aaaaaaaa-0000-4000-8000-000000000001"); len(targets) != 1 || targets[0] != peer {
		t.Fatalf("Hub resolved group to %q", targets)
	}
}

func TestGroupControlsUseRoleAndInvitationState(t *testing.T) {
	owner, other := uuid.New(), uuid.New()
	g := &signalmeow.Group{
		Members: []*signalmeow.GroupMember{
			{ACI: owner, Role: signalmeow.GroupMember_DEFAULT},
			{ACI: other, Role: signalmeow.GroupMember_ADMINISTRATOR},
		},
		AccessControl: &signalmeow.GroupAccessControl{Members: signalmeow.AccessControl_ADMINISTRATOR},
	}
	none := libsignalgo.EmptyServiceID
	if _, err := groupOperation(command{Key: "invite", Members: []string{uuid.NewString()}}, g, owner, none); err == nil {
		t.Fatal("member bypassed invitation permissions")
	}
	if _, err := groupOperation(command{Key: "leave"}, g, other, none); err == nil {
		t.Fatal("last admin was allowed to leave")
	}
	change, err := groupOperation(command{Key: "admin", Destination: owner.String()}, g, other, none)
	if err != nil || len(change.ModifyMemberRoles) != 1 || change.ModifyMemberRoles[0].Role != signalmeow.GroupMember_ADMINISTRATOR {
		t.Fatalf("admin promotion failed: %+v, %v", change, err)
	}
	pni := libsignalgo.NewPNIServiceID(uuid.New())
	g.PendingMembers = []*signalmeow.PendingMember{{ServiceID: pni}}
	change, err = groupOperation(command{Key: "accept"}, g, uuid.New(), pni)
	if err != nil || len(change.PromotePendingPniAciMembers) != 1 || change.PromotePendingPniAciMembers[0].PNI != pni.UUID {
		t.Fatalf("PNI invitation failed: %+v, %v", change, err)
	}
}

func TestGroupSyncPollAndMentionsInLocalHistory(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	owner, other := uuid.New(), uuid.New()
	id := types.GroupIdentifier(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x77}, 32)))
	peer := groupPeer(id)
	now := uint64(time.Now().UnixMilli())
	event := func(sender uuid.UUID, d *signalpb.DataMessage) {
		t.Helper()
		d.GroupV2 = &signalpb.GroupContextV2{MasterKey: make([]byte, 32), Revision: proto.Uint32(2)}
		if !a.recordChatEvent(owner.String(), &events.ChatEvent{
			Info:  events.MessageInfo{ChatID: id.String(), Sender: sender, ServerTimestamp: d.GetTimestamp()},
			Event: d,
		}, int64(now+500)) {
			t.Fatal("group event was not stored")
		}
	}
	// Vote arrives first when Signal replays the backlog.
	event(owner, &signalpb.DataMessage{Timestamp: proto.Uint64(now + 1), PollVote: &signalpb.DataMessage_PollVote{
		TargetAuthorAciBinary: other[:], TargetSentTimestamp: proto.Uint64(now), OptionIndexes: []uint32{1}, VoteCount: proto.Uint32(1),
	}})
	event(other, &signalpb.DataMessage{Timestamp: proto.Uint64(now), PollCreate: &signalpb.DataMessage_PollCreate{
		Question: proto.String("Where?"), Options: []string{"Park", "Station"},
	}})
	history, err := a.history(ctx, owner.String(), peer, 0)
	if err != nil || len(history) != 1 || !history[0].Poll || history[0].Text != "Where?" {
		t.Fatalf("group timeline = %+v, %v", history, err)
	}
	req := command{Owner: owner.String(), Peer: peer, Message: history[0].ID}
	poll, _, _, _, err := a.groupPoll(ctx, req)
	if err != nil || poll.Counts[1] != 1 || len(poll.Mine) != 1 || poll.Mine[0] != 1 {
		t.Fatalf("vote = %+v, %v", poll, err)
	}
	event(other, &signalpb.DataMessage{Timestamp: proto.Uint64(now + 2), PollTerminate: &signalpb.DataMessage_PollTerminate{
		TargetSentTimestamp: proto.Uint64(now),
	}})
	poll, _, _, _, err = a.groupPoll(ctx, req)
	if err != nil || !poll.Closed {
		t.Fatalf("poll end = %+v, %v", poll, err)
	}

	body, ranges := buildMentions("🙂 @Name!", []mentionTarget{{text: "@Name", id: other}})
	if body != "🙂 \ufffc!" || len(ranges) != 1 || ranges[0].GetStart() != 3 {
		t.Fatalf("mention range: %q, %v", body, ranges)
	}
	event(owner, &signalpb.DataMessage{Timestamp: proto.Uint64(now + 3), Body: &body, BodyRanges: ranges})
	history, err = a.history(ctx, owner.String(), peer, 0)
	if err != nil || len(history) != 2 || history[0].Text != "🙂 @"+other.String()+"!" {
		t.Fatalf("mention history = %+v, %v", history, err)
	}
}

func TestGroupHistoryNoticesAreDeduplicatedAndPageWithMessages(t *testing.T) {
	ctx := context.Background()
	a, err := openAccount(ctx, t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	owner, member, removed := uuid.New(), uuid.New(), uuid.New()
	gid := types.GroupIdentifier(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	peer := groupPeer(gid)
	change := &signalmeow.GroupChange{
		SourceServiceID: libsignalgo.NewACIServiceID(owner),
		AddMembers: []*signalmeow.AddMember{
			{GroupMember: signalmeow.GroupMember{ACI: member}, JoinFromInviteLink: true},
		},
		DeleteMembers: []*uuid.UUID{&removed},
	}
	entries := groupTimelineEvents(change)
	if len(entries) != 2 || entries[0].Kind != "joined" || entries[0].Target != member.String() ||
		entries[1].Kind != "removed" || entries[1].Actor != owner.String() {
		t.Fatalf("wrong group notices: %+v", entries)
	}
	for _, at := range []int64{200, 900} {
		if err := a.storeGroupEvent(ctx, owner.String(), peer, 1, at, entries); err != nil {
			t.Fatal(err)
		}
	}
	for _, at := range []uint64{100, 300} {
		m := &signalpb.DataMessage{Timestamp: proto.Uint64(at), Body: proto.String("message")}
		if err := a.record(owner.String(), peer, member.String(), m); err != nil {
			t.Fatal(err)
		}
	}
	history, err := a.history(ctx, owner.String(), peer, 0)
	if err != nil || len(history) != 3 || history[0].Sent != 300 || history[1].ID >= 0 ||
		history[1].Sent != 200 || len(history[1].GroupEvents) != 2 || history[1].UnreadAt != 0 {
		t.Fatalf("history = %+v, %v", history, err)
	}
	older, err := a.history(ctx, owner.String(), peer, history[1].ID)
	if err != nil || len(older) != 1 || older[0].Sent != 100 {
		t.Fatalf("older page = %+v, %v", older, err)
	}
	recent, err := a.historyRange(ctx, owner.String(), peer, peer, 0, history[1].ID)
	if err != nil || len(recent) != 2 || recent[1].ID != history[1].ID {
		t.Fatalf("refresh with notice as floor = %+v, %v", recent, err)
	}
}

func TestGroupMessageInfoKeepsRecipientSnapshotAndFiltersOtherReceipts(t *testing.T) {
	ctx := context.Background()
	a, err := openAccount(ctx, t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	owner, reader, pending, outsider := uuid.NewString(), uuid.New(), uuid.New(), uuid.New()
	peer := groupPeer(types.GroupIdentifier(base64.StdEncoding.EncodeToString(make([]byte, 32))))
	for _, sent := range []uint64{100, 200} {
		if err := a.record(owner, peer, owner, &signalpb.DataMessage{Timestamp: proto.Uint64(sent), Body: proto.String("message")}); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.rememberGroupRecipients(ctx, owner, peer, 200, []uuid.UUID{reader, pending}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec("INSERT INTO signalberry_group_member VALUES(?,?,?)", owner, peer, reader); err != nil {
		t.Fatal(err)
	}
	receipt := func(member uuid.UUID, sent uint64, kind signalpb.ReceiptMessage_Type) {
		t.Helper()
		if _, err := a.recordReceipt(owner, &events.Receipt{
			Sender: member, Content: &signalpb.ReceiptMessage{Type: kind.Enum(), Timestamp: []uint64{sent}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	checkStages := func(newer, older int) []message {
		t.Helper()
		messages, err := a.history(ctx, owner, peer, 0)
		if err != nil || len(messages) != 2 || messages[0].Delivery != newer || messages[1].Delivery != older {
			t.Fatalf("group stages want [%d %d], got %+v, %v", newer, older, messages, err)
		}
		contacts := make(map[string]contact)
		if err := a.addConversationPreviews(ctx, owner, contacts, nil); err != nil {
			t.Fatal(err)
		}
		if got := contacts[peer].LastDelivery; got != newer {
			t.Fatalf("conversation preview stage = %d, want %d", got, newer)
		}
		return messages
	}
	for _, sent := range []uint64{100, 200} {
		receipt(outsider, sent, signalpb.ReceiptMessage_READ)
	}
	checkStages(deliverySent, deliverySent)
	receipt(reader, 100, signalpb.ReceiptMessage_READ)
	receipt(reader, 200, signalpb.ReceiptMessage_DELIVERY)
	checkStages(deliveryDelivered, deliveryRead)
	if err := a.recordEdit(owner, peer, owner, &signalpb.EditMessage{
		TargetSentTimestamp: proto.Uint64(200),
		DataMessage:         &signalpb.DataMessage{Timestamp: proto.Uint64(201), Body: proto.String("edited")},
	}); err != nil {
		t.Fatal(err)
	}
	receipt(reader, 201, signalpb.ReceiptMessage_READ)
	messages := checkStages(deliveryRead, deliveryRead)
	older, err := a.messageInfo(ctx, owner, peer, peer, messages[1].ID)
	if err != nil || len(older.Members) != 1 || older.Members[0].Peer != reader.String() || older.Members[0].Read <= 0 {
		t.Fatalf("legacy receipts = %+v, %v", older, err)
	}
	if _, err := a.db.Exec("DELETE FROM signalberry_group_member WHERE owner=? AND peer=?", owner, peer); err != nil {
		t.Fatal(err)
	}
	checkStages(deliveryRead, deliverySent)
	recent, err := a.messageInfo(ctx, owner, peer, peer, messages[0].ID)
	if err != nil || !recent.Group || !recent.Own || len(recent.Members) != 2 ||
		recent.Members[0].Peer != reader.String() || recent.Members[0].Read <= 0 || recent.Members[0].Delivered <= 0 ||
		recent.Members[1].Peer != pending.String() || recent.Members[1].Read != 0 || recent.Members[1].Delivered != 0 {
		t.Fatalf("snapshotted receipts = %+v, %v", recent, err)
	}
}

func TestGroupsInCommonFiltersBothMembershipsAndAccount(t *testing.T) {
	a := backupAccount(t, t.TempDir())
	owner, member, unrelated := uuid.NewString(), uuid.NewString(), uuid.NewString()
	add := func(account, peer, title, joined, rosterMember string) {
		t.Helper()
		backupExec(t, a.db, "INSERT INTO signalberry_group(owner,peer,title,joined,seen) VALUES(?,?,?,?,0)", account, peer, title, joined)
		backupExec(t, a.db, "INSERT INTO signalberry_group_member VALUES(?,?,?)", account, peer, rosterMember)
	}
	add(owner, "g1", "Zoo", "member", member)
	add(owner, "g2", "alpha", "member", member)
	add(owner, "g3", "Old", "left", member)
	add(owner, "g4", "Invitation", "invited", member)
	add(owner, "g5", "Other members", "member", unrelated)
	add(unrelated, "g6", "Other account", "member", member)
	groups, err := a.groupsInCommon(context.Background(), owner, member)
	if err != nil || len(groups) != 2 || groups[0].Peer != "g2" || groups[1].Peer != "g1" || !groups[0].Group {
		t.Fatalf("shared memberships = %+v, %v", groups, err)
	}
	none, err := a.groupsInCommon(context.Background(), owner, uuid.NewString())
	if err != nil || none == nil || len(none) != 0 {
		t.Fatalf("unrelated contact = %+v, %v", none, err)
	}
}
