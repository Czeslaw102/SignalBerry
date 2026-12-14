package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestProvisioningNoticeClassifiesFailuresWithoutSecrets(t *testing.T) {
	const secret = "sgnl://linkdevice?uuid=private"
	for _, test := range []struct {
		err error
		qr  bool
		has string
	}{
		{&net.DNSError{Err: "name not found", Name: "chat.signal.org"}, false, "DNS"},
		{&tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}, false, "certyfikatu"},
		{&net.OpError{Op: "dial", Err: syscall.EACCES}, false, "odmówił"},
		{&net.OpError{Op: "dial", Err: syscall.ENETUNREACH}, false, "trasy"},
		{context.DeadlineExceeded, false, "nie odpowiedział"},
		{context.DeadlineExceeded, true, "wygasł"},
		{fmt.Errorf("ws: %s", secret), true, "przerwane"},
		{fmt.Errorf("ws: %s", secret), false, "pobrać adresu"},
	} {
		notice := provisioningNotice(fmt.Errorf("parowanie: %w", test.err), test.qr)
		if !strings.Contains(notice, test.has) || strings.Contains(notice, secret) {
			t.Errorf("want %q for error type %T, got %q", test.has, test.err, notice)
		}
	}
}

func TestBootReportsDatabaseAndLocalSocketFailures(t *testing.T) {
	for _, stage := range []string{"database", "socket"} {
		t.Run(stage, func(t *testing.T) {
			dir := t.TempDir()
			if stage == "database" {
				if err := os.WriteFile(filepath.Join(dir, "signal.db"), []byte("invalid SQLite fixture"), 0600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.MkdirAll(filepath.Join(dir, "ipc", "nonempty"), 0700); err != nil {
				t.Fatal(err)
			}

			if err := run(context.Background(), dir, dir, "test", nil, nil); err == nil {
				t.Fatal("startup succeeded with an invalid fixture")
			}
			got, err := os.ReadFile(filepath.Join(dir, "startup-error"))
			if err != nil || string(got) != stage {
				t.Fatalf("startup marker = %q, %v; want %q", got, err, stage)
			}
		})
	}
}
