package main

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// The system ringtone and silent-mode check follow HyperBerry's calls_ring.go.
func callPPSValue(path, key string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if ok && name == key {
			_, value, _ := strings.Cut(rest, ":")
			return value
		}
	}
	return ""
}

func runCallVibration(ctx context.Context, program string) {
	if runtime.GOOS != "qnx" || ctx.Err() != nil {
		return
	}
	cmd := exec.CommandContext(ctx, program, "--vibrate")
	input, err := cmd.StdinPipe()
	if err != nil {
		diagnose(ctx, "call vibration input error=%s", diagnosticError(err))
		return
	}
	defer input.Close()
	// EOF lets the native process stop an in-progress pulse before exiting.
	cmd.Cancel = input.Close
	cmd.WaitDelay = time.Second
	output, err := cmd.Output()
	diagnose(ctx, "call vibration settings=%s error=%s", strings.Join(strings.Fields(string(output)), " "), diagnosticError(err))
}

func startCallTone(ctx context.Context, program string, incoming bool) func() {
	if runtime.GOOS != "qnx" {
		return func() {}
	}
	args := []string{"ringback"}
	if incoming {
		if callPPSValue("/pps/services/notify/settings/global", "modeid") != "phoneonly" &&
			callPPSValue("/pps/services/notify/status", "sound") == "off" {
			return func() {}
		}
		tone := callPPSValue("/pps/services/notify/settings/cat.phone", "tone")
		args = []string{"ringtone", strings.TrimPrefix(tone, "file://")}
	}
	work, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(work, program, args...)
	stdin, err := cmd.StdinPipe()
	if err == nil {
		cmd.Cancel = stdin.Close
		cmd.WaitDelay = time.Second
		err = cmd.Start()
	}
	if err != nil {
		if stdin != nil {
			stdin.Close()
		}
		cancel()
		diagnose(ctx, "call tone could not start error=%s", diagnosticError(err))
		return func() {}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		err := cmd.Wait()
		diagnose(ctx, "call tone stopped inbound=%t status=%s error=%s", incoming, cmd.ProcessState.String(), diagnosticError(err))
	}()
	return func() {
		stdin.Close()
		timer := time.NewTimer(750 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-done:
		case <-timer.C:
		}
		cancel()
	}
}
