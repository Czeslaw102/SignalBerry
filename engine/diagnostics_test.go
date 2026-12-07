package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiagnosticsFollowPersistedToggle(t *testing.T) {
	home := t.TempDir()
	shared := filepath.Join(home, "shared")
	downloads := filepath.Join(shared, "downloads")
	if err := os.MkdirAll(downloads, 0700); err != nil {
		t.Fatal(err)
	}
	diagnostics := &serviceDiagnostics{dataDir: filepath.Join(home, "signalberry"), shared: shared}
	t.Cleanup(diagnostics.close)
	ctx := context.WithValue(context.Background(), diagnosticsKey{}, diagnostics)
	log := filepath.Join(downloads, "SignalBerry", serviceLogName)
	settings := filepath.Join(home, "signalberry-settings.ini")
	setLogs := func(contents string) {
		t.Helper()
		if err := os.WriteFile(settings, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	readLog := func() string {
		t.Helper()
		data, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	diagnose(ctx, "default")
	setLogs("[General]\nlanguage=pl\n[Other]\ncollectLogs=true\n")
	diagnose(ctx, "unrelated section")
	if _, err := os.Stat(filepath.Dir(log)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("disabled logging created its output directory: %v", err)
	}
	if hubLanguage(diagnostics.dataDir) != polish {
		t.Fatal("the existing language setting was lost")
	}

	setLogs("[General]\ncollectLogs=true\n")
	diagnose(ctx, "first event")
	before := readLog()
	if !strings.HasSuffix(before, " first event\n") {
		t.Fatalf("enabled logging did not write the event: %q", before)
	}
	setLogs("[General]\ncollectLogs=false\n")
	diagnose(ctx, "disabled event")
	if after := readLog(); after != before {
		t.Fatalf("disabled logging changed existing data: %q", after)
	}

	setLogs("[General]\ncollectLogs=true\n")
	diagnose(ctx, "second event")
	if after := readLog(); !strings.HasPrefix(after, before) || !strings.HasSuffix(after, " second event\n") {
		t.Fatalf("re-enabled logging failed to append: %q", after)
	}
}
