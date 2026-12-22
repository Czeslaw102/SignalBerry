package main

// long long sqlite3_memory_used(void);
// long long sqlite3_memory_highwater(int reset);
import "C"

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/mattn/go-sqlite3"
)

const maxServiceLogSize = 1 << 20
const serviceLogName = "service.log"
const previousServiceLogName = "service.previous.log"
const diagnosticsFolderMode = 0755
const diagnosticsLogMode = 0644
const privateDiagnosticsFolder = "diagnostics"

type diagnosticsKey struct{}
type callLogKey struct{}

type callLogSession struct {
	id      uint64
	started time.Time
}

var callLogCounter atomic.Uint64

func withCallLog(ctx context.Context) context.Context {
	return context.WithValue(ctx, callLogKey{}, callLogSession{callLogCounter.Add(1), time.Now()})
}

type serviceDiagnostics struct {
	mu      sync.Mutex
	dataDir string
	shared  string
	root    *os.Root
	private bool
}

func openDiagnosticsFolder(parent, name string, folderMode, logMode os.FileMode) *os.Root {
	directory, err := os.OpenRoot(parent)
	if err != nil {
		return nil
	}
	defer directory.Close()
	_ = directory.Mkdir(name, folderMode)
	info, err := directory.Lstat(name)
	if err != nil || !info.IsDir() {
		return nil
	}
	if info.Mode().Perm() != folderMode {
		_ = directory.Chmod(name, folderMode)
	}
	root, err := directory.OpenRoot(name)
	if err != nil {
		return nil
	}
	for _, name := range []string{serviceLogName, previousServiceLogName} {
		if info, err := root.Lstat(name); err == nil && info.Mode().IsRegular() &&
			info.Mode().Perm() != logMode {
			_ = root.Chmod(name, logMode)
		}
	}
	return root
}

func diagnose(ctx context.Context, format string, values ...any) {
	d, _ := ctx.Value(diagnosticsKey{}).(*serviceDiagnostics)
	if d != nil {
		if call, ok := ctx.Value(callLogKey{}).(callLogSession); ok {
			values = append([]any{call.id, time.Since(call.started).Milliseconds()}, values...)
			format = "call_trace=%d call_elapsed_ms=%d " + format
		}
		d.write(format, values...)
	}
}

func (d *serviceDiagnostics) close() {
	if d.root != nil {
		_ = d.root.Close()
		d.root = nil
	}
	d.private = false
}

func (d *serviceDiagnostics) write(format string, values ...any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	// Read at write time so a running service follows the switch without a restart.
	if uiSetting(d.dataDir, "collectLogs") != "true" {
		d.close()
		return
	}
	line := time.Now().UTC().Format(time.RFC3339Nano) + " " + fmt.Sprintf(format, values...) + "\n"
	if d.private && d.root != nil {
		if appendDiagnostic(d.root, line, 0600) {
			return
		}
		d.close()
	}
	if d.root == nil {
		d.root = openDiagnosticsFolder(filepath.Join(d.shared, "downloads"), "SignalBerry", diagnosticsFolderMode, diagnosticsLogMode)
	}
	if d.root != nil && appendDiagnostic(d.root, line, diagnosticsLogMode) {
		return
	}
	d.close()
	d.root = openDiagnosticsFolder(d.dataDir, privateDiagnosticsFolder, 0700, 0600)
	if d.root != nil {
		d.private = true
		appendDiagnostic(d.root, line, 0600)
	}
}

func appendDiagnostic(root *os.Root, line string, mode os.FileMode) bool {
	info, err := root.Lstat(serviceLogName)
	setMode := errors.Is(err, os.ErrNotExist)
	if err == nil {
		if !info.Mode().IsRegular() {
			return false
		}
		setMode = info.Mode().Perm() != mode
		if info.Size()+int64(len(line)) > maxServiceLogSize {
			if root.Rename(serviceLogName, previousServiceLogName) != nil {
				return false
			}
			setMode = true
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return false
	}
	file, err := root.OpenFile(serviceLogName, os.O_WRONLY|os.O_CREATE|os.O_APPEND|syscall.O_NONBLOCK, mode)
	if err != nil {
		return false
	}
	defer file.Close()
	if setMode {
		_ = file.Chmod(mode)
	}
	_, err = file.WriteString(line)
	return err == nil
}

func (a *account) diagnoseDatabaseMemory(ctx context.Context, op string, err error) {
	var sqliteErr sqlite3.Error
	if !errors.As(err, &sqliteErr) || sqliteErr.Code != sqlite3.ErrNomem {
		return
	}
	d, _ := ctx.Value(diagnosticsKey{}).(*serviceDiagnostics)
	if d == nil || uiSetting(d.dataDir, "collectLogs") != "true" {
		return
	}
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	main, reads := a.db.Stats(), a.snapshots.Stats()
	diagnose(ctx, "service memory op=%s pid=%d go_heap_kib=%d go_sys_kib=%d sqlite_kib=%d sqlite_peak_kib=%d db_open=%d db_in_use=%d snapshot_open=%d snapshot_in_use=%d",
		op, os.Getpid(), mem.HeapAlloc/1024, mem.Sys/1024, int64(C.sqlite3_memory_used())/1024,
		int64(C.sqlite3_memory_highwater(0))/1024, main.OpenConnections, main.InUse, reads.OpenConnections, reads.InUse)
}

// Underlying error text may contain request URLs, identifiers or filenames.
func diagnosticError(err error) string {
	var db sqlite3.Error
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var system syscall.Errno
	switch {
	case err == nil:
		return "none"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.As(err, &db):
		return fmt.Sprintf("sqlite=%d/%d", db.Code, db.ExtendedCode)
	case errors.As(err, &dns):
		return "dns"
	case errors.As(err, &cert):
		return "certificate"
	case errors.As(err, &system):
		return fmt.Sprintf("errno=%d", system)
	default:
		return fmt.Sprintf("type=%T", err)
	}
}

type syncDiagnostics struct{ ctx context.Context }

func (d syncDiagnostics) Write(data []byte) (int, error) {
	var event struct {
		Message         string `json:"message"`
		Error           string `json:"error"`
		DeviceCount     int    `json:"device_count"`
		DeliveryRecords int    `json:"delivery_records"`
		HasPhone        bool   `json:"has_phone"`
	}
	if json.Unmarshal(data, &event) != nil {
		return len(data), nil
	}
	switch event.Message {
	case "Linked-device sent destination is missing":
		diagnose(d.ctx, "signal sent sync skipped reason=missing_destination delivery_records=%d has_phone=%t", event.DeliveryRecords, event.HasPhone)
		return len(data), nil
	case "Failed to resolve linked-device sent destination":
		diagnose(d.ctx, "signal sent sync destination lookup failed")
		return len(data), nil
	case "Sync WebSocket rejected; trying authenticated sync RPC":
		diagnose(d.ctx, "signal own-device sync websocket=400 rpc_fallback=true devices=%d", event.DeviceCount)
		return len(data), nil
	case "Failed to send sync message to myself":
	default:
		return len(data), nil
	}
	// Keep identifiers and other details from upstream errors out of exported logs.
	var status int
	reason := "other"
	switch {
	case strings.HasPrefix(event.Error, "no sessions found for recipient"):
		reason = "no_sessions"
	case strings.Contains(event.Error, "too many retries"):
		reason = "retry_limit"
	case strings.Contains(event.Error, "deadline exceeded"):
		reason = "timeout"
	case strings.Contains(event.Error, "context canceled"):
		reason = "canceled"
	case strings.Contains(event.Error, "send returned 404"):
		reason = "unregistered"
	default:
		if _, err := fmt.Sscanf(event.Error, "unexpected status code while sending: %d", &status); err == nil && status >= 100 && status <= 599 {
			reason = fmt.Sprintf("http=%d", status)
		}
	}
	diagnose(d.ctx, "signal own-device sync failed reason=%s", reason)
	return len(data), nil
}
