package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"go.mau.fi/mautrix-signal/pkg/signalmeow"
)

func TestBackupAndRestoreOverLocalSocket(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	shared := t.TempDir()
	origin := backupAccount(t, shared)
	backupExec(t, origin.db, "INSERT INTO message VALUES(1,?,?,?,30,'test over IPC',31,32)",
		backupTestOwner, backupTestPeer, backupTestOwner)

	server := func(a *account) string {
		t.Helper()
		a.mu.Lock()
		a.client = &signalmeow.Client{}
		a.state = status{Owner: backupTestOwner, State: "offline"}
		a.mu.Unlock()
		path := filepath.Join(a.dir, "ipc")
		l, err := net.Listen("unix", path)
		if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
			t.Skipf("local sockets unavailable: %v", err)
		}
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- serve(ctx, l, a) }()
		t.Cleanup(func() {
			cancel()
			_ = l.Close()
			if err := <-done; err != nil {
				t.Error(err)
			}
		})
		return path
	}

	request := func(socket string, req command) (backupResult, []string, string) {
		t.Helper()
		conn, err := net.Dial("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if err = conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
			t.Fatal(err)
		}
		if err = json.NewEncoder(conn).Encode(req); err != nil {
			t.Fatal(err)
		}
		decoder := json.NewDecoder(conn)
		var stages []string
		for {
			var msg struct {
				Data     backupResult
				Error    string
				Progress *uploadProgress
			}
			if err = decoder.Decode(&msg); err != nil {
				t.Fatalf("reading %s result after %v: %v", req.Op, stages, err)
			}
			if msg.Progress != nil {
				stages = append(stages, msg.Progress.Stage)
				continue
			}
			return msg.Data, stages, msg.Error
		}
	}

	create := command{Op: "createBackup", Owner: backupTestOwner, Password: "a test-only password",
		Path: filepath.Join(shared, "backup IPC.sbbackup"), Language: polish}
	socket := server(origin)
	invalid := create
	invalid.Path = filepath.Join(shared, "missing", "backup.sbbackup")
	if _, _, msg := request(socket, invalid); msg != errBackupFile.Error() {
		t.Fatalf("invalid destination returned %q", msg)
	}
	result, stages, msg := request(socket, create)
	if msg != "" || result.Messages != 1 || len(stages) != 2 || stages[0] != "backupHistory" || stages[1] != "backupEncrypt" {
		t.Fatalf("backup result %+v, stages %v, error %q", result, stages, msg)
	}
	f, err := os.Open(create.Path)
	if err != nil {
		t.Fatal(err)
	}
	var header [len(backupMagic)]byte
	_, err = io.ReadFull(f, header[:])
	f.Close()
	if err != nil || string(header[:]) != backupMagic {
		t.Fatalf("saved backup header %q, %v", header, err)
	}

	destination := backupAccount(t, shared)
	create.Op = "restoreBackup"
	result, stages, msg = request(server(destination), create)
	if msg != "" || result.Messages != 1 || len(stages) != 2 || stages[0] != "backupVerify" || stages[1] != "backupRestore" {
		t.Fatalf("restore result %+v, stages %v, error %q", result, stages, msg)
	}
	var body string
	if err = destination.db.QueryRow("SELECT body FROM message").Scan(&body); err != nil || body != "test over IPC" {
		t.Fatalf("restored message %q, %v", body, err)
	}
}

func TestBackupReaderAcceptsVersionOne(t *testing.T) {
	const password = "a test-only password"
	salt := bytes.Repeat([]byte{16}, 16)
	cipher, err := newBackupCipher(backupMagicV1, password, salt)
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	archive.WriteString(backupMagicV1)
	archive.Write(salt)
	oldWriter := &backupChunkWriter{backupCipher: cipher, dst: &archive}
	if err = oldWriter.chunk([]byte("legacy archive")); err != nil {
		t.Fatal(err)
	}
	if err = oldWriter.chunk(nil); err != nil {
		t.Fatal(err)
	}
	input, err := newBackupReader(&archive, password)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := io.ReadAll(input)
	if err != nil || string(plain) != "legacy archive" {
		t.Fatalf("version one: %q, %v", plain, err)
	}
}
