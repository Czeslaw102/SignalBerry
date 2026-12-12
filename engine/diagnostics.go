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
const privateDiagnosticsFolder = "diagnostics"

type diagnosticsKey struct{}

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
