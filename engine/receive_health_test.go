package main

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

func TestResumeKeepsTheExistingSocketWhenItReplies(t *testing.T) {
	ctx := context.Background()
	a := &account{ctx: ctx, state: status{Owner: "A", State: "online"}}
	check := checkReceiveConnection(ctx, func(_ context.Context, method, path string, body []byte, headers http.Header) (*signalpb.WebSocketResponseMessage, error) {
		if method != http.MethodGet || path != "/v1/keepalive" || len(body) != 0 || len(headers) != 0 {
			return nil, errors.New("unexpected keepalive request")
		}
		return &signalpb.WebSocketResponseMessage{Status: proto.Uint32(http.StatusServiceUnavailable)}, nil
	})
	defer check.clear()
	select {
	case err := <-check.reply:
		if err != nil {
			t.Fatal(err)
		}
		a.receiveCheckFinished("A", err, func() { t.Fatal("a responding socket was restarted") })
	case <-time.After(time.Second):
		t.Fatal("no result from keepalive")
	}
	if a.state.CatchingUp {
		t.Fatal("entered catch-up after a reply")
	}
}

func TestResumeRecoversOneUnresponsiveSocket(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := &account{ctx: ctx, state: status{Owner: "A", State: "online"}}
	calls := 0
	reconnect := func() { calls++ }
	a.receiveCheckFinished("old account", context.DeadlineExceeded, reconnect)
	a.receiveCheckFinished("A", context.Canceled, reconnect)
	a.state.State = "offline"
	a.receiveCheckFinished("A", context.DeadlineExceeded, reconnect)
	if calls != 0 || a.state.CatchingUp {
		t.Fatalf("unexpected reconnect: %d, state=%+v", calls, a.state)
	}
	a.state.State = "online"
	a.receiveCheckFinished("A", context.DeadlineExceeded, reconnect)
	a.receiveCheckFinished("A", context.DeadlineExceeded, reconnect)
	if calls != 1 || !a.state.CatchingUp || a.canCheckReceive("A") {
		t.Fatalf("reconnects=%d, state=%+v", calls, a.state)
	}
}
