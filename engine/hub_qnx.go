//go:build qnx

package main

import (
	"context"
	"fmt"
	"log"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type hubClient struct {
	program, assets string
}

func newHubClient(dir string) *hubClient {
	sandbox := filepath.Dir(filepath.Dir(dir))
	return &hubClient{program: nativeProgram(dir, "signalberry-hub"),
		assets: "/apps/" + filepath.Base(sandbox) + "/public/"}
}

func (hub *hubClient) send(ctx context.Context, mode string, n notification, alert bool) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, hub.program, mode, hub.assets,
		strconv.FormatUint(n.sent, 10), strconv.Itoa(n.unread), strconv.FormatBool(alert))
	command.WaitDelay = 250 * time.Millisecond
	// The preview stays out of process arguments and diagnostic output.
	peer := strings.Replace(n.peer, "PNI:", "pni_", 1)
	if mode == "register" {
		peer = "test"
	}
	source := "signalberry_chat_" + n.owner + "_" + peer
	command.Stdin = strings.NewReader(source + "\n" + n.title + "\n" + n.body + "\n")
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
