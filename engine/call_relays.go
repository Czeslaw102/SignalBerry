package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"slices"
	"time"

	"github.com/pion/stun/v4"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/rpc/calling"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/web"
	grpcstatus "google.golang.org/grpc/status"
)

const (
	callRelayPath    = "/v2/calling/relays"
	maxCallRelayJSON = 32 << 10
)

type callRelay struct {
	Username string   `json:"username"`
	Password string   `json:"password"`
	URLs     []string `json:"urls"`
	IPURLs   []string `json:"urlsWithIps"`
	Hostname string   `json:"hostname"`
}

func callTestRelays(ctx context.Context, cli *signalmeow.Client) []*stun.URI {
	if cli.AuthedWS != nil {
		started := time.Now()
		request, cancel := context.WithTimeout(ctx, 5*time.Second)
		response, err := cli.AuthedWS.SendRequest(request, http.MethodGet, callRelayPath, nil, nil)
		cancel()
		diagnose(ctx, "call test relay request transport=websocket status=%d bytes=%d elapsed_ms=%d error=%s",
			response.GetStatus(), len(response.GetBody()), time.Since(started).Milliseconds(), diagnosticError(err))
		if err == nil {
			if servers := parseCallRelayJSON(ctx, int(response.GetStatus()), response.GetBody()); len(servers) != 0 {
				return servers
			}
			if callRelayRequestRejected(int(response.GetStatus())) {
				return nil
			}
		}
	}
	if ctx.Err() == nil {
		servers, code := callTestRelaysHTTPS(ctx, cli)
		if len(servers) != 0 || callRelayRequestRejected(code) {
			return servers
		}
	}
	if cli.GRPC == nil || ctx.Err() != nil {
		return nil
	}
	started := time.Now()
	request, cancel := context.WithTimeout(ctx, 5*time.Second)
	response, err := cli.GRPC.Calling.GetCallingRelays(request, &calling.GetCallingRelaysRequest{})
	cancel()
	diagnose(ctx, "call test relay request transport=grpc code=%s groups=%d elapsed_ms=%d error=%s",
		grpcstatus.Code(err), len(response.GetRelays()), time.Since(started).Milliseconds(), diagnosticError(err))
	if err != nil {
		return nil
	}
	var relays []callRelay
	for _, relay := range response.GetRelays() {
		relays = append(relays, callRelay{
			Username: relay.GetUsername(), Password: relay.GetPassword(), URLs: relay.GetHostnameUrls().GetUrls(),
			IPURLs: relay.GetIpUrls().GetUrls(), Hostname: relay.GetIpUrls().GetHostname(),
		})
	}
	return callRelayEndpoints(ctx, relays)
}

func callTestRelaysHTTPS(ctx context.Context, cli *signalmeow.Client) ([]*stun.URI, int) {
	started := time.Now()
	request, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	username, password := cli.Store.BasicAuthCreds()
	response, err := web.SendHTTPRequest(request, web.APIHostname, http.MethodGet, callRelayPath, &web.HTTPReqOpt{
		Username: &username, Password: &password, Headers: map[string]string{"Accept": "application/json"},
	})
	if err != nil {
		diagnose(ctx, "call test relay request transport=https elapsed_ms=%d error=%s",
			time.Since(started).Milliseconds(), diagnosticError(err))
		return nil, 0
	}
	defer response.Body.Close()
	var data []byte
	if response.StatusCode == http.StatusOK {
		data, err = io.ReadAll(io.LimitReader(response.Body, maxCallRelayJSON+1))
	}
	diagnose(ctx, "call test relay request transport=https status=%d bytes=%d elapsed_ms=%d error=%s",
		response.StatusCode, len(data), time.Since(started).Milliseconds(), diagnosticError(err))
	if err != nil {
		return nil, response.StatusCode
	}
	return parseCallRelayJSON(ctx, response.StatusCode, data), response.StatusCode
}

func callRelayRequestRejected(code int) bool {
	return code == http.StatusUnauthorized || code == http.StatusForbidden || code == http.StatusTooManyRequests
}

func parseCallRelayJSON(ctx context.Context, code int, data []byte) []*stun.URI {
	if code != http.StatusOK {
		return nil
	}
	if len(data) > maxCallRelayJSON {
		diagnose(ctx, "call test relay response too large")
		return nil
	}
	var response struct {
		Relays []callRelay `json:"relays"`
	}
	if err := json.Unmarshal(data, &response); err != nil {
		diagnose(ctx, "call test relay response invalid JSON error=%s", diagnosticError(err))
		return nil
	}
	return callRelayEndpoints(ctx, response.Relays)
}

// Signal supplies both numeric endpoints and hostname-based fallbacks. The
// BB10 call configuration uses IPv4. Use the advertised DNS name for TLS
// entries with numeric addresses so Pion can validate the server certificate.
func callRelayEndpoints(ctx context.Context, relays []callRelay) []*stun.URI {
	var endpoints []*stun.URI
	var udp, tcp, tls, ipv6, rejected int
	seen := make(map[stun.URI]bool)
	for _, relay := range relays {
		for _, raw := range slices.Concat(relay.IPURLs, relay.URLs) {
			uri, err := stun.ParseURI(raw)
			if err != nil || (uri.Scheme != stun.SchemeTypeTURN && uri.Scheme != stun.SchemeTypeTURNS) ||
				relay.Username == "" || relay.Password == "" {
				rejected++
				continue
			}
			if ip := net.ParseIP(uri.Host); ip != nil {
				if uri.Scheme == stun.SchemeTypeTURNS && relay.Hostname != "" {
					uri.Host = relay.Hostname
				} else if ip.To4() == nil {
					ipv6++
					continue
				}
			}
			uri.Username, uri.Password = relay.Username, relay.Password
			if seen[*uri] {
				continue
			}
			seen[*uri] = true
			endpoints = append(endpoints, uri)
			switch {
			case uri.Scheme == stun.SchemeTypeTURNS:
				tls++
			case uri.Proto == stun.ProtoTypeTCP:
				tcp++
			default:
				udp++
			}
		}
	}
	diagnose(ctx, "call test relay endpoints groups=%d udp=%d tcp=%d tls=%d skipped_ipv6=%d rejected=%d", len(relays), udp, tcp, tls, ipv6, rejected)
	return endpoints
}
