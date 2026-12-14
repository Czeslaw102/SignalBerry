package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"hash"
	"io"
	"math"
	"net/http"
	"os"
	"strconv"
	"time"

	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/web"
	"google.golang.org/protobuf/proto"
)

const defaultAttachmentCiphertextLimit = 200 << 20

var defaultUploadLimit = maxAttachmentPlaintext(defaultAttachmentCiphertextLimit)

type attachmentUploadForm struct {
	CDN      uint32            `json:"cdn"`
	Key      string            `json:"key"`
	Headers  map[string]string `json:"headers"`
	Location string            `json:"signedUploadLocation"`
}

type attachmentZeros struct{}

func (attachmentZeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func attachmentSizes(size int64) (padded, encrypted int64) {
	// Signal brackets attachment sizes exponentially before applying PKCS#7.
	padded = max(size, 541)
	if size > 541 {
		padded = max(size, int64(math.Floor(math.Pow(1.05, math.Ceil(math.Log(float64(size))/math.Log(1.05))))))
	}
	return padded, aes.BlockSize + (padded/aes.BlockSize+1)*aes.BlockSize + sha256.Size
}

func attachmentSizeError(limit int64) error {
	return fmt.Errorf("Plik przekracza limit Signala (%d B).", limit)
}

// Encode the same IV, AES-CBC ciphertext and HMAC as mautrix-signal's UploadAttachment.
// Only the ciphertext is staged on disk, and the plaintext is read in bounded chunks.
func encryptAttachment(ctx context.Context, dst io.Writer, src io.Reader, size, uploadLimit int64, streaming bool) (*signalpb.AttachmentPointer, int64, error) {
	if size < 0 || size > uploadLimit {
		return nil, 0, attachmentSizeError(uploadLimit)
	}
	keys := make([]byte, 64)
	iv := make([]byte, aes.BlockSize)
	if _, err := rand.Read(keys); err != nil {
		return nil, 0, err
	}
	if _, err := rand.Read(iv); err != nil {
		return nil, 0, err
	}
	block, err := aes.NewCipher(keys[:32])
	if err != nil {
		return nil, 0, err
	}
	padded, length := attachmentSizes(size)
	tail := aes.BlockSize - padded%aes.BlockSize
	stream := cipher.NewCBCEncrypter(block, iv)
	mac := hmac.New(sha256.New, keys[32:])
	digest := sha256.New()
	writers := []io.Writer{dst, digest}
	var incremental *attachmentPrefixMAC
	if streaming {
		incremental = newAttachmentPrefixMAC(keys[32:], length)
		writers = append(writers, incremental)
	}
	withDigest := io.MultiWriter(writers...)
	out := io.MultiWriter(withDigest, mac)
	if _, err = out.Write(iv); err != nil {
		return nil, 0, err
	}

	input := io.MultiReader(io.LimitReader(src, size),
		io.LimitReader(attachmentZeros{}, padded-size),
		bytes.NewReader(bytes.Repeat([]byte{byte(tail)}, int(tail))))
	buf := make([]byte, 64<<10)
	for remaining := padded + tail; remaining > 0; {
		if err = ctx.Err(); err != nil {
			return nil, 0, err
		}
		part := buf[:min(remaining, int64(len(buf)))]
		if _, err = io.ReadFull(input, part); err != nil {
			return nil, 0, fmt.Errorf("odczyt pliku podczas szyfrowania: %w", err)
		}
		stream.CryptBlocks(part, part)
		if _, err = out.Write(part); err != nil {
			return nil, 0, err
		}
		remaining -= int64(len(part))
	}
	if _, err = withDigest.Write(mac.Sum(nil)); err != nil {
		return nil, 0, err
	}
	pointer := &signalpb.AttachmentPointer{
		Key: keys, Digest: digest.Sum(nil), Size: proto.Uint32(uint32(size)),
	}
	if incremental != nil {
		pointer.ChunkSize = proto.Uint32(uint32(incremental.chunk))
		pointer.IncrementalMac = incremental.mac.Sum(incremental.checkpoints)
	}
	return pointer, length, nil
}

// Signal authenticates each prefix of the encrypted file through the next
// chunk boundary, then the whole file including the final CBC HMAC.
type attachmentPrefixMAC struct {
	mac              hash.Hash
	chunk, remaining int
	checkpoints      []byte
}

func newAttachmentPrefixMAC(key []byte, ciphertextSize int64) *attachmentPrefixMAC {
	const targetChunks = (8 << 10) / sha256.Size
	chunk := int(max(64<<10, min(2<<20, (ciphertextSize+targetChunks-1)/targetChunks)))
	return &attachmentPrefixMAC{mac: hmac.New(sha256.New, key), chunk: chunk, remaining: chunk}
}

func (m *attachmentPrefixMAC) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) != 0 {
		written := min(len(p), m.remaining)
		_, _ = m.mac.Write(p[:written])
		p = p[written:]
		m.remaining -= written
		if m.remaining == 0 {
			m.checkpoints = m.mac.Sum(m.checkpoints)
			m.remaining = m.chunk
		}
	}
	return n, nil
}

// Retain the upload connection and credentials while the account session is locked.
// Reconnecting can replace the client's socket while an attachment is being prepared.
type attachmentConnection struct {
	socket             *web.SignalWebsocket
	username, password string
}

func snapshotAttachmentConnection(cli *signalmeow.Client) attachmentConnection {
	username, password := cli.Store.BasicAuthCreds()
	return attachmentConnection{socket: cli.AuthedWS, username: username, password: password}
}

func uploadAttachment(ctx context.Context, connection attachmentConnection, directory string, src *os.File, size, uploadLimit int64, streaming bool, progress func(uploadProgress)) (*signalpb.AttachmentPointer, error) {
	staged, err := os.CreateTemp(directory, "upload-")
	if err != nil {
		return nil, errors.New("Nie można przygotować pliku do wysłania.")
	}
	defer staged.Close()
	if os.Remove(staged.Name()) != nil {
		defer os.Remove(staged.Name())
	}
	pointer, length, err := encryptAttachment(ctx, staged, src, size, uploadLimit, streaming)
	if err != nil {
		return nil, fmt.Errorf("Nie udało się zaszyfrować pliku: %w", err)
	}
	response, err := connection.socket.SendRequest(ctx, http.MethodGet,
		fmt.Sprintf("/v4/attachments/form/upload?uploadLength=%d", length), nil, nil)
	if err != nil {
		return nil, fmt.Errorf("Nie udało się uzyskać adresu wysyłania z Signal: %w", err)
	}
	var form attachmentUploadForm
	if err = web.DecodeWSResponseBody(ctx, &form, response); err != nil {
		return nil, fmt.Errorf("Signal odrzucił przygotowanie załącznika: %w", err)
	}
	if form.Key == "" {
		return nil, errors.New("Signal nie zwrócił danych do wysłania załącznika.")
	}
	if err = sendEncryptedAttachment(ctx, form, staged, length, size, connection.username, connection.password, progress); err != nil {
		return nil, err
	}
	pointer.AttachmentIdentifier = &signalpb.AttachmentPointer_CdnKey{CdnKey: form.Key}
	pointer.CdnNumber = proto.Uint32(form.CDN)
	return pointer, nil
}

type attachmentProgress struct {
	report                func(uploadProgress)
	length, size, written int64
	lastReport            time.Time
}

func (p *attachmentProgress) Write(data []byte) (int, error) {
	p.written += int64(len(data))
	now := time.Now()
	if p.written == p.length || now.Sub(p.lastReport) >= 250*time.Millisecond {
		// Report the attachment size, scaling out transport padding and authentication bytes.
		p.report(uploadProgress{Stage: "uploading", Sent: p.written * p.size / p.length, Total: p.size})
		p.lastReport = now
	}
	return len(data), nil
}

func sendEncryptedAttachment(ctx context.Context, form attachmentUploadForm, body io.ReaderAt, length, size int64, username, password string, progress func(uploadProgress)) error {
	method, contentType, location := http.MethodPost, web.ContentTypeOffsetOctetStream, form.Location
	if form.CDN != 3 {
		if req, err := http.NewRequest(http.MethodPost, location, nil); err != nil || req.URL.Scheme != "https" || req.URL.Host == "" {
			return errors.New("Signal zwrócił nieprawidłowy adres wysyłania.")
		}
		allocated, err := web.SendHTTPRequest(ctx, "", http.MethodPost, "", &web.HTTPReqOpt{
			OverrideURL: location, ContentType: web.ContentTypeOctetStream, Headers: form.Headers,
			Username: &username, Password: &password,
		})
		web.CloseBody(allocated)
		if err != nil {
			return errors.New("Nie udało się połączyć z serwerem załączników.")
		}
		if allocated.StatusCode < 200 || allocated.StatusCode >= 300 {
			return fmt.Errorf("Serwer załączników odrzucił przygotowanie pliku (HTTP %d).", allocated.StatusCode)
		}
		target, err := allocated.Location()
		if err != nil {
			return errors.New("Serwer załączników nie zwrócił adresu wysyłania.")
		}
		method, contentType, location = http.MethodPut, web.ContentTypeOctetStream, target.String()
	}

	getBody := func() (io.ReadCloser, error) {
		var reader io.Reader = io.NewSectionReader(body, 0, length)
		if progress != nil {
			reader = io.TeeReader(reader, &attachmentProgress{report: progress, length: length, size: size, lastReport: time.Now()})
		}
		return io.NopCloser(reader), nil
	}
	reader, _ := getBody()
	req, err := http.NewRequestWithContext(ctx, method, location, reader)
	if err != nil || req.URL.Scheme != "https" || req.URL.Host == "" {
		return errors.New("Signal zwrócił nieprawidłowy adres wysyłania.")
	}
	req.ContentLength = length
	req.GetBody = getBody
	if form.CDN == 3 {
		for key, value := range form.Headers {
			req.Header.Set(key, value)
		}
		req.Header.Set("Tus-Resumable", "1.0.0")
		req.Header.Set("Upload-Length", strconv.FormatInt(length, 10))
		req.Header.Set("Upload-Metadata", "filename "+base64.StdEncoding.EncodeToString([]byte(form.Key)))
	} else {
		req.SetBasicAuth(username, password)
	}
	req.Header.Set("Content-Type", string(contentType))
	req.Header.Set("User-Agent", web.UserAgent)
	req.Header.Set("X-Signal-Agent", web.SignalAgent)
	if progress != nil {
		progress(uploadProgress{Stage: "uploading", Total: size})
	}
	response, err := web.SignalUploadHTTPClient.Do(req)
	web.CloseBody(response)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("Przerwano wysyłanie pliku: %w", ctx.Err())
		}
		return errors.New("Połączenie z serwerem załączników zostało przerwane.")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("Serwer załączników odrzucił plik (HTTP %d).", response.StatusCode)
	}
	return nil
}
