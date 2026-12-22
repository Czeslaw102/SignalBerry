package main

import (
	"bytes"
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/pion/ice/v4"
	"github.com/pion/logging"
	"github.com/pion/transport/v5/vnet"
	"github.com/pion/turn/v5"
	"go.mau.fi/mautrix-signal/pkg/libsignalgo"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func TestIncomingAnswerCanQueueBeforeMediaIsReady(t *testing.T) {
	owner := uuid.NewString()
	peer := libsignalgo.NewACIServiceID(uuid.New())
	cli := &signalmeow.Client{}
	ringing, stopRinging := context.WithCancel(context.Background())
	defer stopRinging()
	prompt, dismissPrompt := context.WithCancel(ringing)
	test := &callTestSession{id: 42, peer: peer, offer: &signalpb.CallMessage_Offer{},
		answer: make(chan struct{}, 1), stopRinging: stopRinging, dismissPrompt: dismissPrompt}
	test.stage.Store("incomingRinging")
	a := &account{client: cli, state: status{Owner: owner}, callProbe: &callProbe{client: cli, test: test}}
	req := command{Op: "dismissCallPrompt", Owner: owner, Peer: peer.String(), Token: "41"}
	if _, err := a.handleCallAction(req); err == nil || prompt.Err() != nil {
		t.Fatal("a stale handoff dismissed the active preview")
	}
	req.Token = "42"
	if _, err := a.handleCallAction(req); err != nil {
		t.Fatal(err)
	}
	if prompt.Err() != context.Canceled || ringing.Err() != nil ||
		test.stage.Load() != "incomingRinging" || len(test.answer) != 0 {
		t.Fatal("handing off to the app must dismiss only the native preview")
	}
	req.Op = "answerCall"
	if _, err := a.handleCallAction(req); err != nil {
		t.Fatal(err)
	}
	if test.stage.Load() != "answering" || len(test.answer) != 1 || ringing.Err() != context.Canceled {
		t.Fatal("answer was not queued before the audio channel or ringing did not stop")
	}
	if _, err := a.handleCallAction(req); err == nil || len(test.answer) != 1 {
		t.Fatal("the same call was answered twice")
	}
}

func TestIncomingCallHubAlertIsPublishedAsNewItem(t *testing.T) {
	for _, tt := range []struct {
		name  string
		retry bool
		want  string
	}{
		{"screen wakes", false, "add:alert preview remove"},
		{"screen stays off", true, "add:alert preview remove add:alert remove"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ringing, stop := context.WithTimeout(context.Background(), time.Second)
			defer stop()
			var events []string
			publishIncomingCallHub(ringing, ringing, func(mode string, alert bool) {
				if alert {
					mode += ":alert"
				}
				events = append(events, mode)
				if len(events) == 4 {
					stop()
				}
			}, func(retry chan<- struct{}) {
				events = append(events, "preview")
				if tt.retry {
					retry <- struct{}{}
				} else {
					stop()
				}
			})
			if got := strings.Join(events, " "); got != tt.want {
				t.Fatalf("alert sequence = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestIncomingCallHubAlertSurvivesPreviewHandoff(t *testing.T) {
	ringing, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	prompt, dismiss := context.WithCancel(ringing)
	defer dismiss()
	var events []string
	publishIncomingCallHub(ringing, prompt, func(mode string, alert bool) {
		if mode == "remove" && ringing.Err() == nil {
			t.Fatal("Hub alert removed before the call stopped ringing")
		}
		events = append(events, mode)
	}, func(retry chan<- struct{}) {
		dismiss()
		retry <- struct{}{}
		time.AfterFunc(20*time.Millisecond, stop)
	})
	if got := strings.Join(events, " "); got != "add remove" {
		t.Fatalf("alert sequence = %q, want one add and one remove", got)
	}
}

func TestCallHangupIncludesTypeAndTargetsTheRightDevices(t *testing.T) {
	for _, inbound := range []bool{false, true} {
		session := &callTestSession{id: 43, from: 2}
		if inbound {
			session.offer = &signalpb.CallMessage_Offer{}
		}
		wire, err := proto.Marshal(session.hangupMessage())
		if err != nil {
			t.Fatal(err)
		}
		var msg signalpb.CallMessage
		if err = proto.Unmarshal(wire, &msg); err != nil {
			t.Fatal(err)
		}
		if msg.Hangup == nil || msg.Hangup.Type == nil || msg.Hangup.GetId() != 43 ||
			msg.Hangup.GetType() != signalpb.CallMessage_Hangup_HANGUP_NORMAL {
			t.Fatalf("bad hangup: %v", &msg)
		}
		if inbound && msg.GetDestinationDeviceId() != 2 || !inbound && msg.DestinationDeviceId != nil {
			t.Fatalf("bad hangup destination: %v", &msg)
		}
	}
}

func TestIncomingCallCannotBeAnsweredAfterRemoteHangup(t *testing.T) {
	owner := uuid.NewString()
	peer := libsignalgo.NewACIServiceID(uuid.New())
	cli := &signalmeow.Client{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	test := &callTestSession{id: 44, peer: peer, from: 2, offer: &signalpb.CallMessage_Offer{},
		cancel: cancel, answer: make(chan struct{}, 1), incoming: make(chan callTestSignal, 1)}
	test.stage.Store("incomingRinging")
	probe := &callProbe{client: cli, test: test}
	a := &account{client: cli, state: status{Owner: owner}, callProbe: probe}
	now := time.Now()
	stamp := uint64(now.UnixMilli())
	msg := &signalpb.CallMessage{Hangup: &signalpb.CallMessage_Hangup{Id: &test.id}}
	probe.receive(cli, peer, 3, stamp, stamp, msg, now)
	if ctx.Err() != nil || len(test.incoming) != 0 {
		t.Fatal("hangup from an unrelated device affected the incoming call")
	}
	if view := probe.view(cli); view == nil || view.ID != "44" || view.Stage != "incomingRinging" {
		t.Fatalf("status should allow the alert to open the ringing call: %+v", view)
	}
	req := command{Op: "answerCall", Owner: owner, Peer: peer.String(), Token: "44"}
	test.finishing.Store(true)
	if view := probe.view(cli); view == nil || view.Stage != "ending" {
		t.Fatalf("status should hide the answer controls after the call loop exits: %+v", view)
	}
	if _, err := a.handleCallAction(req); err == nil || len(test.answer) != 0 {
		t.Fatal("answer was accepted after the call loop exited")
	}
	test.finishing.Store(false)
	probe.receive(cli, peer, 2, stamp, stamp, msg, now)
	if view := probe.view(cli); view == nil || view.Stage != "ending" {
		t.Fatalf("status must hide the answer controls while history is being saved: %+v", view)
	}
	if _, err := a.handleCallAction(req); err == nil || ctx.Err() == nil || len(test.answer) != 0 {
		t.Fatal("hangup from the caller did not prevent a late answer")
	}
	probe.end(test)
	if view := probe.view(cli); view != nil {
		t.Fatalf("status still shows a call after cleanup: %+v", view)
	}
}

func TestRingRTCOfferHasVideoCodecForAudioCalls(t *testing.T) {
	params := ringRTCBytes(ringRTCOffer(bytes.Repeat([]byte{1}, 32), "ufrag", "password-for-local-test"), 4)
	wantVP8 := []byte{0x08, 0x08} // VideoCodec.type, VP8.
	for _, field := range []protowire.Number{4, 6, 7} {
		if got := ringRTCBytes(params, field); !bytes.Equal(got, wantVP8) {
			t.Fatalf("RingRTC codec list %d = %x, want VP8 (%x)", field, got, wantVP8)
		}
	}
}

func TestCallTestConnectsThroughTURN(t *testing.T) {
	logger := logging.NewDefaultLoggerFactory()
	router, err := vnet.NewRouter(&vnet.RouterConfig{CIDR: "192.0.2.0/24", LoggerFactory: logger})
	if err != nil {
		t.Fatal(err)
	}
	attach := func(ip string) *vnet.Net {
		stack, err := vnet.NewNet(&vnet.NetConfig{StaticIPs: []string{ip}})
		if err != nil {
			t.Fatal(err)
		}
		if err := router.AddNet(stack); err != nil {
			t.Fatal(err)
		}
		return stack
	}
	relayNet, callerNet, calleeNet := attach("192.0.2.1"), attach("192.0.2.2"), attach("192.0.2.3")
	if err := router.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = router.Stop() })
	socket, err := relayNet.ListenPacket("udp4", "192.0.2.1:3478")
	if err != nil {
		t.Fatal(err)
	}
	turnServer, err := turn.NewServer(turn.ServerConfig{
		Realm: "signalberry.test", LoggerFactory: logger,
		AuthHandler: func(request *turn.RequestAttributes) (string, []byte, bool) {
			return request.Username, turn.GenerateAuthKey(request.Username, request.Realm, "test-password"), request.Username == "test-user"
		},
		PacketConnConfigs: []turn.PacketConnConfig{{PacketConn: socket, RelayAddressGenerator: &turn.RelayAddressGeneratorStatic{
			RelayAddress: net.ParseIP("192.0.2.1"), Address: "192.0.2.1", Net: relayNet,
		}}},
	})
	if err != nil {
		_ = socket.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = turnServer.Close() })
	relays := parseCallRelayJSON(context.Background(), 200, []byte(`{"relays":[{
		"urlsWithIps":["turn:192.0.2.1:3478?transport=udp"],"username":"test-user","password":"test-password"
	}]}`))
	caller, err := ice.NewAgent(&ice.AgentConfig{
		Net: callerNet, Urls: relays,
		NetworkTypes: []ice.NetworkType{ice.NetworkTypeUDP4}, CandidateTypes: []ice.CandidateType{ice.CandidateTypeRelay},
		MulticastDNSMode: ice.MulticastDNSModeDisabled,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = caller.Close() })
	callee, err := ice.NewAgent(&ice.AgentConfig{
		Net: calleeNet, NetworkTypes: []ice.NetworkType{ice.NetworkTypeUDP4},
		CandidateTypes: []ice.CandidateType{ice.CandidateTypeHost}, MulticastDNSMode: ice.MulticastDNSModeDisabled,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = callee.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	callerCandidates, err := gatherCallTestCandidates(ctx, caller)
	if err != nil || len(callerCandidates) != 1 || callerCandidates[0].Type() != ice.CandidateTypeRelay {
		t.Fatalf("expected one TURN candidate, got %v (%v)", callerCandidates, err)
	}
	calleeCandidates, err := gatherCallTestCandidates(ctx, callee)
	if err != nil || len(calleeCandidates) != 1 {
		t.Fatalf("expected one callee candidate, got %v (%v)", calleeCandidates, err)
	}
	publicFixture := bytes.Repeat([]byte{7}, 32)
	callerUfrag, callerPwd, err := caller.GetLocalUserCredentials()
	if err != nil {
		t.Fatal(err)
	}
	ufrag, password, ok := ringRTCAnswer(ringRTCOffer(publicFixture, callerUfrag, callerPwd))
	if !ok || ufrag != callerUfrag || password != callerPwd {
		t.Fatal("could not decode the caller credentials")
	}
	sdp := ringRTCSDP(ringRTCCandidate(callerCandidates[0]))
	if strings.Contains(sdp, "192.0.2.2") {
		t.Fatal("signalled relay candidate disclosed the caller's local IP")
	}
	candidate, err := ice.UnmarshalCandidate(sdp)
	if err != nil {
		t.Fatal(err)
	}
	if err := callee.AddRemoteCandidate(candidate); err != nil {
		t.Fatal(err)
	}
	calleeUfrag, calleePwd, err := callee.GetLocalUserCredentials()
	if err != nil {
		t.Fatal(err)
	}
	session := &callTestSession{incoming: make(chan callTestSignal, 2)}
	// Trickle ICE may arrive before the answer from that Signal device.
	session.incoming <- callTestSignal{device: 1, message: &signalpb.CallMessage{
		IceUpdate: []*signalpb.CallMessage_IceUpdate{{Opaque: ringRTCCandidate(calleeCandidates[0])}},
	}}
	session.incoming <- callTestSignal{device: 1, message: &signalpb.CallMessage{
		Answer: &signalpb.CallMessage_Answer{Opaque: ringRTCOffer(publicFixture, calleeUfrag, calleePwd)},
	}}
	accepted := make(chan error, 1)
	go func() {
		_, err := callee.Accept(ctx, ufrag, password)
		accepted <- err
	}()
	go func() {
		if <-accepted == nil {
			for ctx.Err() == nil && session.stage.Load() != "connected" {
				time.Sleep(5 * time.Millisecond)
			}
			cancel()
		}
	}()
	if state, err := session.connect(context.Background(), ctx, caller, nil); err != nil || state != "connected" {
		t.Fatalf("test call state = %q, %v", state, err)
	}
}

func gatherCallTestCandidates(ctx context.Context, agent *ice.Agent) ([]ice.Candidate, error) {
	updates, err := callCandidates(ctx, agent)
	if err != nil {
		return nil, err
	}
	var candidates []ice.Candidate
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case c := <-updates:
			if c == nil {
				return candidates, nil
			}
			candidates = append(candidates, c)
		}
	}
}
