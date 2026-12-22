package main

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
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

func (a *account) send(ctx context.Context, cli *signalmeow.Client, r command, uploadLimit int64) (uint64, error) {
	stamp := r.sendTime(time.Now())
	if strings.TrimSpace(r.Text) == "" && r.Path == "" {
		return 0, errors.New("Wpisz wiadomość lub wybierz plik.")
	}
	if len(r.Text) > 12<<10 {
		return 0, errors.New("Tekst jest za długi (maks. 12 KiB).")
	}
	if r.Voice && r.Path == "" {
		return 0, errors.New("Nagranie nie jest już dostępne.")
	}
	releaseDuringUpload := r.cancellableVideo() || r.Voice
	if releaseDuringUpload {
		if err := a.transfer.Acquire(ctx, 1); err != nil {
			return 0, err
		}
	}
	prepareStart := time.Now()
	target, err := a.sendDestination(ctx, cli, r.Owner, r.Peer)
	if r.Path == "" {
		diagnose(ctx, "text send destination elapsed_ms=%d result=%s", time.Since(prepareStart).Milliseconds(), diagnosticError(err))
	}
	var connection attachmentConnection
	if err == nil && r.Path != "" {
		connection = snapshotAttachmentConnection(cli)
	}
	if releaseDuringUpload {
		a.transfer.Release(1)
	}
	if err != nil {
		return 0, err
	}
	m := &signalpb.DataMessage{Timestamp: proto.Uint64(stamp)}
	if r.Message != 0 {
		m.Quote, err = a.makeQuote(ctx, r.Owner, r.Peer, r.Message)
		if err != nil {
			return 0, err
		}
	}
	if r.Text != "" {
		m.Body = proto.String(r.Text)
	}
	if r.Path != "" {
		var f *os.File
		var size int64
		var meta *signalpb.AttachmentPointer
		if r.Voice {
			f, size, meta, err = a.outgoingVoice(ctx, r.Path)
			if err != nil {
				return 0, err
			}
			defer os.Remove(f.Name())
		} else {
			var ct string
			f, size, ct, err = a.openOutgoingAttachment(r.Path)
			if err != nil {
				return 0, err
			}
			meta = &signalpb.AttachmentPointer{
				FileName: proto.String(filepath.Base(f.Name())), ContentType: proto.String(ct), Thumbnail: decodeUIPoster(r.Poster),
			}
		}
		defer f.Close()
		var progress func(uploadProgress)
		if videoExtension(meta, meta.GetFileName()) != "" {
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
			plan := planVideoCompression(size, uploadLimit, preference)
			if r.VideoCompression == "compress" && size > 0 && size <= uploadLimit {
				plan = planVideoCompression(max(size, 8<<20), uploadLimit, "auto")
			}
			plan.quality = r.VideoQuality
			plan.progress = progress
			diagnose(ctx, "video selected original_bytes=%d preference=%s timeout_ms=%d estimate=%t",
				size, preference, plan.timeout.Milliseconds(), plan.automatic)
			if plan.timeout > 0 {
				if progress != nil {
					progress(uploadProgress{Stage: "compressing"})
				}
				if compressed, compressedSize := a.compressVideo(ctx, f.Name(), size, uploadLimit, plan); compressed != nil {
					defer os.Remove(compressed.Name())
					defer compressed.Close()
					f, size = compressed, compressedSize
					useMP4Name(meta)
				} else {
					if err := ctx.Err(); err != nil {
						return 0, err
					}
					if r.VideoCompression == "compress" && size <= uploadLimit {
						return 0, errors.New("Nie udało się przygotować mniejszego filmu. Możesz wysłać go bez kompresji.")
					}
					diagnose(ctx, "video selected source=original reason=no-accepted-compression bytes=%d uploadable=%t", size, size <= uploadLimit)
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
				diagnose(ctx, "video selected source=original reason=%s bytes=%d uploadable=%t", reason, size, size <= uploadLimit)
			}
		}
		if size > uploadLimit {
			return 0, attachmentSizeError(uploadLimit)
		}
		p, err := a.uploadMedia(ctx, connection, f, size, uploadLimit, meta, progress)
		if err != nil {
			return 0, err
		}
		m.Attachments = []*signalpb.AttachmentPointer{p}
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if releaseDuringUpload {
		if err := a.transfer.Acquire(ctx, 1); err != nil {
			return 0, err
		}
		defer a.transfer.Release(1)
		// The session and the conversation settings may change during the upload.
		target, err = a.sendDestination(ctx, cli, r.Owner, r.Peer)
		if err != nil {
			return 0, err
		}
	}
	if err = a.sendData(ctx, cli, r.Owner, r.Peer, target, m); err != nil {
		return 0, err
	}
	return stamp, nil
}

func (a *account) sendDestination(ctx context.Context, cli *signalmeow.Client, owner, peer string) (libsignalgo.ServiceID, error) {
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
	err := a.db.QueryRowContext(ctx, "SELECT seconds FROM chat_timer WHERE owner=? AND peer=?", owner, peer).Scan(&seconds)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return libsignalgo.ServiceID{}, err
	}
	if seconds > 0 {
		return libsignalgo.ServiceID{}, errors.New("Ta rozmowa ma włączone znikające wiadomości. Użyj telefonu głównego.")
	}
	if id, ok := groupID(peer); ok {
		return libsignalgo.EmptyServiceID, a.checkGroupSend(ctx, cli, id)
	}
	id, err := libsignalgo.ServiceIDFromString(peer)
	if err != nil || id.IsEmpty() {
		return libsignalgo.EmptyServiceID, errors.New("Nieprawidłowy odbiorca.")
	}
	return a.verifiedDestination(ctx, cli, id)
}

func (a *account) sendChatContent(ctx context.Context, cli *signalmeow.Client, peer string, target libsignalgo.ServiceID, content *signalpb.Content) error {
	ctx = signalmeow.WithSentQueue(ctx, func(ctx context.Context, sent *signalpb.SyncMessage_Sent) bool {
		owner := cli.Store.ACI.String()
		if err := a.enqueueTranscript(owner, peer, sent); err != nil {
			// A busy or full database must not turn an accepted recipient send
			// into an invitation to send the same message to that contact again.
			diagnose(ctx, "sent transcript queue insert failed error=%s", diagnosticError(err))
			if err := cli.SendSentTranscript(ctx, sent); err != nil {
				if err := a.enqueueTranscript(owner, peer, sent); err != nil {
					diagnose(ctx, "sent transcript could not be retained error=%s", diagnosticError(err))
					a.mu.Lock()
					if a.client == cli {
						a.state.SyncStoreFailures++
					}
					a.mu.Unlock()
				}
			}
		}
		return true
	})
	if id, ok := groupID(peer); ok {
		// Read current membership before encrypting for the recipients.
		cli.GroupCache.Delete(id)
		if err := a.checkGroupSend(ctx, cli, id); err != nil {
			return err
		}
		group, _, err := cli.RetrieveGroupByID(ctx, id, 0)
		if err != nil {
			return err
		}
		groupMentions(ctx, cli, group, content.GetDataMessage())
		groupMentions(ctx, cli, group, content.GetEditMessage().GetDataMessage())
		result, err := cli.SendGroupMessage(ctx, id, content)
		if err == nil && result != nil && groupReceiptMessage(content.GetDataMessage()) {
			members := make([]uuid.UUID, 0, len(result.SuccessfullySentTo))
			for _, recipient := range result.SuccessfullySentTo {
				if recipient.Recipient.Type == libsignalgo.ServiceIDTypeACI {
					members = append(members, recipient.Recipient.UUID)
				}
			}
			if saveErr := a.rememberGroupRecipients(a.ctx, cli.Store.ACI.String(), peer, content.GetDataMessage().GetTimestamp(), members); saveErr != nil {
				diagnose(a.ctx, "signal group recipient snapshot error=%s", diagnosticError(saveErr))
			}
		}
		return err
	}
	result := cli.SendMessage(ctx, target, content)
	if !result.WasSuccessful {
		diagnose(ctx, "signal send rejected self=%t explicit_error=%t", target == cli.Store.ACIServiceID(), result.Error != nil)
		return sendError(result.Error)
	}
	return nil
}

func (a *account) sendData(ctx context.Context, cli *signalmeow.Client, owner, peer string, target libsignalgo.ServiceID, m *signalpb.DataMessage) error {
	// Upstream reports note-to-self sync failures through its request logger.
	log := zerolog.New(syncDiagnostics{ctx: ctx}).Level(zerolog.ErrorLevel)
	start := time.Now()
	err := a.sendChatContent(log.WithContext(ctx), cli, peer, target, signalmeow.WrapDataMessage(m))
	if len(m.Attachments) == 0 {
		diagnose(ctx, "text send Signal request elapsed_ms=%d result=%s", time.Since(start).Milliseconds(), diagnosticError(err))
	}
	if err != nil {
		return err
	}
	start = time.Now()
	_, err = a.recordAt(owner, peer, owner, m, int64(m.GetTimestamp()))
	if len(m.Attachments) == 0 {
		diagnose(ctx, "text send history commit elapsed_ms=%d result=%s", time.Since(start).Milliseconds(), diagnosticError(err))
	}
	if err != nil {
		return errors.New("Wysłano do Signal, lecz zapis historii nie powiódł się.")
	}
	a.changedStamp(peer, dataStamp(m))
	return nil
}

type savedAttachment struct {
	Name   string `json:"name"`
	Folder string `json:"folder"`
}

const photoAlbum = "SignalBerry"

func (a *account) download(ctx context.Context, owner string, r command, online bool) (savedAttachment, error) {
	msg, p, token, err := a.attachment(ctx, owner, r)
	if err != nil {
		return savedAttachment{}, err
	}
	if len(p.Key) != 64 || len(p.Digest) != 32 {
		return savedAttachment{}, errors.New("Załącznik ma niekompletne dane szyfrowania.")
	}
	if restored := openBackupMedia(restoredAttachmentPath(a.dir, msg, r.Attachment, p), int64(p.GetSize())); restored != nil {
		defer restored.Close()
		return a.exportAttachment(r, p, restored)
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
			if info, err := cached.Stat(); err == nil && info.Mode().IsRegular() && info.Size() == int64(p.GetSize()) {
				return a.exportAttachment(r, p, cached)
			}
		}
	}
	if !online {
		return savedAttachment{}, errors.New("Brak połączenia z Signalem.")
	}
	// Verify and decrypt inside the sandbox before exporting any bytes to shared storage.
	f, err := os.CreateTemp(a.dir, "download-")
	if err != nil {
		return savedAttachment{}, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = a.downloadStoredAttachment(ctx, p, f); err != nil {
		return savedAttachment{}, err
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return savedAttachment{}, err
	}
	return a.exportAttachment(r, p, f)
}

func attachmentName(name string, pointer *signalpb.AttachmentPointer) string {
	name = strings.TrimSpace(filepath.Base(strings.ReplaceAll(name, "\\", "/")))
	if name == "" || name == "." || name == ".." || name == "/" {
		name = "zalacznik"
	}
	if filepath.Ext(name) == "" {
		name += attachmentExtension(pointer.GetContentType())
	}
	return name
}

func attachmentExtension(contentType string) string {
	switch strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0])) {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "image/bmp":
		return ".bmp"
	case "image/heic", "image/heif":
		return ".heic"
	case "image/avif":
		return ".avif"
	case "video/mp4":
		return ".mp4"
	case "video/quicktime":
		return ".mov"
	case "video/webm":
		return ".webm"
	case "audio/aac":
		return ".aac"
	case "audio/mp4":
		return ".m4a"
	case "audio/mpeg":
		return ".mp3"
	case "audio/ogg", "application/ogg":
		return ".ogg"
	case "audio/wav", "audio/x-wav", "audio/wave":
		return ".wav"
	case "application/pdf":
		return ".pdf"
	case "application/zip":
		return ".zip"
	}
	return ""
}

func (a *account) exportAttachment(r command, pointer *signalpb.AttachmentPointer, file io.Reader) (savedAttachment, error) {
	buffer := bufio.NewReader(file)
	header, err := buffer.Peek(512)
	if err != nil && !errors.Is(err, io.EOF) {
		return savedAttachment{}, err
	}
	detected := http.DetectContentType(header)
	image := strings.HasPrefix(detected, "image/")
	// The standard sniffer does not recognize ISO image containers.
	if !image && len(header) >= 12 && string(header[4:8]) == "ftyp" {
		switch string(header[8:12]) {
		case "heic", "heix", "hevc", "hevx", "mif1", "msf1":
			detected, image = "image/heic", true
		case "avif", "avis":
			detected, image = "image/avif", true
		}
	}
	declared := strings.ToLower(strings.TrimSpace(strings.SplitN(pointer.GetContentType(), ";", 2)[0]))
	if !image && strings.HasPrefix(declared, "image/") && attachmentExtension(declared) != "" {
		return savedAttachment{}, errors.New("Pobrany plik nie zawiera rozpoznawanego zdjęcia.")
	}
	folder, name := "downloads", fileName(pointer)
	if image {
		folder = "photos"
	}
	// Accept an explicit destination from older clients that used the native saver.
	target := r.Path
	automatic := target == ""
	if automatic {
		if r.ExportName != "" && !image && pointer.GetFlags()&voiceFlag != 0 {
			name = voiceExportFilename(r.ExportName, name, declared)
		}
		name = strings.TrimLeft(name, ".")
		if name == "" {
			name = "zalacznik"
		}
	} else {
		folder, name = filepath.Base(filepath.Dir(target)), filepath.Base(target)
	}
	if ext := attachmentExtension(detected); image && ext != "" {
		original := filepath.Ext(name)
		if !(ext == ".jpg" && strings.EqualFold(original, ".jpeg")) && !strings.EqualFold(original, ext) {
			name = strings.TrimSuffix(name, original) + ext
		}
	} else if filepath.Ext(name) == "" {
		ext := filepath.Ext(fileName(pointer))
		if ext == "" {
			ext = attachmentExtension(detected)
		}
		name += ext
	}
	if !automatic {
		target = filepath.Join(filepath.Dir(target), name)
	} else if image {
		target, err = a.photoExportPath(name)
		if errors.Is(err, os.ErrNotExist) {
			folder = "downloads"
			target = filepath.Join(a.shared, folder, name)
		} else if err != nil {
			return savedAttachment{}, err
		}
	} else {
		target = filepath.Join(a.shared, folder, name)
	}
	dst, err := a.sharedPath(target, false)
	if err != nil {
		return savedAttachment{}, err
	}
	path, err := saveSharedAttachment(dst, buffer, int64(pointer.GetSize()), automatic)
	if err != nil {
		return savedAttachment{}, err
	}
	return savedAttachment{Name: filepath.Base(path), Folder: folder}, nil
}

func voiceExportFilename(stem, original, contentType string) string {
	stem = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || strings.ContainsRune(`<>:"/\|?*`, r) {
			return ' '
		}
		return r
	}, stem)
	stem = strings.Trim(strings.Join(strings.Fields(stem), " "), " .")
	if stem == "" || len(stem) > 200 {
		return original
	}
	ext := attachmentExtension(contentType)
	if ext == "" {
		ext = filepath.Ext(original)
	}
	return stem + ext
}

func (a *account) photoExportPath(name string) (string, error) {
	album, err := a.sharedPath(filepath.Join(a.shared, "photos", photoAlbum), false)
	if err != nil {
		return "", err
	}
	photos, err := os.OpenRoot(filepath.Dir(album))
	if err != nil {
		return "", err
	}
	defer photos.Close()
	if err := photos.Mkdir(photoAlbum, 0755); err == nil {
		if err := photos.Chmod(photoAlbum, 0755); err != nil {
			return "", err
		}
	} else if !errors.Is(err, os.ErrExist) {
		return "", err
	}
	info, err := photos.Lstat(photoAlbum)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("Nie można zapisać zdjęcia w albumie SignalBerry.")
	}
	return filepath.Join(album, name), nil
}

func saveSharedAttachment(dst string, data io.Reader, size int64, renameOnConflict bool) (string, error) {
	// Only publish the final name once all bytes are present and the system
	// media indexer can read the file.
	temp, err := os.CreateTemp(filepath.Dir(dst), ".signalberry-save-")
	if err != nil {
		return "", err
	}
	defer os.Remove(temp.Name())
	n, err := io.Copy(temp, data)
	if err == nil && n != size {
		err = errors.New("Zapisany załącznik ma nieprawidłowy rozmiar.")
	}
	if err == nil {
		err = temp.Chmod(0644)
	}
	if err := errors.Join(err, temp.Close()); err != nil {
		return "", err
	}

	ext := filepath.Ext(dst)
	stem := strings.TrimSuffix(dst, ext)
	path := dst
	for suffix := 2; ; suffix++ {
		err = publishSharedAttachment(temp.Name(), path)
		if err == nil {
			return path, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
		if !renameOnConflict || suffix > 10000 {
			return "", errors.New("Plik o tej nazwie już istnieje. Wybierz inną nazwę.")
		}
		path = fmt.Sprintf("%s (%d)%s", stem, suffix, ext)
	}
}

func publishSharedAttachment(temp, dst string) error {
	// BB10's Qt copy finishes by renaming a complete file into the album.
	// Reserve the name first so a second export cannot overwrite a photo.
	reservation, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err = reservation.Close(); err == nil {
		err = os.Rename(temp, dst)
	}
	if err != nil {
		_ = os.Remove(dst)
	}
	return err
}
