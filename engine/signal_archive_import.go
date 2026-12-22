package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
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

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/libsignalgo"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/backuppb"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/types"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

const maxSignalHistory = 1 << 30

var errSignalFolder = errors.New("Wybierz plik main lub metadata z folderu kopii Signal.")

type signalHistoryResult struct {
	backupResult
	Skipped int64 `json:"skipped"`
	media   signalHistoryMedia
}

type signalHistoryMedia struct {
	transit, backupOnly, noLocator, restored int64
}

type signalFrameSource func(func(*backuppb.Frame) error) error

func (a *account) openSignalSnapshot(path string) (*os.Root, string, error) {
	path, err := a.backupPath(path, true)
	if err != nil {
		return nil, "", err
	}
	if base := filepath.Base(path); base == "main" || base == "metadata" {
		path = filepath.Dir(path)
	}
	snapshot := filepath.Base(path)
	if !strings.HasPrefix(snapshot, signalSnapshotPrefix) {
		return nil, "", errSignalFolder
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	return root, snapshot, err
}

func (a *account) importSignalBackup(ctx context.Context, cli *signalmeow.Client, r command) (signalHistoryResult, error) {
	var result signalHistoryResult
	meter := a.startFileImport(r.Owner, false)
	defer meter.publish(historyImportProgress{})
	key := signalRecoveryKey(r.Password)
	if key == "" {
		return result, errSignalRecoveryKey
	}
	root, snapshot, err := a.openSignalSnapshot(r.Path)
	if err != nil {
		return result, err
	}
	defer root.Close()
	keys, backup, err := signalKeys(key, cli.Store.ACIServiceID())
	if err != nil {
		return result, err
	}
	metadata, err := root.Open(filepath.Join(snapshot, "metadata"))
	if err != nil {
		return result, errSignalFolder
	}
	raw, err := io.ReadAll(io.LimitReader(metadata, 4097))
	metadata.Close()
	if err != nil || len(raw) > 4096 {
		return result, errBackupInvalid
	}
	id, err := signalMetadataID(raw, backup)
	if err != nil || !bytes.Equal(id, keys.id[:]) {
		return result, errBackupInvalid
	}
	source, err := root.Open(filepath.Join(snapshot, "main"))
	if err != nil {
		return result, errSignalFolder
	}
	defer source.Close()
	stage, err := os.MkdirTemp(a.dir, ".backup-work-")
	if err != nil {
		return result, err
	}
	defer os.RemoveAll(stage)
	gz, err := os.Create(filepath.Join(stage, "history.gz"))
	if err != nil {
		return result, err
	}
	defer gz.Close()
	reportBackup(r, "backupVerify", 0, 0)
	info, err := source.Stat()
	if err != nil {
		return result, err
	}
	meter.report("verifying", 0, info.Size())
	if err = openSignalEnvelope(ctx, gz, countedImportFile{source, meter}, maxSignalHistory, keys.cipher[:], keys.mac[:]); err != nil {
		return result, err
	}
	total, err := gz.Seek(0, io.SeekCurrent)
	if err != nil {
		return result, err
	}
	if _, err = gz.Seek(0, io.SeekStart); err != nil {
		return result, err
	}
	reportBackup(r, "backupRestore", 0, 0)
	meter.report("importing", 0, total)
	return a.mergeSignalHistory(ctx, r.Owner, meter.counted(func(visit func(*backuppb.Frame) error) error {
		return readSignalFrames(backupReader{ctx, countedImportFile{gz, meter}}, visit)
	}), root, stage)
}

type signalImporter struct {
	*historyImportSQL
	dir, owner string
	stage      string
	media      *os.Root
	recipients map[uint64]string
	chats      map[uint64]string
	created    []string
	result     signalHistoryResult
}

func (a *account) mergeSignalHistory(ctx context.Context, owner string, read signalFrameSource, media *os.Root, stage string) (signalHistoryResult, error) {
	a.photoCommit.Lock()
	defer a.photoCommit.Unlock()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return signalHistoryResult{}, err
	}
	defer tx.Rollback()
	i := signalImporter{historyImportSQL: newHistoryImportSQL(ctx, tx), dir: a.dir, owner: owner, stage: stage, media: media,
		recipients: make(map[uint64]string), chats: make(map[uint64]string)}
	if err = beginConversationRebuild(ctx, tx); err == nil {
		err = read(i.frame)
	}
	if err == nil {
		err = finishConversationRebuild(ctx, tx, owner)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		for _, path := range i.created {
			_ = os.Remove(path)
		}
		return signalHistoryResult{}, err
	}
	a.changed()
	return i.result, nil
}

func (i *signalImporter) frame(frame *backuppb.Frame) error {
	switch item := frame.Item.(type) {
	case *backuppb.Frame_Recipient:
		return i.recipient(item.Recipient)
	case *backuppb.Frame_Chat:
		c := item.Chat
		if peer := i.recipients[c.RecipientId]; peer != "" {
			i.chats[c.Id] = peer
			if c.GetExpirationTimerMs() > 0 {
				return i.exec("INSERT OR IGNORE INTO chat_timer VALUES(?,?,?,?)",
					i.owner, peer, c.GetExpirationTimerMs()/1000, c.ExpireTimerVersion)
			}
		}
	case *backuppb.Frame_ChatItem:
		return i.message(item.ChatItem)
	}
	return nil
}

func signalArchiveUUID(raw []byte) string {
	id, err := uuid.FromBytes(raw)
	if err != nil || id == uuid.Nil {
		return ""
	}
	return id.String()
}

func (i *signalImporter) recipient(r *backuppb.Recipient) error {
	switch dst := r.Destination.(type) {
	case *backuppb.Recipient_Self:
		i.recipients[r.Id] = i.owner
	case *backuppb.Recipient_Contact:
		c := dst.Contact
		peer := signalArchiveUUID(c.Aci)
		if pni := signalArchiveUUID(c.Pni); peer == "" && pni != "" {
			peer = "PNI:" + pni
		}
		if peer == "" {
			return nil
		}
		i.recipients[r.Id] = peer
		phone := ""
		if c.GetE164() > 0 {
			phone = "+" + strconv.FormatUint(c.GetE164(), 10)
		}
		name := cmp.Or(strings.TrimSpace(c.GetNickname().GetGiven()+" "+c.GetNickname().GetFamily()),
			c.GetSystemNickname(), strings.TrimSpace(c.GetSystemGivenName()+" "+c.GetSystemFamilyName()),
			strings.TrimSpace(c.GetProfileGivenName()+" "+c.GetProfileFamilyName()), c.GetUsername(), phone)
		return i.exec("INSERT OR IGNORE INTO backup_contact VALUES(?,?,?,?)", i.owner, peer, name, phone)
	case *backuppb.Recipient_Group:
		g := dst.Group
		if len(g.MasterKey) != libsignalgo.GroupMasterKeyLength {
			return nil
		}
		id, err := libsignalgo.GroupMasterKey(g.MasterKey).GroupIdentifier()
		if err != nil {
			return err
		}
		gid := types.BytesToGroupIdentifier(id)
		peer := groupPeer(gid)
		i.recipients[r.Id] = peer
		if err = i.exec("INSERT OR IGNORE INTO signalmeow_groups(account_id,group_identifier,master_key) VALUES(?,?,?)",
			i.owner, gid, base64.StdEncoding.EncodeToString(g.MasterKey)); err != nil {
			return err
		}
		s := g.GetSnapshot()
		joined, admin := "unknown", false
		for _, member := range s.GetMembers() {
			aci := signalArchiveUUID(member.GetUserId())
			if aci == i.owner {
				joined, admin = "member", member.GetRole() == backuppb.Group_Member_ADMINISTRATOR
			}
			if aci != "" {
				if err = i.exec("INSERT OR IGNORE INTO signalberry_group_member(owner,peer,member) VALUES(?,?,?)", i.owner, peer, aci); err != nil {
					return err
				}
			}
		}
		return i.exec(`INSERT OR IGNORE INTO signalberry_group(owner,peer,title,joined,seen,revision,admin)
			VALUES(?,?,?,?,?,?,?)`, i.owner, peer, s.GetTitle().GetTitle(), joined, 0, s.GetVersion(), admin)
	}
	return nil
}

func (i *signalImporter) message(m *backuppb.ChatItem) error {
	peer, sender := i.chats[m.ChatId], i.recipients[m.AuthorId]
	if peer == "" || !validReceiptTime(m.DateSent) || m.GetExpiresInMs() != 0 || m.Sms {
		i.result.Skipped++
		return nil
	}
	if sender == "" && m.GetOutgoing() != nil {
		sender = i.owner
	}
	if update := m.GetUpdateMessage(); update != nil {
		return i.update(peer, m.DateSent, update)
	}
	if sender == "" || m.DirectionalDetails == nil {
		i.result.Skipped++
		return nil
	}
	standard, poll := m.GetStandardMessage(), m.GetPoll()
	if standard == nil && poll == nil {
		i.result.Skipped++
		return nil
	}
	sent, body := m.DateSent, standard.GetText().GetBody()
	if poll != nil {
		body = poll.Question
	}
	originalBody := body
	for _, revision := range m.Revisions {
		if validReceiptTime(revision.DateSent) && revision.DateSent < sent {
			sent = revision.DateSent
			if original := revision.GetStandardMessage().GetText(); original != nil {
				originalBody = original.Body
			}
		}
	}
	received := cmp.Or(m.GetIncoming().GetDateReceived(), m.GetOutgoing().GetDateReceived(), sent)
	server := m.GetIncoming().GetDateServerSent()
	if !validReceiptTime(received) {
		received = sent
	}
	if server > math.MaxInt64 {
		server = 0
	}
	at := messageTimelineTime(sent, int64(received), server, sender == i.owner)
	message, err := i.messageID(i.owner, peer, sender, sent, originalBody, received, at)
	if err != nil || message == 0 {
		return err
	}
	i.result.Messages++
	if sent != m.DateSent {
		if err = i.exec("INSERT OR IGNORE INTO message_edit VALUES(?,?,?)", message, m.DateSent, body); err != nil {
			return err
		}
	}
	for _, revision := range m.Revisions {
		if text := revision.GetStandardMessage().GetText(); text != nil && revision.DateSent > sent && revision.DateSent < m.DateSent {
			if err = i.exec("INSERT OR IGNORE INTO message_edit VALUES(?,?,?)", message, revision.DateSent, text.Body); err != nil {
				return err
			}
		}
	}
	return i.messageDetails(m, message, peer, sender, sent)
}

func (i *signalImporter) messageDetails(m *backuppb.ChatItem, msg int64, peer, sender string, sent uint64) error {
	standard := m.GetStandardMessage()
	for _, a := range standard.GetAttachments() {
		if err := i.attachment(msg, a); err != nil {
			return err
		}
	}
	if q := standard.GetQuote(); q != nil {
		author, _ := libsignalgo.ServiceIDFromString(i.recipients[q.AuthorId])
		if !author.IsEmpty() {
			quote := &signalpb.DataMessage_Quote{Id: q.TargetSentTimestamp, AuthorAci: proto.String(author.String()), Text: proto.String(q.GetText().GetBody())}
			for _, file := range q.Attachments {
				quote.Attachments = append(quote.Attachments, &signalpb.DataMessage_Quote_QuotedAttachment{ContentType: file.ContentType, FileName: file.FileName})
			}
			raw, err := proto.Marshal(quote)
			if err != nil {
				return err
			}
			if err = i.exec("INSERT OR IGNORE INTO message_quote VALUES(?,?)", msg, raw); err != nil {
				return err
			}
		}
	}
	reactions := standard.GetReactions()
	if p := m.GetPoll(); p != nil {
		var names []string
		for _, opt := range p.Options {
			names = append(names, opt.Option)
		}
		if validPoll(p.Question, names) {
			raw, err := json.Marshal(names)
			if err != nil {
				return err
			}
			if err = i.exec("INSERT OR IGNORE INTO group_poll VALUES(?,?,?)", msg, raw, p.AllowMultiple); err != nil {
				return err
			}
			type pollBallot struct {
				choices []uint32
				count   uint32
			}
			votes := make(map[string]pollBallot)
			for index, option := range p.Options {
				for _, v := range option.Votes {
					peer := i.recipients[v.VoterId]
					if peer == "" {
						continue
					}
					b := votes[peer]
					b.count = max(b.count, v.VoteCount)
					b.choices = append(b.choices, uint32(index))
					votes[peer] = b
				}
			}
			for who, vote := range votes {
				choices, _ := json.Marshal(vote.choices)
				if err = i.exec("INSERT OR IGNORE INTO group_poll_vote VALUES(?,?,?,?,?,?,?,?)",
					i.owner, peer, sender, sent, who, vote.count, m.DateSent, choices); err != nil {
					return err
				}
			}
			if p.HasEnded {
				if err = i.exec("INSERT OR IGNORE INTO group_poll_end VALUES(?,?,?,?,?)", i.owner, peer, sender, sent, m.DateSent); err != nil {
					return err
				}
			}
		}
		reactions = p.GetReactions()
	}
	for _, reaction := range reactions {
		if reactor := i.recipients[reaction.AuthorId]; reactor != "" && validReceiptTime(reaction.SentTimestamp) {
			if err := i.exec("INSERT OR IGNORE INTO message_reaction VALUES(?,?,?,?,?,?,?)",
				i.owner, peer, sender, sent, reactor, reaction.SentTimestamp, reaction.Emoji); err != nil {
				return err
			}
		}
	}
	if pin := m.GetPinDetails(); pin != nil && validReceiptTime(pin.PinnedAtTimestamp) &&
		(pin.GetPinNeverExpires() || pin.GetPinExpiresAtTimestamp() > uint64(time.Now().UnixMilli())) &&
		pin.GetPinExpiresAtTimestamp() <= math.MaxInt64 {
		if err := i.exec("INSERT OR IGNORE INTO message_pin VALUES(?,?,?,?,?,?)", i.owner, peer, sender, sent,
			pin.PinnedAtTimestamp, pin.GetPinExpiresAtTimestamp()); err != nil {
			return err
		}
	}
	if m.GetIncoming().GetRead() {
		if err := i.exec("INSERT OR IGNORE INTO incoming_read VALUES(?,?,?,1)", i.owner, sender, m.DateSent); err != nil {
			return err
		}
	}
	for _, s := range m.GetOutgoing().GetSendStatus() {
		to := i.recipients[s.RecipientId]
		stage := deliverySent
		switch s.DeliveryStatus.(type) {
		case *backuppb.SendStatus_Delivered_:
			stage = deliveryDelivered
		case *backuppb.SendStatus_Read_, *backuppb.SendStatus_Viewed_:
			stage = deliveryRead
		default:
			continue
		}
		if to == "" {
			continue
		}
		if err := i.exec(`INSERT INTO outgoing_receipt VALUES(?,?,?,?)
			ON CONFLICT(owner,recipient,sent) DO UPDATE SET stage=max(stage,excluded.stage)`,
			i.owner, to, m.DateSent, stage); err != nil {
			return err
		}
		if validReceiptTime(s.Timestamp) {
			if err := i.exec("INSERT OR IGNORE INTO outgoing_receipt_time VALUES(?,?,?,?,?)",
				i.owner, to, m.DateSent, stage, s.Timestamp); err != nil {
				return err
			}
		}
	}
	return nil
}

func (i *signalImporter) update(peer string, sent uint64, update *backuppb.ChatUpdateMessage) error {
	if c := update.GetIndividualCall(); c != nil {
		outcome := "completed"
		switch c.State {
		case backuppb.IndividualCall_MISSED, backuppb.IndividualCall_MISSED_NOTIFICATION_PROFILE:
			outcome = "missed"
		case backuppb.IndividualCall_NOT_ACCEPTED:
			outcome = "declined"
		}
		at := c.StartedCallTimestamp
		if !validReceiptTime(at) {
			at = sent
		}
		res, err := i.execute(`INSERT OR IGNORE INTO call_history(owner,peer,call_id,sent,inbound,outcome,seconds)
			VALUES(?,?,?,?,?,?,0)`, i.owner, peer, strconv.FormatUint(cmp.Or(c.GetCallId(), sent), 10), at,
			c.Direction != backuppb.IndividualCall_OUTGOING, outcome)
		if err == nil {
			n, _ := res.RowsAffected()
			i.result.Calls += n
		}
		return err
	}
	return i.groupUpdate(peer, sent, update.GetGroupChange())
}

func (i *signalImporter) attachment(msg int64, a *backuppb.MessageAttachment) error {
	fp := a.GetPointer()
	if fp == nil {
		i.result.Missing++
		i.result.media.noLocator++
		return nil
	}
	loc := fp.GetLocatorInfo()
	p := &signalpb.AttachmentPointer{
		ContentType: fp.ContentType, FileName: fp.FileName, Width: fp.Width, Height: fp.Height, BlurHash: fp.BlurHash,
		AudioWaveform: fp.AudioWaveform, AudioDurationSeconds: fp.AudioDurationSeconds,
		IncrementalMac: fp.IncrementalMac, ChunkSize: fp.IncrementalMacChunkSize,
	}
	source := archiveSourceLinked
	if i.media != nil {
		source = archiveSourceLocal
	}
	if loc != nil {
		p.Size, p.Key = proto.Uint32(loc.Size), loc.Key
		if loc.GetTransitCdnKey() != "" {
			p.AttachmentIdentifier = &signalpb.AttachmentPointer_CdnKey{CdnKey: loc.GetTransitCdnKey()}
			p.CdnNumber = loc.TransitCdnNumber
			p.UploadTimestamp = loc.TransitTierUploadTimestamp
		}
		if loc.MediaTierCdnNumber != nil {
			source |= archiveHasBackupCDN
		}
	}
	if a.GetFlag() == backuppb.MessageAttachment_VOICE_MESSAGE {
		p.Flags = proto.Uint32(voiceFlag)
	}
	var marker []byte
	switch {
	case len(loc.GetEncryptedDigest()) == 32:
		p.Digest = loc.GetEncryptedDigest()
	case len(loc.GetPlaintextHash()) == 32:
		p.Digest = loc.GetPlaintextHash()
		marker = protowire.AppendVarint(protowire.AppendTag(nil, archivePlaintextDigestTag, protowire.VarintType), 1)
	}
	p.ProtoReflect().SetUnknown(protowire.AppendVarint(protowire.AppendTag(marker, archiveAttachmentSourceTag, protowire.VarintType), source))
	if !hasAttachmentIntegrity(p) {
		p.AttachmentIdentifier = nil
	}
	name := fileName(p)
	attachment, stored, err := i.findAttachment(msg, p)
	if err != nil {
		return err
	}
	if attachment == 0 {
		res, err := i.execute("INSERT INTO attachment(message,name,pointer) VALUES(?,?,?)", msg, name, marshalSignalPointer(p))
		if err != nil {
			return err
		}
		attachment, err = res.LastInsertId()
		if err != nil {
			return err
		}
	} else {
		if hasAttachmentTransit(p) && (!hasAttachmentTransit(stored) || p.GetUploadTimestamp() > stored.GetUploadTimestamp()) {
			stored.AttachmentIdentifier, stored.CdnNumber, stored.UploadTimestamp = p.AttachmentIdentifier, p.CdnNumber, p.UploadTimestamp
			if err = i.exec("UPDATE attachment SET pointer=? WHERE id=?", marshalSignalPointer(stored), attachment); err != nil {
				return err
			}
		}
		p = stored
	}
	if i.media != nil && loc != nil && len(loc.LocalKey) == 64 && len(loc.GetPlaintextHash()) == 32 {
		saved, err := i.restoreMedia(msg, attachment, p, loc)
		if err != nil {
			return err
		}
		if saved {
			i.result.Files++
			i.result.media.restored++
			return nil
		}
	}
	if hasAttachmentTransit(p) {
		i.result.Files++
		i.result.media.transit++
	} else {
		i.result.Missing++
		if source&archiveHasBackupCDN != 0 {
			i.result.media.backupOnly++
		} else {
			i.result.media.noLocator++
		}
	}
	return nil
}

func (i *signalImporter) findAttachment(msg int64, pointer *signalpb.AttachmentPointer) (int64, *signalpb.AttachmentPointer, error) {
	stmt, err := i.prepare("SELECT id,pointer FROM attachment WHERE message=? ORDER BY id")
	if err != nil {
		return 0, nil, err
	}
	rows, err := stmt.QueryContext(i.ctx, msg)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var raw []byte
		if err = rows.Scan(&id, &raw); err != nil {
			return 0, nil, err
		}
		stored := &signalpb.AttachmentPointer{}
		if proto.Unmarshal(raw, stored) == nil && stored.GetSize() == pointer.GetSize() && bytes.Equal(stored.Key, pointer.Key) {
			if len(pointer.Key) != 0 || proto.Equal(stored, pointer) {
				return id, stored, nil
			}
		}
	}
	return 0, nil, rows.Err()
}

func marshalSignalPointer(p *signalpb.AttachmentPointer) []byte {
	raw, _ := proto.Marshal(p)
	return raw
}

func (i *signalImporter) restoreMedia(msg, attachment int64, p *signalpb.AttachmentPointer, loc *backuppb.FilePointer_LocatorInfo) (bool, error) {
	path := restoredAttachmentPath(i.dir, msg, attachment, p)
	if f := openBackupMedia(path, int64(loc.Size)); f != nil {
		f.Close()
		return true, nil
	}
	name := signalLocalMediaName(loc.GetPlaintextHash(), loc.LocalKey)
	source, err := i.media.Open(signalLocalMediaPath(name))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer source.Close()
	dst, err := os.CreateTemp(i.stage, "signal-media-")
	if err != nil {
		return false, err
	}
	defer os.Remove(dst.Name())
	defer dst.Close()
	hash := sha256.New()
	writer := &signalMediaWriter{file: dst, hash: hash, left: int64(loc.Size)}
	_, sealedSize := attachmentSizes(int64(loc.Size))
	if err = openSignalEnvelope(i.ctx, writer, source, sealedSize+64<<10, loc.LocalKey[:32], loc.LocalKey[32:]); err != nil {
		return false, err
	}
	if writer.left != 0 || !bytes.Equal(hash.Sum(nil), loc.GetPlaintextHash()) {
		return false, errBackupInvalid
	}
	if err = dst.Close(); err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0700)
	}
	if err == nil {
		err = os.Rename(dst.Name(), path)
	}
	if err == nil {
		i.created = append(i.created, path)
	}
	return err == nil, err
}

type signalMediaWriter struct {
	file io.Writer
	hash io.Writer
	left int64
}

func (w *signalMediaWriter) Write(p []byte) (int, error) {
	count := min(int64(len(p)), w.left)
	prefix := p[:count]
	if _, err := io.MultiWriter(w.file, w.hash).Write(prefix); err != nil {
		return 0, err
	}
	w.left -= count
	return len(p), nil
}

func (i *signalImporter) groupUpdate(peer string, sent uint64, group *backuppb.GroupChangeChatUpdate) error {
	if group == nil || !strings.HasPrefix(peer, "group:") {
		i.result.Skipped++
		return nil
	}
	var events []groupTimelineEvent
	for _, change := range group.Updates {
		switch {
		case change.GetGroupNameUpdate() != nil:
			u := change.GetGroupNameUpdate()
			events = append(events, groupTimelineEvent{Kind: "title", Actor: signalArchiveUUID(u.UpdaterAci), Text: u.GetNewGroupName()})
		case change.GetGroupMemberAddedUpdate() != nil:
			u := change.GetGroupMemberAddedUpdate()
			events = append(events, groupTimelineEvent{Kind: "added", Actor: signalArchiveUUID(u.UpdaterAci), Target: signalArchiveUUID(u.NewMemberAci)})
		case change.GetGroupMemberRemovedUpdate() != nil:
			u := change.GetGroupMemberRemovedUpdate()
			events = append(events, groupTimelineEvent{Kind: "removed", Actor: signalArchiveUUID(u.RemoverAci), Target: signalArchiveUUID(u.RemovedAci)})
		case change.GetGroupMemberJoinedUpdate() != nil:
			u := change.GetGroupMemberJoinedUpdate()
			events = append(events, groupTimelineEvent{Kind: "joined", Target: signalArchiveUUID(u.NewMemberAci)})
		case change.GetGroupMemberLeftUpdate() != nil:
			u := change.GetGroupMemberLeftUpdate()
			events = append(events, groupTimelineEvent{Kind: "left", Target: signalArchiveUUID(u.Aci)})
		default:
			i.result.Skipped++
		}
	}
	if len(events) == 0 {
		return nil
	}
	raw, err := json.Marshal(events)
	if err != nil {
		return fmt.Errorf("encode group history: %w", err)
	}
	return i.exec("INSERT OR IGNORE INTO signalberry_group_event(owner,peer,revision,at,events) VALUES(?,?,?,?,?)",
		i.owner, peer, -int64(sent), sent, raw)
}
