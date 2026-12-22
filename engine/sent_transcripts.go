package main

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	grpcstatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// Private transport state. Do not export it with a conversation backup.
const sentTranscriptSchema = `
CREATE TABLE IF NOT EXISTS pending_sent_transcript(
 id INTEGER PRIMARY KEY AUTOINCREMENT, owner TEXT NOT NULL REFERENCES signalmeow_device(aci_uuid) ON DELETE CASCADE,
 peer TEXT NOT NULL, payload BLOB NOT NULL, attempts INTEGER NOT NULL DEFAULT 0, retry_at INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS pending_transcript_peer ON pending_sent_transcript(owner,peer,id);
CREATE INDEX IF NOT EXISTS pending_transcript_retry ON pending_sent_transcript(owner,retry_at);
CREATE TRIGGER IF NOT EXISTS clear_old_sent_transcripts AFTER UPDATE OF password ON signalmeow_device
 WHEN OLD.password IS NOT NEW.password BEGIN DELETE FROM pending_sent_transcript WHERE owner=OLD.aci_uuid; END;
`

func (a *account) wakeTranscripts() {
	select {
	case a.transcriptWake <- struct{}{}:
	default:
	}
}

func (a *account) enqueueTranscript(owner, peer string, sent *signalpb.SyncMessage_Sent) error {
	payload, err := proto.Marshal(sent)
	if err == nil {
		_, err = a.db.ExecContext(a.ctx, "INSERT INTO pending_sent_transcript(owner,peer,payload) VALUES(?,?,?)", owner, peer, payload)
	}
	if err == nil {
		a.wakeTranscripts()
	}
	return err
}

func (a *account) runTranscripts() {
	defer a.wg.Done()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-a.transcriptWake:
		case <-ticker.C:
		}
		// Share the client's teardown lock with the read-receipt worker.
		a.reads.send.Lock()
		a.mu.Lock()
		cli, state := a.client, a.state
		a.mu.Unlock()
		if cli != nil && state.State == "online" {
			ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
			log := zerolog.New(syncDiagnostics{ctx: ctx}).Level(zerolog.WarnLevel)
			processed, err := a.flushTranscript(log.WithContext(ctx), state.Owner, cli.SendSentTranscript)
			cancel()
			if err != nil {
				diagnose(a.ctx, "sent transcript queue error=%s", diagnosticError(err))
			}
			if processed && err == nil {
				a.wakeTranscripts()
			}
		}
		a.reads.send.Unlock()
	}
}

func (a *account) flushTranscript(ctx context.Context, owner string, deliver func(context.Context, *signalpb.SyncMessage_Sent) error) (bool, error) {
	var id int64
	var attempts int
	var payload []byte
	// Preserve send/edit/delete order for each chat while another chat backs off.
	err := a.db.QueryRowContext(ctx, `SELECT q.id,q.payload,q.attempts FROM pending_sent_transcript q
		WHERE q.owner=? AND q.retry_at<=? AND NOT EXISTS (SELECT 1 FROM pending_sent_transcript prev
		WHERE prev.owner=q.owner AND prev.peer=q.peer AND prev.id<q.id) ORDER BY q.id LIMIT 1`, owner, time.Now().Unix()).Scan(&id, &payload, &attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var sent signalpb.SyncMessage_Sent
	if err = proto.Unmarshal(payload, &sent); err == nil {
		err = deliver(ctx, &sent)
	}
	if err != nil {
		delay := (15 * time.Second) << min(attempts, 8)
		diagnose(a.ctx, "sent transcript deferred attempt=%d retry_seconds=%d result=%s rpc=%s", attempts+1, int(delay.Seconds()), diagnosticError(err), grpcstatus.Code(err))
		_, err = a.db.ExecContext(a.ctx, "UPDATE pending_sent_transcript SET attempts=attempts+1,retry_at=? WHERE owner=? AND id=?", time.Now().Add(delay).Unix(), owner, id)
	} else {
		_, err = a.db.ExecContext(a.ctx, "DELETE FROM pending_sent_transcript WHERE owner=? AND id=?", owner, id)
		diagnose(a.ctx, "sent transcript accepted attempt=%d", attempts+1)
	}
	return true, err
}
