package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

type videoInfo struct {
	mime          string
	width, height uint32
}

func (a *account) probeVideo(ctx context.Context, path string) videoInfo {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	result, err := exec.CommandContext(ctx, nativeProgram(a.dir, "video-thumbnailer"), "--probe", path).Output()
	if err != nil {
		return videoInfo{}
	}
	var info videoInfo
	if n, err := fmt.Sscanf(string(result), "%s %d %d", &info.mime, &info.width, &info.height); err != nil ||
		n != 3 || videoExtension(&signalpb.AttachmentPointer{ContentType: &info.mime}, "") == "" ||
		info.width == 0 || info.width > 16384 || info.height == 0 || info.height > 16384 {
		return videoInfo{}
	}
	return info
}

// Use the pixels in the actual file to avoid uploading camera clips as generic documents
// on systems without an up-to-date MIME database.
func localAttachmentType(f io.ReaderAt, name string) (string, error) {
	var prefix [512]byte
	n, err := f.ReadAt(prefix[:], 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	sniff := http.DetectContentType(prefix[:n])
	switch {
	case strings.HasPrefix(sniff, "image/"), strings.HasPrefix(sniff, "audio/"):
		return sniff, nil
	case n >= 12 && string(prefix[4:8]) == "ftyp":
		switch brand := string(prefix[8:12]); {
		case brand == "qt  ":
			return "video/quicktime", nil
		case strings.HasPrefix(brand, "3gp"):
			return "video/3gpp", nil
		case strings.HasPrefix(brand, "3g2"):
			return "video/3gpp2", nil
		case brand == "M4A ", strings.EqualFold(filepath.Ext(name), ".m4a"):
			return "audio/mp4", nil
		}
	}
	if videoType := videoTypeFromName(name); videoType != "" {
		return videoType, nil
	}
	if byExtension := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); byExtension != "" {
		return byExtension, nil
	}
	return sniff, nil
}

func isFastStartMP4(src io.ReaderAt, size int64) bool {
	var header [16]byte
	sawType, sawMovie := false, false
	for offset := int64(0); offset <= size-8; {
		if _, err := src.ReadAt(header[:8], offset); err != nil {
			return false
		}
		length, headerSize := uint64(binary.BigEndian.Uint32(header[:4])), uint64(8)
		if length == 1 {
			if _, err := src.ReadAt(header[8:], offset+8); err != nil {
				return false
			}
			length, headerSize = binary.BigEndian.Uint64(header[8:]), 16
		} else if length == 0 {
			length = uint64(size - offset)
		}
		if length < headerSize || length > uint64(size-offset) {
			return false
		}
		switch string(header[4:8]) {
		case "ftyp":
			sawType = length >= headerSize+8
		case "moov":
			sawMovie = length > headerSize
		case "mdat":
			return sawType && sawMovie && length > headerSize
		}
		offset += int64(length)
	}
	return false
}

func (a *account) fastStartCopy(ctx context.Context, source string) (*os.File, int64) {
	out, err := os.CreateTemp(a.dir, ".video-send-*.mp4")
	if err != nil {
		return nil, 0
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	err = exec.CommandContext(ctx, nativeProgram(a.dir, "video-thumbnailer"),
		"--mp4", source, out.Name()).Run()
	stat, statErr := out.Stat()
	if err == nil && statErr == nil && stat.Size() <= maxUpload && isFastStartMP4(out, stat.Size()) {
		return out, stat.Size()
	}
	out.Close()
	os.Remove(out.Name())
	return nil, 0
}

func (a *account) uploadMedia(ctx context.Context, cli *signalmeow.Client, file *os.File, size int64, meta *signalpb.AttachmentPointer) (*signalpb.AttachmentPointer, error) {
	fastStart := false
	video := videoExtension(meta, meta.GetFileName()) != ""
	posterSource := ""
	if video {
		source := file.Name()
		if info := a.probeVideo(ctx, file.Name()); info.mime != "" {
			if info.mime != "video/x-matroska" || videoTypeFromName(meta.GetFileName()) != "video/webm" {
				meta.ContentType = proto.String(info.mime)
			} else {
				meta.ContentType = proto.String("video/webm")
			}
			meta.Width, meta.Height = proto.Uint32(info.width), proto.Uint32(info.height)
		} else if !strings.HasPrefix(meta.GetContentType(), "video/") {
			meta.ContentType = proto.String(videoTypeFromName(meta.GetFileName()))
		}
		fastStart = meta.GetContentType() == "video/mp4" && isFastStartMP4(file, size)
		switch meta.GetContentType() {
		case "video/mp4", "video/x-m4v", "video/quicktime", "video/3gpp", "video/3gpp2":
			if !fastStart {
				if ready, readySize := a.fastStartCopy(ctx, file.Name()); ready != nil {
					defer os.Remove(ready.Name())
					defer ready.Close()
					file, size, fastStart = ready, readySize, true
					meta.ContentType = proto.String("video/mp4")
					stem := strings.TrimSuffix(fileName(meta), filepath.Ext(fileName(meta)))
					meta.FileName = proto.String(stem + ".mp4")
				}
			}
		}

		posterSource = a.prepareVideoPoster(ctx, meta, source, file.Name())
	}

	p, err := uploadAttachment(ctx, cli, a.dir, file, size, fastStart)
	if err != nil {
		return nil, err
	}
	p.FileName, p.ContentType = meta.FileName, meta.ContentType
	p.Width, p.Height, p.Thumbnail, p.BlurHash = meta.Width, meta.Height, meta.Thumbnail, meta.BlurHash
	p.Flags, p.Caption = meta.Flags, meta.Caption
	p.AudioDurationSeconds, p.AudioWaveform = meta.AudioDurationSeconds, meta.AudioWaveform
	p.UploadTimestamp = proto.Uint64(uint64(time.Now().UnixMilli()))
	if video {
		diagnose(ctx, "video upload poster=%s blurhash=%t jpeg=%t dimensions=%dx%d faststart=%t mac_chunks=%d",
			posterSource, p.GetBlurHash() != "", len(p.GetThumbnail()) > 0, p.GetWidth(), p.GetHeight(), fastStart, len(p.GetIncrementalMac())/32)
	}
	return p, nil
}

func (a *account) prepareVideoPoster(ctx context.Context, meta *signalpb.AttachmentPointer, source, uploaded string) string {
	if setVideoFrame(meta, meta.GetThumbnail()) {
		return "provided"
	}
	meta.Thumbnail = nil
	if setVideoFrame(meta, a.makeVideoPoster(ctx, source, false)) {
		return "original"
	}
	if source != uploaded && setVideoFrame(meta, a.makeVideoPoster(ctx, uploaded, false)) {
		return "remux"
	}
	// Forwarded clips may already carry the original sender's BlurHash.
	if meta.GetBlurHash() != "" {
		return "forwarded"
	}
	return "unavailable"
}

func setVideoFrame(meta *signalpb.AttachmentPointer, poster []byte) bool {
	if !validVideoPoster(poster) {
		return false
	}
	frame, _, err := image.Decode(bytes.NewReader(poster))
	if err != nil {
		return false
	}
	// Android reads BlurHash for incoming videos. Keep the image for clients
	// that also understand AttachmentPointer.thumbnail, including SignalBerry.
	meta.Thumbnail = poster
	meta.BlurHash = proto.String(encodeBlurHash(frame))
	if meta.GetWidth() == 0 || meta.GetHeight() == 0 {
		meta.Width = proto.Uint32(uint32(frame.Bounds().Dx()))
		meta.Height = proto.Uint32(uint32(frame.Bounds().Dy()))
	}
	return true
}
