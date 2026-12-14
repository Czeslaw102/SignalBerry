package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"testing"
	"time"

	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/web"
	"google.golang.org/protobuf/proto"
)

type attachmentTestTransport func(*http.Request) (*http.Response, error)

func (f attachmentTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestVideoUploadTransportReceivesCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	original := web.SignalUploadHTTPClient
	defer func() { web.SignalUploadHTTPClient = original }()
	web.SignalUploadHTTPClient = &http.Client{Transport: attachmentTestTransport(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		<-req.Context().Done()
		return nil, req.Context().Err()
	})}
	form := attachmentUploadForm{CDN: 3, Location: "https://example.invalid/upload"}
	data := bytes.NewReader([]byte("video"))
	err := sendEncryptedAttachment(ctx, form, data, data.Size(), data.Size(), "", "", func(p uploadProgress) {
		if p.Stage == "uploading" {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("upload cancellation: %v", err)
	}
}

type limitedAttachmentReader struct{ io.Reader }

func (r limitedAttachmentReader) Read(p []byte) (int, error) {
	if len(p) > 64<<10 {
		return 0, fmt.Errorf("attachment buffered more than 64 KiB")
	}
	return r.Reader.Read(p)
}

func TestLargeAttachmentUsesSignalFormatAndBothUploadPaths(t *testing.T) {
	ctx := context.Background()
	plaintext := bytes.Repeat([]byte("film testowy\x00\xff"), 420000)
	var ciphertext bytes.Buffer
	pointer, length, err := encryptAttachment(ctx, &ciphertext, limitedAttachmentReader{bytes.NewReader(plaintext)}, int64(len(plaintext)), defaultUploadLimit, true)
	if err != nil || length != int64(ciphertext.Len()) || pointer.GetSize() != uint32(len(plaintext)) {
		t.Fatalf("stream encryption length = %d, error = %v", length, err)
	}
	chunk := int(pointer.GetChunkSize())
	if chunk < 64<<10 || len(pointer.GetIncrementalMac()) != (ciphertext.Len()/chunk+1)*sha256.Size {
		t.Fatalf("video upload has an invalid incremental MAC: chunk=%d mac=%d", chunk, len(pointer.GetIncrementalMac()))
	}
	// Check the format used by Signal's stream validator against the actual outbound bytes.
	for index, end := 0, chunk; ; index, end = index+1, end+chunk {
		mac := hmac.New(sha256.New, pointer.GetKey()[32:])
		mac.Write(ciphertext.Bytes()[:min(end, ciphertext.Len())])
		if !hmac.Equal(mac.Sum(nil), pointer.GetIncrementalMac()[index*sha256.Size:(index+1)*sha256.Size]) {
			t.Fatalf("incorrect authenticated prefix %d", index)
		}
		if end > ciphertext.Len() {
			break
		}
	}
	oldClient, oldUpload := web.SignalHTTPClient, web.SignalUploadHTTPClient
	t.Cleanup(func() { web.SignalHTTPClient, web.SignalUploadHTTPClient = oldClient, oldUpload })
	for _, cdn := range []uint32{2, 3} {
		pointer.CdnNumber = proto.Uint32(cdn)
		pointer.AttachmentIdentifier = &signalpb.AttachmentPointer_CdnKey{CdnKey: "test-key"}
		uploaded := false
		transport := attachmentTestTransport(func(req *http.Request) (*http.Response, error) {
			response := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Request: req}
			switch {
			case req.Method == http.MethodGet:
				response.ContentLength = length
				response.Body = io.NopCloser(bytes.NewReader(ciphertext.Bytes()))
			case cdn == 2 && req.Method == http.MethodPost:
				if req.ContentLength != 0 {
					t.Error("legacy allocation included an upload body")
				}
				response.Header.Set("Location", "https://example.invalid/put")
			default:
				uploaded = true
				if req.ContentLength != length || req.Header.Get("Content-Type") == "" {
					t.Errorf("missing attachment size or type: %d, %s", req.ContentLength, req.Header.Get("Content-Type"))
				}
				if cdn == 3 && (req.Method != http.MethodPost || req.Header.Get("Tus-Resumable") != "1.0.0" ||
					req.Header.Get("Upload-Length") != strconv.FormatInt(length, 10) ||
					req.Header.Get("Upload-Metadata") != "filename dGVzdC1rZXk=") {
					t.Error("invalid TUS upload request")
				}
				if cdn == 2 {
					name, pass, ok := req.BasicAuth()
					if req.Method != http.MethodPut || !ok || name != "name" || pass != "password" {
						t.Error("invalid legacy upload request")
					}
				}
				payload, err := io.ReadAll(req.Body)
				req.Body.Close()
				if err != nil || !bytes.Equal(payload, ciphertext.Bytes()) {
					t.Error("incorrect uploaded payload", err)
				}
			}
			return response, nil
		})
		web.SignalHTTPClient = &http.Client{Transport: transport}
		web.SignalUploadHTTPClient = web.SignalHTTPClient
		form := attachmentUploadForm{CDN: cdn, Key: "test-key", Location: "https://example.invalid/create"}
		size := int64(len(plaintext))
		var updates []uploadProgress
		report := func(progress uploadProgress) { updates = append(updates, progress) }
		if err := sendEncryptedAttachment(ctx, form, bytes.NewReader(ciphertext.Bytes()), length, size, "name", "password", report); err != nil || !uploaded {
			t.Fatalf("CDN %d upload failed: %v", cdn, err)
		}
		if len(updates) < 2 || updates[0] != (uploadProgress{Stage: "uploading", Total: size}) ||
			updates[len(updates)-1] != (uploadProgress{Stage: "uploading", Sent: size, Total: size}) {
			t.Fatalf("CDN %d reported incorrect video progress: %+v", cdn, updates)
		}
	}
	file, err := os.CreateTemp(t.TempDir(), "download-")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err = signalmeow.DownloadAttachmentWithPointer(ctx, pointer, nil, file); err != nil {
		t.Fatal("mautrix could not decode the attachment", err)
	}
	decoded, err := os.ReadFile(file.Name())
	if err != nil || !bytes.Equal(decoded, plaintext) {
		t.Fatal("decoded attachment differs from its input", err)
	}
}

func TestAttachmentStreamingRejectsTruncatedAndOversizeFiles(t *testing.T) {
	for _, size := range []int64{6, defaultUploadLimit + 1} {
		if _, _, err := encryptAttachment(context.Background(), io.Discard, bytes.NewReader([]byte("short")), size, defaultUploadLimit, false); err == nil {
			t.Fatalf("accepted invalid attachment of declared size %d", size)
		}
	}
}

func TestSignalAttachmentLimitAccountsForPadding(t *testing.T) {
	for _, tc := range []struct {
		config    string
		encrypted int64
	}{
		{`{"config":{"global.attachments.maxBytes":"209715200"}}`, 200 << 20},
		{`{"config":{"global.attachments.maxBytes":104857600}}`, 100 << 20},
	} {
		limit := signalUploadLimit([]byte(tc.config))
		_, lastAllowed := attachmentSizes(limit)
		_, next := attachmentSizes(limit + 1)
		if limit <= 0 || lastAllowed > tc.encrypted || next <= tc.encrypted {
			t.Errorf("config %q: limit=%d, encrypted=%d, next=%d", tc.config, limit, lastAllowed, next)
		}
	}
	for _, config := range []string{`{}`, `{"config":{"global.attachments.maxBytes":"bad"}}`, `{"config":{"global.attachments.maxBytes":"2147483648"}}`} {
		if got := signalUploadLimit([]byte(config)); got != 0 {
			t.Errorf("unexpected limit %d for %q", got, config)
		}
	}
	ctx := context.Background()
	pointer, length, err := encryptAttachment(ctx, io.Discard, limitedAttachmentReader{attachmentZeros{}},
		defaultUploadLimit, defaultUploadLimit, true)
	if err != nil || int64(pointer.GetSize()) != defaultUploadLimit || length > defaultAttachmentCiphertextLimit {
		t.Fatalf("streaming at the new limit: bytes=%d, err=%v", length, err)
	}
}
