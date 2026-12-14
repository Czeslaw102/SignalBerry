package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/store"
	"google.golang.org/protobuf/proto"
)

func TestVideoCancelRequestAndDisconnect(t *testing.T) {
	for _, disconnect := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		server, client := net.Pipe()
		go waitForRequestCancel(server, cancel)
		if _, err := client.Write([]byte("\n")); err != nil || ctx.Err() != nil {
			t.Fatalf("request separator cancelled video: %v, %v", err, ctx.Err())
		}
		if disconnect {
			client.Close()
		} else if _, err := client.Write([]byte("!")); err != nil {
			t.Fatal(err)
		}
		<-ctx.Done()
		client.Close()
		server.Close()
		cancel()
		if ctx.Err() != context.Canceled {
			t.Fatalf("disconnect=%t: %v", disconnect, ctx.Err())
		}
	}
}

func TestVideoCompressionProgressAndCancel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", "printf '250 1000\\n'; exec sleep 10")
	var observed uploadProgress
	err := runVideoPreparation(cmd, func(p uploadProgress) {
		observed = p
		cancel()
	})
	if err == nil || observed != (uploadProgress{Stage: "compressing", Sent: 250, Total: 1000}) || ctx.Err() != context.Canceled {
		t.Fatalf("progress=%+v process=%v context=%v", observed, err, ctx.Err())
	}
}

func TestVideoPreparationAllowsTextSends(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dir := t.TempDir()
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	owner := uuid.New()
	textPeer, videoPeer := uuid.NewString(), uuid.NewString()
	// Stop the text send at the normal conversation check without contacting Signal.
	if _, err = a.db.ExecContext(ctx, "INSERT INTO chat_timer(owner, peer, seconds, version) VALUES(?,?,60,1)", owner.String(), textPeer); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.client = &signalmeow.Client{Store: &store.Device{DeviceData: store.DeviceData{ACI: owner}}}
	a.state = status{State: "online", Owner: owner.String()}
	a.mu.Unlock()

	path := filepath.Join(dir, "clip.mp4")
	if err = os.WriteFile(path, mp4TestBox("ftyp", "isom\x00\x00\x00\x00"), 0600); err != nil {
		t.Fatal(err)
	}
	videoCtx, cancelVideo := context.WithCancel(ctx)
	defer cancelVideo()
	preparing, finished := make(chan struct{}), make(chan error, 1)
	video := command{Op: "send", Owner: owner.String(), Peer: videoPeer, Path: path, VideoCompression: "original"}
	video.progress = func(progress uploadProgress) {
		if progress.Stage == "preparing" {
			close(preparing)
			<-videoCtx.Done()
		}
	}
	go func() {
		_, err := a.handle(videoCtx, video)
		finished <- err
	}()
	select {
	case <-preparing:
	case err := <-finished:
		t.Fatalf("video did not reach preparation: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	if _, err := a.handle(ctx, command{Op: "send", Owner: owner.String(), Peer: textPeer, Text: "hello"}); err == nil ||
		err.Error() != "Ta rozmowa ma włączone znikające wiadomości. Użyj telefonu głównego." {
		t.Errorf("text send could not reach its conversation check: %v", err)
	}
	video.progress = nil
	if _, err := a.handle(ctx, video); err == nil || err.Error() != "Trwa inna operacja. Spróbuj za chwilę." {
		t.Errorf("second video send was not rejected: %v", err)
	}
	cancelVideo()
	if err := <-finished; !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled video returned %v", err)
	}
}

func mp4TestBox(name, data string) []byte {
	box := binary.BigEndian.AppendUint32(nil, uint32(8+len(data)))
	box = append(box, name...)
	return append(box, data...)
}

func TestCameraVideoTypeDoesNotDependOnOperatingSystemMimeDatabase(t *testing.T) {
	for _, test := range []struct{ name, brand, mime string }{
		{"Clip.BIN", "3gp5", "video/3gpp"},
		{"Clip.BIN", "3g2a", "video/3gpp2"},
		{"Clip.BIN", "qt  ", "video/quicktime"},
		{"Clip.MP4", "isom", "video/mp4"},
		{"Recording.M4A", "isom", "audio/mp4"},
		{"Clip.3GP", "", "video/3gpp"},
	} {
		var data []byte
		if test.brand != "" {
			data = mp4TestBox("ftyp", test.brand+"\x00\x00\x00\x00")
		}
		got, err := localAttachmentType(bytes.NewReader(data), test.name)
		if got != test.mime || err != nil {
			t.Errorf("%s %s: MIME = %q, error = %v", test.name, test.brand, got, err)
		}
	}
}

func TestVideoStreamingRequiresMetadataAheadOfMedia(t *testing.T) {
	first := mp4TestBox("ftyp", "isom\x00\x00\x00\x00")
	metadata := mp4TestBox("moov", "tracks")
	media := mp4TestBox("mdat", "samples")
	for i, input := range [][]byte{
		bytes.Join([][]byte{first, metadata, media}, nil),
		bytes.Join([][]byte{first, media, metadata}, nil),
		bytes.Join([][]byte{first, metadata}, nil),
		bytes.Join([][]byte{first, metadata, media[:9]}, nil),
	} {
		if isFastStartMP4(bytes.NewReader(input), int64(len(input))) != (i == 0) {
			t.Errorf("unexpected MP4 streaming support for fixture %d", i)
		}
	}
}

func TestVideoPreparationTraceRetainsLastStageAndCrash(t *testing.T) {
	crash := "fatal time_unix=1796959292 pid=3 tid=1 signal=11 code=1 address=0x00000000 pc=0x000a1234 lr=0x00123456 sp=0x7e001000 fp=0x7e002000"
	detail := "video-trace source bytes=65000000 fps=30000/1001 video_codec=h264"
	input := "compression-entry\nopen-video\nopen-video-encoder\n" + crash +
		"\nexternal codec output\nvideo-trace stray path=/private/movie.mp4\n" + detail + "\n"
	var details []string
	stage, record := videoPreparationTrace(strings.NewReader(input), func(line string) { details = append(details, line) })
	if stage != "open-video-encoder" || record != crash {
		t.Errorf("trace produced stage %q and record %q", stage, record)
	}
	if len(details) != 1 || details[0] != detail {
		t.Errorf("trace forwarded unexpected records: %q", details)
	}
}

func TestVideoCompressionBudget(t *testing.T) {
	for _, tc := range []struct {
		size       int64
		preference string
		timeout    time.Duration
		automatic  bool
	}{
		{7 << 20, "", 0, false},
		{8 << 20, "", 13 * time.Second, true},
		{32_000_000, "auto", 53 * time.Second, true},
		{65_134_910, "", 108 * time.Second, true},
		{defaultUploadLimit, "original", 0, false},
		{defaultUploadLimit, "auto", 110 * time.Second, true},
		{defaultUploadLimit + 1, "auto", 6 * time.Minute, false},
		{65_134_910, "compress", 6 * time.Minute, false},
	} {
		got := planVideoCompression(tc.size, defaultUploadLimit, tc.preference)
		if got.timeout != tc.timeout || got.automatic != tc.automatic {
			t.Errorf("size=%d preference=%q got %+v", tc.size, tc.preference, got)
		}
	}
}

func TestVideoCompressionRetriesAfterNativeCrash(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data", "signalberry")
	programDir := filepath.Join(dir, "app", "native")
	for _, path := range []string{dataDir, programDir} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(dataDir), "signalberry-settings.ini"),
		[]byte("[General]\ncollectLogs=true\nvideoQuality=high\n"), 0600); err != nil {
		t.Fatal(err)
	}
	mp4 := bytes.Join([][]byte{
		mp4TestBox("ftyp", "isom\x00\x00\x00\x00"),
		mp4TestBox("moov", "tracks"),
		mp4TestBox("mdat", "samples"),
	}, nil)
	source := filepath.Join(dir, "movie.mp4")
	if err := os.WriteFile(source, mp4, 0600); err != nil {
		t.Fatal(err)
	}
	probe := `#!/bin/sh
case "$1" in
    --compress-openmax)
        test "$SIGNALBERRY_VIDEO_TRACE" = 1 || exit 3
        test "$4" -gt 0 && test "$4" -le 13000 || exit 2
        test "$SIGNALBERRY_VIDEO_QUALITY" = "$EXPECTED_VIDEO_QUALITY" && test "$SIGNALBERRY_VIDEO_LIMIT_BYTES" = 7549748 || exit 2
        printf '%s\n' 'video-trace openmax-codec-error codec=decoder step=configure-input code=0x80001019' >&2
        ulimit -c 0
        kill -SEGV "$$"
        ;;
    *) exit 3 ;;
esac
`
	if err := os.WriteFile(filepath.Join(programDir, "video-openmax"), []byte(probe), 0700); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
case "$1" in
    --compress)
        test "$SIGNALBERRY_VIDEO_TRACE" = 1 || exit 3
        test "$4" -gt 0 && test "$4" -le 13000 || exit 2
        test "$SIGNALBERRY_VIDEO_QUALITY" = "$EXPECTED_VIDEO_QUALITY" || exit 2
        ulimit -c 0
        kill -SEGV "$$"
        ;;
    --compress-mpeg4)
        test "$4" -gt 0 && test "$4" -le 13000 || exit 2
        test "$SIGNALBERRY_VIDEO_QUALITY" = "$EXPECTED_VIDEO_QUALITY" || exit 2
        printf '%s\n' 'video-trace encoder name=mpeg4 target_bps=650000' >&2
        cat "$2" > "$3"
        ;;
    *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(programDir, "video-thumbnailer"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	a := account{dir: dataDir}
	diagnostics := &serviceDiagnostics{dataDir: dataDir, shared: filepath.Join(dir, "shared")}
	defer diagnostics.close()
	ctx := context.WithValue(context.Background(), diagnosticsKey{}, diagnostics)
	for _, tc := range []struct{ name, requested, want string }{
		{"saved setting", "", "high"},
		{"current video", "standard", "standard"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("EXPECTED_VIDEO_QUALITY", tc.want)
			plan := planVideoCompression(8<<20, defaultUploadLimit, "auto")
			plan.quality = tc.requested
			file, size := a.compressVideo(ctx, source, 8<<20, defaultUploadLimit, plan)
			if file == nil {
				t.Fatal("fallback returned no compressed video")
			}
			defer file.Close()
			if size != int64(len(mp4)) {
				t.Errorf("fallback output size = %d, want %d", size, len(mp4))
			}
		})
	}
	log, err := os.ReadFile(filepath.Join(dataDir, privateDiagnosticsFolder, serviceLogName))
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range []string{"video-trace openmax-codec-error",
		"mode=--compress-openmax stage=start signal=11", "mode=--compress stage=start signal=11",
		"video-trace encoder name=mpeg4 target_bps=650000", "mode=--compress-mpeg4 accepted"} {
		if !strings.Contains(string(log), event) {
			t.Errorf("missing event %q in service log", event)
		}
	}
}

func TestGeneratedVideoBlurHashCanBeUsedByTheReceiver(t *testing.T) {
	pixels := image.NewRGBA(image.Rect(0, 0, 16, 9))
	for y := range 9 {
		for x := range 16 {
			pixels.SetRGBA(x, y, color.RGBA{R: 210, G: 55, B: 20, A: 255})
		}
	}
	hash := encodeBlurHash(pixels)
	img, err := jpeg.Decode(bytes.NewReader(blurHashPoster(hash, 16, 9)))
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, _ := img.At(24, 13).RGBA()
	if r>>8 < 200 || g>>8 < 45 || g>>8 > 65 || b>>8 > 30 {
		t.Fatalf("reconstructed colours = %d, %d, %d", r>>8, g>>8, b>>8)
	}
}

func TestVideoPreviewIsSentInTheAttachmentMetadata(t *testing.T) {
	pixels := image.NewRGBA(image.Rect(0, 0, 96, 160))
	for y := range 160 {
		for x := range 96 {
			pixel := color.RGBA{R: 210, A: 255}
			if x >= 48 {
				pixel = color.RGBA{B: 210, A: 255}
			}
			pixels.SetRGBA(x, y, pixel)
		}
	}
	var poster bytes.Buffer
	if err := jpeg.Encode(&poster, pixels, nil); err != nil {
		t.Fatal(err)
	}
	pointer := &signalpb.AttachmentPointer{
		ContentType: proto.String("video/mp4"),
		Width:       proto.Uint32(720),
		Height:      proto.Uint32(1200),
		BlurHash:    proto.String("stale preview"),
	}
	if !setVideoFrame(pointer, poster.Bytes()) {
		t.Fatal("video frame rejected")
	}
	wire, err := proto.Marshal(&signalpb.DataMessage{Attachments: []*signalpb.AttachmentPointer{pointer}})
	if err != nil {
		t.Fatal(err)
	}
	var received signalpb.DataMessage
	if err = proto.Unmarshal(wire, &received); err != nil {
		t.Fatal(err)
	}
	p := received.GetAttachments()[0]
	if p.GetWidth() != 720 || p.GetHeight() != 1200 || !bytes.Equal(p.GetThumbnail(), poster.Bytes()) {
		t.Fatal("video dimensions or JPEG changed")
	}
	preview, err := jpeg.Decode(bytes.NewReader(blurHashPoster(p.GetBlurHash(), p.GetWidth(), p.GetHeight())))
	if err != nil {
		t.Fatal(err)
	}
	rLeft, _, bLeft, _ := preview.At(4, 24).RGBA()
	rRight, _, bRight, _ := preview.At(24, 24).RGBA()
	if rLeft <= bLeft || bRight <= rRight {
		t.Fatal("the BlurHash did not preserve the two sides of the video")
	}
}
