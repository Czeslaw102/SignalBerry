package main

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/libsignalgo"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/events"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/types"
	"google.golang.org/protobuf/proto"
)

const schema = `
CREATE TABLE IF NOT EXISTS message (
 id INTEGER PRIMARY KEY, owner TEXT NOT NULL, peer TEXT NOT NULL, sender TEXT NOT NULL,
 sent INTEGER NOT NULL, body TEXT NOT NULL, received INTEGER NOT NULL DEFAULT 0,
 timeline_at INTEGER NOT NULL DEFAULT 0,
 UNIQUE(owner,peer,sender,sent));
CREATE INDEX IF NOT EXISTS history ON message(owner,peer,id);
CREATE TABLE IF NOT EXISTS attachment (
 id INTEGER PRIMARY KEY, message INTEGER NOT NULL REFERENCES message(id) ON DELETE CASCADE,
 name TEXT NOT NULL, pointer BLOB NOT NULL);
CREATE INDEX IF NOT EXISTS message_files ON attachment(message);
CREATE TABLE IF NOT EXISTS chat_timer (
 owner TEXT NOT NULL, peer TEXT NOT NULL, seconds INTEGER NOT NULL, version INTEGER NOT NULL,
 PRIMARY KEY(owner,peer));
CREATE TABLE IF NOT EXISTS deleted_message (
 owner TEXT NOT NULL, peer TEXT NOT NULL, sender TEXT NOT NULL, sent INTEGER NOT NULL,
 PRIMARY KEY(owner,peer,sender,sent));
CREATE TABLE IF NOT EXISTS message_edit (
 message INTEGER NOT NULL REFERENCES message(id) ON DELETE CASCADE,
 sent INTEGER NOT NULL, body TEXT NOT NULL, PRIMARY KEY(message,sent));
` + liveMessageView + receiptSchema + hubSchema + safetySchema + messageDetailSchema + callHistorySchema + groupSchema + groupHistorySchema + pollSchema

const liveMessageView = `
CREATE VIEW IF NOT EXISTS live_message AS SELECT m.id,m.owner,m.peer,m.sender,m.sent,m.received,
 coalesce((SELECT body FROM message_edit WHERE message=m.id ORDER BY sent DESC LIMIT 1),m.body) AS body,
 EXISTS(SELECT 1 FROM message_edit WHERE message=m.id) AS edited,m.timeline_at
 FROM message m WHERE NOT EXISTS (SELECT 1 FROM deleted_message d
 WHERE d.owner=m.owner AND d.peer=m.peer AND d.sender=m.sender AND d.sent=m.sent);
`

func (a *account) upgradeTimeline() error {
	tx, err := a.db.BeginTx(a.ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var hasReceived, hasTimeline bool
	if err = tx.QueryRow(`SELECT count(CASE WHEN name='received' THEN 1 END),
		count(CASE WHEN name='timeline_at' THEN 1 END) FROM pragma_table_info('message')`).Scan(&hasReceived, &hasTimeline); err != nil {
		return err
	}
	if !hasReceived || !hasTimeline {
		if _, err = tx.Exec("DROP VIEW IF EXISTS live_message"); err != nil {
			return err
		}
	}
	if !hasReceived {
		if _, err = tx.Exec("ALTER TABLE message ADD COLUMN received INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
	}
	if !hasTimeline {
		// Use the timestamps previously shown in the UI for messages stored
		// before the Signal server timestamp was available in the timeline.
		if _, err = tx.Exec(`ALTER TABLE message ADD COLUMN timeline_at INTEGER NOT NULL DEFAULT 0;
			UPDATE message SET timeline_at=CASE
				WHEN received>0 AND (sent<=0 OR sent>received) THEN received ELSE sent END;
			DROP INDEX IF EXISTS history_timeline;`); err != nil {
			return err
		}
	}
	if !hasReceived || !hasTimeline {
		if _, err = tx.Exec(liveMessageView); err != nil {
			return err
		}
	}
	if _, err = tx.Exec("CREATE INDEX IF NOT EXISTS history_chronology ON message(owner,peer,timeline_at,id)"); err != nil {
		return err
	}
	return tx.Commit()
}

func fileName(p *signalpb.AttachmentPointer) string {
	return attachmentName(p.GetFileName(), p)
}

func (a *account) record(owner, peer, sender string, m *signalpb.DataMessage) error {
	_, err := a.recordIncoming(owner, peer, sender, m)
	return err
}

func (a *account) recordIncoming(owner, peer, sender string, m *signalpb.DataMessage) (inserted bool, err error) {
	return a.recordAt(owner, peer, sender, m, time.Now().UnixMilli())
}

func (a *account) recordAt(owner, peer, sender string, m *signalpb.DataMessage, received int64) (inserted bool, err error) {
	return a.recordWithServerTime(owner, peer, sender, m, received, 0)
}

func (a *account) recordChatEvent(owner string, event *events.ChatEvent, received int64) bool {
	return a.recordChatEventForClient(nil, owner, event, received)
}

func (a *account) recordChatEventForClient(cli *signalmeow.Client, owner string, event *events.ChatEvent, received int64) bool {
	peer := event.Info.ChatID
	var group *signalpb.GroupContextV2
	switch m := event.Event.(type) {
	case *signalpb.DataMessage:
		group = m.GetGroupV2()
	case *signalpb.EditMessage:
		group = m.GetDataMessage().GetGroupV2()
	}
	if group != nil {
		id := types.GroupIdentifier(peer)
		peer = groupPeer(id)
		if peer == "" {
			return true
		}
		created, err := a.noteGroup(owner, peer, received)
		if err != nil {
			return false
		}
		if created {
			a.changed()
		}
		if cli != nil {
			verifiedChange := false
			if len(group.GetGroupChange()) != 0 {
				change, decodeErr := cli.DecryptGroupChange(a.ctx, group)
				if decodeErr == nil && change.Revision == group.GetRevision() {
					verifiedChange = true
					at := messageTimelineTime(0, received, event.Info.ServerTimestamp, false)
					if err := a.storeGroupEvent(a.ctx, owner, peer, change.Revision, at, groupTimelineEvents(change)); err != nil {
						return false
					}
				} else {
					diagnose(a.ctx, "signal group notice rejected error=%s", diagnosticError(decodeErr))
				}
			}
			refresh := groupRefreshRequest{client: cli, id: id, revision: group.GetRevision()}
			if m, ok := event.Event.(*signalpb.DataMessage); ok && m.GetAdminDelete() != nil {
				refresh.adminDelete = m.GetAdminDelete()
				refresh.sender = event.Info.Sender
				refresh.server = event.Info.ServerTimestamp
			}
			select {
			case a.groupRefresh <- refresh:
			default:
				if refresh.adminDelete != nil || verifiedChange {
					return false
				}
			}
			if refresh.adminDelete != nil {
				return true
			}
		}
	} else {
		resolved, err := libsignalgo.ServiceIDFromString(peer)
		if err != nil || resolved.IsEmpty() {
			return true
		}
		peer = resolved.String()
	}
	sender := event.Info.Sender.String()
	switch m := event.Event.(type) {
	case *signalpb.DataMessage:
		if m == nil {
			return true
		}
		if group != nil && sender == owner && groupReceiptMessage(m) {
			if synced, ok := any(event).(interface{ GroupRecipients() []uuid.UUID }); ok {
				if err := a.rememberGroupRecipients(a.ctx, owner, peer, m.GetTimestamp(), synced.GroupRecipients()); err != nil {
					return false
				}
			}
		}
		changed, err := a.recordWithServerTime(owner, peer, sender, m, received, event.Info.ServerTimestamp)
		if sender == owner && len(m.Attachments) != 0 {
			diagnose(a.ctx, "signal synced attachments count=%d stored=%t error=%s", len(m.Attachments), changed, diagnosticError(err))
		}
		if err != nil {
			diagnose(a.ctx, "signal incoming message store failed error=%s", diagnosticError(err))
			return false
		}
		if changed || m.GetDelete() != nil || m.GetReaction() != nil || m.GetPinMessage() != nil || m.GetUnpinMessage() != nil {
			a.changed()
		}
	case *signalpb.EditMessage:
		if err := a.recordEdit(owner, peer, sender, m); err != nil {
			return false
		}
		a.changed()
	}
	return true
}

func messageTimelineTime(sent uint64, received int64, server uint64, own bool) int64 {
	if validReceiptTime(server) {
		if !own || !validReceiptTime(sent) || sent > server {
			return int64(server)
		}
		return int64(sent)
	}
	if validReceiptTime(sent) && (received <= 0 || int64(sent) <= received) {
		return int64(sent)
	}
	return received
}

func (a *account) recordWithServerTime(owner, peer, sender string, m *signalpb.DataMessage, received int64, server uint64) (inserted bool, err error) {
	tx, err := a.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if m.ExpireTimer != nil || m.GetFlags()&uint32(signalpb.DataMessage_EXPIRATION_TIMER_UPDATE) != 0 {
		_, err = tx.Exec(`INSERT INTO chat_timer VALUES(?,?,?,?) ON CONFLICT(owner,peer) DO UPDATE SET
		seconds=excluded.seconds, version=excluded.version WHERE excluded.version>=chat_timer.version`,
			owner, peer, m.GetExpireTimer(), m.GetExpireTimerVersion())
		if err != nil {
			return false, err
		}
	}
	if d := m.GetDelete(); d != nil {
		target := d.GetTargetSentTimestamp()
		err = tx.QueryRow(`SELECT m.sent FROM message m JOIN message_edit e ON e.message=m.id
			WHERE m.owner=? AND m.peer=? AND m.sender=? AND e.sent=?`, owner, peer, sender, target).Scan(&target)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
		if err = a.removeMessage(tx, owner, peer, sender, target); err != nil {
			return false, err
		}
		if err = tx.Commit(); err == nil {
			a.forgetPhotos(owner, peer, sender, target)
		}
		return false, err
	}
	if isPollChange, changed, pollErr := storePollChange(tx, owner, peer, sender, m); isPollChange {
		if pollErr != nil {
			return false, pollErr
		}
		if m.GetIsViewOnce() || m.GetExpireTimer() > 0 {
			return false, nil
		}
		return changed, tx.Commit()
	}
	if detail, detailErr := a.recordDetail(tx, owner, peer, sender, m); detail {
		if detailErr != nil {
			return false, detailErr
		}
		return false, tx.Commit()
	}
	sent := m.GetTimestamp()
	body := mentionDisplay(tx, owner, m)
	poll := m.GetPollCreate()
	if poll != nil {
		if _, group := groupID(peer); !group || !validPoll(poll.GetQuestion(), poll.GetOptions()) {
			return false, tx.Commit()
		}
		body = poll.GetQuestion()
	}
	if !validReceiptTime(sent) || m.GetIsViewOnce() || m.GetExpireTimer() > 0 || (body == "" && len(m.Attachments) == 0) {
		return false, tx.Commit()
	}
	timelineAt := messageTimelineTime(sent, received, server, sender == owner)
	res, err := tx.Exec(`INSERT INTO message(owner,peer,sender,sent,body,received,timeline_at) SELECT ?1,?2,?3,?4,?5,?6,?7 WHERE NOT EXISTS (
		SELECT 1 FROM deleted_message WHERE owner=?1 AND peer=?2 AND sender=?3 AND sent=?4)
	ON CONFLICT(owner,peer,sender,sent) DO NOTHING`, owner, peer, sender, sent, body, received, timelineAt)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n == 0 {
		// A retried linked-device transcript can carry attachments for a
		// message we already saved without any. Respect local deletions.
		if sender == owner && server > 0 && len(m.Attachments) != 0 {
			var id int64
			err = tx.QueryRow(`SELECT m.id FROM live_message m WHERE m.owner=? AND m.peer=? AND m.sender=? AND m.sent=?
				AND NOT EXISTS(SELECT 1 FROM attachment WHERE message=m.id)`, owner, peer, sender, sent).Scan(&id)
			if err == nil {
				changed, err := storeAttachments(tx, id, m.Attachments)
				if err != nil {
					return false, err
				}
				return changed, tx.Commit()
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return false, err
			}
		}
		return false, tx.Commit()
	}
	id, err := res.LastInsertId()
	if err != nil {
		return false, err
	}
	if poll != nil {
		options, err := json.Marshal(poll.GetOptions())
		if err != nil {
			return false, err
		}
		if _, err = tx.Exec("INSERT INTO group_poll VALUES(?,?,?)", id, options, poll.GetAllowMultiple()); err != nil {
			return false, err
		}
	}
	if quote := m.GetQuote(); quote != nil {
		raw, quoteErr := proto.Marshal(quote)
		if quoteErr != nil {
			return false, quoteErr
		}
		if _, err = tx.Exec("INSERT INTO message_quote VALUES(?,?)", id, raw); err != nil {
			return false, err
		}
	}
	if _, err = storeAttachments(tx, id, m.Attachments); err != nil {
		return false, err
	}
	if sender != owner {
		if _, err = tx.Exec(enqueueHubSQL, owner, peer, true); err != nil {
			return false, err
		}
	}
	err = tx.Commit()
	if err == nil && sender != owner {
		a.wakeHub()
	}
	return err == nil, err
}

func storeAttachments(tx *sql.Tx, id int64, attachments []*signalpb.AttachmentPointer) (bool, error) {
	var added bool
	for _, p := range attachments {
		if p == nil {
			continue
		}
		raw, err := proto.Marshal(p)
		if err != nil {
			return false, err
		}
		if _, err = tx.Exec("INSERT INTO attachment(message,name,pointer) VALUES(?,?,?)", id, fileName(p), raw); err != nil {
			return false, err
		}
		added = true
	}
	return added, nil
}

type contact struct {
	Peer         string            `json:"peer"`
	Name         string            `json:"name"`
	Phone        string            `json:"phone"`
	Last         int64             `json:"last"`
	Preview      string            `json:"preview,omitempty"`
	LastOwn      bool              `json:"lastOwn,omitempty"`
	LastDelivery int               `json:"lastDelivery,omitempty"`
	LastFiles    bool              `json:"lastFiles,omitempty"`
	Avatar       string            `json:"avatar,omitempty"`
	Group        bool              `json:"group,omitempty"`
	GroupAdmin   bool              `json:"groupAdmin,omitempty"`
	GroupState   string            `json:"groupState,omitempty"`
	LastCall     *callHistoryEntry `json:"lastCall,omitempty"`
}

func contactName(person *types.Recipient, fallback string) string {
	return cmp.Or(person.Nickname, person.ContactName, person.Profile.Name, person.E164, fallback)
}

func (a *account) contacts(ctx context.Context, cli *signalmeow.Client, owner string) ([]contact, error) {
	list, err := cli.Store.RecipientStore.LoadAllContacts(ctx)
	if err != nil {
		return nil, err
	}
	byPeer := make(map[string]contact)
	blocked := make(map[string]bool)
	for _, p := range list {
		id := libsignalgo.NewACIServiceID(p.ACI)
		if p.ACI == uuid.Nil {
			id = libsignalgo.NewPNIServiceID(p.PNI)
		}
		if id.IsEmpty() {
			continue
		}
		peer := id.String()
		if p.Blocked {
			blocked[peer] = true
			continue
		}
		byPeer[peer] = contact{Peer: peer, Name: contactName(p, peer), Phone: p.E164, Avatar: cachedAvatar(avatarBase(a.dir, owner, peer))}
	}
	err = a.addConversationPreviews(ctx, owner, byPeer, blocked)
	if err != nil {
		return nil, err
	}
	if err = a.addCallPreviews(ctx, owner, byPeer, blocked); err != nil {
		return nil, err
	}
	if err = a.addGroups(ctx, owner, byPeer); err != nil {
		return nil, err
	}
	out := make([]contact, 0, len(byPeer))
	for _, v := range byPeer {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Last != out[j].Last {
			return out[i].Last > out[j].Last
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Peer < out[j].Peer
	})
	return out, nil
}

func (a *account) addConversationPreviews(ctx context.Context, owner string, byPeer map[string]contact, blocked map[string]bool) error {
	rows, err := a.db.QueryContext(ctx, `SELECT latest.peer, m.timeline_at, substr(m.body,1,160), m.sender=m.owner,
		EXISTS (SELECT 1 FROM attachment WHERE message=m.id),
		CASE WHEN m.sender<>m.owner THEN 0
		     WHEN substr(m.peer,1,6)='group:' THEN coalesce(`+groupDeliverySQL+`,1)
		     ELSE coalesce(o.stage,1) END
		FROM (SELECT DISTINCT peer FROM live_message WHERE owner=?1) latest
		JOIN live_message m ON m.id=(SELECT id FROM live_message
			WHERE owner=?1 AND peer=latest.peer ORDER BY timeline_at DESC,id DESC LIMIT 1)
		LEFT JOIN signalmeow_recipients p ON m.sender=m.owner AND p.account_id=m.owner
			AND substr(m.peer,1,4)='PNI:' AND p.pni_uuid=substr(m.peer,5)
		LEFT JOIN outgoing_receipt o ON m.sender=m.owner AND o.owner=m.owner
			AND o.recipient=coalesce(p.aci_uuid,m.peer)
			AND o.sent=coalesce((SELECT max(e.sent) FROM message_edit e WHERE e.message=m.id),m.sent)`, owner)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var c contact
		if err = rows.Scan(&c.Peer, &c.Last, &c.Preview, &c.LastOwn, &c.LastFiles, &c.LastDelivery); err != nil {
			return err
		}
		if blocked[c.Peer] {
			continue
		}
		known := byPeer[c.Peer]
		c.Name = cmp.Or(known.Name, c.Peer)
		c.Phone = known.Phone
		c.Avatar = known.Avatar
		byPeer[c.Peer] = c
	}
	return rows.Err()
}

type media struct {
	ID    int64   `json:"id"`
	Name  string  `json:"name"`
	Photo string  `json:"photo,omitempty"`
	Video string  `json:"video,omitempty"`
	Ratio float64 `json:"ratio,omitempty"`
}
type message struct {
	ID          int64                `json:"id"`
	Author      string               `json:"author,omitempty"`
	Poll        bool                 `json:"poll,omitempty"`
	Own         bool                 `json:"own"`
	Sent        int64                `json:"sent"`
	DisplayAt   int64                `json:"displayAt"`
	Text        string               `json:"text"`
	Edited      bool                 `json:"edited,omitempty"`
	Delivery    int                  `json:"delivery,omitempty"`
	UnreadAt    uint64               `json:"unreadAt,omitempty"`
	Files       []media              `json:"files"`
	Quote       *quotePreview        `json:"quote,omitempty"`
	Reactions   []reaction           `json:"reactions,omitempty"`
	Call        *callHistoryEntry    `json:"call,omitempty"`
	GroupEvents []groupTimelineEvent `json:"groupEvents,omitempty"`
}

func (a *account) history(ctx context.Context, owner, peer string, before int64) ([]message, error) {
	return a.historyRange(ctx, owner, peer, peer, before, 0)
}

func (a *account) historyRange(ctx context.Context, owner, peer, receiptPeer string, before, floor int64) ([]message, error) {
	return a.historyWindow(ctx, owner, peer, receiptPeer, before, floor, 0)
}

func (a *account) historyWindow(ctx context.Context, owner, peer, receiptPeer string, before, floor, around int64) ([]message, error) {
	if around < 0 {
		return nil, errors.New("Nieprawidłowa strona.")
	}
	// Calls and group notices use separate ranges of negative IDs. Only this
	// timeline combines them with real messages.
	rows, err := a.db.QueryContext(ctx, `WITH timeline AS NOT MATERIALIZED (
		SELECT m.*,coalesce((SELECT max(e.sent) FROM message_edit e WHERE e.message=m.id),m.sent) AS version,
			'' AS outcome,0 AS call_seconds,0 AS inbound,NULL AS group_events
		FROM live_message m WHERE owner=?1 AND peer=?2
		UNION ALL
		SELECT -id,owner,peer,CASE WHEN inbound THEN peer ELSE owner END,sent,sent,'',0,sent,0,outcome,seconds,inbound,NULL
		FROM call_history WHERE owner=?1 AND peer=?2
		UNION ALL
		SELECT -1099511627776-id,owner,peer,'',at,at,'',0,at,0,'',0,0,events
		FROM signalberry_group_event WHERE owner=?1 AND peer=?2
	), anchors(id,timeline_at) AS (
		SELECT id,timeline_at FROM message WHERE owner=?1 AND peer=?2 AND id IN (?3,?4,?6)
		UNION ALL
		SELECT -id,sent FROM call_history WHERE owner=?1 AND peer=?2 AND id IN (-?3,-?4)
		UNION ALL
		SELECT -1099511627776-id,at FROM signalberry_group_event
		WHERE owner=?1 AND peer=?2 AND id IN (-?3-1099511627776,-?4-1099511627776)
	), nearby AS (
		SELECT timeline_at,id FROM timeline WHERE ?6>0
		AND (timeline_at,id)>=(SELECT timeline_at,id FROM anchors WHERE id=?6)
		ORDER BY timeline_at,id LIMIT 12
	), page AS (
		SELECT m.* FROM timeline m WHERE
		(?3=0 OR (m.timeline_at,m.id)<(coalesce((SELECT timeline_at FROM anchors WHERE id=?3),0),?3))
		AND (?4=0 OR (m.timeline_at,m.id)>=(coalesce((SELECT timeline_at FROM anchors WHERE id=?4),0),?4))
		AND (?6=0 OR (m.timeline_at,m.id)<=(SELECT timeline_at,id FROM nearby ORDER BY timeline_at DESC,id DESC LIMIT 1))
		ORDER BY m.timeline_at DESC,m.id DESC LIMIT CASE WHEN ?4<>0 THEN -1 ELSE 50 END
	)
	SELECT m.id,m.sender=m.owner,m.sent,
		CASE WHEN m.sender<>m.owner AND substr(m.peer,1,6)='group:' THEN coalesce(
		(SELECT coalesce(nullif(nickname,''),nullif(contact_name,''),nullif(profile_name,''),nullif(e164_number,'')) FROM signalmeow_recipients WHERE account_id=m.owner AND aci_uuid=m.sender), m.sender) ELSE '' END,
		m.timeline_at,
		m.body,m.edited,
		CASE WHEN m.id<=0 OR m.sender<>m.owner THEN 0
		     WHEN substr(m.peer,1,6)='group:' THEN coalesce(`+groupDeliverySQL+`,1)
		     ELSE coalesce(o.stage,1) END,
		CASE WHEN m.id>0 AND m.sender<>m.owner AND r.sent IS NULL THEN m.version ELSE 0 END,
		f.id,f.name,f.pointer,q.quote,
		(SELECT emoji FROM message_reaction WHERE owner=m.owner AND peer=m.peer AND author=m.sender AND target=m.sent
		 AND reactor=m.owner AND emoji<>''),
		(SELECT emoji FROM message_reaction WHERE owner=m.owner AND peer=m.peer AND author=m.sender AND target=m.sent
		 AND reactor<>m.owner AND emoji<>'' ORDER BY stamp DESC LIMIT 1),
		m.outcome,m.call_seconds,m.inbound, EXISTS(SELECT 1 FROM group_poll WHERE message=m.id), m.group_events
	FROM page m
	LEFT JOIN outgoing_receipt o ON m.sender=m.owner AND o.owner=m.owner AND o.recipient=?5 AND o.sent=m.version
	LEFT JOIN incoming_read r ON m.sender<>m.owner AND r.owner=m.owner AND r.sender=m.sender AND r.sent=m.version
	LEFT JOIN message_quote q ON q.message=m.id
	LEFT JOIN attachment f ON f.message=m.id ORDER BY m.timeline_at DESC,m.id DESC,f.id`, owner, peer, before, floor, receiptPeer, around)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []message{}
	var groupNames map[string]string
	for rows.Next() {
		var m message
		var id *int64
		var name *string
		var pointer, quote, groupEvents []byte
		var ownReaction, peerReaction sql.NullString
		var call callHistoryEntry
		if err = rows.Scan(&m.ID, &m.Own, &m.Sent, &m.Author, &m.DisplayAt, &m.Text, &m.Edited, &m.Delivery, &m.UnreadAt, &id, &name, &pointer, &quote, &ownReaction, &peerReaction,
			&call.Outcome, &call.Seconds, &call.Inbound, &m.Poll, &groupEvents); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].ID != m.ID {
			m.Files = []media{}
			if len(groupEvents) > 0 {
				if err = json.Unmarshal(groupEvents, &m.GroupEvents); err != nil {
					return nil, err
				}
				out = append(out, m)
				continue
			}
			if call.Outcome != "" {
				call.ID, call.Peer, call.Sent = -m.ID, peer, m.Sent
				m.Call = &call
				out = append(out, m)
				continue
			}
			var q signalpb.DataMessage_Quote
			if len(quote) != 0 && proto.Unmarshal(quote, &q) == nil {
				label := q.GetText()
				if label == "" && len(q.GetAttachments()) > 0 {
					label = q.GetAttachments()[0].GetFileName()
					if label != "" {
						label = fileName(&signalpb.AttachmentPointer{FileName: proto.String(label)})
					}
				}
				m.Quote = &quotePreview{Own: authorACI(q.GetAuthorAciBinary(), q.GetAuthorAci()) == owner, Text: label}
			}
			if ownReaction.Valid {
				m.Reactions = append(m.Reactions, reaction{Emoji: ownReaction.String, Own: true})
			}
			if peerReaction.Valid {
				m.Reactions = append(m.Reactions, reaction{Emoji: peerReaction.String})
			}
			out = append(out, m)
		}
		if id != nil {
			last := &out[len(out)-1]
			file := media{ID: *id, Name: *name, Photo: photoToken(pointer, *name)}
			var p signalpb.AttachmentPointer
			if proto.Unmarshal(pointer, &p) == nil {
				file.Name = attachmentName(*name, &p)
				file.Video = videoToken(&p, file.Name)
				if file.Video != "" && p.GetWidth() > 0 && p.GetHeight() > 0 {
					file.Ratio = float64(p.GetHeight()) / float64(p.GetWidth())
				}
			}
			last.Files = append(last.Files, file)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	for i := range out {
		if len(out[i].GroupEvents) == 0 {
			continue
		}
		if groupNames == nil {
			groupNames, err = a.groupContactNames(ctx, owner)
			if err != nil {
				return nil, err
			}
		}
		for j := range out[i].GroupEvents {
			event := &out[i].GroupEvents[j]
			event.ActorName = groupNames[event.Actor]
			event.TargetName = groupNames[event.Target]
		}
	}
	return out, nil
}

type messageTimes struct {
	Own       bool                 `json:"own"`
	Sent      int64                `json:"sent"`
	Received  int64                `json:"received"`
	Delivered int64                `json:"delivered"`
	Read      int64                `json:"read"`
	Group     bool                 `json:"group,omitempty"`
	Members   []groupMemberReceipt `json:"members,omitempty"`
}

func (a *account) messageInfo(ctx context.Context, owner, peer, recipient string, id int64) (messageTimes, error) {
	var result messageTimes
	err := a.db.QueryRowContext(ctx, `SELECT m.sender=m.owner,m.sent,
		CASE WHEN m.sender<>m.owner THEN m.received ELSE 0 END,
		coalesce(d.at,0),coalesce(r.at,0)
		FROM live_message m
		LEFT JOIN outgoing_receipt_time d ON m.sender=m.owner AND d.owner=m.owner AND d.recipient=?4 AND d.sent=m.sent AND d.stage=?5
		LEFT JOIN outgoing_receipt_time r ON m.sender=m.owner AND r.owner=m.owner AND r.recipient=?4 AND r.sent=m.sent AND r.stage=?6
		WHERE m.owner=?1 AND m.peer=?2 AND m.id=?3`, owner, peer, id, recipient, deliveryDelivered, deliveryRead).
		Scan(&result.Own, &result.Sent, &result.Received, &result.Delivered, &result.Read)
	if errors.Is(err, sql.ErrNoRows) {
		err = errors.New("Wiadomość nie jest już dostępna.")
	}
	if _, result.Group = groupID(peer); err == nil && result.Group && result.Own {
		result.Members, err = a.groupMessageReceipts(ctx, owner, peer, id, result.Sent)
	}
	return result, err
}

const searchPageSize = 100

type messageSearchPage struct {
	IDs  []int64 `json:"ids"`
	More bool    `json:"more"`
}

func (a *account) searchMessages(ctx context.Context, owner, peer, query string, before int64) (messageSearchPage, error) {
	out := messageSearchPage{IDs: []int64{}}
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" || before < 0 || len(query) > 12<<10 {
		return out, nil
	}
	rows, err := a.db.QueryContext(ctx, `SELECT id,body FROM live_message WHERE owner=?1 AND peer=?2
		AND (?3=0 OR (timeline_at,id)<(SELECT timeline_at,id FROM message WHERE owner=?1 AND peer=?2 AND id=?3))
		ORDER BY timeline_at DESC,id DESC`, owner, peer, before)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var body string
		if err = rows.Scan(&id, &body); err != nil {
			return out, err
		}
		if strings.Contains(strings.ToLower(body), query) {
			if len(out.IDs) == searchPageSize {
				out.More = true
				break
			}
			out.IDs = append(out.IDs, id)
		}
	}
	return out, rows.Err()
}
