package main

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/libsignalgo"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

const messageDetailSchema = `
CREATE TABLE IF NOT EXISTS message_quote (
 message INTEGER PRIMARY KEY REFERENCES message(id) ON DELETE CASCADE, quote BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS message_reaction (
 owner TEXT NOT NULL, peer TEXT NOT NULL, author TEXT NOT NULL, target INTEGER NOT NULL,
 reactor TEXT NOT NULL, stamp INTEGER NOT NULL, emoji TEXT NOT NULL,
 PRIMARY KEY(owner,peer,author,target,reactor));
CREATE TABLE IF NOT EXISTS message_pin (
 owner TEXT NOT NULL, peer TEXT NOT NULL, author TEXT NOT NULL, target INTEGER NOT NULL,
 stamp INTEGER NOT NULL, expiry INTEGER NOT NULL,
 PRIMARY KEY(owner,peer,author,target));
`

type quotePreview struct {
	Own  bool   `json:"own"`
	Text string `json:"text"`
}

type reaction struct {
	Emoji string `json:"emoji"`
	Own   bool   `json:"own"`
}

type pinnedMessage struct {
	ID     int64  `json:"id"`
	Expiry int64  `json:"expiry"`
	Text   string `json:"text"`
}

func authorACI(binary []byte, text string) string {
	id, err := uuid.FromBytes(binary)
	if len(binary) == 0 {
		id, err = uuid.Parse(text)
	}
	if err != nil || id == uuid.Nil {
		return ""
	}
	return id.String()
}

func (a *account) makeQuote(ctx context.Context, owner, peer string, id int64) (*signalpb.DataMessage_Quote, error) {
	var sender, body string
	var sent uint64
	err := a.db.QueryRowContext(ctx, "SELECT sender, body, sent FROM live_message WHERE owner=? AND peer=? AND id=?",
		owner, peer, id).Scan(&sender, &body, &sent)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New("Cytowana wiadomość jest niedostępna.")
	}
	if err != nil {
		return nil, err
	}
	aci, err := uuid.Parse(sender)
	if err != nil {
		return nil, errors.New("Signal nie udostępnił identyfikatora autora tej wiadomości.")
	}
	q := &signalpb.DataMessage_Quote{Id: proto.Uint64(sent), AuthorAci: proto.String(sender),
		AuthorAciBinary: aci[:], Text: proto.String(body), Type: signalpb.DataMessage_Quote_NORMAL.Enum()}
	var name string
	var raw []byte
	err = a.db.QueryRowContext(ctx, "SELECT name,pointer FROM attachment WHERE message=? ORDER BY id LIMIT 1", id).Scan(&name, &raw)
	if err == nil {
		var p signalpb.AttachmentPointer
		if err = proto.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		q.Attachments = []*signalpb.DataMessage_Quote_QuotedAttachment{{
			ContentType: proto.String(p.GetContentType()), FileName: proto.String(name),
		}}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	return q, nil
}

func (a *account) recordDetail(tx *sql.Tx, owner, peer, sender string, m *signalpb.DataMessage) (bool, error) {
	stamp := m.GetTimestamp()
	if r := m.GetReaction(); r != nil {
		author := authorACI(r.GetTargetAuthorAciBinary(), r.GetTargetAuthorAci())
		if author == "" || stamp == 0 || r.GetTargetSentTimestamp() == 0 || len(r.GetEmoji()) > 128 || r.GetEmoji() == "" {
			return true, nil
		}
		emoji := r.GetEmoji()
		if r.GetRemove() {
			// A removal of an older emoji must not clear a newer replacement.
			_, err := tx.Exec(`INSERT INTO message_reaction VALUES(?,?,?,?,?,?,'')
				ON CONFLICT(owner,peer,author,target,reactor) DO UPDATE SET stamp=excluded.stamp,emoji=''
				WHERE excluded.stamp>message_reaction.stamp AND (message_reaction.emoji=? OR message_reaction.emoji='')`,
				owner, peer, author, r.GetTargetSentTimestamp(), sender, stamp, emoji)
			return true, err
		}
		_, err := tx.Exec(`INSERT INTO message_reaction VALUES(?,?,?,?,?,?,?)
			ON CONFLICT(owner,peer,author,target,reactor) DO UPDATE SET stamp=excluded.stamp,emoji=excluded.emoji
			WHERE excluded.stamp>message_reaction.stamp`, owner, peer, author, r.GetTargetSentTimestamp(), sender, stamp, emoji)
		return true, err
	}
	var author string
	var target uint64
	var expiry int64 = -1 // removal
	if p := m.GetPinMessage(); p != nil {
		author, target = authorACI(p.GetTargetAuthorAciBinary(), ""), p.GetTargetSentTimestamp()
		if p.GetPinDurationForever() {
			expiry = 0
		} else if p.GetPinDurationSeconds() != 0 && stamp > 0 && stamp < 1<<62 {
			expiry = int64(stamp) + int64(p.GetPinDurationSeconds())*1000
		} else {
			return true, nil
		}
	} else if p := m.GetUnpinMessage(); p != nil {
		author, target = authorACI(p.GetTargetAuthorAciBinary(), ""), p.GetTargetSentTimestamp()
	} else {
		return false, nil
	}
	if author == "" || target == 0 || stamp == 0 {
		return true, nil
	}
	_, err := tx.Exec(`INSERT INTO message_pin VALUES(?,?,?,?,?,?)
		ON CONFLICT(owner,peer,author,target) DO UPDATE SET stamp=excluded.stamp,expiry=excluded.expiry
		WHERE excluded.stamp>message_pin.stamp`, owner, peer, author, target, stamp, expiry)
	if err != nil || expiry < 0 {
		return true, err
	}
	// Discard replaced pins permanently, including when the newest pin later expires.
	_, err = tx.Exec(`UPDATE message_pin SET expiry=-1
		WHERE rowid IN (SELECT rowid FROM message_pin WHERE owner=? AND peer=? AND (expiry=0 OR expiry>?)
		ORDER BY stamp DESC,rowid DESC LIMIT -1 OFFSET 3)`, owner, peer, time.Now().UnixMilli())
	return true, err
}

func (a *account) pinned(ctx context.Context, owner, peer string) ([]pinnedMessage, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT m.id,p.expiry,coalesce(nullif(m.body,''),(SELECT name FROM attachment
		WHERE message=m.id ORDER BY id LIMIT 1),'')
		FROM message_pin p JOIN live_message m ON m.owner=p.owner AND m.peer=p.peer AND m.sender=p.author AND m.sent=p.target
		WHERE p.owner=? AND p.peer=? AND (p.expiry=0 OR p.expiry>?) ORDER BY p.stamp LIMIT 3`, owner, peer, time.Now().UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	pins := []pinnedMessage{}
	for rows.Next() {
		var p pinnedMessage
		if err = rows.Scan(&p.ID, &p.Expiry, &p.Text); err != nil {
			return nil, err
		}
		pins = append(pins, p)
	}
	return pins, rows.Err()
}

func (a *account) sendDetail(ctx context.Context, cli *signalmeow.Client, peer libsignalgo.ServiceID, r command) error {
	var sender string
	var sent uint64
	if err := a.db.QueryRowContext(ctx, "SELECT sender,sent FROM live_message WHERE owner=? AND peer=? AND id=?",
		r.Owner, peer.String(), r.Message).Scan(&sender, &sent); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("Wiadomość nie jest już dostępna.")
		}
		return err
	}
	aci, err := uuid.Parse(sender)
	if err != nil {
		return errors.New("Signal nie udostępnił identyfikatora autora tej wiadomości.")
	}
	target, err := a.verifiedDestination(ctx, cli, peer)
	if err != nil {
		return err
	}
	m := &signalpb.DataMessage{Timestamp: proto.Uint64(uint64(time.Now().UnixMilli()))}
	switch r.Op {
	case "react":
		if r.Text == "" || len(r.Text) > 128 {
			return errors.New("Wybierz emoji reakcji.")
		}
		m.Reaction = &signalpb.DataMessage_Reaction{Emoji: proto.String(r.Text), Remove: proto.Bool(r.Remove),
			TargetAuthorAci: proto.String(sender), TargetAuthorAciBinary: aci[:], TargetSentTimestamp: proto.Uint64(sent)}
	case "pin":
		p := &signalpb.DataMessage_PinMessage{TargetAuthorAciBinary: aci[:], TargetSentTimestamp: proto.Uint64(sent)}
		switch r.Value {
		case 0:
			p.PinDuration = &signalpb.DataMessage_PinMessage_PinDurationForever{PinDurationForever: true}
		case 86400, 604800, 2592000:
			p.PinDuration = &signalpb.DataMessage_PinMessage_PinDurationSeconds{PinDurationSeconds: uint32(r.Value)}
		default:
			return errors.New("Wybierz czas przypięcia wiadomości.")
		}
		m.PinMessage = p
	case "unpin":
		m.UnpinMessage = &signalpb.DataMessage_UnpinMessage{TargetAuthorAciBinary: aci[:], TargetSentTimestamp: proto.Uint64(sent)}
	}
	res := cli.SendMessage(ctx, target, signalmeow.WrapDataMessage(m))
	if !res.WasSuccessful {
		return sendError(res.Error)
	}
	return a.record(r.Owner, peer.String(), r.Owner, m)
}
