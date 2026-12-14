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
	audio, err := openCallAudio(ctx, program, nil)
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
