//go:build qnx

package main

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type hubClient struct {
	program, assets, preview, dir string
	messageWakeActive             atomic.Bool
}

func newHubClient(dir string) *hubClient {
	sandbox := filepath.Dir(filepath.Dir(dir))
	return &hubClient{program: nativeProgram(dir, "signalberry-hub"),
		assets:  "/apps/" + filepath.Base(sandbox) + "/public/",
		preview: nativeProgram(dir, "signalberry-call-preview"), dir: dir}
}

func (hub *hubClient) showCallPreview(ctx context.Context, n notification, retry chan<- struct{}) {
	cmd := exec.CommandContext(ctx, hub.preview, hub.assets)
	input, err := cmd.StdinPipe()
	if err != nil {
		diagnose(ctx, "call preview input error=%s", diagnosticError(err))
		return
	}
	defer input.Close()
	// EOF tells the helper to stop renewing and clear the current notification.
	cmd.Cancel = input.Close
	cmd.WaitDelay = time.Second
	output, err := cmd.StdoutPipe()
	if err != nil {
		diagnose(ctx, "call preview output error=%s", diagnosticError(err))
		return
	}
	if err = cmd.Start(); err != nil {
		diagnose(ctx, "call preview start error=%s", diagnosticError(err))
		return
	}
	_, writeErr := input.Write([]byte(notificationPayload(n)))
	if writeErr != nil {
		_ = input.Close()
	}
	lines := bufio.NewScanner(output)
	for lines.Scan() {
		result := lines.Text()
		diagnose(ctx, "call preview %s", result)
		if result == "retry-wake" {
			select {
			case retry <- struct{}{}:
			default:
			}
		}
	}
	err = cmd.Wait()
	if writeErr != nil || lines.Err() != nil || (err != nil && ctx.Err() == nil) {
		diagnose(ctx, "call preview stopped write_error=%s read_error=%s exit_error=%s",
			diagnosticError(writeErr), diagnosticError(lines.Err()), diagnosticError(err))
	}
}

func notificationPayload(n notification) string {
	uri := "signalberry://chat/" + n.owner + "/" + n.peer
	if n.callID != "" {
		uri += "?call=" + n.callID
	}
	return n.title + "\n" + n.body + "\n" + uri + "\n"
}

func (hub *hubClient) checkMessageWake(ctx context.Context, n notification) {
	// A burst of incoming messages needs at most one native wake attempt.
	if !hub.messageWakeActive.CompareAndSwap(false, true) {
		return
	}
	defer hub.messageWakeActive.Store(false)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, hub.preview, "--message-wake", hub.assets)
	cmd.Stdin = strings.NewReader(notificationPayload(n))
	cmd.WaitDelay = 250 * time.Millisecond
	output, err := cmd.Output()
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		if line != "" {
			diagnose(ctx, "message preview %s", line)
		}
	}
	if err != nil {
		diagnose(ctx, "message preview failed error=%s", diagnosticError(err))
	}
}

func (hub *hubClient) send(ctx context.Context, mode string, n notification, alert bool) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	lang := hubLanguage(hub.dir)
	command := exec.CommandContext(ctx, hub.program, mode, hub.assets,
		strconv.FormatUint(n.sent, 10), strconv.Itoa(n.unread), strconv.FormatBool(alert),
		lang.text("Oznacz jako przeczytane"), lang.text("Oznacz jako nieprzeczytane"))
	command.WaitDelay = 250 * time.Millisecond
	// The preview stays out of process arguments and diagnostic output.
	if mode == "register" {
		n.peer = "test"
	}
	command.Stdin = strings.NewReader(hubNotificationSource(n) + "\n" + n.title + "\n" + n.body + "\n")
	output, err := command.Output()
	status := strings.TrimSpace(string(output))
	if err == nil {
		if status != "" {
			diagnose(ctx, "hub operation=%s stage=%s", mode, status)
		}
		return nil
	}
	diagnose(ctx, "hub request failed operation=%s stage=%s error=%s", mode, status, diagnosticError(err))
	log.Printf("BlackBerry Hub: %s: %v %s", mode, err, status)
	return fmt.Errorf("BlackBerry Hub: %w", err)
}
