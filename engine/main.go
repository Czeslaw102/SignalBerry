package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"sync"
	"syscall"
	"time"
)

type command struct {
	Incremental      bool
	Epoch            string
	Cursor           int64
	affectedIDs      *[]int64
	Op               string
	Owner            string
	Peer             string
	Text             string
	Path             string
	ExportName       string
	Password         string
	Full             bool
	Before           int64
	Floor            int64
	Around           int64
	Message          int64
	Through          int64
	QueuedAt         int64
	Token            string
	Visible          bool
	HubCard          bool
	Cover            bool
	CallsVisible     bool
	Read             []uint64
	Attachment       int64
	Key              string
	Value            int
	Automatic        bool
	Remove           bool
	Destination      string
	Members          []string
	Description      string
	Options          []string
	Votes            []uint32
	Multiple         bool
	Poster           string
	Voice            bool
	VideoCompression string
	VideoQuality     string
	Language         language
	ReportProgress   bool
	CallSignal       []byte
	After            uint64
	progress         func(uploadProgress)
}

func (r command) sendTime(now time.Time) uint64 {
	at := now.UnixMilli()
	if r.QueuedAt > 0 && r.QueuedAt <= at && r.QueuedAt >= now.Add(-time.Minute).UnixMilli() {
		at = r.QueuedAt
	}
	return uint64(at)
}

type reply struct {
	Data     any             `json:"data,omitempty"`
	Error    string          `json:"error,omitempty"`
	Progress *uploadProgress `json:"progress,omitempty"`
}

type uploadProgress struct {
	Stage string `json:"stage"`
	Sent  int64  `json:"sent"`
	Total int64  `json:"total"`
}

func (r command) cancellableVideo() bool {
	return r.Op == "send" && r.Path != "" && (r.VideoCompression == "compress" || r.VideoCompression == "original")
}

func waitForRequestCancel(conn net.Conn, cancel context.CancelFunc) {
	// A request decoder may finish before the newline after the JSON arrives.
	var message [1]byte
	for {
		if _, err := conn.Read(message[:]); err != nil || message[0] == '!' {
			cancel()
			return
		}
	}
}

// Headless and UI-launched processes can report different executable paths on BB10.
func nativeProgram(dir, name string) string {
	if exe, err := os.Executable(); err == nil && filepath.IsAbs(exe) {
		program := filepath.Join(filepath.Dir(exe), name)
		if st, err := os.Stat(program); err == nil && st.Mode().IsRegular() {
			return program
		}
	}
	return filepath.Join(filepath.Dir(filepath.Dir(dir)), "app", "native", name)
}

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		log.Fatal(err)
	}
	dir := flag.String("data", filepath.Join(home, "signalberry"), "private session directory")
	shared := flag.String("shared", filepath.Join(home, "../shared"), "directory for selected media files")
	child := flag.Bool("foreground", false, "run as a child of the SignalBerry interface")
	callPeer := flag.String("call-probe-peer", "", "enable experimental call signalling with this Signal ACI")
	flag.Parse()
	probe, err := configureCallProbe(*callPeer)
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var invocations chan hubInvocation
	if !*child {
		invocations = make(chan hubInvocation, 32)
		startNavigator(ctx, stop, invocations)
	}
	debug.SetMemoryLimit(20 << 20)
	mode := "headless"
	if *child {
		mode = "ui-child"
	}
	if err = run(ctx, *dir, *shared, mode, invocations, probe); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, dir, shared, mode string, invocations <-chan hubInvocation, probe *callProbe) (err error) {
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err = os.Chmod(dir, 0700); err != nil {
		return err
	}
	// Keep the descriptor open. Advisory record locks are released by the kernel on exit.
	lock, err := os.OpenFile(filepath.Join(dir, "engine.lock"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.FcntlFlock(lock.Fd(), syscall.F_SETLK, &syscall.Flock_t{Type: syscall.F_WRLCK}); err != nil {
		return fmt.Errorf("engine lock: %w", err)
	}
	removeBackupWork(dir)
	diagnostics := &serviceDiagnostics{dataDir: dir, shared: shared}
	defer diagnostics.close()
	ctx = context.WithValue(ctx, diagnosticsKey{}, diagnostics)
	diagnose(ctx, "service start pid=%d mode=%s", os.Getpid(), mode)
	startupError := filepath.Join(dir, "startup-error")
	_ = os.Remove(startupError)
	starting := "database"
	defer func() {
		if err != nil && starting != "" {
			_ = os.WriteFile(startupError, []byte(starting), 0600)
			diagnose(ctx, "service startup failed stage=%s error=%s", starting, diagnosticError(err))
		}
	}()
	a, err := openAccountWithCallProbe(ctx, dir, shared, probe)
	if err != nil {
		return err
	}
	if invocations != nil {
		a.wg.Go(func() { a.runHubActions(invocations) })
	}
	diagnose(ctx, "service database ready")
	defer func() {
		a.close()
		if err == nil && ctx.Err() != nil {
			diagnose(ctx, "service stopped")
		}
	}()
	starting = "socket"
	// Keep the filename short for sockaddr_un.sun_path on BB10.
	path := filepath.Join(dir, "ipc")
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	starting = ""
	diagnose(ctx, "service local socket ready")
	defer ln.Close()
	go func() { <-ctx.Done(); ln.Close() }()
	if err = serve(ctx, ln, a); err != nil {
		diagnose(ctx, "service local socket failed error=%s", diagnosticError(err))
		return err
	}
	diagnose(ctx, "service shutdown requested")
	return nil
}

func serve(ctx context.Context, ln net.Listener, a *account) error {
	var handlers sync.WaitGroup
	defer handlers.Wait()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		handlers.Add(1)
		go func() {
			defer handlers.Done()
			defer conn.Close()
			stopClose := context.AfterFunc(ctx, func() { conn.Close() })
			defer stopClose()
			conn.SetDeadline(time.Now().Add(4 * time.Minute))
			var req command
			var res reply
			writer := json.NewEncoder(conn)
			var writeMu sync.Mutex
			finished := false
			if err := json.NewDecoder(io.LimitReader(conn, 128<<10)).Decode(&req); err != nil {
				res.Error = req.Language.text("Nieprawidłowe polecenie.")
			} else {
				timeout := 3 * time.Minute
				if (req.Op == "send" && req.Path != "") || req.Op == "forward" ||
					req.Op == "download" || (req.Op == "video" && !req.Automatic) {
					timeout = 15 * time.Minute
					conn.SetWriteDeadline(time.Now().Add(timeout + 10*time.Second))
				}
				var requestCtx context.Context
				var cancel context.CancelFunc
				backup := backupOperation(req.Op)
				openRequest := req.Op == "watchTimeline" || req.Op == "startCallTest" || req.Op == "voice" || (req.Op == "send" && req.Voice) || backup
				if openRequest {
					// Calls and voice conversions can run while the UI socket is open.
					conn.SetDeadline(time.Time{})
					requestCtx, cancel = context.WithCancel(ctx)
				} else {
					requestCtx, cancel = context.WithTimeout(ctx, timeout)
				}
				ctx := requestCtx
				defer cancel()
				readRequest := req.Op == "status" || req.Op == "openHubChat" || req.Op == "contacts" || req.Op == "history"
				if req.cancellableVideo() || openRequest || readRequest {
					conn.SetReadDeadline(time.Time{})
					go waitForRequestCancel(conn, cancel)
				}
				if req.Op == "watchTimeline" {
					a.watchTimeline(ctx, conn, writer, req)
					return
				}
				if (req.Op == "send" && req.Path != "" && req.ReportProgress && !req.Voice) || backup {
					deadline := time.Now().Add(timeout + 10*time.Second)
					if openRequest {
						deadline = time.Time{}
					}
					progressTimeout := time.Second
					if backup {
						progressTimeout = 5 * time.Second
					}
					req.progress = func(update uploadProgress) {
						writeMu.Lock()
						defer writeMu.Unlock()
						if !finished {
							conn.SetWriteDeadline(time.Now().Add(progressTimeout))
							err := writer.Encode(reply{Progress: &update})
							finished = err != nil
							conn.SetWriteDeadline(deadline)
							if err != nil && backup {
								diagnose(ctx, "backup progress disconnected stage=%s error=%s", update.Stage, diagnosticError(err))
								cancel()
							}
						}
					}
				}
				data, err := a.handle(ctx, req)
				if err != nil {
					a.diagnoseDatabaseMemory(ctx, req.Op, err)
					if req.cancellableVideo() && ctx.Err() == context.Canceled {
						err = errors.New("Anulowano wysyłanie filmu.")
						res.Data = map[string]bool{"cancelled": true}
					}
					if (req.Op == "photo" || req.Op == "video") && errors.Is(err, errAttachmentUnavailable) {
						res.Data = map[string]bool{"unavailable": true}
					}
					switch req.Op {
					case "link", "contacts", "history", "messageInfo", "send", "photo", "avatar", "download", "edit", "deleteLocal", "deleteAll", "read", "sync":
						diagnose(ctx, "local request failed op=%s error=%s", req.Op, diagnosticError(err))
					}
					res.Error = req.Language.text(err.Error())
				} else {
					res.Data = data
				}
			}
			writeMu.Lock()
			if !finished {
				finished = true
				if err := writer.Encode(res); err != nil && backupOperation(req.Op) {
					diagnose(ctx, "backup result disconnected error=%s", diagnosticError(err))
				}
			}
			writeMu.Unlock()
		}()
	}
}
