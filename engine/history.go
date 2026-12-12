package main

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/libsignalgo"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/types"
	"google.golang.org/protobuf/proto"
)

const schema = `
CREATE TABLE IF NOT EXISTS message (
 id INTEGER PRIMARY KEY, owner TEXT NOT NULL, peer TEXT NOT NULL, sender TEXT NOT NULL,
 sent INTEGER NOT NULL, body TEXT NOT NULL, received INTEGER NOT NULL DEFAULT 0,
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
` + liveMessageView + receiptSchema + hubSchema + safetySchema + messageDetailSchema

const liveMessageView = `
CREATE VIEW IF NOT EXISTS live_message AS SELECT m.id,m.owner,m.peer,m.sender,m.sent,m.received,
 coalesce((SELECT body FROM message_edit WHERE message=m.id ORDER BY sent DESC LIMIT 1),m.body) AS body,
 EXISTS(SELECT 1 FROM message_edit WHERE message=m.id) AS edited
 FROM message m WHERE NOT EXISTS (SELECT 1 FROM deleted_message d
 WHERE d.owner=m.owner AND d.peer=m.peer AND d.sender=m.sender AND d.sent=m.sent);
`

func (a *account) upgradeTimeline() error {
	tx, err := a.db.BeginTx(a.ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var hasReceived bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('message') WHERE name='received')").Scan(&hasReceived); err != nil {
		return err
	}
	if !hasReceived {
		// Old records lack a local receive time. Keep their insertion order
		// without changing the wire timestamps used to identify them.
		if _, err = tx.Exec(`DROP VIEW IF EXISTS live_message;
			ALTER TABLE message ADD COLUMN received INTEGER NOT NULL DEFAULT 0;` + liveMessageView); err != nil {
			return err
		}
	}
	if _, err = tx.Exec("CREATE INDEX IF NOT EXISTS history_timeline ON message(owner,peer,received,id)"); err != nil {
		return err
	}
	return tx.Commit()
}

func fileName(p *signalpb.AttachmentPointer) string {
	name := filepath.Base(strings.ReplaceAll(p.GetFileName(), "\\", "/"))
	if name == "." || name == ".." || name == "/" {
		return "zalacznik"
	}
	return name
}

func (a *account) record(owner, peer, sender string, m *signalpb.DataMessage) error {
	_, err := a.recordIncoming(owner, peer, sender, m)
	return err
}

func (a *account) recordIncoming(owner, peer, sender string, m *signalpb.DataMessage) (inserted bool, err error) {
	return a.recordAt(owner, peer, sender, m, time.Now().UnixMilli())
}

func (a *account) recordAt(owner, peer, sender string, m *signalpb.DataMessage, received int64) (inserted bool, err error) {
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
	if detail, detailErr := a.recordDetail(tx, owner, peer, sender, m); detail {
		if detailErr != nil {
			return false, detailErr
		}
		return false, tx.Commit()
	}
	if m.GetIsViewOnce() || m.GetExpireTimer() > 0 || (m.GetBody() == "" && len(m.Attachments) == 0) {
		return false, tx.Commit()
	}
	res, err := tx.Exec(`INSERT INTO message(owner,peer,sender,sent,body,received) SELECT ?1,?2,?3,?4,?5,?6 WHERE NOT EXISTS (
		SELECT 1 FROM deleted_message WHERE owner=?1 AND peer=?2 AND sender=?3 AND sent=?4)
	ON CONFLICT(owner,peer,sender,sent) DO NOTHING`, owner, peer, sender, m.GetTimestamp(), m.GetBody(), received)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n == 0 {
		return false, tx.Commit()
	}
	id, err := res.LastInsertId()
	if err != nil {
		return false, err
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
	for _, p := range m.Attachments {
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

type contact struct {
	Peer         string `json:"peer"`
	Name         string `json:"name"`
	Phone        string `json:"phone"`
	Last         int64  `json:"last"`
	Preview      string `json:"preview,omitempty"`
	LastOwn      bool   `json:"lastOwn,omitempty"`
	LastDelivery int    `json:"lastDelivery,omitempty"`
	LastFiles    bool   `json:"lastFiles,omitempty"`
	Avatar       string `json:"avatar,omitempty"`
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
	rows, err := a.db.QueryContext(ctx, `SELECT latest.peer, latest.sent, substr(m.body,1,160), m.sender=m.owner,
		EXISTS (SELECT 1 FROM attachment WHERE message=m.id),
		CASE WHEN m.sender=m.owner THEN coalesce(o.stage,1) ELSE 0 END
		FROM (SELECT peer, MAX(sent) AS sent FROM live_message WHERE owner=?1 GROUP BY peer) latest
		JOIN live_message m ON m.id=(SELECT id FROM live_message
			WHERE owner=?1 AND peer=latest.peer AND sent=latest.sent ORDER BY id DESC LIMIT 1)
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
	ID        int64         `json:"id"`
	Own       bool          `json:"own"`
	Sent      int64         `json:"sent"`
	DisplayAt int64         `json:"displayAt"`
	Text      string        `json:"text"`
	Edited    bool          `json:"edited,omitempty"`
	Delivery  int           `json:"delivery,omitempty"`
	UnreadAt  uint64        `json:"unreadAt,omitempty"`
	Files     []media       `json:"files"`
	Quote     *quotePreview `json:"quote,omitempty"`
	Reactions []reaction    `json:"reactions,omitempty"`
}

func (a *account) history(ctx context.Context, owner, peer string, before int64) ([]message, error) {
	return a.historyRange(ctx, owner, peer, peer, before, 0)
}

func (a *account) historyRange(ctx context.Context, owner, peer, receiptPeer string, before, floor int64) ([]message, error) {
	return a.historyWindow(ctx, owner, peer, receiptPeer, before, floor, 0)
}

func (a *account) historyWindow(ctx context.Context, owner, peer, receiptPeer string, before, floor, around int64) ([]message, error) {
	if before < 0 || floor < 0 || around < 0 {
		return nil, errors.New("Nieprawidłowa strona.")
	}
	rows, err := a.db.QueryContext(ctx, `WITH nearby AS (
		SELECT received,id FROM live_message WHERE owner=?1 AND peer=?2 AND ?6>0
		AND (received,id)>=(SELECT received,id FROM live_message WHERE owner=?1 AND peer=?2 AND id=?6)
		ORDER BY received,id LIMIT 12
	), page AS (
		SELECT m.*,coalesce((SELECT max(e.sent) FROM message_edit e WHERE e.message=m.id),m.sent) AS version
		FROM live_message m WHERE m.owner=?1 AND m.peer=?2
		AND (?3=0 OR (m.received,m.id)<(coalesce((SELECT received FROM message WHERE owner=?1 AND peer=?2 AND id=?3),0),?3))
		AND (?4=0 OR (m.received,m.id)>=(coalesce((SELECT received FROM message WHERE owner=?1 AND peer=?2 AND id=?4),0),?4))
		AND (?6=0 OR (m.received,m.id)<=(SELECT received,id FROM nearby ORDER BY received DESC,id DESC LIMIT 1))
		ORDER BY m.received DESC,m.id DESC LIMIT CASE WHEN ?4>0 THEN -1 ELSE 50 END
	)
	SELECT m.id,m.sender=m.owner,m.sent,
		CASE WHEN m.received>0 AND (m.sent<=0 OR m.sent>m.received) THEN m.received ELSE m.sent END,
		m.body,m.edited,
		CASE WHEN m.sender=m.owner THEN coalesce(o.stage,1) ELSE 0 END,
		CASE WHEN m.sender<>m.owner AND r.sent IS NULL THEN m.version ELSE 0 END,
		f.id,f.name,f.pointer,q.quote,
		(SELECT emoji FROM message_reaction WHERE owner=m.owner AND peer=m.peer AND author=m.sender AND target=m.sent
		 AND reactor=m.owner AND emoji<>''),
		(SELECT emoji FROM message_reaction WHERE owner=m.owner AND peer=m.peer AND author=m.sender AND target=m.sent
		 AND reactor<>m.owner AND emoji<>'' ORDER BY stamp DESC LIMIT 1)
	FROM page m
	LEFT JOIN outgoing_receipt o ON m.sender=m.owner AND o.owner=m.owner AND o.recipient=?5 AND o.sent=m.version
	LEFT JOIN incoming_read r ON m.sender<>m.owner AND r.owner=m.owner AND r.sender=m.sender AND r.sent=m.version
	LEFT JOIN message_quote q ON q.message=m.id
	LEFT JOIN attachment f ON f.message=m.id ORDER BY m.received DESC,m.id DESC,f.id`, owner, peer, before, floor, receiptPeer, around)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []message{}
	for rows.Next() {
		var m message
		var id *int64
		var name *string
		var pointer, quote []byte
		var ownReaction, peerReaction sql.NullString
		if err = rows.Scan(&m.ID, &m.Own, &m.Sent, &m.DisplayAt, &m.Text, &m.Edited, &m.Delivery, &m.UnreadAt, &id, &name, &pointer, &quote, &ownReaction, &peerReaction); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].ID != m.ID {
			m.Files = []media{}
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
				file.Video = videoToken(&p, *name)
				if file.Video != "" && p.GetWidth() > 0 && p.GetHeight() > 0 {
					file.Ratio = float64(p.GetHeight()) / float64(p.GetWidth())
				}
			}
			last.Files = append(last.Files, file)
		}
	}
	return out, rows.Err()
}

type messageTimes struct {
	Own       bool  `json:"own"`
	Sent      int64 `json:"sent"`
	Received  int64 `json:"received"`
	Delivered int64 `json:"delivered"`
	Read      int64 `json:"read"`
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
		AND (?3=0 OR (received,id)<(SELECT received,id FROM message WHERE owner=?1 AND peer=?2 AND id=?3))
		ORDER BY received DESC,id DESC`, owner, peer, before)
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
