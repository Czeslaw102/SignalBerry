package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

func TestQuoteAndReactionRoundTrip(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	owner, peer := uuid.New(), uuid.New()
	stamp := uint64(time.Now().UnixMilli())
	react := func(at uint64, emoji string, remove bool) {
		t.Helper()
		err := a.record(owner.String(), peer.String(), owner.String(), &signalpb.DataMessage{
			Timestamp: proto.Uint64(at), Reaction: &signalpb.DataMessage_Reaction{
				TargetAuthorAciBinary: peer[:], TargetSentTimestamp: proto.Uint64(stamp),
				Emoji: proto.String(emoji), Remove: proto.Bool(remove),
			},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	react(stamp+2, "👍", false)
	if err = a.record(owner.String(), peer.String(), peer.String(), &signalpb.DataMessage{
		Timestamp: proto.Uint64(stamp), Body: proto.String("Cytowany tekst"),
	}); err != nil {
		t.Fatal(err)
	}
	history, err := a.history(ctx, owner.String(), peer.String(), 0)
	if err != nil || len(history) != 1 || len(history[0].Reactions) != 1 || !history[0].Reactions[0].Own {
		t.Fatalf("history with reaction = %+v, %v", history, err)
	}
	quote, err := a.makeQuote(ctx, owner.String(), peer.String(), history[0].ID)
	if err != nil || quote.GetId() != stamp || quote.GetText() != "Cytowany tekst" {
		t.Fatalf("quote = %+v, %v", quote, err)
	}
	if err = a.record(owner.String(), peer.String(), owner.String(), &signalpb.DataMessage{
		Timestamp: proto.Uint64(stamp + 3), Body: proto.String("Odpowiedź"), Quote: quote,
	}); err != nil {
		t.Fatal(err)
	}
	react(stamp+4, "👍", true)
	react(stamp+2, "👍", false)
	history, err = a.history(ctx, owner.String(), peer.String(), 0)
	if err != nil || len(history) != 2 || len(history[1].Reactions) != 0 ||
		history[0].Quote == nil || history[0].Quote.Text != "Cytowany tekst" || history[0].Quote.Own {
		t.Fatalf("history after removal = %+v, %v", history, err)
	}
}

func TestFourthPinReplacesOldestAndUnpinDoesNotRestoreIt(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	owner, peer := uuid.New(), uuid.New()
	stamp := uint64(time.Now().UnixMilli())
	for i := uint64(0); i < 4; i++ {
		if err = a.record(owner.String(), peer.String(), peer.String(), &signalpb.DataMessage{
			Timestamp: proto.Uint64(stamp + i), Body: proto.String("Przypięta wiadomość"),
		}); err != nil {
			t.Fatal(err)
		}
		if err = a.record(owner.String(), peer.String(), owner.String(), &signalpb.DataMessage{
			Timestamp: proto.Uint64(stamp + i + 5), PinMessage: &signalpb.DataMessage_PinMessage{
				TargetAuthorAciBinary: peer[:], TargetSentTimestamp: proto.Uint64(stamp + i),
				PinDuration: &signalpb.DataMessage_PinMessage_PinDurationSeconds{PinDurationSeconds: 86400},
			},
		}); err != nil {
			t.Fatal(err)
		}
	}
	pins, err := a.pinned(ctx, owner.String(), peer.String())
	if err != nil || len(pins) != 3 || pins[0].ID != 2 || pins[0].Expiry != int64(stamp+6+86400000) {
		t.Fatalf("pins = %+v, %v", pins, err)
	}
	if err = a.record(owner.String(), peer.String(), peer.String(), &signalpb.DataMessage{
		Timestamp: proto.Uint64(stamp + 9), UnpinMessage: &signalpb.DataMessage_UnpinMessage{
			TargetAuthorAciBinary: peer[:], TargetSentTimestamp: proto.Uint64(stamp + 3),
		},
	}); err != nil {
		t.Fatal(err)
	}
	pins, err = a.pinned(ctx, owner.String(), peer.String())
	if err != nil || len(pins) != 2 || pins[0].ID != 2 {
		t.Fatalf("pins after removal = %+v, %v", pins, err)
	}
}

func TestVideoPosterAvailableOfflineWithoutExport(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	var pixels bytes.Buffer
	if err = jpeg.Encode(&pixels, image.NewRGBA(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
	p := &signalpb.AttachmentPointer{
		FileName: proto.String("clip.mp4"), ContentType: proto.String("video/mp4"),
		Size: proto.Uint32(1600), Digest: make([]byte, 32), Key: make([]byte, 64), Thumbnail: pixels.Bytes(),
	}
	if err = a.record("owner", "peer", "peer", &signalpb.DataMessage{
		Timestamp: proto.Uint64(100), Attachments: []*signalpb.AttachmentPointer{p},
	}); err != nil {
		t.Fatal(err)
	}
	h, err := a.history(ctx, "owner", "peer", 0)
	if err != nil || len(h) != 1 || h[0].Files[0].Video == "" || h[0].Files[0].Photo != "" {
		t.Fatalf("video history = %+v, %v", h, err)
	}
	file := h[0].Files[0]
	r := command{Owner: "owner", Peer: "peer", Attachment: file.ID, Token: file.Video, Automatic: true}
	oldPoster := videoPath(dir, h[0].ID, file.ID, file.Video, ".mp4") + ".poster"
	if err = writeAvatar(oldPoster, []byte("a previously generated local preview")); err != nil {
		t.Fatal(err)
	}
	got, err := a.video(ctx, r, false)
	if err != nil || got.Path != "" || filepath.Dir(got.Poster) != filepath.Join(dir, "photos") {
		t.Fatalf("offline poster = %+v, %v", got, err)
	}
	raw, err := os.ReadFile(got.Poster)
	if err != nil || !bytes.Equal(raw, pixels.Bytes()) {
		t.Fatalf("poster bytes = %d, %v", len(raw), err)
	}
	r.Owner = "other"
	if _, err = a.video(ctx, r, false); err == nil {
		t.Fatal("another account could read the video")
	}
}

func TestVideoDecoderFrameIsConvertedToJPEG(t *testing.T) {
	frame := []byte("P6\n2 1\n255\n")
	frame = append(frame, 10, 32, 255, 0, 12, 100)
	poster := encodeVideoPoster(frame)
	image, err := jpeg.Decode(bytes.NewReader(poster))
	if err != nil || image.Bounds().Dx() != 2 || image.Bounds().Dy() != 1 {
		t.Fatalf("decoded thumbnail dimensions: %v", err)
	}
	if encodeVideoPoster(frame[:len(frame)-1]) != nil {
		t.Fatal("accepted an incomplete frame")
	}
}

func TestVideoBlurHashPreviewUsesAttachmentDimensions(t *testing.T) {
	poster := blurHashPoster("LlMF%n00%#MwS|WCWEM{R*bbWBbH", 1920, 1080)
	image, err := jpeg.Decode(bytes.NewReader(poster))
	if err != nil || image.Bounds().Dx() != 48 || image.Bounds().Dy() != 27 {
		t.Fatalf("decoded BlurHash dimensions: %v", err)
	}
	if blurHashPoster("invalid", 1920, 1080) != nil {
		t.Fatal("accepted invalid metadata")
	}
}

func TestCapturePersistsInTheCorrectVideoCache(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	p := &signalpb.AttachmentPointer{
		FileName: proto.String("clip.mp4"), ContentType: proto.String("video/mp4"),
		Size: proto.Uint32(400), Digest: make([]byte, 32), Key: make([]byte, 64),
	}
	if err = a.record("owner", "peer", "peer", &signalpb.DataMessage{
		Timestamp: proto.Uint64(100), Attachments: []*signalpb.AttachmentPointer{p},
	}); err != nil {
		t.Fatal(err)
	}
	h, err := a.history(ctx, "owner", "peer", 0)
	if err != nil || len(h) != 1 || len(h[0].Files) != 1 {
		t.Fatalf("missing attachment: %v", err)
	}
	file := h[0].Files[0]
	video := videoPath(dir, h[0].ID, file.ID, file.Video, ".mp4")
	if err = os.MkdirAll(filepath.Dir(video), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(video, []byte("cached clip"), 0600); err != nil {
		t.Fatal(err)
	}
	var pixels bytes.Buffer
	if err = jpeg.Encode(&pixels, image.NewRGBA(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
	r := command{Owner: "owner", Peer: "peer", Attachment: file.ID, Token: file.Video,
		Poster: base64.StdEncoding.EncodeToString(pixels.Bytes())}
	poster, err := a.keepVideoPoster(ctx, r)
	if err != nil || poster != video+".poster.native.jpg" {
		t.Fatalf("captured poster = %q, %v", poster, err)
	}
	out, err := a.video(ctx, r, false)
	if err != nil || out.Poster != poster || out.Provisional {
		t.Fatalf("cached result = %+v, %v", out, err)
	}
	r.Owner = "other"
	if _, err = a.keepVideoPoster(ctx, r); err == nil {
		t.Fatal("accepted a captured poster for a different account")
	}
}
