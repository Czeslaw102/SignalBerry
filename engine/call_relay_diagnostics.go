package main

import (
	"context"
	"io"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/pion/logging"
)

type callTransportLogger struct {
	ctx   context.Context
	count atomic.Uint32
}

func newCallTransportLogger(ctx context.Context) *callTransportLogger {
	return &callTransportLogger{ctx: ctx}
}

func (factory *callTransportLogger) NewLogger(scope string) logging.LeveledLogger {
	return &callTransportLog{
		LeveledLogger: logging.NewDefaultLeveledLoggerForScope(scope, logging.LogLevelDisabled, io.Discard),
		factory:       factory, scope: scope,
	}
}

type callTransportLog struct {
	logging.LeveledLogger
	factory *callTransportLogger
	scope   string
}

func (l *callTransportLog) Warn(msg string)                   { l.report("warn", msg, nil) }
func (l *callTransportLog) Error(msg string)                  { l.report("error", msg, nil) }
func (l *callTransportLog) Warnf(format string, args ...any)  { l.report("warn", format, args) }
func (l *callTransportLog) Errorf(format string, args ...any) { l.report("error", format, args) }

func (l *callTransportLog) report(level, message string, args []any) {
	if l.factory.count.Add(1) > 48 {
		return
	}
	cause := "none"
	var code int
	for _, arg := range args {
		if err, ok := arg.(error); ok {
			cause = diagnosticError(err)
			if turnCode := callRelayErrorCode(err.Error()); turnCode != 0 {
				code = turnCode
			}
		}
	}
	if code == 0 {
		code = callRelayErrorCode(message)
	}
	diagnose(l.factory.ctx, "call test transport scope=%s level=%s event=%s cause=%s stun_code=%d",
		l.scope, level, callTransportEvent(message), cause, code)
}

// Log fixed event names only. Pion can include credentials, IP addresses and
// entire candidate descriptions in its messages and formatting arguments.
func callTransportEvent(message string) string {
	message = strings.ToLower(message)
	switch {
	case strings.Contains(message, "fail") && strings.Contains(message, "allocate"):
		return "turn_allocate"
	case strings.Contains(message, "resolve"):
		return "resolve"
	case strings.Contains(message, "handshake"), strings.Contains(message, "dtls client"):
		return "secure_handshake"
	case strings.Contains(message, "connect to relay"), strings.Contains(message, "dial"):
		return "connect"
	case strings.Contains(message, "listen"):
		return "listen"
	case strings.Contains(message, "turn client"):
		return "turn_client"
	case strings.Contains(message, "candidate"):
		return "candidate"
	case strings.Contains(message, "stun"):
		return "stun"
	default:
		return "other"
	}
}

func callRelayErrorCode(message string) int {
	const marker = "error response (error "
	_, suffix, ok := strings.Cut(message, marker)
	if !ok || len(suffix) < 4 || suffix[3] != ':' {
		return 0
	}
	code, err := strconv.Atoi(suffix[:3])
	if err != nil || code < 300 || code > 699 {
		return 0
	}
	return code
}
