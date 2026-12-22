package main

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
)

const groupHistorySchema = `
CREATE TABLE IF NOT EXISTS signalberry_group_event (
 id INTEGER PRIMARY KEY, owner TEXT NOT NULL, peer TEXT NOT NULL, revision INTEGER NOT NULL,
 at INTEGER NOT NULL, events BLOB NOT NULL, UNIQUE(owner,peer,revision));
CREATE INDEX IF NOT EXISTS signalberry_group_event_time ON signalberry_group_event(owner,peer,at,id);
CREATE TABLE IF NOT EXISTS signalberry_group_member (
 owner TEXT NOT NULL, peer TEXT NOT NULL, member TEXT NOT NULL, PRIMARY KEY(owner,peer,member));
CREATE TABLE IF NOT EXISTS group_message_recipient (
 owner TEXT NOT NULL, peer TEXT NOT NULL, sent INTEGER NOT NULL, recipient TEXT NOT NULL,
 PRIMARY KEY(owner,peer,sent,recipient));
`

// The roster contains full members only. The owner's membership lives on the
// group row and can change independently (for example after leaving a group).
func (a *account) groupsInCommon(ctx context.Context, owner, member string) ([]contact, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT g.peer, coalesce(nullif(g.title,''),'Signal'), g.avatar, g.admin
		FROM signalberry_group g WHERE g.owner=? AND g.joined='member'
		AND EXISTS (SELECT 1 FROM signalberry_group_member m WHERE m.owner=g.owner AND m.peer=g.peer AND m.member=?)
		ORDER BY 2 COLLATE NOCASE, g.peer`, owner, member)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := []contact{}
	for rows.Next() {
		item := contact{Group: true, GroupState: "member"}
		if err = rows.Scan(&item.Peer, &item.Name, &item.Avatar, &item.GroupAdmin); err != nil {
			return nil, err
		}
		groups = append(groups, item)
	}
	return groups, rows.Err()
}

// These subqueries use the outer message row m. A saved recipient list takes
// precedence over cached membership, which is only a fallback for older messages.
const groupRecipientSnapshotSQL = `SELECT recipient FROM group_message_recipient
	WHERE owner=m.owner AND peer=m.peer AND sent=m.sent`

const groupDeliverySQL = `(SELECT max(r.stage) FROM outgoing_receipt r
	WHERE r.owner=m.owner AND r.recipient<>m.owner
	AND r.sent IN (SELECT m.sent UNION ALL SELECT sent FROM message_edit WHERE message=m.id)
	AND r.recipient IN (` + groupRecipientSnapshotSQL + `
		UNION ALL SELECT member FROM signalberry_group_member
		WHERE owner=m.owner AND peer=m.peer AND NOT EXISTS (` + groupRecipientSnapshotSQL + `)))`

type groupTimelineEvent struct {
	Kind       string `json:"kind"`
	Actor      string `json:"actor,omitempty"`
	Target     string `json:"target,omitempty"`
	ActorName  string `json:"actorName,omitempty"`
	TargetName string `json:"targetName,omitempty"`
	Text       string `json:"text,omitempty"`
}

func groupTimelineEvents(change *signalmeow.GroupChange) []groupTimelineEvent {
	var entries []groupTimelineEvent
	actor := change.SourceServiceID.String()
	add := func(kind, target, text string) {
		entries = append(entries, groupTimelineEvent{Kind: kind, Actor: actor, Target: target, Text: text})
	}
	for _, member := range change.AddMembers {
		target := member.ACI.String()
		kind := "added"
		if member.JoinFromInviteLink || actor == target {
			kind = "joined"
		}
		add(kind, target, "")
	}
	for _, member := range change.DeleteMembers {
		kind := "removed"
		if actor == member.String() {
			kind = "left"
		}
		add(kind, member.String(), "")
	}
	for _, member := range change.AddPendingMembers {
		add("invited", member.ServiceID.String(), "")
	}
	for _, member := range change.DeletePendingMembers {
		kind := "revoked"
		if actor == member.String() {
			kind = "declined"
		}
		add(kind, member.String(), "")
	}
	for _, member := range change.PromotePendingMembers {
		add("joined", member.ACI.String(), "")
	}
	for _, member := range change.PromotePendingPniAciMembers {
		add("joined", member.ACI.String(), "")
	}
	for _, member := range change.AddRequestingMembers {
		add("requested", member.ACI.String(), "")
	}
	for _, member := range change.DeleteRequestingMembers {
		kind := "requestDenied"
		if actor == member.String() {
			kind = "requestWithdrawn"
		}
		add(kind, member.String(), "")
	}
	for _, member := range change.PromoteRequestingMembers {
		add("approved", member.ACI.String(), "")
	}
	for _, member := range change.ModifyMemberRoles {
		kind := "member"
		if member.Role == signalmeow.GroupMember_ADMINISTRATOR {
			kind = "admin"
		}
		add(kind, member.ACI.String(), "")
	}
	if change.ModifyTitle != nil {
		add("title", "", *change.ModifyTitle)
	}
	if change.ModifyAvatar != nil {
		kind := "avatar"
		if *change.ModifyAvatar == "" {
			kind = "avatarRemoved"
		}
		add(kind, "", "")
	}
	if change.ModifyDescription != nil {
		add("description", "", "")
	}
	if change.ModifyDisappearingMessagesDuration != nil {
		add("timer", "", "")
	}
	if change.ModifyAttributesAccess != nil || change.ModifyMemberAccess != nil || change.ModifyAnnouncementsOnly != nil {
		add("permissions", "", "")
	}
	if change.ModifyAddFromInviteLinkAccess != nil || change.ModifyInviteLinkPassword != nil {
		add("inviteLink", "", "")
	}
	if change.TerminateGroup {
		add("terminated", "", "")
	}
	return entries
}

func (a *account) storeGroupEvent(ctx context.Context, owner, peer string, revision uint32, at int64, events []groupTimelineEvent) error {
	if len(events) == 0 {
		return nil
	}
	if at <= 0 {
		at = time.Now().UnixMilli()
	}
	raw, err := json.Marshal(events)
	if err != nil {
		return err
	}
	res, err := a.db.ExecContext(ctx, `INSERT INTO signalberry_group_event(owner,peer,revision,at,events)
		VALUES(?,?,?,?,?) ON CONFLICT(owner,peer,revision) DO NOTHING`, owner, peer, revision, at, raw)
	if err == nil {
		if n, _ := res.RowsAffected(); n != 0 {
			a.changed()
		}
	}
	return err
}

func (a *account) ownGroupChange(cli *signalmeow.Client, owner string) func(*signalpb.GroupContextV2) {
	return func(group *signalpb.GroupContextV2) {
		confirmed, err := cli.DecryptGroupChange(a.ctx, group)
		if err != nil {
			diagnose(a.ctx, "signal local group notice error=%s", diagnosticError(err))
			return
		}
		gid, err := cli.StoreMasterKey(a.ctx, confirmed.GroupMasterKey)
		if err == nil {
			err = a.storeGroupEvent(a.ctx, owner, groupPeer(gid), confirmed.Revision, time.Now().UnixMilli(), groupTimelineEvents(confirmed))
		}
		if err != nil {
			diagnose(a.ctx, "signal group notice storage error=%s", diagnosticError(err))
		}
	}
}

func (a *account) groupContactNames(ctx context.Context, owner string) (map[string]string, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT coalesce(aci_uuid,''), coalesce(pni_uuid,''),
		coalesce(nullif(nickname,''),nullif(contact_name,''),nullif(profile_name,''),e164_number,'')
		FROM signalmeow_recipients WHERE account_id=?`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := make(map[string]string)
	for rows.Next() {
		var aci, pni, name string
		if err := rows.Scan(&aci, &pni, &name); err != nil {
			return nil, err
		}
		if aci != "" {
			names[aci] = name
		}
		if pni != "" {
			names["PNI:"+pni] = name
		}
	}
	return names, rows.Err()
}

type groupMemberReceipt struct {
	Peer      string `json:"peer"`
	Name      string `json:"name,omitempty"`
	Delivered int64  `json:"delivered,omitempty"`
	Read      int64  `json:"read,omitempty"`
}

func groupReceiptMessage(m *signalpb.DataMessage) bool {
	return m.GetBody() != "" || len(m.GetAttachments()) != 0 || m.GetPollCreate() != nil
}

func (a *account) rememberGroupRecipients(ctx context.Context, owner, peer string, sent uint64, members []uuid.UUID) error {
	if !validReceiptTime(sent) || len(members) == 0 {
		return nil
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, member := range members {
		if member == uuid.Nil || member.String() == owner {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO group_message_recipient VALUES(?,?,?,?)`, owner, peer, sent, member); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (a *account) groupMessageReceipts(ctx context.Context, owner, peer string, id, sent int64) ([]groupMemberReceipt, error) {
	// A snapshot survives membership changes. For messages stored without a
	// snapshot, only show actual receipts tied to members of the known group.
	rows, err := a.db.QueryContext(ctx, `WITH versions(sent) AS (
		SELECT ?3 UNION SELECT sent FROM message_edit WHERE message=?4
	), snapshot(recipient) AS (
		SELECT recipient FROM group_message_recipient WHERE owner=?1 AND peer=?2 AND sent=?3
	), confirmations AS (
		SELECT recipient, min(CASE WHEN stage=?5 THEN at END) delivered, min(CASE WHEN stage=?6 THEN at END) read
		FROM outgoing_receipt_time WHERE owner=?1 AND sent IN (SELECT sent FROM versions) GROUP BY recipient
	), recipients(recipient) AS (
		SELECT recipient FROM snapshot
		UNION ALL
		SELECT member FROM signalberry_group_member WHERE owner=?1 AND peer=?2
		AND NOT EXISTS(SELECT 1 FROM snapshot) AND member IN (SELECT recipient FROM confirmations)
	)
	SELECT p.recipient, coalesce(nullif(n.nickname,''),nullif(n.contact_name,''),nullif(n.profile_name,''),n.e164_number,''),
		coalesce(c.delivered,0),coalesce(c.read,0)
	FROM recipients p LEFT JOIN confirmations c USING(recipient)
	LEFT JOIN signalmeow_recipients n ON n.account_id=?1 AND n.aci_uuid=p.recipient
	WHERE p.recipient<>?1 ORDER BY c.read DESC,c.delivered DESC,2 COLLATE NOCASE,p.recipient`,
		owner, peer, sent, id, deliveryDelivered, deliveryRead)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []groupMemberReceipt
	for rows.Next() {
		var receipt groupMemberReceipt
		if err := rows.Scan(&receipt.Peer, &receipt.Name, &receipt.Delivered, &receipt.Read); err != nil {
			return nil, err
		}
		out = append(out, receipt)
	}
	return out, rows.Err()
}
