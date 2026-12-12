package main

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/mautrix-signal/pkg/libsignalgo"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

func (a *account) sharedPath(path string, existing bool) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("Wybierz plik w pamięci współdzielonej.")
	}
	root, err := filepath.EvalSymlinks(a.shared)
	if err != nil {
		return "", err
	}
	check := path
	if !existing {
		check = filepath.Dir(path)
	}
	target, err := filepath.EvalSymlinks(check)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("Wybierz plik w pamięci współdzielonej.")
	}
	if !existing {
		target = filepath.Join(target, filepath.Base(path))
	}
	return target, nil
}

func (a *account) openOutgoingAttachment(path string) (*os.File, int64, string, error) {
	path, err := a.sharedPath(path, true)
	if err != nil {
		return nil, 0, "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, "", err
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		f.Close()
		if err == nil {
			err = errors.New("Wybierz zwykły plik z pamięci telefonu.")
		}
		return nil, 0, "", err
	}
	ct, err := localAttachmentType(f, filepath.Base(path))
	if err != nil {
		f.Close()
		return nil, 0, "", err
	}
	return f, st.Size(), ct, nil
}

func (a *account) send(ctx context.Context, cli *signalmeow.Client, peer libsignalgo.ServiceID, r command) (uint64, error) {
	stamp := r.sendTime(time.Now())
	if strings.TrimSpace(r.Text) == "" && r.Path == "" {
		return 0, errors.New("Wpisz wiadomość lub wybierz plik.")
	}
	if len(r.Text) > 12<<10 {
		return 0, errors.New("Tekst jest za długi (maks. 12 KiB).")
	}
	video := r.cancellableVideo()
	if video {
		if err := a.transfer.Acquire(ctx, 1); err != nil {
			return 0, err
		}
	}
	target, err := a.sendDestination(ctx, cli, r.Owner, peer)
	var connection attachmentConnection
	if err == nil && r.Path != "" {
		connection = snapshotAttachmentConnection(cli)
	}
	if video {
		a.transfer.Release(1)
	}
	if err != nil {
		return 0, err
	}
	m := &signalpb.DataMessage{Timestamp: proto.Uint64(stamp)}
	if r.Message != 0 {
		m.Quote, err = a.makeQuote(ctx, r.Owner, peer.String(), r.Message)
		if err != nil {
			return 0, err
		}
	}
	if r.Text != "" {
		m.Body = proto.String(r.Text)
	}
	if r.Path != "" {
		f, size, ct, err := a.openOutgoingAttachment(r.Path)
		if err != nil {
			return 0, err
		}
		defer f.Close()
		name := filepath.Base(f.Name())
		meta := &signalpb.AttachmentPointer{
			FileName: proto.String(name), ContentType: proto.String(ct), Thumbnail: decodeUIPoster(r.Poster),
		}
		var progress func(uploadProgress)
		if videoExtension(meta, name) != "" {
			progress = r.progress
			if progress != nil {
				progress(uploadProgress{Stage: "preparing"})
			}
			preference := r.VideoCompression
			if !r.cancellableVideo() {
				preference = uiSetting(a.dir, "videoCompression")
			}
			if preference != "original" && preference != "compress" {
				preference = "auto"
			}
			plan := planVideoCompression(size, preference)
			if r.VideoCompression == "compress" && size > 0 && size <= maxUpload {
				plan = planVideoCompression(max(size, 8<<20), "auto")
			}
			plan.quality = r.VideoQuality
			plan.progress = progress
			diagnose(ctx, "video selected original_bytes=%d preference=%s timeout_ms=%d estimate=%t",
				size, preference, plan.timeout.Milliseconds(), plan.automatic)
			if plan.timeout > 0 {
				if progress != nil {
					progress(uploadProgress{Stage: "compressing"})
				}
				if compressed, compressedSize := a.compressVideo(ctx, f.Name(), size, plan); compressed != nil {
					defer os.Remove(compressed.Name())
					defer compressed.Close()
					f, size = compressed, compressedSize
					useMP4Name(meta)
				} else {
					if err := ctx.Err(); err != nil {
						return 0, err
					}
					if r.VideoCompression == "compress" && size <= maxUpload {
						return 0, errors.New("Nie udało się przygotować mniejszego filmu. Możesz wysłać go bez kompresji.")
					}
					diagnose(ctx, "video selected source=original reason=no-accepted-compression bytes=%d uploadable=%t", size, size <= maxUpload)
					if progress != nil {
						progress = func(update uploadProgress) {
							if update.Stage == "uploading" {
								update.Stage = "uploadingOriginal"
							}
							r.progress(update)
						}
					}
				}
				if progress != nil {
					progress(uploadProgress{Stage: "preparing"})
				}
			} else {
				reason := "below-compression-threshold"
				if preference == "original" {
					reason = "user-setting"
				}
				diagnose(ctx, "video selected source=original reason=%s bytes=%d uploadable=%t", reason, size, size <= maxUpload)
			}
			if size > maxUpload && plan.timeout > 0 {
				return 0, errors.New("Film nadal przekracza limit wysyłki 90 MiB.")
			}
		}
		if size > maxUpload {
			return 0, errors.New("Plik przekracza limit 90 MiB.")
		}
		p, err := a.uploadMedia(ctx, connection, f, size, meta, progress)
		if err != nil {
			return 0, err
		}
		m.Attachments = []*signalpb.AttachmentPointer{p}
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if video {
		if err := a.transfer.Acquire(ctx, 1); err != nil {
			return 0, err
		}
		defer a.transfer.Release(1)
		// The session and the conversation settings may change during the upload.
		target, err = a.sendDestination(ctx, cli, r.Owner, peer)
		if err != nil {
			return 0, err
		}
	}
	if err = a.sendData(ctx, cli, r.Owner, peer.String(), target, m); err != nil {
		return 0, err
	}
	return stamp, nil
}

func (a *account) sendDestination(ctx context.Context, cli *signalmeow.Client, owner string, peer libsignalgo.ServiceID) (libsignalgo.ServiceID, error) {
	a.mu.Lock()
	state, current := a.state, a.client
	a.mu.Unlock()
	if current != cli || state.Owner != owner {
		return libsignalgo.ServiceID{}, errors.New("Sesja uległa zmianie. Otwórz ponownie rozmowę.")
	}
	if state.State != "online" {
		return libsignalgo.ServiceID{}, errors.New("Brak połączenia z Signalem.")
	}
	var seconds uint32
	err := a.db.QueryRowContext(ctx, "SELECT seconds FROM chat_timer WHERE owner=? AND peer=?", owner, peer.String()).Scan(&seconds)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return libsignalgo.ServiceID{}, err
	}
	if seconds > 0 {
		return libsignalgo.ServiceID{}, errors.New("Ta rozmowa ma włączone znikające wiadomości. Użyj telefonu głównego.")
	}
	return a.verifiedDestination(ctx, cli, peer)
}

func (a *account) sendData(ctx context.Context, cli *signalmeow.Client, owner, peer string, target libsignalgo.ServiceID, m *signalpb.DataMessage) error {
	// Upstream reports note-to-self sync failures through its request logger.
	log := zerolog.New(sendDiagnostics{ctx: ctx}).Level(zerolog.ErrorLevel)
	res := cli.SendMessage(log.WithContext(ctx), target, signalmeow.WrapDataMessage(m))
	if !res.WasSuccessful {
		diagnose(ctx, "signal send rejected self=%t explicit_error=%t", target == cli.Store.ACIServiceID(), res.Error != nil)
		if res.Error != nil {
			return res.Error
		}
		return errors.New("Signal nie potwierdził wysłania.")
	}
	if _, err := a.recordAt(owner, peer, owner, m, int64(m.GetTimestamp())); err != nil {
		return errors.New("Wysłano do Signal, lecz zapis historii nie powiódł się.")
	}
	a.changed()
	return nil
}

func (a *account) download(ctx context.Context, owner string, r command, online bool) error {
	msg, p, token, err := a.attachment(ctx, owner, r)
	if err != nil {
		return err
	}
	if len(p.Key) != 64 || len(p.Digest) != 32 {
		return errors.New("Załącznik ma niekompletne dane szyfrowania.")
	}
	dst, err := a.sharedPath(r.Path, false)
	if err != nil {
		return err
	}
	var path string
	if token != "" {
		path = photoPath(a.dir, msg, r.Attachment, token)
	} else if video := videoToken(p, fileName(p)); video != "" {
		path = videoPath(a.dir, msg, r.Attachment, video, videoExtension(p, fileName(p)))
	}
	if path != "" {
		if cached, err := os.Open(path); err == nil {
			defer cached.Close()
			return saveAttachment(dst, cached)
		}
	}
	if !online {
		return errors.New("Brak połączenia z Signalem.")
	}
	// Verify and decrypt inside the sandbox before exporting any bytes to shared storage.
	f, err := os.CreateTemp(a.dir, "download-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = signalmeow.DownloadAttachmentWithPointer(ctx, p, nil, f); err != nil {
		return err
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return saveAttachment(dst, f)
}

func saveAttachment(dst string, f io.Reader) error {
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, f)
	if err = errors.Join(copyErr, out.Close()); err != nil {
		os.Remove(dst)
	}
	return err
}
