//go:build !qnx

package main

import (
	"testing"

	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/types"
	"google.golang.org/protobuf/proto"
)

func TestNotificationPreviewUsesContactAndMessage(t *testing.T) {
	person := &types.Recipient{Nickname: "Ania", ContactName: "Anna Testowa", E164: "+48123456789"}
	if got := contactName(person, "SignalBerry"); got != "Ania" {
		t.Fatalf("contact title = %q", got)
	}
	if got := previewLine("  Żółć 🙂\n druga linia\x00 ", 160); got != "Żółć 🙂 druga linia" {
		t.Fatalf("preview = %q", got)
	}
	if got := previewLine("abc 🙂 x", 5); got != "abc 🙂…" {
		t.Fatalf("truncated UTF-8 preview = %q", got)
	}
	for _, tt := range []struct {
		body, mime, want string
		flags            uint32
	}{
		{" Podpis\nzdjęcia ", "image/png", "Podpis zdjęcia", 0},
		{"", "image/jpeg", "Zdjęcie", 0},
		{"", "video/mp4", "Film", 0},
		{"", "audio/ogg", "Wiadomość głosowa", uint32(signalpb.AttachmentPointer_VOICE_MESSAGE)},
		{"", "application/pdf", "Załącznik", 0},
	} {
		m := &signalpb.DataMessage{Body: proto.String(tt.body), Attachments: []*signalpb.AttachmentPointer{{
			ContentType: proto.String(tt.mime), Flags: proto.Uint32(tt.flags),
		}}}
		if got := messageNotificationBody(m, polish); got != tt.want {
			t.Errorf("preview for %s = %q, want %q", tt.mime, got, tt.want)
		}
	}
}
