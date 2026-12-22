package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

const maxBackupRecord = 8 << 20
const backupFileExtension = ".sbbackup"

var (
	errBackupPassword = errors.New("Hasło kopii musi mieć od 8 do 128 znaków.")
	errBackupAccount  = errors.New("Ta kopia należy do innego konta Signal.")
	errBackupFile     = errors.New("Wybierz plik kopii w pamięci współdzielonej lub na karcie SD.")
	errBackupFS       = errors.New("Nie udało się zapisać lub odczytać kopii. Sprawdź wolne miejsce i dostęp do pliku.")
	errBackupExists   = errors.New("Plik już istnieje. Wybierz inną nazwę kopii.")
	errBackupBusy     = errors.New("Tworzenie lub odtwarzanie kopii już trwa.")
)

type backupResult struct {
	Messages int64 `json:"messages"`
	Calls    int64 `json:"calls"`
	Files    int64 `json:"files"`
	Missing  int64 `json:"missing"`
}

type backupHeader struct {
	Owner    string
	Full     bool
	Metadata int64
	Files    int64
}

type backupMediaEntry struct {
	ID, Size int64
	Missing  int64 // Only on the end marker, where ID is zero.
}

func writeBackupRecord(w io.Writer, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(data) > maxBackupRecord {
		return errBackupInvalid
	}
	if err = binary.Write(w, binary.BigEndian, uint32(len(data))); err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

func readBackupRecord(r io.Reader) ([]byte, error) {
	var length uint32
	if err := binary.Read(r, binary.BigEndian, &length); err != nil {
		return nil, err
	}
	if length == 0 || length > maxBackupRecord {
		return nil, errBackupInvalid
	}
	data := make([]byte, length)
	_, err := io.ReadFull(r, data)
	return data, err
}

func decodeBackupRecord(r io.Reader, to any) error {
	data, err := readBackupRecord(r)
	if err != nil {
		return err
	}
	if json.Unmarshal(data, to) != nil {
		return errBackupInvalid
	}
	return nil
}

type backupReader struct {
	ctx context.Context
	io.Reader
}

func (r backupReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func reportBackup(r command, stage string, done, total int64) {
	if r.progress != nil {
		r.progress(uploadProgress{Stage: stage, Sent: done, Total: total})
	}
}

func (a *account) backupPath(path string, existing bool) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errBackupFile
	}
	if !existing && !strings.HasSuffix(strings.ToLower(path), backupFileExtension) {
		path += backupFileExtension
	}
	if resolved, err := a.sharedPath(path, existing); err == nil {
		return resolved, nil
	}
	// BB10 mounts removable media next to the account's shared directory.
	shared, err := filepath.EvalSymlinks(a.shared)
	if err != nil {
		return "", errBackupFile
	}
	root, err := filepath.EvalSymlinks(filepath.Join(filepath.Dir(shared), "removable", "sdcard"))
	if err != nil {
		return "", errBackupFile
	}
	check := path
	if !existing {
		check = filepath.Dir(path)
	}
	target, err := filepath.EvalSymlinks(check)
	if err != nil || (target != root && !strings.HasPrefix(target, root+string(filepath.Separator))) {
		return "", errBackupFile
	}
	if !existing {
		target = filepath.Join(target, filepath.Base(path))
	}
	return target, nil
}

func (a *account) handleBackup(ctx context.Context, r command, online bool) (backupResult, error) {
	if !a.backupMu.TryLock() {
		return backupResult{}, errBackupBusy
	}
	defer a.backupMu.Unlock()
	if len([]rune(r.Password)) < 8 || len([]rune(r.Password)) > 128 {
		return backupResult{}, errBackupPassword
	}
	restore := r.Op == "restoreBackup"
	diagnose(ctx, "backup request restore=%t full=%t", restore, r.Full)
	path, err := a.backupPath(r.Path, restore)
	if err != nil {
		diagnose(ctx, "backup destination rejected error=%s", diagnosticError(err))
		return backupResult{}, err
	}
	stage, err := os.MkdirTemp(a.dir, ".backup-work-")
	if err != nil {
		diagnose(ctx, "backup staging failed error=%s", diagnosticError(err))
		return backupResult{}, errBackupFS
	}
	defer os.RemoveAll(stage)
	start := time.Now()
	diagnose(ctx, "backup start restore=%t full=%t", restore, r.Full)
	var result backupResult
	if restore {
		result, err = a.restoreBackup(ctx, r, path, stage)
		if err == nil {
			a.changed()
		}
	} else {
		result, err = a.createBackup(ctx, r, path, stage, online)
	}
	diagnose(ctx, "backup finish restore=%t messages=%d calls=%d files=%d missing=%d elapsed_ms=%d error=%s",
		restore, result.Messages, result.Calls, result.Files, result.Missing, time.Since(start).Milliseconds(), diagnosticError(err))
	switch {
	case err == nil, errors.Is(err, errBackupInvalid), errors.Is(err, errBackupAccount), errors.Is(err, errBackupExists):
		return result, err
	case ctx.Err() != nil:
		return result, ctx.Err()
	default:
		return result, errBackupFS
	}
}

func (a *account) createBackup(ctx context.Context, r command, path, stage string, online bool) (backupResult, error) {
	var result backupResult
	if _, err := os.Lstat(path); err == nil {
		return result, errBackupExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return result, err
	}
	metadata, err := os.Create(filepath.Join(stage, "history"))
	if err != nil {
		return result, err
	}
	defer metadata.Close()
	list, err := os.Create(filepath.Join(stage, "attachments"))
	if err != nil {
		return result, err
	}
	defer list.Close()

	reportBackup(r, "backupHistory", 0, 0)
	rows, sources := bufio.NewWriter(metadata), bufio.NewWriter(list)
	result, err = a.snapshotBackup(ctx, r.Owner, r.Full, rows, sources)
	if err = errors.Join(err, rows.Flush(), sources.Flush()); err != nil {
		return result, err
	}
	diagnose(ctx, "backup snapshot ready messages=%d calls=%d attachments=%d", result.Messages, result.Calls, result.Files)
	size, err := metadata.Seek(0, io.SeekCurrent)
	if err != nil {
		return result, err
	}
	if _, err = metadata.Seek(0, io.SeekStart); err != nil {
		return result, err
	}
	if _, err = list.Seek(0, io.SeekStart); err != nil {
		return result, err
	}

	dst, err := os.CreateTemp(filepath.Dir(path), ".signalberry-backup-")
	if err != nil {
		return result, err
	}
	defer os.Remove(dst.Name())
	defer dst.Close()
	reportBackup(r, "backupEncrypt", 0, 0)
	if err = ctx.Err(); err != nil {
		return result, err
	}
	keyStart := time.Now()
	diagnose(ctx, "backup key derivation start format=2")
	encrypted, chunks, err := newBackupWriter(dst, r.Password)
	diagnose(ctx, "backup key derivation finished elapsed_ms=%d error=%s", time.Since(keyStart).Milliseconds(), diagnosticError(err))
	if err != nil {
		return result, err
	}
	if err = writeBackupRecord(encrypted, backupHeader{r.Owner, r.Full, size, result.Files}); err != nil {
		return result, err
	}
	if _, err = io.CopyN(encrypted, backupReader{ctx, metadata}, size); err != nil {
		return result, err
	}
	for done := int64(0); done < result.Files; done++ {
		reportBackup(r, "backupMedia", done, result.Files)
		var item backupMediaSource
		if err = decodeBackupRecord(list, &item); err != nil {
			return result, err
		}
		saved, err := a.writeBackupMedia(ctx, r.Owner, stage, online, item, encrypted)
		if err != nil {
			return result, err
		}
		if !saved {
			result.Missing++
		}
	}
	if err = writeBackupRecord(encrypted, backupMediaEntry{Missing: result.Missing}); err != nil {
		return result, err
	}
	if err = encrypted.Flush(); err != nil {
		return result, err
	}
	if err = chunks.chunk(nil); err != nil {
		return result, err
	}
	// The payload is encrypted. BB10 file managers need read permission to move it.
	if err = errors.Join(dst.Chmod(0644), dst.Sync(), dst.Close()); err != nil {
		return result, err
	}
	if err = ctx.Err(); err != nil {
		return result, err
	}
	if err = publishSharedAttachment(dst.Name(), path); errors.Is(err, os.ErrExist) {
		return result, errBackupExists
	}
	result.Files -= result.Missing
	return result, err
}

func openBackupMedia(path string, size int64) *os.File {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() || st.Size() != size {
		f.Close()
		return nil
	}
	return f
}

func restoredAttachmentPath(dir string, message, attachment int64, p *signalpb.AttachmentPointer) string {
	return filepath.Join(dir, "restored-media",
		fmt.Sprintf("%d-%d-%x%s", message, attachment, p.GetDigest(), videoExtension(p, fileName(p))))
}

func (a *account) writeBackupMedia(ctx context.Context, owner, stage string, online bool, item backupMediaSource, output io.Writer) (bool, error) {
	p := &signalpb.AttachmentPointer{}
	if proto.Unmarshal(item.Pointer, p) != nil || len(p.GetKey()) != 64 || len(p.GetDigest()) != 32 {
		return false, nil
	}
	size := int64(p.GetSize())
	f := openBackupMedia(restoredAttachmentPath(a.dir, item.Message, item.ID, p), size)
	if f == nil {
		if token := photoToken(item.Pointer, item.Name); token != "" {
			f = openBackupMedia(photoPath(a.dir, item.Message, item.ID, token), size)
		} else if token := videoToken(p, fileName(p)); token != "" {
			f = openBackupMedia(videoPath(a.dir, item.Message, item.ID, token, videoExtension(p, fileName(p))), size)
		}
	}
	if f == nil && online {
		a.mu.Lock()
		sameAccount := a.state.Owner == owner
		a.mu.Unlock()
		if !sameAccount {
			return false, errBackupAccount
		}
		var err error
		f, err = os.CreateTemp(stage, "media-")
		if err != nil {
			return false, err
		}
		defer os.Remove(f.Name())
		defer f.Close()
		download, cancel := context.WithTimeout(ctx, 5*time.Minute)
		_, err = a.downloadStoredAttachment(download, p, f)
		cancel()
		if err != nil {
			diagnose(ctx, "backup attachment download cdn=%d bytes=%d error=%s", p.GetCdnNumber(), size, diagnosticError(err))
			return false, ctx.Err()
		}
		if written, err := f.Seek(0, io.SeekEnd); err != nil || written != size {
			return false, err
		}
		if _, err = f.Seek(0, io.SeekStart); err != nil {
			return false, err
		}
	}
	if f == nil {
		return false, nil
	}
	defer f.Close()
	if err := writeBackupRecord(output, backupMediaEntry{ID: item.ID, Size: size}); err != nil {
		return false, err
	}
	_, err := io.CopyN(output, backupReader{ctx, f}, size)
	return err == nil, err
}

func (a *account) restoreBackup(ctx context.Context, r command, path, stage string) (backupResult, error) {
	var result backupResult
	meter := a.startFileImport(r.Owner, true)
	defer meter.publish(historyImportProgress{})
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return result, errBackupInvalid
	}
	file, err := os.Open(path)
	if err != nil {
		return result, err
	}
	defer file.Close()
	reportBackup(r, "backupVerify", 0, 0)
	keyStart := time.Now()
	diagnose(ctx, "backup restore key derivation start")
	meter.report("verifying", 0, info.Size())
	plain, err := newBackupReader(backupReader{ctx, countedImportFile{file, meter}}, r.Password)
	diagnose(ctx, "backup restore key derivation finished elapsed_ms=%d error=%s", time.Since(keyStart).Milliseconds(), diagnosticError(err))
	if err != nil {
		return result, err
	}
	var header backupHeader
	if err = decodeBackupRecord(plain, &header); err != nil {
		return result, errBackupInvalid
	}
	if header.Owner != r.Owner {
		return result, errBackupAccount
	}
	if header.Metadata < 0 || header.Metadata > info.Size() || header.Files < 0 ||
		header.Files > header.Metadata || (!header.Full && header.Files != 0) {
		return result, errBackupInvalid
	}
	history, err := os.Create(filepath.Join(stage, "history"))
	if err != nil {
		return result, err
	}
	defer history.Close()
	if _, err = io.CopyN(history, plain, header.Metadata); err != nil {
		return result, err
	}
	for {
		var entry backupMediaEntry
		if err = decodeBackupRecord(plain, &entry); err != nil {
			return result, errBackupInvalid
		}
		if entry.ID == 0 {
			if entry.Size != 0 || entry.Missing != header.Files-result.Files {
				return result, errBackupInvalid
			}
			result.Missing = entry.Missing
			break
		}
		if entry.ID < 0 || entry.Size < 0 || entry.Size > math.MaxUint32 || entry.Missing != 0 || result.Files >= header.Files {
			return result, errBackupInvalid
		}
		staged := filepath.Join(stage, strconv.FormatInt(entry.ID, 10))
		f, err := os.OpenFile(staged, os.O_EXCL|os.O_CREATE|os.O_WRONLY, 0600)
		if err != nil {
			return result, err
		}
		_, err = io.CopyN(f, plain, entry.Size)
		if err = errors.Join(err, f.Close()); err != nil {
			return result, err
		}
		result.Files++
		reportBackup(r, "backupVerify", result.Files, header.Files)
	}
	var trailing [1]byte
	if _, err = io.ReadFull(plain, trailing[:]); err != io.EOF {
		return result, errBackupInvalid
	}
	if _, err = history.Seek(0, io.SeekStart); err != nil {
		return result, err
	}
	reportBackup(r, "backupRestore", 0, 0)
	meter.report("importing", 0, header.Metadata)
	err = a.mergeBackup(ctx, r.Owner, stage, countedImportFile{history, meter}, header, &result, meter)
	return result, err
}

func (a *account) mergeBackup(ctx context.Context, owner, stage string, history io.Reader, header backupHeader, result *backupResult, meter *historyImportMeter) error {
	a.photoCommit.Lock()
	defer a.photoCommit.Unlock()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Acquire the main database's write lock before reading any destination IDs.
	// The authenticated archive has already been unpacked outside this transaction.
	if err = beginConversationRebuild(ctx, tx); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "CREATE TEMP TABLE "+backupMessageMap+" (old INTEGER PRIMARY KEY,id INTEGER NOT NULL)"); err != nil {
		return err
	}
	var added []string
	committed := false
	defer func() {
		if !committed {
			for _, path := range added {
				_ = os.Remove(path)
			}
		}
	}()
	q := newHistoryImportSQL(ctx, tx)
	files := int64(0)
	rows := bufio.NewReader(history)
	for {
		// No trailing bytes are allowed, including a partial record length.
		if _, err = rows.Peek(1); err == io.EOF {
			break
		} else if err != nil {
			return err
		}
		record, err := readBackupRecord(rows)
		if err != nil {
			return errBackupInvalid
		}
		var row backupRow
		if err = row.unmarshal(record); err != nil {
			return err
		}
		switch row.Table {
		case "message":
			err = restoreMessage(q, owner, row.Values)
			result.Messages++
		case "attachment":
			files++
			if !header.Full || files > header.Files {
				return errBackupInvalid
			}
			var path string
			path, err = a.mergeBackupAttachment(q, stage, row.Values)
			if path != "" {
				added = append(added, path)
			}
		default:
			err = restoreOtherBackupRow(q, owner, row)
			if row.Table == "call_history" {
				result.Calls++
			}
		}
		if err != nil {
			return err
		}
		meter.Items++
		meter.report("importing", meter.Done, meter.Total)
	}
	if files != header.Files {
		return errBackupInvalid
	}
	if _, err = tx.ExecContext(ctx, "DROP TABLE "+backupMessageMap); err != nil {
		return err
	}
	meter.report("saving", 0, 0)
	if err = finishConversationRebuild(ctx, tx, owner); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	committed = true
	return nil
}

func (a *account) mergeBackupAttachment(q *historyImportSQL, stage string, values []any) (string, error) {
	oldID, ok := values[0].(int64)
	pointer, blob := values[3].([]byte)
	if !ok || !blob || oldID <= 0 {
		return "", errBackupInvalid
	}
	message, err := q.lookupID("SELECT id FROM "+backupMessageMap+" WHERE old=?", values[1])
	if errors.Is(err, sql.ErrNoRows) {
		// A message already deleted on the destination must remain deleted.
		return "", nil
	}
	if err != nil {
		return "", err
	}
	attachment, err := q.lookupID("SELECT id FROM attachment WHERE message=? AND pointer=? AND name=? LIMIT 1", message, pointer, values[2])
	if errors.Is(err, sql.ErrNoRows) {
		result, err := q.execute("INSERT INTO attachment(message,name,pointer) VALUES(?,?,?)", message, values[2], pointer)
		if err != nil {
			return "", err
		}
		attachment, err = result.LastInsertId()
		if err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	source := filepath.Join(stage, strconv.FormatInt(oldID, 10))
	info, err := os.Stat(source)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	p := &signalpb.AttachmentPointer{}
	if proto.Unmarshal(pointer, p) != nil || len(p.GetDigest()) != 32 || len(p.GetKey()) != 64 || info.Size() != int64(p.GetSize()) {
		return "", errBackupInvalid
	}
	path := restoredAttachmentPath(a.dir, message, attachment, p)
	if present := openBackupMedia(path, info.Size()); present != nil {
		present.Close()
		return "", nil
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", err
	}
	if err = os.Rename(source, path); err != nil {
		return "", err
	}
	return path, nil
}

// Keep backend error formatting independent of paths and passwords.
func backupOperation(op string) bool {
	return op == "createBackup" || op == "restoreBackup" || op == "importSignalBackup" || op == "exportSignalBackup"
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func removeBackupWork(dir string) {
	folders, _ := os.ReadDir(dir)
	for _, folder := range folders {
		if folder.IsDir() && strings.HasPrefix(folder.Name(), ".backup-work-") {
			_ = os.RemoveAll(filepath.Join(dir, folder.Name()))
		}
	}
}
