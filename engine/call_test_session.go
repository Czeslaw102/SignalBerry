package main

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/pion/ice/v4"
	"go.mau.fi/mautrix-signal/pkg/libsignalgo"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/encoding/protowire"
)

const callTestDuration = 55 * time.Second

type callTestSignal struct {
	device  uint32
	message *signalpb.CallMessage
}

type callTestSession struct {
	id            uint64
	peer          libsignalgo.ServiceID
	cancel        context.CancelFunc
	stage         atomic.Value
	incoming      chan callTestSignal
	muted         atomic.Bool
	speaker       atomic.Bool
	controls      chan struct{}
	offer         *signalpb.CallMessage_Offer
	from          uint32
	answer        chan struct{}
	name          string
	remoteEnded   atomic.Bool
	remoteHangup  atomic.Int32
	declined      atomic.Bool
	finishing     atomic.Bool
	answeredAt    time.Time
	startedAtMS   atomic.Int64
	endedAt       time.Time
	stopRinging   context.CancelFunc
	dismissPrompt context.CancelFunc
}

type callView struct {
	ID        string `json:"id"`
	Peer      string `json:"peer"`
	Name      string `json:"name,omitempty"`
	Stage     string `json:"stage"`
	Inbound   bool   `json:"inbound"`
	StartedAt int64  `json:"startedAt,omitempty"`
}

func (p *callProbe) view(cli *signalmeow.Client) *callView {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.client == cli && p.test != nil {
		test := p.test
		stage := test.stage.Load().(string)
		if test.offer != nil && (test.remoteEnded.Load() || test.declined.Load() || test.finishing.Load()) {
			stage = "ending"
		}
		return &callView{ID: strconv.FormatUint(test.id, 10), Peer: test.peer.String(), Name: test.name,
			Stage: stage, Inbound: test.offer != nil, StartedAt: test.startedAtMS.Load()}
	}
	return nil
}

func (a *account) startCallTest(parent context.Context, req command) (any, error) {
	p := a.callProbe
	if p == nil {
		return nil, errors.New("Nieznane polecenie.")
	}
	a.mu.Lock()
	s, cli := a.state, a.client
	a.mu.Unlock()
	if cli == nil || s.Owner == "" || s.Owner != req.Owner {
		return nil, errors.New("Sesja uległa zmianie. Otwórz ponownie rozmowę.")
	}
	if s.State != "online" {
		return nil, errors.New("Brak połączenia z Signalem.")
	}
	peer, err := libsignalgo.ServiceIDFromString(req.Peer)
	if err != nil || peer.IsEmpty() || peer.Type != libsignalgo.ServiceIDTypeACI || peer == cli.Store.ACIServiceID() {
		return nil, errors.New("Wybierz rozmowę z innym użytkownikiem Signala.")
	}
	if !p.peer.IsEmpty() && peer != p.peer {
		return nil, errors.New("Tryb testowy jest ograniczony do skonfigurowanego kontaktu.")
	}
	ctx, cancel := context.WithCancel(withCallLog(parent))
	defer cancel()
	var randomID [8]byte
	if _, err := rand.Read(randomID[:]); err != nil {
		return nil, err
	}
	test := &callTestSession{peer: peer, id: max(1, binary.BigEndian.Uint64(randomID[:])), cancel: cancel,
		incoming: make(chan callTestSignal, 48), controls: make(chan struct{}, 1)}
	test.stage.Store("preparing")
	p.mu.Lock()
	if p.client != cli || p.test != nil {
		p.mu.Unlock()
		return nil, errors.New("Trwa inna operacja. Spróbuj za chwilę.")
	}
	p.test = test
	p.mu.Unlock()
	defer p.end(test)
	started := time.Now()
	diagnose(ctx, "call session started inbound=false")
	result, err := test.run(ctx, a, cli)
	test.saveHistory(a, req.Owner, started.UnixMilli(), result, err, ctx.Err() != nil)
	diagnose(ctx, "call session finished stage=%s result=%s elapsed_ms=%d error=%s",
		test.stage.Load().(string), result, time.Since(started).Milliseconds(), diagnosticError(err))
	return result, err
}

func (p *callProbe) end(test *callTestSession) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.test == test {
		p.test = nil
	}
}

func (a *account) handleCallAction(req command) (any, error) {
	p := a.callProbe
	if p == nil {
		return nil, errors.New("Nieznane polecenie.")
	}
	a.mu.Lock()
	owner, cli := a.state.Owner, a.client
	a.mu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	test := p.test
	if owner == "" || owner != req.Owner || p.client != cli || test == nil || test.peer.String() != req.Peer ||
		req.Token != strconv.FormatUint(test.id, 10) {
		return nil, errors.New("Rozmowa jest już zakończona.")
	}
	switch req.Op {
	case "dismissCallPrompt":
		if test.dismissPrompt != nil {
			test.dismissPrompt()
		}
		return true, nil
	case "endCall":
		if test.offer != nil && test.stage.Load() == "incomingRinging" {
			test.declined.Store(true)
		}
		test.cancel()
		return true, nil
	case "answerCall":
		if test.offer == nil || test.stage.Load() != "incomingRinging" || test.remoteEnded.Load() ||
			test.declined.Load() || test.finishing.Load() {
			return nil, errors.New("Rozmowa jest już zakończona.")
		}
		test.stage.Store("answering")
		if test.stopRinging != nil {
			test.stopRinging()
		}
		test.answer <- struct{}{}
		return true, nil
	}
	if test.stage.Load() != "active" {
		return nil, errors.New("Rozmowa jest już zakończona.")
	}
	switch req.Key {
	case "muted":
		test.muted.Store(req.Value != 0)
	case "speaker":
		test.speaker.Store(req.Value != 0)
	default:
		return nil, errors.New("Nieznane ustawienie.")
	}
	select {
	case test.controls <- struct{}{}:
	default:
	}
	return true, nil
}

func (a *account) sendCallTestSignal(ctx context.Context, cli *signalmeow.Client, peer libsignalgo.ServiceID, msg *signalpb.CallMessage) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if msg.Hangup == nil {
		if err := a.transfer.Acquire(ctx, 1); err != nil {
			return err
		}
		defer a.transfer.Release(1)
	}
	a.mu.Lock()
	online := a.client == cli && a.state.State == "online"
	a.mu.Unlock()
	if !online {
		return errors.New("Brak połączenia z Signalem.")
	}
	blocked, err := cli.Store.RecipientStore.IsBlocked(ctx, peer.UUID)
	if err != nil {
		return err
	}
	if blocked {
		return errors.New("Kontakt jest zablokowany.")
	}
	target, err := a.verifiedDestination(ctx, cli, peer)
	if err != nil {
		return err
	}
	return any(cli).(callSignalClient).SendCallSignal(ctx, target, msg)
}

func (test *callTestSession) hangupMessage() *signalpb.CallMessage {
	msg := &signalpb.CallMessage{Hangup: &signalpb.CallMessage_Hangup{
		Id: &test.id, Type: signalpb.CallMessage_Hangup_HANGUP_NORMAL.Enum(),
	}}
	if test.offer != nil {
		msg.DestinationDeviceId = &test.from
	}
	return msg
}

// Hangup shares the client's signalling transport and encryption lock, so it
// can get through while an unrelated message or attachment occupies transfer.
func (test *callTestSession) sendHangup(a *account, cli *signalmeow.Client) {
	if test.remoteEnded.Load() {
		return
	}
	ctx, cancel := context.WithTimeout(a.ctx, 8*time.Second)
	defer cancel()
	msg := test.hangupMessage()
	for attempt := 1; attempt <= 3 && ctx.Err() == nil && !test.remoteEnded.Load(); attempt++ {
		err := a.sendCallTestSignal(ctx, cli, test.peer, msg)
		diagnose(a.ctx, "call hangup inbound=%t attempt=%d error=%s", test.offer != nil, attempt, diagnosticError(err))
		if err == nil || errors.Is(err, errSafetyChanged) || attempt == 3 {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Duration(attempt) * 350 * time.Millisecond):
		}
	}
}

func (test *callTestSession) run(callCtx context.Context, a *account, cli *signalmeow.Client) (string, error) {
	ctx, cancel := context.WithTimeout(callCtx, callTestDuration)
	defer cancel()
	var attemptedStart bool
	defer func() {
		if test.stopRinging != nil {
			test.stopRinging()
		}
		if !attemptedStart && test.declined.Load() {
			test.sendHangup(a, cli)
		}
	}()
	relays := callTestRelays(ctx, cli)
	if len(relays) == 0 {
		return "", errors.New("Nie udało się pobrać danych serwerów rozmów Signala.")
	}
	logger := newCallTransportLogger(ctx)
	iceOptions := []ice.AgentOption{
		ice.WithUrls(relays), ice.WithNetworkTypes([]ice.NetworkType{ice.NetworkTypeUDP4}), ice.WithLoggerFactory(logger),
		ice.WithCandidateTypes([]ice.CandidateType{ice.CandidateTypeRelay}), ice.WithMulticastDNSMode(ice.MulticastDNSModeDisabled),
	}
	if test.offer != nil {
		// RingRTC advertises ICE renomination and can nominate with its STUN
		// NOMINATION attribute alone when acting as the caller.
		iceOptions = append(iceOptions, ice.WithRenomination(ice.DefaultNominationValueGenerator()))
	}
	agent, err := ice.NewAgentWithOptions(iceOptions...)
	if err != nil {
		diagnose(ctx, "call test ICE agent creation error=%s", diagnosticError(err))
		return "", errors.New("Nie udało się przygotować połączenia testowego.")
	}
	defer agent.Close()
	started := time.Now()
	gatherCtx, stopGathering := context.WithTimeout(ctx, 12*time.Second)
	defer stopGathering()
	updates, err := callCandidates(gatherCtx, agent)
	if err != nil {
		return "", err
	}
	var first ice.Candidate
	select {
	case first = <-updates:
	case <-gatherCtx.Done():
	}
	if first == nil {
		return "", errors.New("Nie udało się połączyć z serwerem rozmów Signala.")
	}
	diagnose(ctx, "call first relay ready elapsed_ms=%d", time.Since(started).Milliseconds())
	ufrag, pwd, err := agent.GetLocalUserCredentials()
	if err != nil {
		return "", err
	}
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	var target *uint32
	params := ringRTCOffer(key.PublicKey().Bytes(), ufrag, pwd)
	var start *signalpb.CallMessage
	if test.offer != nil {
		target = &test.from
		start = &signalpb.CallMessage{DestinationDeviceId: target,
			Answer: &signalpb.CallMessage_Answer{Id: &test.id, Opaque: params}}
	} else {
		start = &signalpb.CallMessage{Offer: &signalpb.CallMessage_Offer{
			Id: &test.id, Type: signalpb.CallMessage_Offer_OFFER_AUDIO_CALL.Enum(), Opaque: params}}
	}
	// Even a send whose acknowledgement was lost may have reached the callee.
	attemptedStart = true
	err = a.sendCallTestSignal(ctx, cli, test.peer, start)
	// An active call outlives the setup deadline. Watch user/remote cancellation
	// on the call itself, and send before waiting for local audio or TURN cleanup.
	done := make(chan struct{})
	finish := func() {
		defer close(done)
		test.sendHangup(a, cli)
	}
	stop := context.AfterFunc(callCtx, finish)
	defer func() {
		if stop() {
			finish()
		}
		<-done
	}()
	diagnose(ctx, "call sent connection parameters inbound=%t error=%s", test.offer != nil, diagnosticError(err))
	if err != nil {
		return "", err
	}
	caller, err := cli.Store.ACIIdentityKeyPair.GetPublicKey().Serialize()
	if err != nil || len(caller) != 33 {
		return "", errors.New("Brakuje kluczy potrzebnych do szyfrowania rozmowy.")
	}
	calleeKey, err := cli.Store.ACIIdentityStore.GetIdentityKey(ctx, test.peer)
	if err != nil || calleeKey == nil {
		return "", errors.New("Brakuje kluczy potrzebnych do szyfrowania rozmowy.")
	}
	callee, err := calleeKey.Serialize()
	if err != nil || len(callee) != 33 {
		return "", errors.New("Brakuje kluczy potrzebnych do szyfrowania rozmowy.")
	}
	media := &callMediaConfig{private: key, caller: caller[1:], callee: callee[1:],
		audioProgram: nativeProgram(a.dir, "signalberry-audio"), inbound: test.offer != nil}
	if media.inbound {
		media.caller, media.callee = media.callee, media.caller
	} else {
		test.stage.Store("offer")
	}
	sendCandidate := func(sendCtx context.Context, candidate ice.Candidate) error {
		update := &signalpb.CallMessage_IceUpdate{Id: &test.id, Opaque: ringRTCCandidate(candidate)}
		err := a.sendCallTestSignal(sendCtx, cli, test.peer, &signalpb.CallMessage{
			DestinationDeviceId: target, IceUpdate: []*signalpb.CallMessage_IceUpdate{update},
		})
		diagnose(ctx, "call sent ICE candidate error=%s", diagnosticError(err))
		return err
	}
	if err := sendCandidate(ctx, first); err != nil {
		return "", err
	}
	// Start connecting with the first route. Slow DNS or additional TURN servers
	// must not hold up an answer, but their routes remain available as fallbacks.
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for {
			select {
			case <-gatherCtx.Done():
				return
			case candidate := <-updates:
				if candidate == nil {
					return
				}
				sendCandidate(gatherCtx, candidate)
			}
		}
	}()
	defer func() {
		stopGathering()
		<-finished
	}()
	return test.connect(callCtx, ctx, agent, media)
}

func (test *callTestSession) connect(ctx, setup context.Context, agent *ice.Agent, options *callMediaConfig) (string, error) {
	type dialResult struct {
		conn *ice.Conn
		err  error
	}
	var device uint32
	var dial <-chan dialResult
	var answer <-chan struct{}
	var remoteKey []byte
	var connected bool
	var media *callMedia
	var packets <-chan callMediaPacket
	var audio *callAudioDevice
	var captured <-chan []byte
	var lastPlayed uint16
	var played bool
	var received uint32
	var acceptRetries int
	quality := newCallQuality(ctx, agent)
	if quality != nil {
		defer quality.close()
	}
	var lastQualityReport time.Time
	var stopTone func()
	stopRinging := func() {
		if stopTone != nil {
			stopTone()
			stopTone = nil
		}
	}
	defer stopRinging()
	setupDeadline := setup.Done()
	clock := time.NewTicker(time.Second)
	defer clock.Stop()
	defer func() {
		if audio != nil {
			audio.close()
			if quality != nil {
				quality.report("end", time.Since(test.answeredAt), media, audio)
			}
			diagnose(ctx, "call audio ended sent=%d received=%d", media.frames, received)
		}
	}()
	pending := make(map[uint32][]ice.Candidate)
	pendingCount := 0
	startAudio := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		stopRinging()
		var err error
		const effects = micDenoise | micBoost
		diagnose(ctx, "call audio open microphone_requested=%d", effects)
		audio, err = openCallAudio(ctx, options.audioProgram, effects, quality)
		if err != nil {
			diagnose(ctx, "call audio start failed error=%s", diagnosticError(err))
			return errors.New("Nie udało się uruchomić mikrofonu i głośnika.")
		}
		setupDeadline = nil
		captured = audio.capture
		test.answeredAt = time.Now()
		test.startedAtMS.Store(test.answeredAt.UnixMilli())
		lastQualityReport = test.answeredAt
		if quality != nil {
			diagnose(ctx, "call quality started inbound=%t tx_frame_ms=%d sample_rate=16000 channels=1 codec=opus srtp=aes256-gcm",
				test.offer != nil, callAudioRTPFrame*1000/callRTPClock)
		}
		test.stage.Store("active")
		_ = media.sendControl(test.id, false, test.muted.Load())
		return nil
	}
	if test.offer != nil {
		device = test.from
		ufrag, password, valid := ringRTCAnswer(test.offer.Opaque)
		if !valid {
			return "", errors.New("Signal odesłał nieobsługiwane parametry połączenia.")
		}
		remoteKey = ringRTCBytes(ringRTCBytes(test.offer.Opaque, 4), 1)
		done := make(chan dialResult, 1)
		dial = done
		go func() {
			conn, err := agent.Accept(setup, ufrag, password)
			done <- dialResult{conn, err}
		}()
	}
	defer func() { test.endedAt = time.Now() }()
	for {
		select {
		case <-ctx.Done():
			if media != nil && !test.remoteEnded.Load() {
				_ = media.sendControl(test.id, true, test.muted.Load())
			}
			return "ended", nil
		case <-setupDeadline:
			if options == nil && connected {
				return "connected", nil
			}
			return "timeout", nil
		case result := <-dial:
			dial = nil
			if result.err != nil {
				diagnose(ctx, "call test ICE dial failed error=%s", diagnosticError(result.err))
				return "timeout", nil
			}
			connected = true
			if test.offer == nil {
				test.stage.Store("connected")
			}
			if pair, err := agent.GetSelectedCandidatePair(); err == nil && pair != nil {
				diagnose(ctx, "call test ICE connected local=%s remote=%s", pair.Local.Type(), pair.Remote.Type())
			}
			if options != nil {
				var err error
				media, err = newCallMedia(result.conn, options, remoteKey)
				if err != nil {
					diagnose(ctx, "call media key negotiation failed error=%s", diagnosticError(err))
					return "", errors.New("Nie udało się zaszyfrować rozmowy.")
				}
				packets = media.incoming
				media.quality = quality
				go media.read(ctx, test.id)
				if options.inbound {
					// An answer selected while the relay was connecting is still queued.
					answer = test.answer
				} else {
					test.stage.Store("ringing")
					stopTone = startCallTone(ctx, options.audioProgram, false)
				}
			}
		case <-answer:
			answer = nil
			if media != nil && audio == nil && test.offer != nil {
				if err := startAudio(); err != nil {
					return "", err
				}
				_ = media.sendAccepted(test.id)
				acceptRetries = 5
				diagnose(ctx, "incoming call answered locally")
			}
		case packet, ok := <-packets:
			if !ok {
				return "", errors.New("Połączenie głosowe zostało przerwane.")
			}
			if packet.hangup {
				test.remoteEnded.Store(true)
				return "ended", nil
			}
			if packet.accepted && audio == nil && test.offer == nil {
				diagnose(ctx, "call media authenticated acceptance")
				if err := startAudio(); err != nil {
					return "", err
				}
			}
			if audio != nil && len(packet.audio) != 0 && (!played || int16(packet.sequence-lastPlayed) > 0) {
				if delta := packet.sequence - lastPlayed; played && delta > 1 && delta <= 3 {
					audio.play(nil) // Let Opus conceal a short packet loss.
					if quality != nil {
						quality.concealmentFrames++
					}
				}
				audio.play(packet.audio)
				lastPlayed, played = packet.sequence, true
				received++
			}
		case frame, ok := <-captured:
			if !ok {
				return "", errors.New("Nie udało się uruchomić mikrofonu i głośnika.")
			}
			if err := media.sendAudio(frame, test.muted.Load()); err != nil && ctx.Err() == nil {
				diagnose(ctx, "call audio send failed error=%s", diagnosticError(err))
				return "", errors.New("Połączenie głosowe zostało przerwane.")
			}
		case <-test.controls:
			if audio != nil {
				speaker, muted := test.speaker.Load(), test.muted.Load()
				diagnose(ctx, "call audio controls speaker=%t muted=%t", speaker, muted)
				audio.setSpeaker(speaker)
				_ = media.sendControl(test.id, false, muted)
			}
		case now := <-clock.C:
			if audio != nil {
				if quality != nil && now.Sub(lastQualityReport) >= callQualityInterval {
					quality.report("interval", now.Sub(test.answeredAt), media, audio)
					lastQualityReport = now
				}
				if acceptRetries > 0 {
					_ = media.sendAccepted(test.id)
					acceptRetries--
				}
				_ = media.sendControl(test.id, false, test.muted.Load())
				_ = media.sendReport(now)
			}
		case update := <-test.incoming:
			msg := update.message
			switch {
			case msg.Hangup != nil:
				test.remoteEnded.Store(true)
				diagnose(ctx, "call test received hangup type=%d", msg.Hangup.GetType())
				return "ended", nil
			case msg.Busy != nil && (update.device == device || (device == 0 && update.device == 1)):
				diagnose(ctx, "call test received busy")
				return "busy", nil
			case msg.Answer != nil && device == 0:
				ufrag, pwd, ok := ringRTCAnswer(msg.Answer.Opaque)
				diagnose(ctx, "call test received answer valid=%t bytes=%d pending_ice=%d", ok, len(msg.Answer.Opaque), len(pending[update.device]))
				if !ok {
					return "", errors.New("Signal odesłał nieobsługiwane parametry połączenia.")
				}
				device = update.device
				remoteKey = ringRTCBytes(ringRTCBytes(msg.Answer.Opaque, 4), 1)
				for _, candidate := range pending[device] {
					_ = agent.AddRemoteCandidate(candidate)
				}
				pending = nil
				test.stage.Store("answer")
				done := make(chan dialResult, 1)
				dial = done
				go func() {
					conn, err := agent.Dial(setup, ufrag, pwd)
					done <- dialResult{conn, err}
				}()
			case len(msg.IceUpdate) > 0 && (device == 0 || update.device == device):
				valid := 0
				for _, remote := range msg.IceUpdate {
					candidate, err := ice.UnmarshalCandidate(ringRTCSDP(remote.Opaque))
					if err != nil || candidate.Component() != 1 || !candidate.NetworkType().IsUDP() {
						continue
					}
					valid++
					if device != 0 {
						_ = agent.AddRemoteCandidate(candidate)
					} else if pendingCount < 64 {
						pending[update.device] = append(pending[update.device], candidate)
						pendingCount++
					}
				}
				diagnose(ctx, "call test received ICE count=%d valid=%d before_answer=%t", len(msg.IceUpdate), valid, device == 0)
			}
		}
	}
}

func callCandidates(ctx context.Context, agent *ice.Agent) (<-chan ice.Candidate, error) {
	updates := make(chan ice.Candidate, 16)
	if err := agent.OnCandidate(func(candidate ice.Candidate) {
		select {
		case updates <- candidate:
		case <-ctx.Done():
		}
	}); err != nil {
		return nil, err
	}
	if err := agent.GatherCandidates(); err != nil {
		return nil, err
	}
	return updates, nil
}

// RingRTC wraps ConnectionParametersV4 in Offer/Answer field 4 and builds
// an SDP description with both audio and video sections, even for audio calls.
func ringRTCOffer(public []byte, ufrag, pwd string) []byte {
	params := ringRTCField(nil, 1, public)
	params = ringRTCField(params, 2, []byte(ufrag))
	params = ringRTCField(params, 3, []byte(pwd))
	// WebRTC rejects the offer if the video section lists only repair codecs.
	// Include VP8 for SDP compatibility. The audio test carries no media.
	const ringRTCVP8 = 8
	codec := protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), ringRTCVP8)
	params = ringRTCField(params, 4, codec) // Older RingRTC uses the bidirectional list.
	params = ringRTCField(params, 6, codec)
	params = ringRTCField(params, 7, codec)
	return ringRTCField(nil, 4, params)
}

func ringRTCAnswer(raw []byte) (string, string, bool) {
	params := ringRTCBytes(raw, 4)
	key := ringRTCBytes(params, 1)
	ufrag := string(ringRTCBytes(params, 2))
	pwd := string(ringRTCBytes(params, 3))
	return ufrag, pwd, len(key) == 32 && len(ufrag) >= 4 && len(ufrag) <= 256 && len(pwd) >= 22 && len(pwd) <= 256
}

func ringRTCCandidate(candidate ice.Candidate) []byte {
	sdp := candidate.Marshal()
	// The related address in a TURN candidate can expose the local IP/port.
	if suffix := strings.Index(sdp, " raddr "); suffix != -1 {
		sdp = sdp[:suffix]
	}
	return ringRTCField(nil, 2, ringRTCField(nil, 1, []byte("candidate:"+sdp)))
}

func ringRTCSDP(raw []byte) string { return string(ringRTCBytes(ringRTCBytes(raw, 2), 1)) }

func ringRTCField(dst []byte, number protowire.Number, value []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(dst, number, protowire.BytesType), value)
}

func ringRTCBytes(raw []byte, wanted protowire.Number) []byte {
	for len(raw) != 0 {
		number, kind, tagLen := protowire.ConsumeTag(raw)
		if tagLen < 0 {
			return nil
		}
		raw = raw[tagLen:]
		if number == wanted && kind == protowire.BytesType {
			value, n := protowire.ConsumeBytes(raw)
			if n >= 0 {
				return value
			}
			return nil
		}
		n := protowire.ConsumeFieldValue(number, kind, raw)
		if n < 0 {
			return nil
		}
		raw = raw[n:]
	}
	return nil
}
