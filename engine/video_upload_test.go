package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"testing"

	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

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
