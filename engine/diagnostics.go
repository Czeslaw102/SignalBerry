package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mattn/go-sqlite3"
)

const maxServiceLogSize = 256 << 10
const serviceLogName = "service.log"
const previousServiceLogName = "service.previous.log"
const diagnosticsFolderMode = 0755
const diagnosticsLogMode = 0644

type diagnosticsKey struct{}

type serviceDiagnostics struct {
	mu      sync.Mutex
	dataDir string
	shared  string
	root    *os.Root
}

func openDiagnosticsFolder(shared string) *os.Root {
	downloads, err := os.OpenRoot(filepath.Join(shared, "downloads"))
	if err != nil {
		return nil
	}
	defer downloads.Close()
	_ = downloads.Mkdir("SignalBerry", diagnosticsFolderMode)
	info, err := downloads.Lstat("SignalBerry")
	if err != nil || !info.IsDir() {
		return nil
	}
	if info.Mode().Perm() != diagnosticsFolderMode {
		_ = downloads.Chmod("SignalBerry", diagnosticsFolderMode)
	}
	root, err := downloads.OpenRoot("SignalBerry")
	if err != nil {
		return nil
	}
	for _, name := range []string{serviceLogName, previousServiceLogName} {
		if info, err := root.Lstat(name); err == nil && info.Mode().IsRegular() &&
			info.Mode().Perm() != diagnosticsLogMode {
			_ = root.Chmod(name, diagnosticsLogMode)
		}
	}
	return root
}

func diagnose(ctx context.Context, format string, values ...any) {
	d, _ := ctx.Value(diagnosticsKey{}).(*serviceDiagnostics)
	if d != nil {
		d.write(format, values...)
	}
}

func (d *serviceDiagnostics) close() {
	if d.root != nil {
		_ = d.root.Close()
		d.root = nil
	}
}

func (d *serviceDiagnostics) write(format string, values ...any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	// Read at write time so a running service follows the switch without a restart.
	if uiSetting(d.dataDir, "collectLogs") != "true" {
		d.close()
		return
	}
	if d.root == nil {
		d.root = openDiagnosticsFolder(d.shared)
		if d.root == nil {
			return
		}
	}
	line := time.Now().UTC().Format(time.RFC3339Nano) + " " + fmt.Sprintf(format, values...) + "\n"
	info, err := d.root.Lstat(serviceLogName)
	setMode := errors.Is(err, os.ErrNotExist)
	if err == nil {
		if !info.Mode().IsRegular() {
			return
		}
		setMode = info.Mode().Perm() != diagnosticsLogMode
		if info.Size()+int64(len(line)) > maxServiceLogSize {
			if d.root.Rename(serviceLogName, previousServiceLogName) != nil {
				return
			}
			setMode = true
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return
	}
	file, err := d.root.OpenFile(serviceLogName, os.O_WRONLY|os.O_CREATE|os.O_APPEND|syscall.O_NONBLOCK, diagnosticsLogMode)
	if err == nil {
		if setMode {
			_ = file.Chmod(diagnosticsLogMode)
		}
		_, _ = file.WriteString(line)
		_ = file.Close()
	}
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

type sendDiagnostics struct{ ctx context.Context }

func (d sendDiagnostics) Write(data []byte) (int, error) {
	var event struct {
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(data, &event) != nil || event.Message != "Failed to send sync message to myself" {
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
