package main

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.mau.fi/mautrix-signal/pkg/signalmeow"
)

type ownProfile struct {
	Peer  string `json:"peer"`
	Name  string `json:"name"`
	Phone string `json:"phone"`
	About string `json:"about,omitempty"`
}

func (a *account) ownProfile(ctx context.Context, cli *signalmeow.Client, owner string, online bool) ownProfile {
	profile := ownProfile{Peer: owner, Name: "SignalBerry", Phone: cli.Store.Number}
	recipient, _ := cli.Store.RecipientStore.LoadAndUpdateRecipient(ctx, cli.Store.ACI, cli.Store.PNI, nil)
	if online {
		ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		if updated, err := cli.ContactByACIWithRefreshAfter(ctx, cli.Store.ACI, 12*time.Hour); err == nil && updated != nil {
			recipient = updated
		}
	}
	if recipient != nil {
		if recipient.Profile.Name != "" {
			profile.Name = recipient.Profile.Name
		}
		profile.About = strings.TrimSpace(recipient.Profile.AboutEmoji + " " + recipient.Profile.About)
	}
	return profile
}

type unlinkRequest struct {
	ctx    context.Context
	result chan error
}

func requestUnlink(ctx context.Context, requests chan<- unlinkRequest) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req := unlinkRequest{ctx: ctx, result: make(chan error, 1)}
	select {
	case requests <- req:
	case <-ctx.Done():
		return errors.New("Usługa nie mogła rozpocząć odłączania urządzenia.")
	}
	select {
	case err := <-req.result:
		return err
	case <-ctx.Done():
		return errors.New("Signal nie potwierdził odłączenia urządzenia w wyznaczonym czasie.")
	}
}

// The receive loop owns the client when it handles this command, so reconnect
// and logout cannot replace or close the socket during the request.
func (a *account) unlinkDevice(cli *signalmeow.Client, req unlinkRequest) bool {
	if cli.Store.DeviceID <= 1 {
		req.result <- errors.New("Można odłączyć tylko urządzenie dodatkowe.")
		return false
	}
	if !a.videoSend.TryLock() {
		req.result <- errors.New("Trwa inna operacja. Spróbuj za chwilę.")
		return false
	}
	defer a.videoSend.Unlock()
	if !a.transfer.TryAcquire(1) {
		req.result <- errors.New("Trwa inna operacja. Spróbuj za chwilę.")
		return false
	}
	defer a.transfer.Release(1)
	a.reads.send.Lock()
	defer a.reads.send.Unlock()
	if err := req.ctx.Err(); err != nil {
		req.result <- err
		return false
	}
	if err := cli.Unlink(req.ctx); err != nil {
		diagnose(a.ctx, "signal unlink request failed error=%s", diagnosticError(err))
		req.result <- errors.New("Signal nie potwierdził odłączenia urządzenia.")
		return false
	}

	err := cli.ClearKeysAndDisconnect(a.ctx)
	a.mu.Lock()
	a.client = nil
	a.unlink = nil
	a.state = status{State: "unlinked", Notice: "Odłączono to urządzenie od konta Signal."}
	a.mu.Unlock()
	if err != nil {
		diagnose(a.ctx, "signal unlink cleanup failed error=%s", diagnosticError(err))
		req.result <- errors.New("Urządzenie odłączono w Signalu. Nie udało się w pełni zamknąć sesji lokalnej.")
	} else {
		req.result <- nil
	}
	return true
}
