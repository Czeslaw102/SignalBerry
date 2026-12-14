package main

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/libsignalgo"

	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

func (a *account) removeMessage(tx *sql.Tx, owner, peer, sender string, sent uint64) error {
	if sent == 0 {
		return nil
	}
	if _, err := tx.Exec("INSERT OR IGNORE INTO deleted_message VALUES(?,?,?,?)", owner, peer, sender, sent); err != nil {
		return err
	}
	params := []any{owner, peer, sender, sent}
	const target = "SELECT id FROM message WHERE owner=? AND peer=? AND sender=? AND sent=?"
	// Retain the message/attachment ids so neither a delayed command nor a held list
	// delegate can refer to a different message after a deletion.
	for _, statement := range []string{
		"DELETE FROM message_edit WHERE message IN (" + target + ")",
		"DELETE FROM group_poll WHERE message IN (" + target + ")",
		"DELETE FROM group_poll_vote WHERE owner=? AND peer=? AND author=? AND target=?",
		"DELETE FROM group_poll_end WHERE owner=? AND peer=? AND author=? AND target=?",
		"DELETE FROM message_quote WHERE message IN (" + target + ")",
		"DELETE FROM message_reaction WHERE owner=? AND peer=? AND author=? AND target=?",
		"UPDATE message_pin SET expiry=-1 WHERE owner=? AND peer=? AND author=? AND target=?",
		"UPDATE attachment SET name='',pointer=x'' WHERE message IN (" + target + ")",
		"UPDATE message SET body='' WHERE owner=? AND peer=? AND sender=? AND sent=?",
	} {
		if _, err := tx.Exec(statement, params...); err != nil {
			return err
		}
	}
	return nil
}

func (a *account) recordEdit(owner, peer, sender string, edit *signalpb.EditMessage) error {
	dm := edit.GetDataMessage()
	if dm == nil || dm.GetIsViewOnce() || dm.GetExpireTimer() > 0 ||
		dm.GetTimestamp() <= edit.GetTargetSentTimestamp() {
		return nil
	}
	// A subsequent edit may refer to either the original timestamp or the last edit.
	_, err := a.db.Exec(`INSERT OR IGNORE INTO message_edit(message,sent,body)
		SELECT m.id,?1,?2 FROM live_message m
		WHERE m.owner=?3 AND m.peer=?4 AND m.sender=?5 AND (m.sent=?6 OR EXISTS
		  (SELECT 1 FROM message_edit e WHERE e.message=m.id AND e.sent=?6))`,
		dm.GetTimestamp(), mentionDisplay(a.db, owner, dm), owner, peer, sender, edit.GetTargetSentTimestamp())
	return err
}

func (a *account) messageAction(ctx context.Context, cli *signalmeow.Client, r command) error {
	var sender, body string
	var sent, latest uint64
	var edits int
	err := a.db.QueryRowContext(ctx, `SELECT m.sender,m.sent,m.body,
		coalesce((SELECT max(sent) FROM message_edit WHERE message=m.id),m.sent),
		(SELECT count(*) FROM message_edit WHERE message=m.id)
		FROM live_message m WHERE m.owner=? AND m.peer=? AND m.id=?`,
		r.Owner, r.Peer, r.Message).Scan(&sender, &sent, &body, &latest, &edits)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("Wiadomość nie jest już dostępna.")
	}
	if err != nil {
		return err
	}
	if r.Op == "deleteLocal" {
		return a.deleteLocalMessage(ctx, r.Owner, r.Peer, sender, sent)
	}
	group, groupChat := groupID(r.Peer)
	adminDelete := sender != r.Owner && r.Op == "deleteAll" && groupChat
	if sender != r.Owner && !adminDelete {
		return errors.New("Ta operacja dotyczy własnych wiadomości.")
	}
	now := time.Now()
	if now.Sub(time.UnixMilli(int64(sent))) >= 24*time.Hour && (r.Op != "edit" || r.Peer != r.Owner) {
		return errors.New("Od wysłania wiadomości minęły 24 godziny.")
	}
	target, err := a.sendDestination(ctx, cli, r.Owner, r.Peer)
	if err != nil {
		return err
	}
	stamp := max(uint64(now.UnixMilli()), latest+1)
	if r.Op == "deleteAll" {
		dm := &signalpb.DataMessage{Timestamp: proto.Uint64(stamp)}
		if adminDelete {
			cli.GroupCache.Delete(group)
			g, _, err := cli.RetrieveGroupByID(ctx, group, 0)
			if err != nil {
				return err
			}
			_, admin := groupMemberState(g, cli.Store.ACI, libsignalgo.EmptyServiceID)
			if !admin {
				return errors.New("Brak uprawnień do zmiany ustawień grupy.")
			}
			author, err := uuid.Parse(sender)
			if err != nil {
				return err
			}
			dm.AdminDelete = &signalpb.DataMessage_AdminDelete{TargetAuthorAciBinary: author[:], TargetSentTimestamp: proto.Uint64(sent)}
		} else {
			dm.Delete = &signalpb.DataMessage_Delete{TargetSentTimestamp: proto.Uint64(sent)}
		}
		if err = a.sendChatContent(ctx, cli, r.Peer, target, signalmeow.WrapDataMessage(dm)); err != nil {
			return err
		}
		if adminDelete {
			return a.deleteLocalMessage(ctx, r.Owner, r.Peer, sender, sent)
		}
		return a.record(r.Owner, r.Peer, r.Owner, dm)
	}
	if strings.TrimSpace(r.Text) == "" || len(r.Text) > 12<<10 || body == "" {
		return errors.New("Wpisz tekst wiadomości do 12 KiB.")
	}
	if r.Text == body {
		return nil
	}
	if edits >= 10 && r.Peer != r.Owner {
		return errors.New("Wykorzystano 10 edycji tej wiadomości.")
	}
	files, err := a.db.QueryContext(ctx, "SELECT pointer FROM attachment WHERE message=? ORDER BY id", r.Message)
	if err != nil {
		return err
	}
	dm := &signalpb.DataMessage{Timestamp: proto.Uint64(stamp), Body: proto.String(r.Text)}
	for files.Next() {
		var raw []byte
		p := &signalpb.AttachmentPointer{}
		if err = files.Scan(&raw); err == nil {
			err = proto.Unmarshal(raw, p)
		}
		if err != nil {
			files.Close()
			return err
		}
		dm.Attachments = append(dm.Attachments, p)
	}
	files.Close()
	if err = files.Err(); err != nil {
		return err
	}
	var rawQuote []byte
	err = a.db.QueryRowContext(ctx, "SELECT quote FROM message_quote WHERE message=?", r.Message).Scan(&rawQuote)
	if err == nil {
		dm.Quote = &signalpb.DataMessage_Quote{}
		if err = proto.Unmarshal(rawQuote, dm.Quote); err != nil {
			return err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	edit := &signalpb.EditMessage{TargetSentTimestamp: proto.Uint64(latest), DataMessage: dm}
	if err = a.sendChatContent(ctx, cli, r.Peer, target, signalmeow.WrapEditMessage(edit)); err != nil {
		return err
	}
	return a.recordEdit(r.Owner, r.Peer, r.Owner, edit)
}

func sendError(err error) error {
	if err != nil {
		return err
	}
	return errors.New("Signal nie potwierdził wysłania.")
}

func (a *account) deleteLocalMessage(ctx context.Context, owner, peer, sender string, sent uint64) error {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = a.removeMessage(tx, owner, peer, sender, sent); err != nil {
		return err
	}
	if err = tx.Commit(); err == nil {
		a.forgetPhotos(owner, peer, sender, sent)
	}
	return err
}
