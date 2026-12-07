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
func (a *account) send(ctx context.Context, cli *signalmeow.Client, peer libsignalgo.ServiceID, r command) (uint64, error) {
	stamp := r.sendTime(time.Now())
	if strings.TrimSpace(r.Text) == "" && r.Path == "" {
		return 0, errors.New("Wpisz wiadomość lub wybierz plik.")
	}
	if len(r.Text) > 12<<10 {
		return 0, errors.New("Tekst jest za długi (maks. 12 KiB).")
	}
	target, err := a.sendDestination(ctx, cli, r.Owner, peer)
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
		path, err := a.sharedPath(r.Path, true)
		if err != nil {
			return 0, err
		}
		f, err := os.Open(path)
		if err != nil {
			return 0, err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return 0, err
		}
		if !st.Mode().IsRegular() {
			return 0, errors.New("Wybierz zwykły plik z pamięci telefonu.")
		}
		if st.Size() > maxUpload {
			return 0, errors.New("Plik przekracza limit 90 MiB.")
		}
		name := filepath.Base(path)
		ct, err := localAttachmentType(f, name)
		if err != nil {
			return 0, err
		}
		p, err := a.uploadMedia(ctx, cli, f, st.Size(), &signalpb.AttachmentPointer{
			FileName: proto.String(name), ContentType: proto.String(ct), Thumbnail: decodeUIPoster(r.Poster),
		})
		if err != nil {
			return 0, err
		}
		m.Attachments = []*signalpb.AttachmentPointer{p}
	}
	if err = a.sendData(ctx, cli, r.Owner, peer.String(), target, m); err != nil {
		return 0, err
	}
	return stamp, nil
}

func (a *account) sendDestination(ctx context.Context, cli *signalmeow.Client, owner string, peer libsignalgo.ServiceID) (libsignalgo.ServiceID, error) {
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
