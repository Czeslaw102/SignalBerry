package main

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"go.mau.fi/mautrix-signal/pkg/libsignalgo"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/backuppb"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"google.golang.org/protobuf/encoding/protodelim"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

type signalExportResult struct {
	signalHistoryResult
	Folder      string `json:"folder"`
	RecoveryKey string `json:"recoveryKey"`
}

func (a *account) exportSignalBackup(ctx context.Context, cli *signalmeow.Client, r command, online bool) (signalExportResult, error) {
	var result signalExportResult
	recovery := cli.Store.AccountEntropyPool
	mediaKey := cli.Store.MediaRootBackupKey
	profile := cli.Store.AccountRecord.GetProfileKey()
	if len(profile) != libsignalgo.ProfileKeyLength {
		self, err := cli.Store.RecipientStore.LoadAndUpdateRecipient(ctx, cli.Store.ACI, cli.Store.PNI, nil)
		if err == nil && self != nil && self.Profile.Key != (libsignalgo.ProfileKey{}) {
			profile = self.Profile.Key[:]
		}
	}
	if signalRecoveryKey(string(recovery)) == "" || mediaKey == nil || len(profile) != libsignalgo.ProfileKeyLength {
		return result, errSignalExportKey
	}
	keys, backup, err := signalKeys(recovery, cli.Store.ACIServiceID())
	if err != nil {
		return result, err
	}
	path, err := a.backupPath(r.Path, false)
	if err != nil {
		return result, err
	}
	parent := filepath.Dir(path)
	stamp := time.Now().UTC().Format("2006-01-02-15-04-05")
	target := filepath.Join(parent, "SignalBerry-"+stamp)
	stage, err := os.MkdirTemp(parent, ".signalberry-export-")
	if err != nil {
		return result, err
	}
	defer os.RemoveAll(stage)
	private, err := os.MkdirTemp(a.dir, ".backup-work-")
	if err != nil {
		return result, err
	}
	defer os.RemoveAll(private)
	root := filepath.Join(stage, signalArchiveDirectory)
	snapshot := filepath.Join(root, signalSnapshotPrefix+stamp)
	for _, folder := range []string{snapshot, filepath.Join(root, "files")} {
		if err = os.MkdirAll(folder, 0755); err != nil {
			return result, err
		}
	}
	data, err := makeSignalMetadata(backup, keys.id)
	if err != nil {
		return result, err
	}
	if err = os.WriteFile(filepath.Join(snapshot, "metadata"), data, 0644); err != nil {
		return result, err
	}
	gz, err := os.Create(filepath.Join(private, "history.gz"))
	if err != nil {
		return result, err
	}
	defer gz.Close()
	files, err := os.OpenFile(filepath.Join(snapshot, "files"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return result, err
	}
	compressed := gzip.NewWriter(gz)
	exporter := signalExporter{ctx: ctx, account: a, command: r, stage: private, root: root, online: online,
		frames: compressed, files: files, peers: make(map[string]uint64), chats: make(map[string]uint64)}
	reportBackup(r, "backupHistory", 0, 0)
	err = exporter.export(profile, mediaKey[:], cli.Store.AccountRecord.GetPhoneNumberSharingMode())
	if err = errors.Join(err, compressed.Close(), files.Close()); err != nil {
		return result, err
	}
	info, err := gz.Stat()
	if err != nil {
		return result, err
	}
	if info.Size() >= maxSignalHistory {
		return result, errBackupFS
	}
	if _, err = gz.Seek(0, io.SeekStart); err != nil {
		return result, err
	}
	reportBackup(r, "backupEncrypt", 0, 0)
	main, err := os.OpenFile(filepath.Join(snapshot, "main"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return result, err
	}
	// The gzip stream can be followed by zero padding inside the envelope.
	padded, _ := attachmentSizes(info.Size())
	err = sealSignalArchive(ctx, main, gz, info.Size(), padded-info.Size(), keys.cipher[:], keys.mac[:])
	if err = errors.Join(err, main.Sync(), main.Close()); err != nil {
		return result, err
	}
	if err = ctx.Err(); err != nil {
		return result, err
	}
	reportBackup(r, "backupVerify", 0, 0)
	if err = validateSignalExport(ctx, filepath.Join(snapshot, "main"), recovery, cli.Store.ACIServiceID()); err != nil {
		return result, err
	}
	if _, err = os.Lstat(target); err == nil {
		return result, errBackupExists
	}
	if err = os.Chmod(stage, 0755); err != nil {
		return result, err
	}
	if err = os.Rename(stage, target); err != nil {
		return result, err
	}
	return signalExportResult{exporter.result, filepath.Join(target, signalArchiveDirectory), string(recovery)}, nil
}

type signalExporter struct {
	ctx     context.Context
	account *account
	command command
	stage   string
	root    string
	online  bool
	frames  io.Writer
	files   io.Writer
	peers   map[string]uint64
	chats   map[string]uint64
	tx      *sql.Tx
	result  signalHistoryResult
}

func (e *signalExporter) send(m proto.Message) error {
	if err := e.ctx.Err(); err != nil {
		return err
	}
	if proto.Size(m) > maxBackupRecord {
		return errBackupInvalid
	}
	_, err := protodelim.MarshalTo(e.frames, m)
	return err
}

func (e *signalExporter) export(profile, mediaKey []byte, sharing signalpb.AccountRecord_PhoneNumberSharingMode) error {
	tx, err := e.account.snapshots.BeginTx(e.ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	e.tx = tx
	if err = e.send(&backuppb.BackupInfo{Version: 1, BackupTimeMs: uint64(time.Now().UnixMilli()),
		MediaRootBackupKey: mediaKey, CurrentAppVersion: "SignalBerry"}); err != nil {
		return err
	}
	settings := &backuppb.AccountData_AccountSettings{
		PhoneNumberSharingMode:  backuppb.AccountData_NOBODY,
		DefaultSentMediaQuality: backuppb.AccountData_STANDARD,
		AppTheme:                backuppb.AccountData_SYSTEM,
		CallsUseLessDataSetting: backuppb.AccountData_MOBILE_DATA_ONLY,
	}
	if sharing == signalpb.AccountRecord_EVERYBODY {
		settings.PhoneNumberSharingMode = backuppb.AccountData_EVERYBODY
	}
	settings.ReadReceipts, _ = e.account.readPolicy(e.ctx, e.command.Owner)
	if err = e.send(&backuppb.Frame{Item: &backuppb.Frame_Account{Account: &backuppb.AccountData{
		ProfileKey: profile, AccountSettings: settings,
	}}}); err != nil {
		return err
	}
	if err = e.exportRecipients(); err != nil {
		return err
	}
	if err = e.exportTimeline(); err != nil {
		return err
	}
	return tx.Commit()
}

func (e *signalExporter) exportRecipients() error {
	owner := e.command.Owner
	e.peers[owner] = 1
	if err := e.send(&backuppb.Frame{Item: &backuppb.Frame_Recipient{Recipient: &backuppb.Recipient{
		Id: 1, Destination: &backuppb.Recipient_Self{Self: &backuppb.Self{}},
	}}}); err != nil {
		return err
	}
	rows, err := e.tx.QueryContext(e.ctx, `SELECT peer FROM live_message WHERE owner=?1
		UNION SELECT sender FROM live_message WHERE owner=?1
		UNION SELECT peer FROM call_history WHERE owner=?1
		UNION SELECT peer FROM backup_contact WHERE owner=?1
		UNION SELECT reactor FROM message_reaction WHERE owner=?1
		UNION SELECT voter FROM group_poll_vote WHERE owner=?1
		UNION SELECT recipient FROM outgoing_receipt WHERE owner=?1
		UNION SELECT member FROM signalberry_group_member WHERE owner=?1
		UNION SELECT aci_uuid FROM signalmeow_recipients WHERE account_id=?1 AND coalesce(aci_uuid,'')<>''
		UNION SELECT 'PNI:'||pni_uuid FROM signalmeow_recipients WHERE account_id=?1 AND coalesce(aci_uuid,'')='' AND coalesce(pni_uuid,'')<>''
		ORDER BY 1`, owner)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var peer string
		if err = rows.Scan(&peer); err != nil {
			return err
		}
		if peer == owner {
			continue
		}
		recipient, err := e.exportRecipient(peer)
		if err != nil {
			return err
		}
		if recipient != nil {
			recipient.Id = uint64(len(e.peers) + 1)
			e.peers[peer] = recipient.Id
			if err = e.send(&backuppb.Frame{Item: &backuppb.Frame_Recipient{Recipient: recipient}}); err != nil {
				return err
			}
		}
	}
	return rows.Err()
}

func (e *signalExporter) exportRecipient(peer string) (*backuppb.Recipient, error) {
	if gid, ok := groupID(peer); ok {
		var master, title string
		var version uint32
		var admin bool
		err := e.tx.QueryRowContext(e.ctx, `SELECT k.master_key,coalesce(g.title,''),coalesce(g.revision,0),coalesce(g.admin,0)
			FROM signalmeow_groups k LEFT JOIN signalberry_group g ON g.owner=k.account_id AND g.peer=?3
			WHERE k.account_id=?1 AND k.group_identifier=?2`, e.command.Owner, gid, peer).Scan(&master, &title, &version, &admin)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		key, _ := base64.StdEncoding.DecodeString(master)
		if len(key) != libsignalgo.GroupMasterKeyLength {
			return nil, nil
		}
		snapshot := &backuppb.Group_GroupSnapshot{Version: version, AccessControl: &backuppb.Group_AccessControl{}}
		if title != "" {
			snapshot.Title = &backuppb.Group_GroupAttributeBlob{Content: &backuppb.Group_GroupAttributeBlob_Title{Title: title}}
		}
		members, err := e.tx.QueryContext(e.ctx, "SELECT member FROM signalberry_group_member WHERE owner=? AND peer=?",
			e.command.Owner, peer)
		if err != nil {
			return nil, err
		}
		defer members.Close()
		for members.Next() {
			var member string
			if err = members.Scan(&member); err != nil {
				return nil, err
			}
			id, _ := libsignalgo.ServiceIDFromString(member)
			if id.IsEmpty() || id.Type != libsignalgo.ServiceIDTypeACI {
				continue
			}
			role := backuppb.Group_Member_DEFAULT
			if admin && member == e.command.Owner {
				role = backuppb.Group_Member_ADMINISTRATOR
			}
			snapshot.Members = append(snapshot.Members, &backuppb.Group_Member{UserId: id.UUID[:], Role: role})
		}
		if err = members.Err(); err != nil {
			return nil, err
		}
		return &backuppb.Recipient{Destination: &backuppb.Recipient_Group{Group: &backuppb.Group{MasterKey: key, Snapshot: snapshot}}}, nil
	}
	id, err := libsignalgo.ServiceIDFromString(peer)
	if err != nil || id.IsEmpty() {
		return nil, nil
	}
	c := &backuppb.Contact{Registration: &backuppb.Contact_Registered_{Registered: &backuppb.Contact_Registered{}}}
	column := "aci_uuid"
	if id.Type == libsignalgo.ServiceIDTypePNI {
		column, c.Pni = "pni_uuid", id.UUID[:]
	} else {
		c.Aci = id.UUID[:]
	}
	var name, number string
	err = e.tx.QueryRowContext(e.ctx, `SELECT coalesce(nullif(nickname,''),nullif(contact_name,''),profile_name),e164_number,blocked
		FROM signalmeow_recipients WHERE account_id=? AND `+column+`=?`, e.command.Owner, id.UUID.String()).
		Scan(&name, &number, &c.Blocked)
	if errors.Is(err, sql.ErrNoRows) {
		err = e.tx.QueryRowContext(e.ctx, "SELECT name,phone FROM backup_contact WHERE owner=? AND peer=?", e.command.Owner, peer).
			Scan(&name, &number)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if phone, err := strconv.ParseUint(strings.TrimPrefix(number, "+"), 10, 64); err == nil && phone > 0 {
		c.E164 = proto.Uint64(phone)
	}
	if name != "" && name != number {
		c.ProfileGivenName = proto.String(name)
	}
	return &backuppb.Recipient{Destination: &backuppb.Recipient_Contact{Contact: c}}, nil
}

func (e *signalExporter) exportTimeline() error {
	rows, err := e.tx.QueryContext(e.ctx, `SELECT 'message',id,peer,sender,sent,received,timeline_at,body,'',0,'' FROM live_message WHERE owner=?1
		UNION ALL SELECT 'call',id,peer,CASE WHEN inbound THEN peer ELSE owner END,sent,sent,sent,'',outcome,inbound,call_id FROM call_history WHERE owner=?1
		UNION ALL SELECT 'group',id,peer,'',at,at,at,'','',0,'' FROM signalberry_group_event WHERE owner=?1
		ORDER BY 7,2`, e.command.Owner)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, peer, sender, body, outcome, callID string
		var id, sent, received, timeline int64
		var inbound bool
		if err = rows.Scan(&kind, &id, &peer, &sender, &sent, &received, &timeline, &body, &outcome, &inbound, &callID); err != nil {
			return err
		}
		recipient := e.peers[peer]
		if recipient == 0 || sent <= 0 || (kind == "message" && e.peers[sender] == 0) {
			e.result.Skipped++
			continue
		}
		chat := e.chats[peer]
		if chat == 0 {
			chat = uint64(len(e.chats) + 1)
			e.chats[peer] = chat
			if err = e.send(&backuppb.Frame{Item: &backuppb.Frame_Chat{Chat: &backuppb.Chat{Id: chat, RecipientId: recipient}}}); err != nil {
				return err
			}
		}
		item := &backuppb.ChatItem{ChatId: chat, AuthorId: e.peers[sender], DateSent: uint64(sent)}
		switch kind {
		case "call":
			if err = e.call(item, recipient, outcome, inbound, callID); err != nil {
				return err
			}
			e.result.Calls++
		case "group":
			if err = e.group(item, id, recipient); err != nil {
				return err
			}
			if item.Item == nil {
				continue
			}
		default:
			if err = e.message(item, id, body, sender, peer, received, timeline); err != nil {
				return err
			}
			if item.Item == nil {
				e.result.Skipped++
				continue
			}
			e.result.Messages++
		}
		if err = e.send(&backuppb.Frame{Item: &backuppb.Frame_ChatItem{ChatItem: item}}); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (e *signalExporter) call(item *backuppb.ChatItem, peer uint64, outcome string, inbound bool, callID string) error {
	id, _ := strconv.ParseUint(callID, 10, 64)
	state := backuppb.IndividualCall_ACCEPTED
	switch outcome {
	case "missed":
		state = backuppb.IndividualCall_MISSED
	case "declined", "canceled", "failed", "busy":
		state = backuppb.IndividualCall_NOT_ACCEPTED
	}
	direction := backuppb.IndividualCall_OUTGOING
	if inbound {
		direction = backuppb.IndividualCall_INCOMING
	}
	item.AuthorId = peer
	item.DirectionalDetails = &backuppb.ChatItem_Directionless{Directionless: &backuppb.ChatItem_DirectionlessMessageDetails{}}
	item.Item = &backuppb.ChatItem_UpdateMessage{UpdateMessage: &backuppb.ChatUpdateMessage{
		Update: &backuppb.ChatUpdateMessage_IndividualCall{IndividualCall: &backuppb.IndividualCall{
			CallId: proto.Uint64(id), Type: backuppb.IndividualCall_AUDIO_CALL, State: state, Direction: direction, StartedCallTimestamp: item.DateSent,
		}},
	}}
	return nil
}

func (e *signalExporter) message(item *backuppb.ChatItem, id int64, body, sender, peer string, received, timeline int64) error {
	var err error
	var read bool
	if sender == e.command.Owner {
		statuses, err := e.tx.QueryContext(e.ctx, `SELECT r.recipient,r.stage,max(coalesce(t.at,r.sent)) FROM outgoing_receipt r
			LEFT JOIN outgoing_receipt_time t ON t.owner=r.owner AND t.recipient=r.recipient AND t.sent=r.sent AND t.stage=r.stage
			WHERE r.owner=? AND r.sent IN (SELECT sent FROM message WHERE id=? UNION SELECT sent FROM message_edit WHERE message=?)
			GROUP BY r.recipient,r.stage ORDER BY r.stage DESC`, e.command.Owner, id, id)
		if err != nil {
			return err
		}
		defer statuses.Close()
		o := &backuppb.ChatItem_OutgoingMessageDetails{DateReceived: uint64(max(received, int64(item.DateSent)))}
		seen := make(map[uint64]bool)
		for statuses.Next() {
			var recipient string
			var stage int
			var at uint64
			if err = statuses.Scan(&recipient, &stage, &at); err != nil {
				return err
			}
			to := e.peers[recipient]
			if to == 0 || seen[to] {
				continue
			}
			seen[to] = true
			entry := &backuppb.SendStatus{RecipientId: to, Timestamp: at}
			switch stage {
			case deliveryRead:
				entry.DeliveryStatus = &backuppb.SendStatus_Read_{Read: &backuppb.SendStatus_Read{}}
			case deliveryDelivered:
				entry.DeliveryStatus = &backuppb.SendStatus_Delivered_{Delivered: &backuppb.SendStatus_Delivered{}}
			default:
				entry.DeliveryStatus = &backuppb.SendStatus_Sent_{Sent: &backuppb.SendStatus_Sent{}}
			}
			o.SendStatus = append(o.SendStatus, entry)
		}
		if err = statuses.Err(); err != nil {
			return err
		}
		item.DirectionalDetails = &backuppb.ChatItem_Outgoing{Outgoing: o}
	} else {
		err = e.tx.QueryRowContext(e.ctx, `SELECT EXISTS(SELECT 1 FROM incoming_read WHERE owner=? AND sender=?
			AND sent IN (SELECT sent FROM message WHERE id=? UNION SELECT sent FROM message_edit WHERE message=?))`,
			e.command.Owner, sender, id, id).Scan(&read)
		if err != nil {
			return err
		}
		item.DirectionalDetails = &backuppb.ChatItem_Incoming{Incoming: &backuppb.ChatItem_IncomingMessageDetails{
			Read: read, DateReceived: uint64(max(received, 1)), DateServerSent: proto.Uint64(uint64(max(timeline, 1))),
		}}
	}
	standard := &backuppb.StandardMessage{}
	if body != "" {
		standard.Text = &backuppb.Text{Body: body}
	}
	poll, err := e.poll(id, peer, sender, item.DateSent, body)
	if err != nil {
		return err
	}
	if poll != nil {
		item.Item = &backuppb.ChatItem_Poll{Poll: poll}
	}
	if err = e.exportAttachments(standard, id); err != nil {
		return err
	}
	if standard.Text == nil && len(standard.Attachments) == 0 && poll == nil {
		return nil
	}
	reactions, err := e.reactions(peer, sender, item.DateSent)
	if err != nil {
		return err
	}
	if poll != nil {
		poll.Reactions = reactions
		return nil
	}
	standard.Reactions = reactions
	standard.Quote, err = e.quote(id, peer)
	if err != nil {
		return err
	}
	item.Item = &backuppb.ChatItem_StandardMessage{StandardMessage: standard}
	if err = e.exportEdits(item, id); err != nil {
		return err
	}
	return e.exportPin(item, peer, sender, id)
}

func (e *signalExporter) quote(id int64, peer string) (*backuppb.Quote, error) {
	var raw []byte
	err := e.tx.QueryRowContext(e.ctx, "SELECT quote FROM message_quote WHERE message=?", id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	q := &signalpb.DataMessage_Quote{}
	if proto.Unmarshal(raw, q) != nil {
		return nil, nil
	}
	author := e.peers[authorACI(q.GetAuthorAciBinary(), q.GetAuthorAci())]
	if author == 0 {
		return nil, nil
	}
	out := &backuppb.Quote{AuthorId: author, TargetSentTimestamp: q.Id, Type: backuppb.Quote_NORMAL}
	if q.GetText() != "" {
		out.Text = &backuppb.Text{Body: q.GetText()}
	}
	for _, a := range q.Attachments {
		out.Attachments = append(out.Attachments, &backuppb.Quote_QuotedAttachment{FileName: a.FileName, ContentType: a.ContentType})
	}
	return out, nil
}

func (e *signalExporter) reactions(peer, sender string, sent uint64) ([]*backuppb.Reaction, error) {
	rows, err := e.tx.QueryContext(e.ctx, "SELECT reactor,stamp,emoji FROM message_reaction WHERE owner=? AND peer=? AND author=? AND target=? AND emoji<>'' ORDER BY stamp,reactor", e.command.Owner, peer, sender, sent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*backuppb.Reaction
	for rows.Next() {
		var actor, emoji string
		var stamp uint64
		if err = rows.Scan(&actor, &stamp, &emoji); err != nil {
			return nil, err
		}
		if recipient := e.peers[actor]; recipient != 0 {
			out = append(out, &backuppb.Reaction{AuthorId: recipient, Emoji: emoji, SentTimestamp: stamp, SortOrder: uint64(len(out))})
		}
	}
	return out, rows.Err()
}

func (e *signalExporter) exportEdits(item *backuppb.ChatItem, id int64) error {
	rows, err := e.tx.QueryContext(e.ctx, `SELECT sent,body FROM message WHERE id=?1
		UNION ALL SELECT sent,body FROM message_edit WHERE message=?1 ORDER BY sent`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	last := item.DateSent
	var editText string
	for rows.Next() {
		var stamp uint64
		var body string
		if err = rows.Scan(&stamp, &body); err != nil {
			return err
		}
		if editText != "" && stamp > last {
			revision := proto.CloneOf(item)
			revision.Revisions = nil
			revision.DateSent = last
			revision.GetStandardMessage().Text = &backuppb.Text{Body: editText}
			revision.GetStandardMessage().Reactions = nil
			item.Revisions = append(item.Revisions, revision)
		}
		last, editText = stamp, body
	}
	item.DateSent = last
	return rows.Err()
}

func (e *signalExporter) exportPin(item *backuppb.ChatItem, peer, author string, message int64) error {
	var stamp, expiry int64
	err := e.tx.QueryRowContext(e.ctx, `SELECT stamp,expiry FROM message_pin
		WHERE owner=? AND peer=? AND author=? AND target=(SELECT sent FROM message WHERE id=?)
		AND (expiry=0 OR expiry>?)`, e.command.Owner, peer, author, message, time.Now().UnixMilli()).Scan(&stamp, &expiry)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	item.PinDetails = &backuppb.ChatItem_PinDetails{PinnedAtTimestamp: uint64(stamp)}
	if expiry == 0 {
		item.PinDetails.PinExpiry = &backuppb.ChatItem_PinDetails_PinNeverExpires{PinNeverExpires: true}
	} else {
		item.PinDetails.PinExpiry = &backuppb.ChatItem_PinDetails_PinExpiresAtTimestamp{PinExpiresAtTimestamp: uint64(expiry)}
	}
	return nil
}

func (e *signalExporter) poll(id int64, peer, sender string, sent uint64, body string) (*backuppb.Poll, error) {
	var raw []byte
	var multiple, closed bool
	err := e.tx.QueryRowContext(e.ctx, `SELECT options,multiple,EXISTS(SELECT 1 FROM group_poll_end WHERE owner=? AND peer=? AND author=? AND target=?) FROM group_poll WHERE message=?`,
		e.command.Owner, peer, sender, sent, id).Scan(&raw, &multiple, &closed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	if err = json.Unmarshal(raw, &names); err != nil {
		return nil, err
	}
	out := &backuppb.Poll{Question: body, AllowMultiple: multiple, HasEnded: closed}
	for _, name := range names {
		out.Options = append(out.Options, &backuppb.Poll_PollOption{Option: name})
	}
	rows, err := e.tx.QueryContext(e.ctx, "SELECT voter,count,choices FROM group_poll_vote WHERE owner=? AND peer=? AND author=? AND target=?",
		e.command.Owner, peer, sender, sent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var voter string
		var count uint32
		if err = rows.Scan(&voter, &count, &raw); err != nil {
			return nil, err
		}
		var choices []uint32
		if e.peers[voter] == 0 || json.Unmarshal(raw, &choices) != nil {
			continue
		}
		for _, index := range choices {
			if index < uint32(len(out.Options)) {
				out.Options[index].Votes = append(out.Options[index].Votes, &backuppb.Poll_PollOption_PollVote{VoterId: e.peers[voter], VoteCount: count})
			}
		}
	}
	return out, rows.Err()
}

func (e *signalExporter) group(item *backuppb.ChatItem, id int64, recipient uint64) error {
	var raw []byte
	if err := e.tx.QueryRowContext(e.ctx, "SELECT events FROM signalberry_group_event WHERE id=?", id).Scan(&raw); err != nil {
		return err
	}
	var events []groupTimelineEvent
	if err := json.Unmarshal(raw, &events); err != nil {
		return err
	}
	group := &backuppb.GroupChangeChatUpdate{}
	for _, event := range events {
		actor, _ := libsignalgo.ServiceIDFromString(event.Actor)
		target, _ := libsignalgo.ServiceIDFromString(event.Target)
		update := &backuppb.GroupChangeChatUpdate_Update{}
		switch event.Kind {
		case "title", "name":
			u := &backuppb.GroupNameUpdate{NewGroupName: proto.String(event.Text)}
			if !actor.IsEmpty() {
				u.UpdaterAci = actor.UUID[:]
			}
			update.Update = &backuppb.GroupChangeChatUpdate_Update_GroupNameUpdate{GroupNameUpdate: u}
		case "joined":
			if target.IsEmpty() {
				break
			}
			update.Update = &backuppb.GroupChangeChatUpdate_Update_GroupMemberJoinedUpdate{
				GroupMemberJoinedUpdate: &backuppb.GroupMemberJoinedUpdate{NewMemberAci: target.UUID[:]},
			}
		case "left":
			if target.IsEmpty() {
				break
			}
			update.Update = &backuppb.GroupChangeChatUpdate_Update_GroupMemberLeftUpdate{
				GroupMemberLeftUpdate: &backuppb.GroupMemberLeftUpdate{Aci: target.UUID[:]},
			}
		case "added":
			if target.IsEmpty() {
				break
			}
			u := &backuppb.GroupMemberAddedUpdate{NewMemberAci: target.UUID[:]}
			if !actor.IsEmpty() {
				u.UpdaterAci = actor.UUID[:]
			}
			update.Update = &backuppb.GroupChangeChatUpdate_Update_GroupMemberAddedUpdate{GroupMemberAddedUpdate: u}
		case "removed":
			if target.IsEmpty() {
				break
			}
			u := &backuppb.GroupMemberRemovedUpdate{RemovedAci: target.UUID[:]}
			if !actor.IsEmpty() {
				u.RemoverAci = actor.UUID[:]
			}
			update.Update = &backuppb.GroupChangeChatUpdate_Update_GroupMemberRemovedUpdate{GroupMemberRemovedUpdate: u}
		}
		if update.Update != nil {
			group.Updates = append(group.Updates, update)
		} else {
			e.result.Skipped++
		}
	}
	if len(group.Updates) != 0 {
		item.AuthorId = 1
		item.DirectionalDetails = &backuppb.ChatItem_Directionless{Directionless: &backuppb.ChatItem_DirectionlessMessageDetails{}}
		item.Item = &backuppb.ChatItem_UpdateMessage{UpdateMessage: &backuppb.ChatUpdateMessage{
			Update: &backuppb.ChatUpdateMessage_GroupChange{GroupChange: group},
		}}
	}
	return nil
}

func (e *signalExporter) exportAttachments(record *backuppb.StandardMessage, id int64) error {
	rows, err := e.tx.QueryContext(e.ctx, "SELECT id,name,pointer FROM attachment WHERE message=? ORDER BY id", id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var attachment int64
		var name string
		var raw []byte
		if err = rows.Scan(&attachment, &name, &raw); err != nil {
			return err
		}
		p := &signalpb.AttachmentPointer{}
		if proto.Unmarshal(raw, p) != nil || len(p.Key) != 64 || len(p.Digest) != 32 {
			e.result.Missing++
			continue
		}
		reportBackup(e.command, "backupMedia", e.result.Files, 0)
		item, err := e.exportAttachment(id, attachment, name, raw, p)
		if err != nil {
			return err
		}
		if item != nil {
			record.Attachments = append(record.Attachments, item)
		}
	}
	return rows.Err()
}

func (e *signalExporter) exportAttachment(msg, attach int64, name string, raw []byte, p *signalpb.AttachmentPointer) (*backuppb.MessageAttachment, error) {
	size := int64(p.GetSize())
	f := openBackupMedia(restoredAttachmentPath(e.account.dir, msg, attach, p), size)
	if f == nil {
		if token := photoToken(raw, name); token != "" {
			f = openBackupMedia(photoPath(e.account.dir, msg, attach, token), size)
		} else if token = videoToken(p, name); token != "" {
			f = openBackupMedia(videoPath(e.account.dir, msg, attach, token, videoExtension(p, name)), size)
		}
	}
	if f == nil && e.online && size <= defaultAttachmentCiphertextLimit && (p.GetCdnKey() != "" || p.GetCdnId() != 0) {
		var err error
		f, err = os.CreateTemp(e.stage, "signal-export-media-")
		if err != nil {
			return nil, err
		}
		defer os.Remove(f.Name())
		defer f.Close()
		download, cancel := context.WithTimeout(e.ctx, 5*time.Minute)
		_, err = e.account.downloadStoredAttachment(download, p, f)
		cancel()
		if err != nil {
			f = nil
		} else if _, err = f.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
	}
	locator := &backuppb.FilePointer_LocatorInfo{Key: p.Key, Size: p.GetSize()}
	if key := p.GetCdnKey(); key != "" && p.CdnNumber != nil {
		locator.TransitCdnKey = proto.String(key)
		locator.TransitCdnNumber = p.CdnNumber
		locator.TransitTierUploadTimestamp = p.UploadTimestamp
	}
	if f == nil {
		e.result.Missing++
		if err := e.ctx.Err(); err != nil {
			return nil, err
		}
		if locator.TransitCdnKey == nil {
			return nil, nil
		}
		if archivePlainDigest(p) {
			locator.IntegrityCheck = &backuppb.FilePointer_LocatorInfo_PlaintextHash{PlaintextHash: p.Digest}
		} else {
			locator.IntegrityCheck = &backuppb.FilePointer_LocatorInfo_EncryptedDigest{EncryptedDigest: p.Digest}
		}
	} else {
		defer f.Close()
		if err := e.exportLocalMedia(f, size, locator); err != nil {
			return nil, err
		}
		e.result.Files++
	}
	fp := &backuppb.FilePointer{LocatorInfo: locator, ContentType: p.ContentType, FileName: proto.String(name),
		Width: p.Width, Height: p.Height, BlurHash: p.BlurHash, AudioDurationSeconds: p.AudioDurationSeconds, AudioWaveform: p.AudioWaveform}
	asset := &backuppb.MessageAttachment{Pointer: fp, WasDownloaded: f != nil}
	if p.GetFlags()&voiceFlag != 0 {
		asset.Flag = backuppb.MessageAttachment_VOICE_MESSAGE
	}
	return asset, nil
}

func (e *signalExporter) exportLocalMedia(f *os.File, size int64, locator *backuppb.FilePointer_LocatorInfo) error {
	out, err := os.CreateTemp(e.root, ".encrypted-media-")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	defer out.Close()
	hash := sha256.New()
	local, _, err := encryptAttachment(e.ctx, out, io.TeeReader(f, hash), size, defaultAttachmentCiphertextLimit, false)
	if err != nil {
		return err
	}
	digest := hash.Sum(nil)
	locator.LocalKey = local.Key
	locator.IntegrityCheck = &backuppb.FilePointer_LocatorInfo_PlaintextHash{PlaintextHash: digest}
	name := signalLocalMediaName(digest, locator.LocalKey)
	path := filepath.Join(e.root, signalLocalMediaPath(name))
	if err = out.Chmod(0644); err == nil {
		err = out.Close()
	}
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0755)
	}
	if err == nil {
		err = os.Rename(out.Name(), path)
	}
	if err != nil {
		return err
	}
	frame := protowire.AppendString(protowire.AppendTag(nil, 1, protowire.BytesType), name)
	_, err = e.files.Write(protowire.AppendBytes(nil, frame))
	return err
}
