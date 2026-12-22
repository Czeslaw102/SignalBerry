package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCallAudioCancellationLetsNativeHelperCleanUp(t *testing.T) {
	program := filepath.Join(t.TempDir(), "audio-helper")
	// The helper keeps stdout open until it received EOF and finished cleanup.
	script := "#!/bin/sh\ncat >/dev/null\nprintf released > \"$0.released\"\n"
	if err := os.WriteFile(program, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	audio, err := openCallAudio(ctx, program, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	audio.close()
	content, err := os.ReadFile(program + ".released")
	if err != nil || string(content) != "released" {
		t.Fatalf("helper did not finish its EOF cleanup: %v", err)
	}
}

func TestCallMicrophoneCanChangeWithoutRestartingNativeHelper(t *testing.T) {
	program := filepath.Join(t.TempDir(), "audio-helper")
	script := `#!/bin/sh
printf '%s' "$1" > "$0.initial"
dd bs=2 count=1 of="$0.control" 2>/dev/null
printf '\000\001x'
cat >/dev/null
`
	if err := os.WriteFile(program, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	audio, err := openCallAudio(ctx, program, micDenoise|micBoost, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer audio.close()
	audio.setMicrophone(micBoost)
	select {
	case packet := <-audio.capture:
		if string(packet) != "x" {
			t.Fatalf("unexpected audio packet %q", packet)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	initial, err := os.ReadFile(program + ".initial")
	if err != nil || string(initial) != "--mic-effects=3" {
		t.Fatalf("initial microphone flags = %q, %v", initial, err)
	}
	command, err := os.ReadFile(program + ".control")
	if err != nil || string(command) != "\xff\x12" {
		t.Fatalf("live microphone flags = %x, %v", command, err)
	}
}
