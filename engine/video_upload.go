package main

import (
	"bufio"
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
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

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

var videoCrashRecord = regexp.MustCompile(`^fatal time_unix=[0-9]+ pid=[0-9]+ tid=[0-9]+ signal=[0-9]+( code=[0-9]+ address=0x[0-9a-f]{8,16})?( pc=0x[0-9a-f]{8,16} lr=0x[0-9a-f]{8,16} sp=0x[0-9a-f]{8,16} fp=0x[0-9a-f]{8,16})?$`)
var videoTraceRecord = regexp.MustCompile(`^video-trace [a-z][a-z-]*( [a-z][a-z0-9_]*=([a-zA-Z0-9.,_-]+|[0-9]+/[0-9]+))+$`)

func videoPreparationTrace(trace io.ReaderAt, report func(string)) (stage, crash string) {
	stage = "start"
	data, _ := io.ReadAll(io.NewSectionReader(trace, 0, 32<<10))
	for _, line := range strings.Split(string(data), "\n") {
		switch line {
		case "invalid-compression-budget", "compression-entry", "open-video", "read-track", "remux-mp4", "configure-compression",
			"open-video-decoder", "open-video-encoder", "configure-video-audio", "open-mp4-output",
			"compress-frames", "slow-compression", "write-mp4":
			stage = line
		default:
			if videoCrashRecord.MatchString(line) {
				crash = line
			} else if len(line) <= 512 && videoTraceRecord.MatchString(line) {
				report(line)
			}
		}
	}
	return stage, crash
}

func (a *account) prepareMP4(ctx context.Context, source, mode string, limit int64, plan videoCompressionPlan) (_ *os.File, _ int64, crashed bool) {
	out, err := os.CreateTemp(a.dir, ".video-send-*.mp4")
	if err != nil {
		diagnose(ctx, "video preparation mode=%s failed to create temporary output error=%s", mode, diagnosticError(err))
		return nil, 0, false
	}
	program := "video-thumbnailer"
	if mode == "--compress-openmax" {
		program = "video-openmax"
	}
	cmd := exec.CommandContext(ctx, nativeProgram(a.dir, program), mode, source, out.Name())
	if mode != "--mp4" {
		cmd.Env = append(cmd.Environ(), "SIGNALBERRY_VIDEO_QUALITY="+plan.quality,
			"SIGNALBERRY_VIDEO_LIMIT_BYTES="+strconv.FormatInt(limit, 10))
	}
	budgetMS := int64(0)
	if deadline, ok := ctx.Deadline(); plan.automatic && ok {
		budgetMS = max(1, time.Until(deadline).Milliseconds())
		cmd.Args = append(cmd.Args, strconv.FormatInt(budgetMS, 10))
	}
	var trace *os.File
	if uiSetting(a.dir, "collectLogs") == "true" {
		if file, traceErr := os.CreateTemp(a.dir, ".video-trace-*"); traceErr == nil {
			trace = file
			defer os.Remove(trace.Name())
			defer trace.Close()
			cmd.Stderr = trace
			cmd.Env = append(cmd.Environ(), "SIGNALBERRY_VIDEO_TRACE=1")
		} else {
			diagnose(ctx, "video preparation mode=%s trace_unavailable=%s", mode, diagnosticError(traceErr))
		}
	}
	start := time.Now()
	diagnose(ctx, "video preparation mode=%s attempt=%d budget_ms=%d limit_bytes=%d", mode, start.UnixNano(), budgetMS, limit)
	err = runVideoPreparation(cmd, plan.progress)
	elapsed := time.Since(start).Milliseconds()
	stat, statErr := out.Stat()
	outputBytes := int64(-1)
	if statErr == nil {
		outputBytes = stat.Size()
	}
	stage, crash := "start", ""
	if trace != nil {
		stage, crash = videoPreparationTrace(trace, func(line string) {
			diagnose(ctx, "video preparation mode=%s attempt=%d %s", mode, start.UnixNano(), line)
		})
	}
	diagnose(ctx, "video preparation mode=%s attempt=%d last_stage=%s elapsed_ms=%d output_bytes=%d", mode, start.UnixNano(), stage, elapsed, outputBytes)
	if err != nil {
		if crash != "" {
			diagnose(ctx, "video preparation mode=%s stage=%s %s", mode, stage, crash)
		}
		var exitErr *exec.ExitError
		if ctx.Err() != nil {
			diagnose(ctx, "video preparation mode=%s stage=%s error=%s", mode, stage, diagnosticError(ctx.Err()))
		} else if errors.As(err, &exitErr) {
			if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && status.Signaled() {
				diagnose(ctx, "video preparation mode=%s stage=%s signal=%d", mode, stage, status.Signal())
				switch status.Signal() {
				case syscall.SIGSEGV, syscall.SIGABRT, syscall.SIGBUS, syscall.SIGILL, syscall.SIGFPE:
					crashed = true
				}
			} else {
				diagnose(ctx, "video preparation mode=%s stage=%s exit=%d", mode, stage, exitErr.ExitCode())
			}
		} else {
			diagnose(ctx, "video preparation mode=%s stage=%s error=%s", mode, stage, diagnosticError(err))
		}
	} else if statErr != nil {
		diagnose(ctx, "video preparation mode=%s rejected reason=stat-output error=%s", mode, diagnosticError(statErr))
	} else if outputBytes > limit {
		diagnose(ctx, "video preparation mode=%s rejected reason=output-too-large output_bytes=%d limit_bytes=%d", mode, outputBytes, limit)
	} else if !isFastStartMP4(out, outputBytes) {
		diagnose(ctx, "video preparation mode=%s rejected reason=invalid-fast-start output_bytes=%d", mode, outputBytes)
	} else {
		diagnose(ctx, "video preparation mode=%s accepted output_bytes=%d elapsed_ms=%d", mode, outputBytes, elapsed)
		return out, outputBytes, false
	}
	out.Close()
	os.Remove(out.Name())
	return nil, 0, crashed
}

type videoCompressionPlan struct {
	timeout   time.Duration
	automatic bool
	quality   string
	progress  func(uploadProgress)
}

func runVideoPreparation(cmd *exec.Cmd, report func(uploadProgress)) error {
	if report == nil {
		return cmd.Run()
	}
	cmd.Env = append(cmd.Environ(), "SIGNALBERRY_VIDEO_PROGRESS=1")
	output, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer output.Close()
	if err = cmd.Start(); err != nil {
		return err
	}
	scanner := bufio.NewScanner(output)
	for scanner.Scan() {
		var done, total int64
		if n, err := fmt.Sscanf(scanner.Text(), "%d %d", &done, &total); err == nil && n == 2 && done >= 0 && total > 0 {
			report(uploadProgress{Stage: "compressing", Sent: min(done, total), Total: total})
		}
	}
	return cmd.Wait()
}

func planVideoCompression(size, uploadLimit int64, preference string) videoCompressionPlan {
	if preference == "original" || (size < 8<<20 && size <= uploadLimit) {
		return videoCompressionPlan{}
	}
	if size > uploadLimit || preference == "compress" {
		// An oversized original cannot be uploaded if compression stops early.
		return videoCompressionPlan{timeout: 6 * time.Minute}
	}
	// Full-rate clips feed up to twice as many frames to the encoder as the
	// previous 15 fps limit. Bound the total wait before falling back.
	seconds := min(110, max(10, size/600000))
	return videoCompressionPlan{timeout: time.Duration(seconds) * time.Second, automatic: true}
}

func (a *account) compressVideo(ctx context.Context, source string, size, uploadLimit int64, plan videoCompressionPlan) (*os.File, int64) {
	if plan.automatic {
		if !a.videoDecode.TryLock() {
			diagnose(ctx, "video compression skipped decoder_busy=true")
			return nil, 0
		}
	} else {
		a.videoDecode.Lock()
	}
	defer a.videoDecode.Unlock()
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, plan.timeout)
	defer cancel()
	if plan.quality != "standard" && plan.quality != "high" {
		plan.quality = "standard"
		if uiSetting(a.dir, "videoQuality") == "high" {
			plan.quality = "high"
		}
	}
	diagnose(ctx, "video compression begin original_bytes=%d automatic=%t timeout_ms=%d quality=%s", size, plan.automatic, plan.timeout.Milliseconds(), plan.quality)
	limit := min(uploadLimit, size-size/10)
	mode := "--compress-openmax"
	file, compressed, _ := a.prepareMP4(ctx, source, mode, limit, plan)
	if file == nil && ctx.Err() == nil {
		mode = "--compress"
		diagnose(ctx, "video compression retry mode=%s", mode)
		if plan.progress != nil {
			plan.progress(uploadProgress{Stage: "compressing"})
		}
		var crashed bool
		file, compressed, crashed = a.prepareMP4(ctx, source, mode, limit, plan)
		if crashed && ctx.Err() == nil {
			mode = "--compress-mpeg4"
			diagnose(ctx, "video compression retry mode=%s", mode)
			if plan.progress != nil {
				plan.progress(uploadProgress{Stage: "compressing"})
			}
			file, compressed, _ = a.prepareMP4(ctx, source, mode, limit, plan)
		}
	}
	elapsed := time.Since(start).Milliseconds()
	if file != nil {
		diagnose(ctx, "video compression mode=%s original_bytes=%d compressed_bytes=%d elapsed_ms=%d", mode, size, compressed, elapsed)
	} else {
		diagnose(ctx, "video compression original_bytes=%d no_smaller_copy=true elapsed_ms=%d", size, elapsed)
	}
	return file, compressed
}

func useMP4Name(meta *signalpb.AttachmentPointer) {
	meta.ContentType = proto.String("video/mp4")
	stem := strings.TrimSuffix(fileName(meta), filepath.Ext(fileName(meta)))
	meta.FileName = proto.String(stem + ".mp4")
}

func (a *account) uploadMedia(ctx context.Context, connection attachmentConnection, file *os.File, size, uploadLimit int64, meta *signalpb.AttachmentPointer, progress func(uploadProgress)) (*signalpb.AttachmentPointer, error) {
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
				remuxCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
				ready, readySize, _ := a.prepareMP4(remuxCtx, file.Name(), "--mp4", uploadLimit, videoCompressionPlan{})
				cancel()
				if ready != nil {
					defer os.Remove(ready.Name())
					defer ready.Close()
					file, size, fastStart = ready, readySize, true
					useMP4Name(meta)
				}
			}
		}

		posterSource = a.prepareVideoPoster(ctx, meta, source, file.Name())
		diagnose(ctx, "video upload starting bytes=%d width=%d height=%d faststart=%t remuxed=%t",
			size, meta.GetWidth(), meta.GetHeight(), fastStart, source != file.Name())
	}

	p, err := uploadAttachment(ctx, connection, a.dir, file, size, uploadLimit, fastStart, progress)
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
