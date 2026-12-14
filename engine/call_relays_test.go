package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pion/stun/v4"
)

func TestSignalCallRelayConfiguration(t *testing.T) {
	response := []byte(`{"relays":[{
		"urls":["turn:relay.example:80","stun:relay.example"],
		"urlsWithIps":["turn:192.0.2.10","turn:192.0.2.10:80?transport=tcp","turns:192.0.2.10:443?transport=tcp","turn:[2001:db8::1]"],
		"hostname":"secure-relay.example","username":"test-user","password":"test-secret","ttl":3600
	},{"urls":["turn:invalid.example"]}]}`)
	ctx := context.Background()
	got := parseCallRelayJSON(ctx, http.StatusOK, response)
	if len(got) != 4 {
		t.Fatalf("got %d valid endpoints, want 4", len(got))
	}
	if got[0].Host != "192.0.2.10" || got[0].Proto != stun.ProtoTypeUDP ||
		got[1].Port != 80 || got[1].Proto != stun.ProtoTypeTCP ||
		got[2].Host != "secure-relay.example" || got[2].Scheme != stun.SchemeTypeTURNS ||
		got[3].Host != "relay.example" {
		t.Fatal("missing or reordered TURN transport options")
	}
	for _, uri := range got {
		if uri.Username != "test-user" || uri.Password != "test-secret" {
			t.Fatal("TURN endpoint lost its credentials")
		}
	}
	if parseCallRelayJSON(ctx, http.StatusUnauthorized, response) != nil ||
		parseCallRelayJSON(ctx, http.StatusOK, []byte("not JSON")) != nil ||
		parseCallRelayJSON(ctx, http.StatusOK, make([]byte, maxCallRelayJSON+1)) != nil {
		t.Fatal("accepted an invalid relay response")
	}
}

func TestCallRelayLogsExcludeSensitiveDetails(t *testing.T) {
	home := t.TempDir()
	downloads := filepath.Join(home, "shared", "downloads")
	if err := os.MkdirAll(downloads, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "signalberry-settings.ini"), []byte("[General]\ncollectLogs=true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	d := &serviceDiagnostics{dataDir: filepath.Join(home, "signalberry"), shared: filepath.Dir(downloads)}
	t.Cleanup(d.close)
	ctx := context.WithValue(context.Background(), diagnosticsKey{}, d)
	log := newCallTransportLogger(ctx).NewLogger("ice")
	log.Warnf("failed to allocate on TURN client %s: %v", "192.0.2.31", fmt.Errorf("Allocate error response (error 441: secret credential)"))
	log.Warn("Failed to resolve relay address private.host")
	log.Trace("another secret")
	data, err := os.ReadFile(filepath.Join(downloads, "SignalBerry", serviceLogName))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "event=turn_allocate") || !strings.Contains(text, "stun_code=441") || !strings.Contains(text, "event=resolve") {
		t.Fatalf("diagnostics lost failure information: %s", text)
	}
	for _, sensitive := range []string{"192.0.2.31", "secret", "private.host"} {
		if strings.Contains(text, sensitive) {
			t.Fatal("diagnostics leaked sensitive relay details")
		}
	}
}
