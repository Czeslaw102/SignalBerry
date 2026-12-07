package main

import (
	"context"
	"errors"
	"net/http"
	"time"

	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
)

const receiveCheckTimeout = 8 * time.Second

type receiveHealthCheck struct {
	reply    <-chan error
	deadline <-chan struct{}
	cancel   context.CancelFunc
}

func checkReceiveConnection(ctx context.Context, send func(context.Context, string, string, []byte, http.Header) (*signalpb.WebSocketResponseMessage, error)) receiveHealthCheck {
	ctx, cancel := context.WithTimeout(ctx, receiveCheckTimeout)
	reply := make(chan error, 1)
	go func() {
		// Even an HTTP error proves that the existing WebSocket carried a reply.
		_, err := send(ctx, http.MethodGet, "/v1/keepalive", nil, nil)
		reply <- err
	}()
	// The library can wait for a queued request until the socket closes.
	// The independent timer lets the receive loop recover that socket.
	return receiveHealthCheck{reply: reply, deadline: ctx.Done(), cancel: cancel}
}

func (c *receiveHealthCheck) clear() {
	if c.cancel != nil {
		c.cancel()
	}
	*c = receiveHealthCheck{}
}

func (a *account) canCheckReceive(owner string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state.Owner == owner && a.state.State == "online" && !a.state.CatchingUp
}

func (a *account) receiveCheckFinished(owner string, err error, reconnect func()) {
	if a.ctx.Err() != nil {
		return
	}
	diagnose(a.ctx, "signal keepalive after ui resume result=%s", diagnosticError(err))
	if !errors.Is(err, context.DeadlineExceeded) {
		return
	}
	a.mu.Lock()
	active := a.state.Owner == owner && a.state.State == "online" && !a.state.CatchingUp
	if active {
		a.state.CatchingUp = true
	}
	a.mu.Unlock()
	if active {
		diagnose(a.ctx, "signal reconnect after keepalive timeout")
		reconnect()
	}
}
