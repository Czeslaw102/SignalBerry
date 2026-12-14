package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/libsignalgo"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

const (
	callSignalSize     = 16 << 10
	callSignalCount    = 32
	callSignalLifetime = time.Minute
)

// Only the experimental build of signalmeow implements these methods.
type callSignalClient interface {
	SetCallSignalHandler(func(libsignalgo.ServiceID, uint32, uint64, uint64, *signalpb.CallMessage))
	SendCallSignal(context.Context, libsignalgo.ServiceID, *signalpb.CallMessage) error
}

type receivedCallSignal struct {
	Sequence   uint64 `json:"sequence"`
	Device     uint32 `json:"device"`
	Timestamp  uint64 `json:"timestamp"`
	ServerTime uint64 `json:"serverTime"`
	CallID     string `json:"callId"`
	Kind       string `json:"kind"`
	Signal     []byte `json:"signal"`
	receivedAt time.Time
}

type callProbe struct {
	peer      libsignalgo.ServiceID
	mu        sync.Mutex
	client    *signalmeow.Client
	test      *callTestSession
	sequence  uint64
	received  []receivedCallSignal
	lastOffer *incomingCallOffer
}

func configureCallProbe(peer string) (*callProbe, error) {
	_, supported := any((*signalmeow.Client)(nil)).(callSignalClient)
	if peer == "" {
		if supported {
			return &callProbe{}, nil
		}
		return nil, nil
	}
	id, err := uuid.Parse(peer)
	if err != nil || id == uuid.Nil {
		return nil, errors.New("call probe requires the test contact's Signal ACI UUID")
	}
	if !supported {
		return nil, errors.New("call probe requires an experimental build from scripts/build-call-probe.sh")
	}
	return &callProbe{peer: libsignalgo.NewACIServiceID(id)}, nil
}

func (p *callProbe) attach(a *account, cli *signalmeow.Client) {
	p.mu.Lock()
	if p.test != nil {
		p.test.cancel()
		p.test = nil
	}
	p.client = cli
	p.received = nil
	p.lastOffer = nil
	p.mu.Unlock()
	any(cli).(callSignalClient).SetCallSignalHandler(func(sender libsignalgo.ServiceID, device uint32, stamp, serverTime uint64, msg *signalpb.CallMessage) {
		now := time.Now()
		if p.peer.IsEmpty() && msg.GetOffer() != nil {
			a.queueIncomingCall(cli, sender, device, serverTime, msg, now)
		}
		p.receive(cli, sender, device, stamp, serverTime, msg, now)
	})
}

// A direct signalling message must identify one call and contain one kind of
// update. A single ICE update may carry several candidates for the same call.
func identifyCallSignal(msg *signalpb.CallMessage) (kind string, id uint64, valid bool) {
	if msg == nil || msg.Opaque != nil || proto.Size(msg) > callSignalSize {
		return "", 0, false
	}
	count := 0
	if offer := msg.Offer; offer != nil {
		if offer.GetType() != signalpb.CallMessage_Offer_OFFER_AUDIO_CALL || len(offer.Opaque) == 0 {
			return "", 0, false
		}
		kind, id = "offer", offer.GetId()
		count++
	}
	if answer := msg.Answer; answer != nil {
		if len(answer.Opaque) == 0 {
			return "", 0, false
		}
		kind, id = "answer", answer.GetId()
		count++
	}
	if candidates := msg.IceUpdate; len(candidates) != 0 {
		kind, id = "ice", candidates[0].GetId()
		for _, candidate := range candidates {
			if candidate.GetId() != id || len(candidate.GetOpaque()) == 0 {
				return "", 0, false
			}
		}
		count++
	}
	if msg.Busy != nil {
		kind, id = "busy", msg.Busy.GetId()
		count++
	}
	if msg.Hangup != nil {
		kind, id = "hangup", msg.Hangup.GetId()
		count++
	}
	return kind, id, count == 1 && id != 0
}

func (p *callProbe) receive(cli *signalmeow.Client, sender libsignalgo.ServiceID, device uint32, stamp, serverTime uint64, msg *signalpb.CallMessage, now time.Time) {
	if device == 0 || serverTime == 0 || now.Sub(time.UnixMilli(int64(serverTime))) >= callSignalLifetime {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	test := p.test
	if p.client != cli || (sender != p.peer && (test == nil || sender != test.peer)) {
		return
	}
	kind, id, valid := identifyCallSignal(msg)
	if !valid {
		return
	}
	if test != nil && sender == test.peer && id == test.id {
		if test.offer != nil && msg.Hangup != nil {
			if msg.Hangup.GetType() == signalpb.CallMessage_Hangup_HANGUP_ACCEPTED && msg.Hangup.GetDeviceId() == uint32(cli.Store.DeviceID) {
				return
			}
			if device == test.from {
				test.remoteHangup.Store(int32(msg.Hangup.GetType()))
				test.remoteEnded.Store(true)
				test.cancel()
			}
			return
		}
		select {
		case test.incoming <- callTestSignal{device: device, message: msg}:
		default:
		}
	}
	if sender != p.peer {
		return
	}
	raw, err := proto.Marshal(msg)
	if err != nil {
		return
	}
	p.purge(now)
	if len(p.received) == callSignalCount {
		p.received = p.received[:copy(p.received, p.received[1:])]
	}
	p.sequence++
	p.received = append(p.received, receivedCallSignal{
		Sequence: p.sequence, Device: device, Timestamp: stamp, ServerTime: serverTime,
		CallID: strconv.FormatUint(id, 10), Kind: kind, Signal: raw, receivedAt: now,
	})
}

func (p *callProbe) purge(now time.Time) {
	last := 0
	for _, event := range p.received {
		if now.Sub(event.receivedAt) < callSignalLifetime {
			p.received[last] = event
			last++
		}
	}
	clear(p.received[last:])
	p.received = p.received[:last]
}

func (p *callProbe) read(cli *signalmeow.Client, after uint64, now time.Time) []receivedCallSignal {
	p.mu.Lock()
	defer p.mu.Unlock()
	result := make([]receivedCallSignal, 0)
	if p.client == cli {
		p.purge(now)
		for _, event := range p.received {
			if event.Sequence > after {
				result = append(result, event)
			}
		}
	}
	return result
}

func (a *account) handleCallProbe(ctx context.Context, r command) (any, error) {
	p := a.callProbe
	if p == nil || p.peer.IsEmpty() {
		return nil, errors.New("Nieznane polecenie.")
	}
	if r.Op == "callSignal" {
		if !a.transfer.TryAcquire(1) {
			return nil, errors.New("Trwa inna operacja. Spróbuj za chwilę.")
		}
		defer a.transfer.Release(1)
	}
	a.mu.Lock()
	state, cli := a.state, a.client
	a.mu.Unlock()
	if cli == nil || state.Owner == "" || state.Owner != r.Owner {
		return nil, errors.New("Sesja uległa zmianie. Otwórz ponownie rozmowę.")
	}
	if r.Op == "callSignals" {
		return p.read(cli, r.After, time.Now()), nil
	}
	if state.State != "online" {
		return nil, errors.New("Brak połączenia z Signalem.")
	}
	if r.Peer != p.peer.String() || p.peer == cli.Store.ACIServiceID() {
		return nil, errors.New("call probe is limited to the configured remote test contact")
	}
	msg := &signalpb.CallMessage{}
	if len(r.CallSignal) > callSignalSize || proto.Unmarshal(r.CallSignal, msg) != nil {
		return nil, errors.New("invalid call signal protobuf")
	}
	if _, _, valid := identifyCallSignal(msg); !valid {
		return nil, errors.New("expected a single audio call signal with a nonzero call ID")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	blocked, err := cli.Store.RecipientStore.IsBlocked(ctx, p.peer.UUID)
	if err != nil {
		return nil, err
	}
	if blocked {
		return nil, errors.New("test contact is blocked")
	}
	target, err := a.verifiedDestination(ctx, cli, p.peer)
	if err != nil {
		return nil, err
	}
	if err = any(cli).(callSignalClient).SendCallSignal(ctx, target, msg); err != nil {
		return nil, fmt.Errorf("send call signal: %w", err)
	}
	return true, nil
}
