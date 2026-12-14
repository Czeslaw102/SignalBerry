package main

import (
	"context"
	"math"
	"testing"
	"time"

	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

func TestCallHistoryInChatAndCallsAfterRestart(t *testing.T) {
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
	for _, stamp := range []int64{100, 200} {
		if _, err := a.recordAt("owner", "peer", "peer", &signalpb.DataMessage{
			Timestamp: proto.Uint64(uint64(stamp)), Body: proto.String("text"),
		}, stamp); err != nil {
			a.close()
			t.Fatal(err)
		}
	}
	a.recordCall("owner", "peer", math.MaxUint64, 150, false, "completed", 83)
	a.recordCall("owner", "peer", math.MaxUint64, 150, false, "failed", 0)
	a.recordCall("owner", "peer", 12, 300, true, "missed", 0)
	a.recordCall("owner", "other", 13, 350, false, "busy", 0)
	a.recordCall("other owner", "peer", 12, 400, true, "missed", 0)
	a.close()
	a = open()
	defer a.close()

	calls, err := a.recentCalls(ctx, "owner", 0)
	if err != nil || len(calls) != 3 || calls[0].Peer != "other" ||
		calls[1].Outcome != "missed" || !calls[1].Inbound || calls[2].Outcome != "completed" || calls[2].Seconds != 83 {
		t.Fatalf("calls: %+v, %v", calls, err)
	}
	olderCalls, err := a.recentCalls(ctx, "owner", calls[1].ID)
	if err != nil || len(olderCalls) != 1 || olderCalls[0] != calls[2] {
		t.Fatalf("older calls: %+v, %v", olderCalls, err)
	}
	history, err := a.history(ctx, "owner", "peer", 0)
	if err != nil || len(history) != 4 || history[0].Call == nil || history[0].UnreadAt != 0 ||
		history[1].Text != "text" || history[1].Sent != 200 || history[2].Call == nil ||
		history[2].Call.Seconds != 83 || history[2].Delivery != 0 || history[3].Sent != 100 {
		t.Fatalf("timeline: %+v, %v", history, err)
	}
	before, err := a.history(ctx, "owner", "peer", history[2].ID)
	if err != nil || len(before) != 1 || before[0].Sent != 100 {
		t.Fatalf("timeline before call: %+v, %v", before, err)
	}
	toFloor, err := a.historyRange(ctx, "owner", "peer", "peer", 0, history[2].ID)
	if err != nil || len(toFloor) != 3 || toFloor[2].ID != history[2].ID {
		t.Fatalf("timeline down to call: %+v, %v", toFloor, err)
	}
	previews := map[string]contact{"peer": {Peer: "peer", Name: "Contact", Last: 200, Preview: "text"}}
	if err = a.addCallPreviews(ctx, "owner", previews, nil); err != nil || previews["peer"].LastCall == nil ||
		previews["peer"].Name != "Contact" || previews["peer"].Last != 300 || previews["other"].LastCall == nil {
		t.Fatalf("call previews: %+v, %v", previews, err)
	}
}

func TestCallHistoryRecordsOutcomeAndDuration(t *testing.T) {
	a, err := openAccount(context.Background(), t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	var inbound callTestSession
	inbound.offer = &signalpb.CallMessage_Offer{}
	if got := inbound.historyOutcome("timeout", nil, false); got != "missed" {
		t.Fatalf("unanswered incoming call: %s", got)
	}
	inbound.remoteHangup.Store(int32(signalpb.CallMessage_Hangup_HANGUP_ACCEPTED))
	if got := inbound.historyOutcome("ended", nil, true); got != "answeredElsewhere" {
		t.Fatalf("call answered on another device: %s", got)
	}
	inbound.declined.Store(true)
	if got := inbound.historyOutcome("ended", nil, true); got != "declined" {
		t.Fatalf("locally declined call: %s", got)
	}
	var outbound callTestSession
	outbound.stage.Store("ringing")
	if got := outbound.historyOutcome("timeout", nil, false); got != "unanswered" {
		t.Fatalf("unanswered outgoing call: %s", got)
	}
	outbound.answeredAt = time.Unix(1000, 0)
	outbound.endedAt = outbound.answeredAt.Add(11 * time.Second)
	outbound.saveHistory(a, "owner", 100, "ended", nil, true)
	calls, err := a.recentCalls(context.Background(), "owner", 0)
	if err != nil || len(calls) != 1 || calls[0].Outcome != "completed" || calls[0].Seconds != 11 {
		t.Fatalf("completed call: %+v, %v", calls, err)
	}
}
