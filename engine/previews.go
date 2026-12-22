package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/libsignalgo"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/types"
	"google.golang.org/protobuf/proto"
)

const maxPhoto = 32 << 20

func photoToken(raw []byte, name string) string {
	var p signalpb.AttachmentPointer
	if proto.Unmarshal(raw, &p) != nil || len(p.GetDigest()) != 32 || len(p.GetKey()) != 64 ||
		p.GetSize() == 0 || p.GetSize() > maxPhoto {
		return ""
	}
	switch strings.ToLower(strings.SplitN(p.GetContentType(), ";", 2)[0]) {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "image/bmp":
		return hex.EncodeToString(p.Digest)
	case "", "application/octet-stream":
		switch strings.ToLower(filepath.Ext(name)) {
		case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp":
			return hex.EncodeToString(p.Digest)
		}
	}
	return ""
}

func (a *account) attachment(ctx context.Context, owner string, r command) (int64, *signalpb.AttachmentPointer, string, error) {
	var raw []byte
	var message int64
	var name string
	err := a.db.QueryRowContext(ctx, `SELECT m.id,f.pointer,f.name FROM attachment f JOIN live_message m ON m.id=f.message
		WHERE m.owner=? AND m.peer=? AND f.id=?`, owner, r.Peer, r.Attachment).Scan(&message, &raw, &name)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = errors.New("Załącznik nie jest już dostępny.")
		}
		return 0, nil, "", err
	}
	p := &signalpb.AttachmentPointer{}
	if err = proto.Unmarshal(raw, p); err != nil {
		return 0, nil, "", err
	}
	return message, p, photoToken(raw, name), nil
}

func photoPath(dir string, message, attachment int64, digest string) string {
	return filepath.Join(dir, "photos", fmt.Sprintf("%d-%d-%s", message, attachment, digest))
}

func (a *account) photo(ctx context.Context, r command, online bool) (string, error) {
	message, p, token, err := a.attachment(ctx, r.Owner, r)
	if err != nil {
		return "", err
	}
	if token == "" || token != r.Token {
		return "", errors.New("Podgląd tego załącznika jest niedostępny.")
	}
	if restored := restoredAttachmentPath(a.dir, message, r.Attachment, p); fileExists(restored) {
		return restored, nil
	}
	path := photoPath(a.dir, message, r.Attachment, token)
	if _, err = os.Stat(path); err == nil {
		now := time.Now()
		_ = os.Chtimes(path, now, now)
		return path, nil
	}
	if r.Automatic {
		prefs := a.preferences()
		if !prefs.AutoPhoto || (!prefs.PhotoOnMobile && !onWiFi()) {
			return "", nil
		}
	}
	if !online {
		return "", errors.New("Połącz się z Signalem, aby pobrać zdjęcie.")
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, ".download-")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, err = a.downloadStoredAttachment(ctx, p, f)
	if err = errors.Join(err, f.Close()); err != nil {
		diagnose(ctx, "signal photo download failed cdn=%d error=%s", p.GetCdnNumber(), diagnosticError(err))
		return "", err
	}
	a.photoCommit.Lock()
	defer a.photoCommit.Unlock()
	if _, _, _, err = a.attachment(ctx, r.Owner, r); err != nil {
		return "", err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return "", err
	}
	_, _ = managePhotos(dir, filepath.Base(path), int64(a.preferences().CacheMiB)<<20)
	return path, nil
}

func (a *account) photoCache(trim bool) (int64, error) {
	a.photoCommit.Lock()
	defer a.photoCommit.Unlock()
	var limit int64 = -1
	if trim {
		limit = int64(a.preferences().CacheMiB) << 20
	}
	return managePhotos(filepath.Join(a.dir, "photos"), "", limit)
}

func (a *account) clearPhotoCache() (int64, error) {
	a.photoCommit.Lock()
	defer a.photoCommit.Unlock()
	return managePhotos(filepath.Join(a.dir, "photos"), "", 0)
}

func managePhotos(dir, keep string, limit int64) (int64, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var files []os.FileInfo
	var size int64
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() && !strings.HasPrefix(info.Name(), ".") {
			files = append(files, info)
			size += info.Size()
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].ModTime().Before(files[j].ModTime()) })
	for _, f := range files {
		if limit < 0 || (size <= limit && limit != 0) {
			break
		}
		if f.Name() == keep {
			continue
		}
		if removeErr := os.Remove(filepath.Join(dir, f.Name())); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			err = errors.Join(err, removeErr)
		} else {
			size -= f.Size()
		}
	}
	return size, err
}

func (a *account) forgetPhotos(owner, peer, sender string, sent uint64) {
	a.photoCommit.Lock()
	defer a.photoCommit.Unlock()
	var id int64
	if a.db.QueryRow("SELECT id FROM message WHERE owner=? AND peer=? AND sender=? AND sent=?", owner, peer, sender, sent).Scan(&id) != nil {
		return
	}
	prefix := fmt.Sprintf("%d-", id)
	for _, folder := range []string{"photos", "restored-media"} {
		dir := filepath.Join(a.dir, folder)
		files, _ := os.ReadDir(dir)
		for _, f := range files {
			if strings.HasPrefix(f.Name(), prefix) {
				_ = os.Remove(filepath.Join(dir, f.Name()))
			}
		}
	}
}

func avatarBase(dir, owner, peer string) string {
	key := sha256.Sum256([]byte(owner + "/" + peer))
	return filepath.Join(dir, "avatars", hex.EncodeToString(key[:]))
}

func (a *account) saveContactAvatars(owner string, recipients []*types.Recipient) {
	for _, r := range recipients {
		if r == nil || r.Blocked || r.ACI == uuid.Nil || len(r.ContactAvatar.Image) == 0 {
			continue
		}
		base := avatarBase(a.dir, owner, r.ACI.String())
		_ = writeAvatar(base+".contact", r.ContactAvatar.Image)
	}
}

func cachedAvatar(base string) string {
	for _, suffix := range []string{".contact", ".profile"} {
		if _, err := os.Stat(base + suffix); err == nil {
			return base + suffix
		}
	}
	return ""
}

func writeAvatar(path string, data []byte) error {
	if len(data) == 0 || len(data) > 2<<20 {
		return errors.New("Awatar ma nieobsługiwany rozmiar.")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".avatar-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func (a *account) avatar(ctx context.Context, cli *signalmeow.Client, r command, online bool) (string, error) {
	peer, err := libsignalgo.ServiceIDFromString(r.Peer)
	if err != nil || peer.String() != peer.UUID.String() || peer.UUID == uuid.Nil {
		return "", nil
	}
	base := avatarBase(a.dir, r.Owner, peer.String())
	current := cachedAvatar(base)
	if !online || strings.HasSuffix(current, ".contact") {
		return current, nil
	}
	if st, err := os.Stat(current); err == nil && time.Since(st.ModTime()) < 12*time.Hour {
		return current, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	p, err := cli.ContactByACIWithRefreshAfter(ctx, peer.UUID, 12*time.Hour)
	if err != nil || p == nil || p.Blocked {
		return current, err
	}
	if p.Profile.AvatarPath == "" {
		if !p.Profile.FetchedAt.IsZero() && time.Since(p.Profile.FetchedAt) < 12*time.Hour {
			_ = os.Remove(base + ".profile")
			return "", nil
		}
		return current, nil
	}
	data, err := cli.DownloadUserAvatar(ctx, p.Profile.AvatarPath, p.Profile.Key)
	if err != nil {
		return current, nil
	}
	path := base + ".profile"
	if err = writeAvatar(path, data); err != nil {
		return current, err
	}
	return path, nil
}
