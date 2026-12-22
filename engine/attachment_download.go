package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/encoding/protowire"
)

const (
	archivePlaintextDigestTag         = 532000001
	archiveAttachmentSourceTag        = 532000002
	archiveSourceLinked        uint64 = 1
	archiveSourceLocal         uint64 = 2
	archiveHasBackupCDN        uint64 = 4
)

var errAttachmentUnavailable = errors.New("Plik załącznika nie jest dostępny w SignalBerry.")

func attachmentMarker(p *signalpb.AttachmentPointer, tag protowire.Number) uint64 {
	raw := p.ProtoReflect().GetUnknown()
	for len(raw) != 0 {
		number, kind, width := protowire.ConsumeTag(raw)
		if width < 0 {
			break
		}
		raw = raw[width:]
		if number == tag && kind == protowire.VarintType {
			value, n := protowire.ConsumeVarint(raw)
			if n >= 0 {
				return value
			}
			break
		}
		n := protowire.ConsumeFieldValue(number, kind, raw)
		if n < 0 {
			break
		}
		raw = raw[n:]
	}
	return 0
}

func archivePlainDigest(p *signalpb.AttachmentPointer) bool {
	return attachmentMarker(p, archivePlaintextDigestTag) == 1
}

func hasAttachmentTransit(p *signalpb.AttachmentPointer) bool {
	return p.GetCdnKey() != "" || p.GetCdnId() != 0
}

func hasAttachmentIntegrity(p *signalpb.AttachmentPointer) bool {
	return len(p.GetKey()) == 64 && len(p.GetDigest()) == 32
}

type attachmentHTTPDiagnostics struct {
	status int
	length int64
}

type attachmentCDNLocation struct {
	number uint32
	id     uint64
	key    string
}

func (a *account) attachmentNotFound(p *signalpb.AttachmentPointer) bool {
	location := attachmentCDNLocation{p.GetCdnNumber(), p.GetCdnId(), p.GetCdnKey()}
	a.attachmentFailuresMu.Lock()
	defer a.attachmentFailuresMu.Unlock()
	if until, ok := a.attachmentFailures[location]; ok {
		if time.Now().Before(until) {
			return true
		}
		delete(a.attachmentFailures, location)
	}
	return false
}

func (a *account) rememberAttachmentNotFound(p *signalpb.AttachmentPointer) {
	location := attachmentCDNLocation{p.GetCdnNumber(), p.GetCdnId(), p.GetCdnKey()}
	a.attachmentFailuresMu.Lock()
	defer a.attachmentFailuresMu.Unlock()
	if a.attachmentFailures == nil || len(a.attachmentFailures) >= 1024 {
		a.attachmentFailures = make(map[attachmentCDNLocation]time.Time)
	}
	a.attachmentFailures[location] = time.Now().Add(30 * time.Minute)
}

func (d *attachmentHTTPDiagnostics) Write(data []byte) (int, error) {
	var event struct {
		Message string `json:"message"`
		Status  int    `json:"status_code"`
		Length  int64  `json:"content_length"`
	}
	if json.Unmarshal(data, &event) == nil && event.Message == "Received Attachment HTTP response" {
		d.status, d.length = event.Status, event.Length
	}
	return len(data), nil
}

func (a *account) downloadStoredAttachment(ctx context.Context, p *signalpb.AttachmentPointer, file *os.File) ([]byte, error) {
	plain := archivePlainDigest(p)
	source := attachmentMarker(p, archiveAttachmentSourceTag)
	check := "ciphertext"
	if plain {
		check = "plaintext"
	}
	if !hasAttachmentTransit(p) || !hasAttachmentIntegrity(p) {
		diagnose(ctx, "attachment skipped source=%d has_transit=%t has_integrity=%t size=%d check=%s",
			source, hasAttachmentTransit(p), hasAttachmentIntegrity(p), p.GetSize(), check)
		return nil, errAttachmentUnavailable
	}
	if a.attachmentNotFound(p) {
		return nil, errAttachmentUnavailable
	}

	start := time.Now()
	response := &attachmentHTTPDiagnostics{length: -1}
	// Only the status and content length are retained from the library's HTTP logs.
	diagnosticCtx := ctx
	if d, ok := ctx.Value(diagnosticsKey{}).(*serviceDiagnostics); ok && uiSetting(d.dataDir, "collectLogs") == "true" {
		diagnose(ctx, "attachment download start source=%d cdn=%d size=%d check=%s", source, p.GetCdnNumber(), p.GetSize(), check)
		log := zerolog.New(response).Level(zerolog.DebugLevel)
		diagnosticCtx = log.WithContext(ctx)
	}
	data, err := signalmeow.DownloadAttachment(diagnosticCtx, p.GetCdnId(), p.GetCdnKey(), p.GetCdnNumber(),
		p.Key, p.Digest, plain, p.GetSize(), file)
	result := diagnosticError(err)
	switch {
	case errors.Is(err, signalmeow.ErrAttachmentNotFound):
		result = "cdn_not_found"
		a.rememberAttachmentNotFound(p)
		err = errAttachmentUnavailable
	case errors.Is(err, signalmeow.ErrInvalidMACForAttachment):
		result = "invalid_mac"
	case errors.Is(err, signalmeow.ErrInvalidDigestForAttachment):
		result = "invalid_digest"
	}
	diagnose(ctx, "attachment download end source=%d cdn=%d status=%d encrypted_bytes=%d size=%d check=%s elapsed_ms=%d result=%s",
		source, p.GetCdnNumber(), response.status, response.length, p.GetSize(), check, time.Since(start).Milliseconds(), result)
	return data, err
}
