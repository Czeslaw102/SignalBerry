package main

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

const voiceFlag = uint32(signalpb.AttachmentPointer_VOICE_MESSAGE)

type voiceMedia struct {
	Path     string  `json:"path,omitempty"`
	Duration float64 `json:"duration,omitempty"`
	Wave     []byte  `json:"wave,omitempty"`
}

func voiceToken(p *signalpb.AttachmentPointer) string {
	if p.GetFlags()&voiceFlag == 0 || p.GetSize() == 0 || p.GetSize() > defaultAttachmentCiphertextLimit ||
		len(p.GetDigest()) != 32 || len(p.GetKey()) != 64 {
		return ""
	}
	return hex.EncodeToString(p.GetDigest())
}

func voiceDetails(p *signalpb.AttachmentPointer) voiceMedia {
	var out voiceMedia
	if seconds := p.GetAudioDurationSeconds(); seconds > 0 && !math.IsInf(float64(seconds), 0) {
		out.Duration = float64(seconds)
	}
	if wave := p.GetAudioWaveform(); len(wave) <= 100 {
		out.Wave = wave
	}
	return out
}

// Read PCM16 in bounded blocks and group peaks into the 64 bars used by HyperBerry.
func wavDetails(ctx context.Context, file *os.File) voiceMedia {
	var out voiceMedia
	var chunk [12]byte
	if _, err := io.ReadFull(file, chunk[:]); err != nil || string(chunk[:4]) != "RIFF" || string(chunk[8:]) != "WAVE" {
		return out
	}
	var channels, rate, stride int64
	for ctx.Err() == nil {
		if _, err := io.ReadFull(file, chunk[:8]); err != nil {
			return out
		}
		size := int64(binary.LittleEndian.Uint32(chunk[4:8]))
		switch string(chunk[:4]) {
		case "fmt ":
			var format [16]byte
			if size < 16 {
				return out
			}
			if _, err := io.ReadFull(file, format[:]); err != nil || binary.LittleEndian.Uint16(format[:2]) != 1 ||
				binary.LittleEndian.Uint16(format[14:]) != 16 {
				return out
			}
			channels = int64(binary.LittleEndian.Uint16(format[2:]))
			rate = int64(binary.LittleEndian.Uint32(format[4:]))
			stride = int64(binary.LittleEndian.Uint16(format[12:]))
			size -= 16
		case "data":
			if channels < 1 || channels > 8 || stride != channels*2 || rate < 8000 || rate > 192000 {
				return out
			}
			samples := size / stride
			if samples == 0 {
				return out
			}
			const bars = 64
			wave := make([]byte, bars)
			var block [8192]byte
			for at := int64(0); at < samples; {
				if ctx.Err() != nil {
					return out
				}
				count := min(samples-at, int64(len(block))/stride)
				data := block[:count*stride]
				if _, err := io.ReadFull(file, data); err != nil {
					return out
				}
				for i := int64(0); i < count; i++ {
					bar := (at + i) * bars / samples
					for ch := int64(0); ch < stride; ch += 2 {
						value := int(int16(binary.LittleEndian.Uint16(data[i*stride+ch:])))
						wave[bar] = max(wave[bar], byte((max(value, -value)*255)/32768))
					}
				}
				at += count
			}
			var peak byte
			for _, bar := range wave {
				peak = max(peak, bar)
			}
			for i := range wave {
				wave[i] = byte(int(wave[i]) * 255 / max(12, int(peak)))
			}
			return voiceMedia{Duration: float64(samples) / float64(rate), Wave: wave}
		}
		if _, err := file.Seek(size+(size&1), io.SeekCurrent); err != nil {
			return out
		}
	}
	return out
}

func (a *account) convertVoice(ctx context.Context, input, mode, dir string) (string, error) {
	f, err := os.CreateTemp(dir, ".voice-")
	if err != nil {
		return "", err
	}
	path := f.Name()
	if err = f.Close(); err == nil {
		err = exec.CommandContext(ctx, nativeProgram(a.dir, "video-thumbnailer"), mode, input, path).Run()
	}
	if err != nil {
		os.Remove(path)
		diagnose(ctx, "voice conversion mode=%s error=%s", mode, diagnosticError(err))
		return "", errors.New("Nie udało się przygotować wiadomości głosowej.")
	}
	return path, nil
}

func (a *account) outgoingVoice(ctx context.Context, input string) (*os.File, int64, *signalpb.AttachmentPointer, error) {
	dir := filepath.Join(a.dir, "voice-recordings")
	name := filepath.Base(input)
	unavailable := errors.New("Nagranie nie jest już dostępne.")
	if filepath.Dir(input) != dir || !strings.HasPrefix(name, "note-") || !strings.HasSuffix(name, ".wav") {
		return nil, 0, nil, unavailable
	}
	info, err := os.Lstat(input)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, 0, nil, unavailable
	}
	f, err := os.Open(input)
	if err != nil {
		return nil, 0, nil, unavailable
	}
	details := wavDetails(ctx, f)
	f.Close()
	if err := ctx.Err(); err != nil {
		return nil, 0, nil, err
	}
	path, err := a.convertVoice(ctx, input, "--voice-aac", a.dir)
	if err != nil {
		return nil, 0, nil, err
	}
	f, err = os.Open(path)
	if err != nil {
		os.Remove(path)
		return nil, 0, nil, err
	}
	info, err = f.Stat()
	if err != nil {
		f.Close()
		os.Remove(path)
		return nil, 0, nil, err
	}
	meta := &signalpb.AttachmentPointer{
		FileName: proto.String("voice-message.aac"), ContentType: proto.String("audio/aac"),
		Flags: proto.Uint32(voiceFlag), AudioWaveform: details.Wave,
	}
	if details.Duration > 0 {
		meta.AudioDurationSeconds = proto.Float32(float32(details.Duration))
	}
	return f, info.Size(), meta, nil
}

func (a *account) voice(ctx context.Context, r command, online bool) (voiceMedia, error) {
	message, p, _, err := a.attachment(ctx, r.Owner, r)
	if err != nil {
		return voiceMedia{}, err
	}
	token := voiceToken(p)
	if token == "" || token != r.Token {
		return voiceMedia{}, errors.New("Ta wiadomość głosowa jest niedostępna.")
	}
	if !a.voiceDecode.TryLock() {
		return voiceMedia{}, errors.New("Trwa inna operacja. Spróbuj za chwilę.")
	}
	defer a.voiceDecode.Unlock()
	path := photoPath(a.dir, message, r.Attachment, token) + ".voice.wav"
	if _, err := os.Stat(path); err != nil {
		dir := filepath.Dir(path)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return voiceMedia{}, err
		}
		input := restoredAttachmentPath(a.dir, message, r.Attachment, p)
		if !fileExists(input) {
			if !online {
				return voiceMedia{}, errors.New("Połącz się z Signalem, aby pobrać nagranie.")
			}
			source, err := os.CreateTemp(dir, ".voice-source-")
			if err != nil {
				return voiceMedia{}, err
			}
			input = source.Name()
			defer os.Remove(input)
			_, err = a.downloadStoredAttachment(ctx, p, source)
			if err = errors.Join(err, source.Close()); err != nil {
				return voiceMedia{}, errors.New("Nie udało się pobrać wiadomości głosowej.")
			}
		}
		wav, err := a.convertVoice(ctx, input, "--voice-wav", dir)
		if err != nil {
			return voiceMedia{}, err
		}
		defer os.Remove(wav)
		a.photoCommit.Lock()
		_, _, _, err = a.attachment(ctx, r.Owner, r)
		if err == nil {
			err = os.Rename(wav, path)
		}
		if err == nil {
			_, _ = managePhotos(dir, filepath.Base(path), int64(a.preferences().CacheMiB)<<20)
		}
		a.photoCommit.Unlock()
		if err != nil {
			return voiceMedia{}, err
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return voiceMedia{}, err
	}
	defer f.Close()
	now := time.Now()
	_ = os.Chtimes(path, now, now)
	out := wavDetails(ctx, f)
	if err := ctx.Err(); err != nil {
		return voiceMedia{}, err
	}
	out.Path = path
	return out, nil
}
