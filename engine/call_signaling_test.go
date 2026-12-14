package main

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/libsignalgo"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

func TestDirectCallSignalKinds(t *testing.T) {
	id := proto.Uint64(1<<63 + 7)
	opaque := []byte{0x22, 0x02, 0x12, 0x00}
	ice := &signalpb.CallMessage_IceUpdate{Id: id, Opaque: []byte{0x12, 0x02, 0x0a, 0x00}}
	cases := []struct {
		name string
		msg  *signalpb.CallMessage
		kind string
	}{
		{"offer", &signalpb.CallMessage{Offer: &signalpb.CallMessage_Offer{Id: id, Opaque: opaque}}, "offer"},
		{"answer", &signalpb.CallMessage{DestinationDeviceId: proto.Uint32(2), Answer: &signalpb.CallMessage_Answer{Id: id, Opaque: opaque}}, "answer"},
		{"ice batch", &signalpb.CallMessage{IceUpdate: []*signalpb.CallMessage_IceUpdate{ice, ice}}, "ice"},
		{"busy", &signalpb.CallMessage{Busy: &signalpb.CallMessage_Busy{Id: id}}, "busy"},
		{"hangup", &signalpb.CallMessage{Hangup: &signalpb.CallMessage_Hangup{Id: id}}, "hangup"},
		{"mixed", &signalpb.CallMessage{Busy: &signalpb.CallMessage_Busy{Id: id}, IceUpdate: []*signalpb.CallMessage_IceUpdate{ice}}, ""},
		{"group", &signalpb.CallMessage{Opaque: &signalpb.CallMessage_Opaque{Data: opaque}}, ""},
		{"zero ID", &signalpb.CallMessage{Hangup: &signalpb.CallMessage_Hangup{}}, ""},
		{"video", &signalpb.CallMessage{Offer: &signalpb.CallMessage_Offer{Id: id, Type: signalpb.CallMessage_Offer_OFFER_VIDEO_CALL.Enum(), Opaque: opaque}}, ""},
		{"invalid ICE batch", &signalpb.CallMessage{IceUpdate: []*signalpb.CallMessage_IceUpdate{ice, {Id: proto.Uint64(2), Opaque: opaque}}}, ""},
		{"oversized", &signalpb.CallMessage{Answer: &signalpb.CallMessage_Answer{Id: id, Opaque: make([]byte, callSignalSize)}}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kind, parsedID, ok := identifyCallSignal(tc.msg)
			if tc.kind == "" {
				if ok {
					t.Fatal("invalid call signal accepted")
				}
			} else if !ok || kind != tc.kind || parsedID != *id {
				t.Fatalf("identify = %q, %d, %t", kind, parsedID, ok)
			}
		})
	}
}

func TestCallProbeQueue(t *testing.T) {
	peer := libsignalgo.NewACIServiceID(uuid.New())
	cli := &signalmeow.Client{}
	probe := &callProbe{peer: peer, client: cli}
	now := time.Now()
	stamp := uint64(now.UnixMilli())
	call := &signalpb.CallMessage{DestinationDeviceId: proto.Uint32(2), Answer: &signalpb.CallMessage_Answer{
		Id: proto.Uint64(1<<63 + 7), Opaque: []byte{0x22, 0x02, 0x12, 0x00},
	}}
	probe.receive(cli, libsignalgo.NewACIServiceID(uuid.New()), 1, stamp, stamp, call, now)
	probe.receive(cli, peer, 1, stamp, stamp-uint64(callSignalLifetime.Milliseconds()), call, now)
	probe.receive(&signalmeow.Client{}, peer, 1, stamp, stamp, call, now)
	if len(probe.read(cli, 0, now)) != 0 {
		t.Fatal("stale or foreign signal was retained")
	}
	for i := 0; i < callSignalCount+1; i++ {
		probe.receive(cli, peer, 1, stamp, stamp, call, now)
	}
	all := probe.read(cli, 0, now)
	if len(all) != callSignalCount || all[0].Sequence != 2 {
		t.Fatalf("unexpected queue after overflow, size=%d", len(all))
	}
	updates := probe.read(cli, callSignalCount, now)
	if len(updates) != 1 || updates[0].CallID != "9223372036854775815" || updates[0].Device != 1 {
		t.Fatalf("unexpected cursor result: %+v", updates)
	}
	wire := &signalpb.CallMessage{}
	if err := proto.Unmarshal(updates[0].Signal, wire); err != nil || !proto.Equal(call, wire) {
		t.Fatal("probe did not preserve the full wire message")
	}
	if len(probe.read(cli, 0, now.Add(callSignalLifetime))) != 0 {
		t.Fatal("signals survived their retention window")
	}
}
