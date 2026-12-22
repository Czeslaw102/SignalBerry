package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
)

const (
	maxAutomaticVideo = 12 << 20
	maxReceivedVideo  = defaultAttachmentCiphertextLimit
)

type videoPreview struct {
	Path        string `json:"path,omitempty"`
	Poster      string `json:"poster,omitempty"`
	Provisional bool   `json:"provisional,omitempty"`
}

type videoFormat struct {
	extension string
	mime      string
}

var videoFormats = []videoFormat{
	{".mp4", "video/mp4"}, {".m4v", "video/x-m4v"}, {".mov", "video/quicktime"},
	{".3gp", "video/3gpp"}, {".3g2", "video/3gpp2"}, {".webm", "video/webm"},
	{".mkv", "video/x-matroska"}, {".avi", "video/x-msvideo"}, {".mpg", "video/mpeg"},
	{".mpeg", "video/mpeg"}, {".mts", "video/mp2t"},
}

func videoTypeFromName(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	for _, format := range videoFormats {
		if format.extension == ext {
			return format.mime
		}
	}
	return ""
}

func videoExtension(p *signalpb.AttachmentPointer, name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	mime := strings.ToLower(strings.TrimSpace(strings.SplitN(p.GetContentType(), ";", 2)[0]))
	for _, format := range videoFormats {
		if format.mime == mime && (ext == format.extension || videoTypeFromName(name) != mime) {
			return format.extension
		}
	}
	if videoTypeFromName(name) != "" && (mime == "" || mime == "application/octet-stream" || mime == "application/mp4" || strings.HasPrefix(mime, "video/")) {
		return ext
	}
	return ""
}

func videoToken(p *signalpb.AttachmentPointer, name string) string {
	if p.GetSize() == 0 || p.GetSize() > maxReceivedVideo || len(p.GetDigest()) != 32 ||
		len(p.GetKey()) != 64 || videoExtension(p, name) == "" {
		return ""
	}
	return hex.EncodeToString(p.GetDigest())
}

func videoPath(dir string, message, attachment int64, token, extension string) string {
	return photoPath(dir, message, attachment, token) + extension
}

func (a *account) video(ctx context.Context, r command, online bool) (videoPreview, error) {
	id, p, _, err := a.attachment(ctx, r.Owner, r)
	if err != nil {
		return videoPreview{}, err
	}
	name := fileName(p)
	token := videoToken(p, name)
	if token == "" || token != r.Token {
		return videoPreview{}, errors.New("Ten film jest niedostępny w odtwarzaczu.")
	}

	path := videoPath(a.dir, id, r.Attachment, token, videoExtension(p, name))
	dir := filepath.Dir(path)
	poster := path + ".poster"
	var out videoPreview
	if thumb := p.GetThumbnail(); validVideoPoster(thumb) {
		senderPoster := poster + ".sender"
		if _, err := os.Stat(senderPoster); err == nil || a.publishPoster(ctx, r, dir, senderPoster, thumb) == nil {
			out.Poster = senderPoster
		}
	}
	if out.Poster == "" {
		if native := poster + ".native.jpg"; posterExists(native) {
			out.Poster = native
		} else if posterExists(poster) {
			out.Poster = poster
		}
	}
	if restored := restoredAttachmentPath(a.dir, id, r.Attachment, p); fileExists(restored) {
		out.Path = restored
	} else if _, err = os.Stat(path); err == nil {
		now := time.Now()
		_ = os.Chtimes(path, now, now)
		out.Path = path
	} else if r.Automatic {
		if out.Poster != "" {
			return out, nil
		}
		prefs := a.preferences()
		if !online || !prefs.AutoPhoto ||
			((!prefs.PhotoOnMobile || p.GetSize() > maxAutomaticVideo) && !onWiFi()) {
			out.Poster = a.videoBlurPoster(ctx, r, p, poster)
			out.Provisional = out.Poster != ""
			return out, nil
		}
	}
	if out.Path == "" {
		if !online {
			return out, errors.New("Połącz się z Signalem, aby pobrać film.")
		}
		download := ctx
		if r.Automatic {
			timeout := 2 * time.Minute
			if p.GetSize() <= maxAutomaticVideo {
				timeout = 30 * time.Second
			}
			var cancel context.CancelFunc
			download, cancel = context.WithTimeout(ctx, timeout)
			defer cancel()
		}
		if err = a.cacheVideo(download, r, p, path); err != nil {
			if r.Automatic {
				out.Poster = a.videoBlurPoster(ctx, r, p, poster)
				out.Provisional = out.Poster != ""
				if !errors.Is(err, errAttachmentUnavailable) || out.Poster != "" {
					return out, nil
				}
			}
			return out, err
		}
		out.Path = path
	}
	if out.Poster == "" {
		if thumbnail := a.makeVideoPoster(ctx, out.Path, true); len(thumbnail) != 0 {
			if err = a.publishPoster(ctx, r, dir, poster, thumbnail); err == nil {
				out.Poster = poster
			}
		}
		if out.Poster == "" {
			out.Poster = a.videoBlurPoster(ctx, r, p, poster)
			out.Provisional = out.Poster != ""
		}
	}
	return out, nil
}

func decodeUIPoster(value string) []byte {
	if value == "" || len(value) > base64.StdEncoding.EncodedLen(24<<10) {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(value)
	if err != nil || !validVideoPoster(raw) {
		return nil
	}
	return raw
}

func (a *account) keepVideoPoster(ctx context.Context, r command) (string, error) {
	raw := decodeUIPoster(r.Poster)
	if len(raw) == 0 {
		return "", errors.New("Nie udało się odczytać klatki filmu.")
	}
	message, p, _, err := a.attachment(ctx, r.Owner, r)
	if err != nil {
		return "", err
	}
	name := fileName(p)
	token := videoToken(p, name)
	if token == "" || token != r.Token {
		return "", errors.New("Film jest niedostępny.")
	}
	path := videoPath(a.dir, message, r.Attachment, token, videoExtension(p, name))
	if _, err = os.Stat(path); err != nil {
		return "", errors.New("Film nie znajduje się w pamięci podręcznej.")
	}
	poster := path + ".poster.native.jpg"
	if err = a.publishPoster(ctx, r, filepath.Dir(poster), poster, raw); err != nil {
		return "", err
	}
	return poster, nil
}

func posterExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0 && info.Size() <= 256<<10
}

func (a *account) videoBlurPoster(ctx context.Context, r command, attachment *signalpb.AttachmentPointer, poster string) string {
	path := poster + ".blur"
	if _, err := os.Stat(path); err == nil {
		return path
	}
	data := blurHashPoster(attachment.GetBlurHash(), attachment.GetWidth(), attachment.GetHeight())
	if len(data) != 0 && a.publishPoster(ctx, r, filepath.Dir(path), path, data) == nil {
		return path
	}
	return ""
}

func (a *account) cacheVideo(ctx context.Context, r command, p *signalpb.AttachmentPointer, path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".video-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = a.downloadStoredAttachment(ctx, p, f)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	a.photoCommit.Lock()
	defer a.photoCommit.Unlock()
	if _, _, _, err = a.attachment(ctx, r.Owner, r); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	_, _ = managePhotos(dir, filepath.Base(path), int64(a.preferences().CacheMiB)<<20)
	return nil
}

func (a *account) publishPoster(ctx context.Context, r command, dir, path string, data []byte) error {
	a.photoCommit.Lock()
	defer a.photoCommit.Unlock()
	if _, _, _, err := a.attachment(ctx, r.Owner, r); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return writeAvatar(path, data) // Atomic write of a small image in the private cache.
}

func (a *account) makeVideoPoster(ctx context.Context, path string, cached bool) []byte {
	// Keep at most one decoding process active while scrolling, sending or opening a film.
	if cached {
		if !a.videoDecode.TryLock() {
			return nil
		}
	} else {
		a.videoDecode.Lock()
	}
	defer a.videoDecode.Unlock()
	if ctx.Err() != nil || (cached && time.Now().Before(a.videoRetry[path])) {
		return nil
	}
	poster := extractVideoFrame(ctx, a.dir, path)
	if cached && len(poster) == 0 && ctx.Err() == nil {
		if len(a.videoRetry) >= 64 {
			clear(a.videoRetry)
		}
		if a.videoRetry == nil {
			a.videoRetry = make(map[string]time.Time)
		}
		a.videoRetry[path] = time.Now().Add(2 * time.Minute)
	}
	return poster
}

func extractVideoFrame(ctx context.Context, temporaryDir, path string) []byte {
	temp, err := os.CreateTemp(temporaryDir, ".poster-")
	if err != nil {
		return nil
	}
	defer os.Remove(temp.Name())
	defer temp.Close()

	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, nativeProgram(temporaryDir, "video-thumbnailer"), path)
	cmd.Stdout = temp
	var trace bytes.Buffer
	cmd.Stderr = &trace
	if err := cmd.Run(); err != nil {
		if last := strings.TrimSpace(trace.String()); last != "" {
			stage := last[strings.LastIndexByte(last, '\n')+1:]
			switch stage {
			case "open-video", "read-track", "open-decoder", "decode-frame", "scale-init", "scale-frame", "write-frame":
				diagnose(ctx, "video thumbnail last stage=%s", stage)
			}
		}
		var exitErr *exec.ExitError
		if ctx.Err() != nil {
			diagnose(ctx, "video thumbnail decoder failed error=%s", diagnosticError(ctx.Err()))
		} else if errors.As(err, &exitErr) {
			if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && status.Signaled() {
				diagnose(ctx, "video thumbnail decoder stopped signal=%d", status.Signal())
			} else {
				diagnose(ctx, "video thumbnail decoder failed exit=%d", exitErr.ExitCode())
			}
		} else {
			diagnose(ctx, "video thumbnail decoder could not start error=%s", diagnosticError(err))
		}
		return nil
	}
	info, err := temp.Stat()
	if err != nil || info.Size() <= 0 || info.Size() > 320*240*3+64 {
		diagnose(ctx, "video thumbnail decoder returned an invalid size")
		return nil
	}
	data := make([]byte, int(info.Size()))
	if _, err := temp.ReadAt(data, 0); err != nil {
		return nil
	}
	poster := encodeVideoPoster(data)
	if len(poster) == 0 {
		diagnose(ctx, "video thumbnail decoder returned an invalid frame")
	}
	return poster
}

func encodeVideoPoster(frame []byte) []byte {
	parts := bytes.SplitN(frame, []byte("\n"), 4)
	if len(parts) != 4 || string(parts[0]) != "P6" || string(parts[2]) != "255" {
		return nil
	}
	var width, height int
	if _, err := fmt.Sscanf(string(parts[1]), "%d %d", &width, &height); err != nil ||
		width < 1 || width > 320 || height < 1 || height > 240 || len(parts[3]) != width*height*3 {
		return nil
	}
	pixels := image.NewRGBA(image.Rect(0, 0, width, height))
	for src, dst := 0, 0; src < len(parts[3]); src, dst = src+3, dst+4 {
		copy(pixels.Pix[dst:dst+3], parts[3][src:src+3])
		pixels.Pix[dst+3] = 255
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, pixels, &jpeg.Options{Quality: 82}); err != nil {
		return nil
	}
	return out.Bytes()
}

func validVideoPoster(data []byte) bool {
	if len(data) == 0 || len(data) > 256<<10 {
		return false
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	return err == nil && (format == "png" || format == "jpeg") &&
		cfg.Width > 0 && cfg.Height > 0 && cfg.Width <= 1024 && cfg.Height <= 1024
}
