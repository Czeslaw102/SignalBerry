package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

func TestVoiceExportUsesConversationAndTimeWithoutOverwriting(t *testing.T) {
	dir := t.TempDir()
	downloads := filepath.Join(dir, "downloads")
	if err := os.Mkdir(downloads, 0755); err != nil {
		t.Fatal(err)
	}
	a := account{shared: dir}
	recording := []byte("OggS\x00\x02voice test")
	pointer := &signalpb.AttachmentPointer{
		FileName: proto.String("voice-message.ogg"), ContentType: proto.String("audio/ogg"),
		Flags: proto.Uint32(voiceFlag), Size: proto.Uint32(uint32(len(recording))),
	}
	request := command{ExportName: "../Łucja: dom - 2026-12-19_08-22-00"}
	for _, name := range []string{"Łucja dom - 2026-12-19_08-22-00.ogg", "Łucja dom - 2026-12-19_08-22-00 (2).ogg"} {
		got, err := a.exportAttachment(request, pointer, bytes.NewReader(recording))
		if err != nil || got != (savedAttachment{Name: name, Folder: "downloads"}) {
			t.Fatalf("voice export = %+v, %v", got, err)
		}
		data, err := os.ReadFile(filepath.Join(downloads, name))
		if err != nil || !bytes.Equal(data, recording) {
			t.Fatalf("exported bytes = %q, %v", data, err)
		}
	}
	pointer.Flags = nil
	got, err := a.exportAttachment(request, pointer, bytes.NewReader(recording))
	if err != nil || got.Name != "voice-message.ogg" {
		t.Fatalf("ordinary audio export = %+v, %v", got, err)
	}
}

func TestVoiceMessageHistoryAndOfflinePlayback(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	const owner, peer = "owner", "peer"
	const seconds, rate = 16 * 60, 24000
	pointer := &signalpb.AttachmentPointer{
		Flags: proto.Uint32(voiceFlag), Size: proto.Uint32(33 << 20),
		ContentType: proto.String("audio/aac"), Key: make([]byte, 64), Digest: make([]byte, 32),
		AudioDurationSeconds: proto.Float32(seconds), AudioWaveform: []byte{0, 128, 255},
	}
	regularAudio := proto.CloneOf(pointer)
	regularAudio.Flags = nil
	err = a.record(owner, peer, owner, &signalpb.DataMessage{
		Timestamp: proto.Uint64(1), Attachments: []*signalpb.AttachmentPointer{pointer, regularAudio},
	})
	if err != nil {
		t.Fatal(err)
	}
	history, err := a.history(ctx, owner, peer, 0)
	if err != nil || len(history) != 1 || len(history[0].Files) != 2 {
		t.Fatalf("history = %+v, %v", history, err)
	}
	voice, audio := history[0].Files[0], history[0].Files[1]
	if voice.Voice == "" || voice.Audio == nil || voice.Audio.Duration != seconds ||
		len(voice.Audio.Wave) != 3 || audio.Voice != "" {
		t.Fatalf("voice = %+v, ordinary audio = %+v", voice, audio)
	}
	request := command{Owner: owner, Peer: peer, Attachment: voice.ID, Token: voice.Voice}
	path := photoPath(dir, history[0].ID, voice.ID, voice.Voice) + ".voice.wav"
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const frames = seconds * rate
	wav := make([]byte, 44)
	copy(wav, "RIFF")
	binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8+frames*2))
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:], 16)
	binary.LittleEndian.PutUint16(wav[20:], 1)
	binary.LittleEndian.PutUint16(wav[22:], 1)
	binary.LittleEndian.PutUint32(wav[24:], rate)
	binary.LittleEndian.PutUint32(wav[28:], rate*2)
	binary.LittleEndian.PutUint16(wav[32:], 2)
	binary.LittleEndian.PutUint16(wav[34:], 16)
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:], frames*2)
	if err = os.WriteFile(path, wav, 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	// A sparse WAV exercises long recordings without allocating the PCM in memory.
	_, err = f.WriteAt([]byte{0, 64}, int64(len(wav)+frames*2-2))
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("write WAV tail: %v, close: %v", err, closeErr)
	}
	preview, err := a.voice(ctx, request, false)
	if err != nil || preview.Path != path || preview.Duration != seconds || len(preview.Wave) != 64 {
		t.Fatalf("offline preview = %+v, %v", preview, err)
	}
	if preview.Wave[0] != 0 || preview.Wave[63] != 255 {
		t.Fatalf("waveform = %v", preview.Wave)
	}
	request.Peer = "another-chat"
	if _, err := a.voice(ctx, request, false); err == nil {
		t.Fatal("opened a cached voice note from another chat")
	}
}
