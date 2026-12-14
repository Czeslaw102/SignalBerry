package main

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

const hubSchema = `
CREATE TABLE IF NOT EXISTS hub_item (
 owner TEXT NOT NULL, peer TEXT NOT NULL, title TEXT NOT NULL, body TEXT NOT NULL,
 sent INTEGER NOT NULL, unread INTEGER NOT NULL, PRIMARY KEY(owner,peer));
CREATE TABLE IF NOT EXISTS hub_manual_unread (
 owner TEXT NOT NULL, peer TEXT NOT NULL, PRIMARY KEY(owner,peer),
 FOREIGN KEY(owner,peer) REFERENCES hub_item(owner,peer) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS hub_pending (
 owner TEXT NOT NULL, peer TEXT NOT NULL, revision INTEGER NOT NULL, alert INTEGER NOT NULL,
 remove_item INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(owner,peer));
CREATE TABLE IF NOT EXISTS hub_migrated (owner TEXT PRIMARY KEY);
`

const enqueueHubSQL = `INSERT INTO hub_pending(owner,peer,revision,alert) VALUES(?,?,1,?)
	ON CONFLICT(owner,peer) DO UPDATE SET revision=revision+1,alert=max(alert,excluded.alert),remove_item=0`

const enqueueHubRemovalSQL = `INSERT INTO hub_pending(owner,peer,revision,alert,remove_item)
	VALUES(?,?,1,0,1) ON CONFLICT(owner,peer) DO UPDATE SET revision=revision+1,alert=0,remove_item=1`

// A missed call has its own Hub item, independent of both the live alert and the chat.
const missedCallKey = ".missed."

func hubNotificationSource(n notification) string {
	peer := strings.Replace(n.peer, "PNI:", "pni_", 1)
	peer = strings.Replace(peer, "group:", "group_", 1)
	switch {
	case n.callID != "":
		return "signalberry_call_" + n.owner + "_" + peer + "." + n.callID
	case strings.Contains(peer, missedCallKey):
		return "signalberry_call_" + n.owner + "_" + peer
	default:
		return "signalberry_chat_" + n.owner + "_" + peer
	}
}

func queueMissedCall(tx *sql.Tx, owner, peer, id string, sent int64) error {
	key := peer + missedCallKey + id
	_, err := tx.Exec("INSERT INTO hub_item(owner,peer,title,body,sent,unread) VALUES(?,?,'','',?,1)",
		owner, key, sent)
	if err != nil {
		return err
	}
	_, err = tx.Exec(enqueueHubSQL, owner, key, false)
	return err
}

func setMissedCallUnread(tx *sql.Tx, owner, key string, unread bool) error {
	_, err := tx.Exec("UPDATE hub_item SET unread=? WHERE owner=? AND peer=?", unread, owner, key)
	if err != nil {
		return err
	}
	return enqueueHubRead(tx, owner, key)
}

func (a *account) upgradeHubQueue() error {
	var hasRemove bool
	if err := a.db.QueryRowContext(a.ctx, "SELECT EXISTS(SELECT 1 FROM pragma_table_info('hub_pending') WHERE name='remove_item')").Scan(&hasRemove); err != nil {
		return err
	}
	if hasRemove {
		return nil
	}
	_, err := a.db.ExecContext(a.ctx, "ALTER TABLE hub_pending ADD COLUMN remove_item INTEGER NOT NULL DEFAULT 0")
	return err
}

func (a *account) queueHubRemoval(ctx context.Context, owner, peer string) error {
	_, err := a.db.ExecContext(ctx, enqueueHubRemovalSQL, owner, peer)
	if err == nil {
		diagnose(ctx, "hub removal queued")
		a.wakeHub()
	}
	return err
}

func enqueueHubRead(tx *sql.Tx, owner, peer string) error {
	_, err := tx.Exec(`INSERT INTO hub_pending(owner,peer,revision,alert)
		SELECT ?1,?2,1,0 WHERE EXISTS(SELECT 1 FROM hub_item WHERE owner=?1 AND peer=?2)
		OR EXISTS(SELECT 1 FROM hub_pending WHERE owner=?1 AND peer=?2)
		ON CONFLICT(owner,peer) DO UPDATE SET revision=revision+1 WHERE hub_pending.remove_item=0`, owner, peer)
	return err
}

func (a *account) hubUnread(ctx context.Context, n notification) (int, error) {
	var unread int
	err := a.db.QueryRowContext(ctx, `SELECT max((SELECT count(*) FROM live_message m
		WHERE m.owner=?1 AND m.peer=?2 AND m.sender<>m.owner
		AND NOT EXISTS (SELECT 1 FROM incoming_read r WHERE r.owner=m.owner
			AND r.sender=m.sender AND r.sent=coalesce(
				(SELECT max(e.sent) FROM message_edit e WHERE e.message=m.id),m.sent))),
		EXISTS(SELECT 1 FROM hub_manual_unread WHERE owner=?1 AND peer=?2))`,
		n.owner, n.peer).Scan(&unread)
	return unread, err
}

type hubJob struct {
	notification
	revision int64
	alert    bool
	remove   bool
}

func (a *account) seedHub(ctx context.Context, owner string) error {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO hub_migrated VALUES(?)", owner)
	if err != nil {
		return err
	}
	added, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if added != 0 {
		if _, err = tx.ExecContext(ctx, "DELETE FROM hub_item WHERE owner=? AND peer='test'", owner); err != nil {
			return err
		}
		// Recover conversations that used the old generic alert as well as existing Hub entries.
		_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO hub_pending(owner,peer,revision,alert)
			SELECT owner,peer,1,0 FROM hub_item WHERE owner=?1
			UNION SELECT m.owner,m.peer,1,0 FROM live_message m
			WHERE m.owner=?1 AND m.sender<>m.owner AND NOT EXISTS (
			 SELECT 1 FROM incoming_read r WHERE r.owner=m.owner AND r.sender=m.sender
			 AND r.sent=coalesce((SELECT max(e.sent) FROM message_edit e WHERE e.message=m.id),m.sent))`, owner)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (a *account) nextHubJob(ctx context.Context, owner string) (hubJob, error) {
	job := hubJob{notification: notification{owner: owner}}
	err := a.db.QueryRowContext(ctx, `SELECT peer,revision,alert,remove_item FROM hub_pending WHERE owner=?
		ORDER BY remove_item DESC,alert DESC,rowid LIMIT 1`, owner).Scan(&job.peer, &job.revision, &job.alert, &job.remove)
	return job, err
}

// Read a current preview after coalescing a burst, including after a service restart.
func (a *account) hubPreview(ctx context.Context, n *notification, lang language) error {
	var sender, body string
	var pointer []byte
	err := a.db.QueryRowContext(ctx, `SELECT m.sender,m.body,m.timeline_at,
		(SELECT pointer FROM attachment WHERE message=m.id ORDER BY id LIMIT 1)
		FROM live_message m WHERE m.owner=? AND m.peer=? AND m.sender<>m.owner
		ORDER BY m.timeline_at DESC,m.id DESC LIMIT 1`, n.owner, n.peer).Scan(&sender, &body, &n.sent, &pointer)
	if errors.Is(err, sql.ErrNoRows) {
		return a.db.QueryRowContext(ctx, "SELECT title,body,sent FROM hub_item WHERE owner=? AND peer=?", n.owner, n.peer).
			Scan(&n.title, &n.body, &n.sent)
	}
	if err != nil {
		return err
	}
	n.sender, _ = uuid.Parse(sender)
	m := &signalpb.DataMessage{Body: proto.String(body)}
	var file signalpb.AttachmentPointer
	if len(pointer) > 0 && proto.Unmarshal(pointer, &file) == nil {
		m.Attachments = []*signalpb.AttachmentPointer{&file}
	}
	n.body = messageNotificationBody(m, lang)
	return nil
}

func (a *account) finishHubJob(ctx context.Context, job hubJob, published bool) error {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	n := job.notification
	if job.remove {
		if _, err = tx.ExecContext(ctx, "DELETE FROM hub_item WHERE owner=? AND peer=?", n.owner, n.peer); err != nil {
			return err
		}
	} else if published && !strings.Contains(n.peer, missedCallKey) {
		_, err = tx.ExecContext(ctx, `INSERT INTO hub_item(owner,peer,title,body,sent,unread)
		VALUES(?,?,?,?,?,?) ON CONFLICT(owner,peer) DO UPDATE SET
		title=excluded.title,body=excluded.body,sent=excluded.sent,unread=excluded.unread`,
			n.owner, n.peer, n.title, n.body, n.sent, n.unread)
		if err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM hub_pending WHERE owner=? AND peer=? AND revision=?", n.owner, n.peer, job.revision)
	if err != nil {
		return err
	}
	return tx.Commit()
}
