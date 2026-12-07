package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPreferencesPersistBeforeLinking(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	open := func() *account {
		t.Helper()
		a, err := openAccount(ctx, dir, dir)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := open()
	defer func() { a.close() }()
	for key, value := range map[string]int{"preview": 0, "alerts": 0, "autoPhoto": 0, "photoOnMobile": 0, "cacheMiB": 128} {
		if _, err := a.handle(ctx, command{Op: "preference", Key: key, Value: value}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.handle(ctx, command{Op: "preference", Key: "cacheMiB", Value: 1}); err == nil {
		t.Fatal("invalid cache limit was accepted")
	}
	a.close()
	a = open()
	got, err := a.handle(ctx, command{Op: "status"})
	if err != nil {
		t.Fatal(err)
	}
	p := got.(status).Preferences
	if p != (preferences{CacheMiB: 128}) {
		t.Fatalf("loaded preferences = %+v", p)
	}
	n := p.notification(notification{title: "Nadawca", body: "prywatna treść"}, polish)
	if n.title != "Nadawca" || n.body != "Nowa wiadomość" {
		t.Fatalf("notification has incorrect redaction: %+v", n)
	}
}

func TestPhotoCacheTrimsOldestAndPreservesInProgressDownload(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"old", "new", ".download-busy"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("photo"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "old"), old, old); err != nil {
		t.Fatal(err)
	}
	size, err := managePhotos(dir, "", 5)
	if err != nil || size != 5 {
		t.Fatalf("trimmed cache = %d, %v", size, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "old")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("oldest photo remains in cache: %v", err)
	}
	size, err = managePhotos(dir, "", 0)
	if err != nil || size != 0 {
		t.Fatalf("cleared cache = %d, %v", size, err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".download-busy")); err != nil {
		t.Fatalf("partial download was removed: %v", err)
	}
}
