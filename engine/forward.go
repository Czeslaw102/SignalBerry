package main

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"time"

	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/proto"
)

func (a *account) forward(ctx context.Context, cli *signalmeow.Client, r command, uploadLimit int64) error {
	stamp := r.sendTime(time.Now())
	var body string
	if err := a.db.QueryRowContext(ctx, "SELECT body FROM live_message WHERE owner=? AND peer=? AND id=?",
		r.Owner, r.Peer, r.Message).Scan(&body); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("Wiadomość do przekazania jest niedostępna.")
		}
		return err
	}
	target, err := a.sendDestination(ctx, cli, r.Owner, r.Destination)
	if err != nil {
		return err
	}
	rows, err := a.db.QueryContext(ctx, "SELECT id FROM attachment WHERE message=? ORDER BY id", r.Message)
	if err != nil {
		return err
	}
	var files []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		files = append(files, id)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	m := &signalpb.DataMessage{Timestamp: proto.Uint64(stamp), Body: proto.String(body)}
	for _, id := range files {
		r.Attachment = id
		p, err := a.forwardAttachment(ctx, cli, r, uploadLimit)
		if err != nil {
			return err
		}
		m.Attachments = append(m.Attachments, p)
	}
	if body == "" && len(m.Attachments) == 0 {
		return errors.New("Wiadomość do przekazania jest niedostępna.")
	}
	var live int
	if err = a.db.QueryRowContext(ctx, "SELECT 1 FROM live_message WHERE owner=? AND peer=? AND id=?",
		r.Owner, r.Peer, r.Message).Scan(&live); err != nil {
		return errors.New("Wiadomość do przekazania jest niedostępna.")
	}
	return a.sendData(ctx, cli, r.Owner, r.Destination, target, m)
}

func (a *account) forwardAttachment(ctx context.Context, cli *signalmeow.Client, r command, uploadLimit int64) (*signalpb.AttachmentPointer, error) {
	message, p, _, err := a.attachment(ctx, r.Owner, r)
	if err != nil {
		return nil, err
	}
	size := int64(p.GetSize())
	if size <= 0 || len(p.GetKey()) != 64 || len(p.GetDigest()) != 32 {
		return nil, errors.New("Załącznik nie jest już dostępny.")
	}
	if size > uploadLimit {
		return nil, attachmentSizeError(uploadLimit)
	}
	if restored := openBackupMedia(restoredAttachmentPath(a.dir, message, r.Attachment, p), size); restored != nil {
		defer restored.Close()
		return a.uploadMedia(ctx, snapshotAttachmentConnection(cli), restored, size, uploadLimit, p, nil)
	}
	f, err := os.CreateTemp(a.dir, "forward-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = a.downloadStoredAttachment(ctx, p, f); err != nil {
		return nil, err
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return a.uploadMedia(ctx, snapshotAttachmentConnection(cli), f, size, uploadLimit, p, nil)
}
