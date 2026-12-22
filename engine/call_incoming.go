package main

import (
	"context"
	"strconv"
	"time"

	"go.mau.fi/mautrix-signal/pkg/libsignalgo"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

type incomingCallOffer struct {
	peer   libsignalgo.ServiceID
	id     uint64
	seenAt time.Time
}

func (a *account) queueIncomingCall(cli *signalmeow.Client, sender libsignalgo.ServiceID, device uint32, serverTime uint64, msg *signalpb.CallMessage, now time.Time) {
	if device == 0 || serverTime == 0 || now.Sub(time.UnixMilli(int64(serverTime))) >= callSignalLifetime ||
		sender == cli.Store.ACIServiceID() || a.ctx.Err() != nil {
		return
	}
	_, id, valid := identifyCallSignal(msg)
	if !valid {
		return
	}
	if _, _, ok := ringRTCAnswer(msg.Offer.Opaque); !ok {
		diagnose(a.ctx, "incoming call offer parameters unsupported")
		return
	}
	p := a.callProbe
	p.mu.Lock()
	if p.client != cli || (p.lastOffer != nil && p.lastOffer.peer == sender && p.lastOffer.id == id && now.Sub(p.lastOffer.seenAt) < callSignalLifetime) {
		p.mu.Unlock()
		return
	}
	if p.test != nil {
		activePeer := p.test.peer
		p.mu.Unlock()
		// RingRTC handles a duplicate offer to the active peer without a busy reply.
		if activePeer != sender {
			a.wg.Go(func() {
				err := a.sendCallTestSignal(a.ctx, cli, sender, &signalpb.CallMessage{
					Busy: &signalpb.CallMessage_Busy{Id: proto.Uint64(id)}, DestinationDeviceId: proto.Uint32(device),
				})
				if err == nil {
					a.recordCall(cli.Store.ACI.String(), sender.String(), id, int64(serverTime), true, "missed", 0)
				}
				diagnose(a.ctx, "incoming call busy reply error=%s", diagnosticError(err))
			})
		}
		return
	}
	ctx, cancel := context.WithCancel(withCallLog(a.ctx))
	ringing, stopRinging := context.WithCancel(ctx)
	prompt, dismissPrompt := context.WithCancel(ringing)
	test := &callTestSession{peer: sender, id: id, offer: msg.Offer, from: device, cancel: cancel,
		incoming: make(chan callTestSignal, 48), answer: make(chan struct{}, 1), controls: make(chan struct{}, 1),
		stopRinging: stopRinging, dismissPrompt: dismissPrompt}
	test.stage.Store("incomingPreparing")
	p.lastOffer = &incomingCallOffer{peer: sender, id: id, seenAt: now}
	p.test = test
	p.mu.Unlock()
	a.wg.Go(func() {
		defer cancel()
		diagnose(ctx, "call session started inbound=true")
		defer p.end(test)
		defer stopRinging()
		lang := hubLanguage(a.dir)
		n := notification{owner: cli.Store.ACI.String(), peer: sender.String(), sender: sender.UUID, title: lang.text("Nieznany rozmówca"),
			body: lang.text("Przychodzące połączenie głosowe"), unread: 1, sent: serverTime, callID: strconv.FormatUint(id, 10)}
		if !a.nameNotification(cli, &n) {
			return
		}
		p.mu.Lock()
		if ctx.Err() != nil {
			p.mu.Unlock()
			test.saveHistory(a, n.owner, int64(serverTime), "ended", nil, true)
			return
		}
		test.name = n.title
		test.stage.Store("incomingRinging")
		p.mu.Unlock()
		a.notifyIncomingCall(ringing, prompt, n)
		a.wg.Go(func() {
			runCallVibration(ringing, nativeProgram(a.dir, "signalberry-call-preview"))
		})
		stopTone := startCallTone(ringing, nativeProgram(a.dir, "signalberry-audio"), true)
		defer stopTone()
		result, err := test.run(ctx, a, cli)
		test.finishing.Store(true)
		stopRinging()
		test.saveHistory(a, n.owner, int64(serverTime), result, err, ctx.Err() != nil)
		diagnose(ctx, "incoming call ended stage=%s result=%s error=%s", test.stage.Load(), result, diagnosticError(err))
	})
}

func (a *account) notifyIncomingCall(ringing, prompt context.Context, n notification) {
	hub := newHubClient(a.dir)
	if hub == nil {
		return
	}
	a.wg.Go(func() {
		a.hubAlertMu.Lock()
		a.callHubAlerts++
		a.hubAlertMu.Unlock()
		defer func() {
			a.hubAlertMu.Lock()
			a.callHubAlerts--
			a.hubAlertMu.Unlock()
		}()
		publishIncomingCallHub(ringing, prompt, func(mode string, alert bool) {
			err := hub.send(a.ctx, mode, n, alert)
			diagnose(ringing, "incoming call hub mode=%s alert=%t error=%s", mode, alert, diagnosticError(err))
		}, func(retry chan<- struct{}) {
			a.wg.Go(func() {
				hub.showCallPreview(prompt, n, retry)
			})
		})
	})
}

func publishIncomingCallHub(ringing, prompt context.Context, send func(string, bool), startPreview func(chan<- struct{})) {
	if ringing.Err() != nil {
		return
	}
	// A timed-out add may still have reached the Hub.
	defer send("remove", false)
	// Submit the lock-screen alert before the native preview process starts.
	send("add", true)
	retry := make(chan struct{}, 1)
	if prompt.Err() == nil {
		startPreview(retry)
	}
	select {
	case <-ringing.Done():
		return
	case <-retry:
		// Only re-alert if the device still reported standby after the first add.
		if ringing.Err() == nil && prompt.Err() == nil {
			send("remove", false)
			if ringing.Err() == nil {
				send("add", prompt.Err() == nil)
			}
		}
	}
	<-ringing.Done()
}
