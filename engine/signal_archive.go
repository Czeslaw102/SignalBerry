package main

import (
	"context"
	"errors"
	"time"

	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/backuppb"
)

var (
	errSignalRecoveryKey = errors.New("Podaj 64-znakowy klucz odzyskiwania Signal.")
	errSignalExportKey   = errors.New("Telefon główny nie udostępnił kluczy kopii Signal. Połącz urządzenie ponownie.")
	errSignalInvalid     = errors.New("Klucz odzyskiwania nie pasuje do kopii albo kopia jest uszkodzona.")
)

func (a *account) runSignalHistoryTransfer(ctx context.Context, cli *signalmeow.Client, owner string) {
	setState := func(state string, progress historyImportProgress) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.client == cli {
			if a.state.HistoryTransfer != state {
				a.state.Revision++
			}
			a.state.HistoryTransfer = state
			a.state.HistoryProgress = progress
		}
	}
	defer func() {
		if ctx.Err() != nil {
			setState("", historyImportProgress{})
		}
	}()
	meter := historyImportMeter{publish: func(p historyImportProgress) { setState("importing", p) }}
	diagnose(ctx, "linked history transfer waiting")
	setState("waiting", historyImportProgress{})
	var meta *signalmeow.TransferArchiveMetadata
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		meta, err = cli.WaitForTransfer(ctx)
		if err == nil || ctx.Err() != nil || errors.Is(err, signalmeow.ErrTransferTimedOut) || attempt == 2 {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Duration(attempt+1) * 5 * time.Second):
		}
	}
	if err == nil && meta != nil && meta.Error == "" {
		diagnose(ctx, "linked history transfer importing")
		meter.report("downloading", 0, 0)
		err = cli.VisitTransferArchive(ctx, meta, meter.report, func(read func(func(*backuppb.Frame) error) error) error {
			meter.report("importing", 0, meter.Total)
			result, err := a.mergeSignalHistory(ctx, owner, meter.counted(read), nil, "")
			diagnose(ctx, "linked history imported messages=%d calls=%d files=%d skipped=%d transit=%d backup_only=%d no_locator=%d error=%s",
				result.Messages, result.Calls, result.Files, result.Skipped, result.media.transit,
				result.media.backupOnly, result.media.noLocator, diagnosticError(err))
			return err
		})
	}
	if ctx.Err() != nil {
		return
	}
	if err != nil || meta == nil || (meta.Error != "" && meta.Error != signalmeow.TransferErrorContinueWithoutUpload) {
		diagnose(ctx, "linked history transfer stopped error=%s", diagnosticError(err))
		setState("failed", historyImportProgress{})
		return
	}
	// The transfer uses a one-time key. Leave it available for a retry if
	// the app was stopped or a transient error interrupted the import.
	_, err = a.db.ExecContext(ctx, "UPDATE signalmeow_device SET ephemeral_backup_key=NULL WHERE aci_uuid=? AND password=?", owner, cli.Store.Password)
	if err != nil {
		diagnose(ctx, "linked history key cleanup error=%s", diagnosticError(err))
	}
	setState("", historyImportProgress{})
}

func (a *account) handleSignalBackup(ctx context.Context, cli *signalmeow.Client, r command, online bool) (any, error) {
	if !a.backupMu.TryLock() {
		return nil, errBackupBusy
	}
	defer a.backupMu.Unlock()
	var result any
	var err error
	if r.Op == "importSignalBackup" {
		result, err = a.importSignalBackup(ctx, cli, r)
	} else {
		result, err = a.exportSignalBackup(ctx, cli, r, online)
	}
	if err == nil {
		return result, nil
	}
	diagnose(ctx, "official Signal backup failed op=%s error=%s", r.Op, diagnosticError(err))
	if r.Op == "importSignalBackup" && errors.Is(err, errBackupInvalid) {
		return nil, errSignalInvalid
	}
	for _, known := range []error{errSignalRecoveryKey, errSignalExportKey, errSignalFolder, errBackupFile, errBackupInvalid, errBackupExists} {
		if errors.Is(err, known) {
			return nil, known
		}
	}
	return nil, errBackupFS
}
