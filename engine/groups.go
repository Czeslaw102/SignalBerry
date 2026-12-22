package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/libsignalgo"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/types"
	"google.golang.org/protobuf/proto"
)

const groupSchema = `
CREATE TABLE IF NOT EXISTS signalberry_group (
 owner TEXT NOT NULL, peer TEXT NOT NULL, title TEXT NOT NULL DEFAULT '',
 joined TEXT NOT NULL DEFAULT '', avatar TEXT NOT NULL DEFAULT '', seen INTEGER NOT NULL,
 revision INTEGER NOT NULL DEFAULT 0, admin INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(owner,peer));
`

func groupPeer(gid types.GroupIdentifier) string {
	raw, err := gid.Bytes()
	if err != nil {
		return ""
	}
	return "group:" + base64.RawURLEncoding.EncodeToString(raw[:])
}

func groupID(peer string) (types.GroupIdentifier, bool) {
	text, ok := strings.CutPrefix(peer, "group:")
	if !ok {
		return "", false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(text)
	if err != nil || len(raw) != 32 {
		return "", false
	}
	return types.GroupIdentifier(base64.StdEncoding.EncodeToString(raw)), true
}

type groupMemberView struct {
	Peer  string `json:"peer"`
	Name  string `json:"name"`
	State string `json:"state"`
	Admin bool   `json:"admin,omitempty"`
}

type groupView struct {
	Peer          string            `json:"peer"`
	Name          string            `json:"name"`
	Description   string            `json:"description"`
	Avatar        string            `json:"avatar"`
	State         string            `json:"state"`
	Members       []groupMemberView `json:"members"`
	Admin         bool              `json:"admin"`
	CanInvite     bool              `json:"canInvite"`
	CanEdit       bool              `json:"canEdit"`
	Announcements bool              `json:"announcements"`
	Timer         uint32            `json:"timer"`
	AdminInvite   bool              `json:"adminInvite"`
	AdminEdit     bool              `json:"adminEdit"`
	LinkMode      int               `json:"linkMode"`
	Link          string            `json:"link,omitempty"`
}

func groupMemberState(g *signalmeow.Group, owner uuid.UUID, pni libsignalgo.ServiceID) (string, bool) {
	if g.Terminated {
		return "left", false
	}
	for _, member := range g.Members {
		if member.ACI == owner {
			return "member", member.Role == signalmeow.GroupMember_ADMINISTRATOR
		}
	}
	for _, member := range g.PendingMembers {
		if member.ServiceID == libsignalgo.NewACIServiceID(owner) || (!pni.IsEmpty() && member.ServiceID == pni) {
			return "invited", false
		}
	}
	for _, member := range g.RequestingMembers {
		if member.ACI == owner {
			return "requested", false
		}
	}
	return "left", false
}

func groupPermits(level signalmeow.AccessControl, admin bool) bool {
	return level == signalmeow.AccessControl_MEMBER || level == signalmeow.AccessControl_ANY ||
		(level == signalmeow.AccessControl_ADMINISTRATOR && admin)
}

func (a *account) noteGroup(owner, peer string, at int64) (bool, error) {
	res, err := a.db.Exec("INSERT INTO signalberry_group(owner,peer,seen) VALUES(?,?,?) ON CONFLICT DO NOTHING", owner, peer, at)
	if err != nil {
		return false, err
	}
	changed, err := res.RowsAffected()
	return changed != 0, err
}

func (a *account) saveGroup(ctx context.Context, cli *signalmeow.Client, g *signalmeow.Group) (groupView, error) {
	owner, id := cli.Store.ACI, groupPeer(g.GroupIdentifier)
	state, admin := groupMemberState(g, owner, cli.Store.PNIServiceID())
	view := groupView{Peer: id, Name: g.Title, Description: g.Description, State: state, Admin: admin,
		Announcements: g.AnnouncementsOnly, Timer: g.DisappearingMessagesDuration, Members: []groupMemberView{}}
	if view.Name == "" {
		view.Name = "Signal"
	}
	if a.dir != "" && g.AvatarPath != "" {
		view.Avatar = a.groupAvatar(ctx, cli, g)
	}
	if access := g.AccessControl; access != nil {
		view.AdminInvite = access.Members == signalmeow.AccessControl_ADMINISTRATOR
		view.AdminEdit = access.Attributes == signalmeow.AccessControl_ADMINISTRATOR
		view.CanInvite = state == "member" && groupPermits(access.Members, admin)
		view.CanEdit = state == "member" && groupPermits(access.Attributes, admin)
		switch access.AddFromInviteLink {
		case signalmeow.AccessControl_ANY:
			view.LinkMode = 1
		case signalmeow.AccessControl_ADMINISTRATOR:
			view.LinkMode = 2
		}
	}
	if view.LinkMode != 0 && state == "member" {
		view.Link, _ = g.GetInviteLink()
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return view, err
	}
	defer tx.Rollback()
	// Keep the previous photo visible while the new avatar is unavailable.
	// An empty server avatar path is an explicit removal.
	result, err := tx.ExecContext(ctx, `INSERT INTO signalberry_group(owner,peer,title,joined,avatar,seen,revision,admin)
		VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(owner,peer) DO UPDATE SET title=excluded.title,joined=excluded.joined,
		avatar=CASE WHEN ? THEN avatar ELSE excluded.avatar END,revision=excluded.revision,admin=excluded.admin
		WHERE excluded.revision>=revision AND (title<>excluded.title OR joined<>excluded.joined
		OR (NOT ? AND avatar<>excluded.avatar) OR revision<>excluded.revision OR admin<>excluded.admin)`,
		owner.String(), id, view.Name, state, view.Avatar, time.Now().UnixMilli(), g.Revision, admin,
		g.AvatarPath != "" && view.Avatar == "", g.AvatarPath != "" && view.Avatar == "")
	if err != nil {
		return view, err
	}
	var revision uint32
	var hasMembers bool
	err = tx.QueryRowContext(ctx, `SELECT avatar,title,joined,admin,revision,
		EXISTS(SELECT 1 FROM signalberry_group_member WHERE owner=?1 AND peer=?2)
		FROM signalberry_group WHERE owner=?1 AND peer=?2`, owner, id).
		Scan(&view.Avatar, &view.Name, &view.State, &view.Admin, &revision, &hasMembers)
	if err != nil {
		return view, err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return view, err
	}
	if revision == g.Revision && (changed != 0 || !hasMembers && len(g.Members) != 0) {
		if _, err = tx.ExecContext(ctx, "DELETE FROM signalberry_group_member WHERE owner=? AND peer=?", owner, id); err != nil {
			return view, err
		}
		for _, member := range g.Members {
			if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO signalberry_group_member VALUES(?,?,?)", owner, id, member.ACI); err != nil {
				return view, err
			}
		}
	}
	err = tx.Commit()
	if err == nil && changed != 0 {
		a.changed()
	}
	return view, err
}

func (a *account) describeGroup(ctx context.Context, cli *signalmeow.Client, g *signalmeow.Group) (groupView, error) {
	view, err := a.saveGroup(ctx, cli, g)
	if err != nil {
		return view, err
	}
	people, err := cli.Store.RecipientStore.LoadAllContacts(ctx)
	if err != nil {
		return view, err
	}
	names := make(map[string]string, len(people))
	for _, p := range people {
		name := contactName(p, "")
		if p.ACI != uuid.Nil {
			names[p.ACI.String()] = name
		}
		if p.PNI != uuid.Nil {
			names[libsignalgo.NewPNIServiceID(p.PNI).String()] = name
		}
	}
	add := func(peer, state string, admin bool) {
		name := names[peer]
		if name == "" {
			name = peer
		}
		view.Members = append(view.Members, groupMemberView{Peer: peer, Name: name, State: state, Admin: admin})
	}
	for _, m := range g.Members {
		add(m.ACI.String(), "member", m.Role == signalmeow.GroupMember_ADMINISTRATOR)
	}
	for _, m := range g.PendingMembers {
		add(m.ServiceID.String(), "invited", false)
	}
	for _, m := range g.RequestingMembers {
		add(m.ACI.String(), "requested", false)
	}
	for _, m := range g.BannedMembers {
		add(m.ServiceID.String(), "banned", false)
	}
	return view, nil
}

func (a *account) refreshGroups(cli *signalmeow.Client) {
	owner := cli.Store.ACI.String()
	rows, err := a.db.QueryContext(a.ctx, `SELECT group_identifier FROM signalmeow_groups WHERE account_id=?`, owner)
	if err != nil {
		return
	}
	var ids []types.GroupIdentifier
	for rows.Next() {
		var id types.GroupIdentifier
		if rows.Scan(&id) == nil && groupPeer(id) != "" {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if a.ctx.Err() != nil {
			return
		}
		ctx, stop := context.WithTimeout(a.ctx, 15*time.Second)
		cli.GroupCache.Delete(id)
		g, _, err := cli.RetrieveGroupByID(ctx, id, 0)
		if err == nil {
			_, _ = a.saveGroup(ctx, cli, g)
		}
		stop()
	}
}

func (a *account) addGroups(ctx context.Context, owner string, contacts map[string]contact, peers ...string) error {
	rows, err := a.contactRows(ctx, "SELECT peer,title,joined,avatar,seen,admin FROM signalberry_group WHERE owner=?", "peer"+selectedPeers, owner, peers)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var peer, name, state, avatar string
		var seen int64
		var admin bool
		if err = rows.Scan(&peer, &name, &state, &avatar, &seen, &admin); err != nil {
			return err
		}
		c := contacts[peer]
		c.Peer, c.Group, c.Avatar, c.GroupState, c.GroupAdmin = peer, true, avatar, state, admin
		if name != "" {
			c.Name = name
		} else {
			c.Name = "Signal"
		}
		if c.Last == 0 {
			c.Last = seen
		}
		contacts[peer] = c
	}
	return rows.Err()
}

func parseGroupMembers(values []string, owner uuid.UUID) ([]libsignalgo.ServiceID, error) {
	if len(values) > 999 {
		return nil, errors.New("Grupa może mieć najwyżej 1000 członków.")
	}
	out := make([]libsignalgo.ServiceID, 0, len(values))
	seen := make(map[libsignalgo.ServiceID]bool)
	for _, text := range values {
		id, err := libsignalgo.ServiceIDFromString(text)
		if err != nil || id.IsEmpty() || id.UUID == owner {
			return nil, errors.New("Wybierz prawidłowy kontakt Signal.")
		}
		if !seen[id] {
			out = append(out, id)
			seen[id] = true
		}
	}
	return out, nil
}

func groupTitle(text string) (string, error) {
	name := strings.TrimSpace(text)
	if name == "" || utf8.RuneCountInString(name) > 100 || len(name) > 400 {
		return "", errors.New("Wpisz nazwę grupy do 100 znaków.")
	}
	return name, nil
}

func (a *account) createGroup(ctx context.Context, cli *signalmeow.Client, r command) (groupView, error) {
	owner := cli.Store.ACI
	name, err := groupTitle(r.Text)
	if err != nil {
		return groupView{}, err
	}
	members, err := parseGroupMembers(r.Members, owner)
	if err != nil {
		return groupView{}, err
	}
	group := &signalmeow.Group{Title: name,
		AccessControl: &signalmeow.GroupAccessControl{Members: signalmeow.AccessControl_MEMBER,
			Attributes: signalmeow.AccessControl_MEMBER, AddFromInviteLink: signalmeow.AccessControl_UNSATISFIABLE},
		Members: []*signalmeow.GroupMember{{ACI: owner, Role: signalmeow.GroupMember_ADMINISTRATOR}}}
	for _, member := range members {
		if member.Type == libsignalgo.ServiceIDTypePNI {
			group.PendingMembers = append(group.PendingMembers, &signalmeow.PendingMember{
				ServiceID: member, Role: signalmeow.GroupMember_DEFAULT, AddedByUserID: owner})
		} else {
			group.Members = append(group.Members, &signalmeow.GroupMember{ACI: member.UUID, Role: signalmeow.GroupMember_DEFAULT})
		}
	}
	created, err := cli.CreateGroup(ctx, group)
	if err != nil {
		return groupView{}, err
	}
	if err := a.storeGroupEvent(a.ctx, r.Owner, groupPeer(created.GroupIdentifier), created.Revision, time.Now().UnixMilli(),
		[]groupTimelineEvent{{Kind: "created", Actor: r.Owner}}); err != nil {
		diagnose(a.ctx, "signal group creation notice error=%s", diagnosticError(err))
	}
	return a.describeGroup(ctx, cli, created)
}

func groupOperation(r command, g *signalmeow.Group, owner uuid.UUID, pni libsignalgo.ServiceID) (*signalmeow.GroupChange, error) {
	change := &signalmeow.GroupChange{SourceServiceID: libsignalgo.NewACIServiceID(owner)}
	state, admin := groupMemberState(g, owner, pni)
	if r.Key == "accept" || r.Key == "reject" {
		for _, m := range g.PendingMembers {
			if m.ServiceID.UUID == owner && m.ServiceID.Type == libsignalgo.ServiceIDTypeACI ||
				(!pni.IsEmpty() && m.ServiceID == pni) {
				if r.Key == "reject" {
					change.DeletePendingMembers = []*libsignalgo.ServiceID{&m.ServiceID}
				} else if m.ServiceID.Type == libsignalgo.ServiceIDTypePNI {
					change.PromotePendingPniAciMembers = []*signalmeow.PromotePendingPniAciMember{{ACI: owner, PNI: pni.UUID}}
				} else {
					change.PromotePendingMembers = []*signalmeow.PromotePendingMember{{ACI: owner}}
				}
				return change, nil
			}
		}
		return nil, errors.New("Zaproszenie do grupy jest niedostępne.")
	}
	if r.Key == "cancelRequest" && state == "requested" {
		change.DeleteRequestingMembers = []*uuid.UUID{&owner}
		return change, nil
	}
	if state != "member" {
		return nil, errors.New("Nie należysz do tej grupy.")
	}
	if r.Key == "leave" {
		admins := 0
		for _, member := range g.Members {
			if member.Role == signalmeow.GroupMember_ADMINISTRATOR {
				admins++
			}
		}
		if len(g.Members) > 1 && admin && admins == 1 {
			return nil, errors.New("Najpierw wyznacz innego administratora.")
		}
		change.DeleteMembers = []*uuid.UUID{&owner}
		return change, nil
	}
	deny := errors.New("Brak uprawnień do zmiany ustawień grupy.")
	switch r.Key {
	case "invite":
		if g.AccessControl == nil || !groupPermits(g.AccessControl.Members, admin) {
			return nil, deny
		}
		members, err := parseGroupMembers(r.Members, owner)
		if err != nil {
			return nil, err
		}
		existing := map[libsignalgo.ServiceID]bool{}
		for _, m := range g.Members {
			existing[m.UserServiceID()] = true
		}
		for _, m := range g.PendingMembers {
			existing[m.ServiceID] = true
		}
		for _, m := range members {
			if existing[m] {
				continue
			}
			if m.Type == libsignalgo.ServiceIDTypePNI {
				change.AddPendingMembers = append(change.AddPendingMembers, &signalmeow.PendingMember{ServiceID: m, Role: signalmeow.GroupMember_DEFAULT, AddedByUserID: owner})
			} else {
				change.AddMembers = append(change.AddMembers, &signalmeow.AddMember{GroupMember: signalmeow.GroupMember{ACI: m.UUID, Role: signalmeow.GroupMember_DEFAULT}})
			}
		}
		if len(change.AddMembers) == 0 && len(change.AddPendingMembers) == 0 {
			return nil, nil
		}
	case "details", "avatar", "clearAvatar":
		if g.AccessControl == nil || !groupPermits(g.AccessControl.Attributes, admin) {
			return nil, deny
		}
		switch r.Key {
		case "details":
			name, err := groupTitle(r.Text)
			if err != nil {
				return nil, err
			}
			if utf8.RuneCountInString(r.Description) > 480 || len(r.Description) > 1920 {
				return nil, errors.New("Opis grupy może mieć najwyżej 480 znaków.")
			}
			change.ModifyTitle, change.ModifyDescription = &name, &r.Description
		default:
			change.ModifyAvatar = proto.String("")
		}
	case "permissions":
		if !admin {
			return nil, deny
		}
		attributes, members := signalmeow.AccessControl_MEMBER, signalmeow.AccessControl_MEMBER
		if r.Value&1 != 0 {
			attributes = signalmeow.AccessControl_ADMINISTRATOR
		}
		if r.Value&2 != 0 {
			members = signalmeow.AccessControl_ADMINISTRATOR
		}
		change.ModifyAttributesAccess, change.ModifyMemberAccess = &attributes, &members
		change.ModifyAnnouncementsOnly = proto.Bool(r.Value&4 != 0)
	case "link", "resetLink":
		if !admin || g.AccessControl == nil {
			return nil, deny
		}
		if r.Key == "resetLink" {
			if g.AccessControl.AddFromInviteLink == signalmeow.AccessControl_UNSATISFIABLE {
				return nil, deny
			}
			password := signalmeow.GenerateInviteLinkPassword()
			change.ModifyInviteLinkPassword = &password
			break
		}
		mode := signalmeow.AccessControl_UNSATISFIABLE
		switch r.Value {
		case 0:
		case 1:
			mode = signalmeow.AccessControl_ANY
		case 2:
			mode = signalmeow.AccessControl_ADMINISTRATOR
		default:
			return nil, deny
		}
		change.ModifyAddFromInviteLinkAccess = &mode
		if r.Value != 0 && g.InviteLinkPassword == nil {
			password := signalmeow.GenerateInviteLinkPassword()
			change.ModifyInviteLinkPassword = &password
		}
	case "remove", "ban", "admin", "member", "revoke", "approve", "deny", "unban":
		if !admin {
			return nil, deny
		}
		id, err := libsignalgo.ServiceIDFromString(r.Destination)
		if err != nil || id.IsEmpty() || id.UUID == owner {
			return nil, errors.New("Wybierz prawidłowy kontakt Signal.")
		}
		switch r.Key {
		case "remove", "ban":
			change.DeleteMembers = []*uuid.UUID{&id.UUID}
			if r.Key == "ban" {
				if id.Type != libsignalgo.ServiceIDTypeACI {
					return nil, deny
				}
				change.AddBannedMembers = []*signalmeow.BannedMember{{ServiceID: id, Timestamp: uint64(time.Now().UnixMilli())}}
			}
		case "revoke":
			change.DeletePendingMembers = []*libsignalgo.ServiceID{&id}
		case "approve":
			change.PromoteRequestingMembers = []*signalmeow.RoleMember{{ACI: id.UUID, Role: signalmeow.GroupMember_DEFAULT}}
		case "deny":
			change.DeleteRequestingMembers = []*uuid.UUID{&id.UUID}
		case "unban":
			change.DeleteBannedMembers = []*libsignalgo.ServiceID{&id}
		default:
			role := signalmeow.GroupMember_DEFAULT
			if r.Key == "admin" {
				role = signalmeow.GroupMember_ADMINISTRATOR
			}
			change.ModifyMemberRoles = []*signalmeow.RoleMember{{ACI: id.UUID, Role: role}}
		}
	default:
		return nil, deny
	}
	return change, nil
}

func (a *account) groupAvatarPath(owner string, gid types.GroupIdentifier, avatar string) string {
	hash := sha256.Sum256([]byte(owner + "/" + gid.String() + "/" + avatar))
	return filepath.Join(a.dir, "group-avatars", hex.EncodeToString(hash[:])+".image")
}

func (a *account) groupAvatar(ctx context.Context, cli *signalmeow.Client, g *signalmeow.Group) string {
	dest := a.groupAvatarPath(cli.Store.ACI.String(), g.GroupIdentifier, g.AvatarPath)
	if _, err := os.Stat(dest); err == nil {
		return dest
	}
	data, err := cli.DownloadGroupAvatar(ctx, g.AvatarPath, g.GroupMasterKey)
	if err != nil {
		diagnose(ctx, "signal group avatar fetch error=%s", diagnosticError(err))
		return ""
	}
	return writeGroupAvatar(dest, data)
}

func writeGroupAvatar(dest string, data []byte) string {
	if len(data) == 0 || len(data) > 8<<20 {
		return ""
	}
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return ""
	}
	file, err := os.CreateTemp(dir, ".avatar-")
	if err != nil {
		return ""
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if errors.Join(err, file.Close()) != nil || os.Rename(file.Name(), dest) != nil {
		return ""
	}
	return dest
}

func (a *account) groupCommand(ctx context.Context, cli *signalmeow.Client, r command) (groupView, error) {
	if r.Op == "groupCreate" {
		return a.createGroup(ctx, cli, r)
	}
	gid, ok := groupID(r.Peer)
	if !ok {
		return groupView{}, errors.New("Nieprawidłowa grupa Signal.")
	}
	if r.Op == "groupInfo" {
		cli.GroupCache.Delete(gid)
	}
	g, _, err := cli.RetrieveGroupByID(ctx, gid, 0)
	if err != nil {
		if errors.Is(err, signalmeow.AuthorizationFailedError) {
			var local groupView
			local.Peer = r.Peer
			local.Members = []groupMemberView{}
			localErr := a.db.QueryRowContext(ctx, "SELECT title,joined,avatar FROM signalberry_group WHERE owner=? AND peer=?", r.Owner, r.Peer).
				Scan(&local.Name, &local.State, &local.Avatar)
			if localErr == nil && (local.State == "requested" || local.State == "left") {
				if r.Op == "groupInfo" {
					return local, nil
				}
				if r.Key == "cancelRequest" && local.State == "requested" {
					client, ok := any(cli).(groupInviteClient)
					if !ok {
						return local, err
					}
					key, err := cli.Store.GroupStore.MasterKeyFromGroupIdentifier(ctx, gid)
					if err != nil {
						return local, err
					}
					bytes, err := base64.StdEncoding.Strict().DecodeString(string(key))
					if err != nil || len(bytes) != 32 {
						return local, errors.New("Nieprawidłowa grupa Signal.")
					}
					if patched, ok := any(cli).(interface {
						CancelGroupJoinWithChange(context.Context, libsignalgo.GroupMasterKey, func(*signalpb.GroupContextV2)) error
					}); ok {
						err = patched.CancelGroupJoinWithChange(ctx, libsignalgo.GroupMasterKey(bytes), a.ownGroupChange(cli, r.Owner))
					} else {
						err = client.CancelGroupJoin(ctx, libsignalgo.GroupMasterKey(bytes))
					}
					if err != nil {
						return local, err
					}
					_, err = a.db.ExecContext(ctx, "UPDATE signalberry_group SET joined='left' WHERE owner=? AND peer=?", r.Owner, r.Peer)
					if err == nil {
						local.State = "left"
						a.changed()
					}
					return local, err
				}
			}
		}
		return groupView{}, err
	}
	if r.Op == "groupInfo" {
		return a.describeGroup(ctx, cli, g)
	}
	change, err := groupOperation(r, g, cli.Store.ACI, cli.Store.PNIServiceID())
	if err != nil {
		return groupView{}, err
	}
	if change == nil {
		return a.describeGroup(ctx, cli, g)
	}
	var avatarData []byte
	if r.Key == "avatar" {
		file, size, mime, openErr := a.openOutgoingAttachment(r.Path)
		if openErr != nil {
			return groupView{}, openErr
		}
		defer file.Close()
		if size < 1 || size > 8<<20 || !strings.HasPrefix(mime, "image/") {
			return groupView{}, errors.New("Wybierz zdjęcie grupy do 8 MiB.")
		}
		data, readErr := io.ReadAll(io.LimitReader(file, 8<<20+1))
		if readErr != nil {
			return groupView{}, readErr
		}
		if len(data) > 8<<20 {
			return groupView{}, errors.New("Wybierz zdjęcie grupy do 8 MiB.")
		}
		avatar, uploadErr := cli.UploadGroupAvatar(ctx, data, gid, g.GroupMasterKey)
		if uploadErr != nil {
			return groupView{}, uploadErr
		}
		change.ModifyAvatar = &avatar
		avatarData = data
	}
	var revision uint32
	if patched, ok := any(cli).(interface {
		UpdateGroupWithChange(context.Context, *signalmeow.GroupChange, types.GroupIdentifier, func(*signalpb.GroupContextV2)) (uint32, error)
	}); ok {
		revision, err = patched.UpdateGroupWithChange(ctx, change, gid, a.ownGroupChange(cli, r.Owner))
	} else {
		revision, err = cli.UpdateGroup(ctx, change, gid)
	}
	if err != nil {
		return groupView{}, err
	}
	if len(avatarData) > 0 && change.ModifyAvatar != nil {
		writeGroupAvatar(a.groupAvatarPath(r.Owner, gid, *change.ModifyAvatar), avatarData)
	}
	switch r.Key {
	case "leave", "reject", "cancelRequest":
		_, err = a.db.ExecContext(ctx, "UPDATE signalberry_group SET joined='left',admin=0,revision=? WHERE owner=? AND peer=?", revision, r.Owner, r.Peer)
		if err == nil {
			a.changed()
		}
		return groupView{Peer: r.Peer, Name: g.Title, State: "left", Members: []groupMemberView{}}, err
	}
	updated, _, err := cli.RetrieveGroupByID(ctx, gid, revision)
	if err != nil {
		return groupView{}, err
	}
	return a.describeGroup(ctx, cli, updated)
}

type groupRefreshRequest struct {
	client      *signalmeow.Client
	id          types.GroupIdentifier
	revision    uint32
	adminDelete *signalpb.DataMessage_AdminDelete
	sender      uuid.UUID
	server      uint64
}

func (a *account) runGroupRefresh() {
	defer a.wg.Done()
	for {
		select {
		case <-a.ctx.Done():
			return
		case refresh := <-a.groupRefresh:
			a.mu.Lock()
			current := a.client == refresh.client
			a.mu.Unlock()
			if !current {
				continue
			}
			ctx, stop := context.WithTimeout(a.ctx, 20*time.Second)
			g, _, err := refresh.client.RetrieveGroupByID(ctx, refresh.id, refresh.revision)
			if err == nil {
				_, _ = a.saveGroup(ctx, refresh.client, g)
				if refresh.adminDelete != nil {
					a.applyGroupAdminDelete(ctx, g, refresh)
				}
			} else if errors.Is(err, signalmeow.AuthorizationFailedError) {
				result, writeErr := a.db.ExecContext(ctx, "UPDATE signalberry_group SET joined='left',admin=0,revision=? WHERE owner=? AND peer=? AND revision<? AND joined='member'", refresh.revision, refresh.client.Store.ACI.String(), groupPeer(refresh.id), refresh.revision)
				if writeErr == nil {
					if n, _ := result.RowsAffected(); n != 0 {
						a.changed()
					}
				}
			}
			stop()
		}
	}
}

func (a *account) checkGroupSend(ctx context.Context, cli *signalmeow.Client, id types.GroupIdentifier) error {
	g, _, err := cli.RetrieveGroupByID(ctx, id, 0)
	if err != nil {
		return err
	}
	state, admin := groupMemberState(g, cli.Store.ACI, cli.Store.PNIServiceID())
	if state != "member" {
		return errors.New("Nie należysz do tej grupy.")
	}
	if g.AnnouncementsOnly && !admin {
		return errors.New("W tej grupie pisać mogą tylko administratorzy.")
	}
	if g.DisappearingMessagesDuration != 0 {
		return errors.New("Ta rozmowa ma włączone znikające wiadomości. Użyj telefonu głównego.")
	}
	return nil
}

type groupInviteClient interface {
	PreviewGroupInvite(context.Context, libsignalgo.GroupMasterKey, []byte) (*signalmeow.Group, *signalpb.GroupJoinInfo, error)
	JoinGroupInvite(context.Context, libsignalgo.GroupMasterKey, []byte) (*signalmeow.Group, bool, error)
	CancelGroupJoin(context.Context, libsignalgo.GroupMasterKey) error
}

func decodeGroupInvite(text string) (libsignalgo.GroupMasterKey, []byte, error) {
	var key libsignalgo.GroupMasterKey
	bad := errors.New("Wklej prawidłowy link do grupy Signal.")
	if len(text) > 1024 {
		return key, nil, bad
	}
	link, err := url.Parse(strings.TrimSpace(text))
	if err != nil || link.Scheme != "https" || !strings.EqualFold(link.Host, "signal.group") ||
		link.User != nil || (link.Path != "" && link.Path != "/") || link.RawQuery != "" || link.Fragment == "" {
		return key, nil, bad
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(strings.TrimRight(link.Fragment, "="))
	if err != nil {
		return key, nil, bad
	}
	payload := &signalpb.GroupInviteLink{}
	if err = proto.Unmarshal(raw, payload); err != nil {
		return key, nil, bad
	}
	content := payload.GetContentsV1()
	if len(content.GetGroupMasterKey()) != len(key) || len(content.GetInviteLinkPassword()) != 16 {
		return key, nil, bad
	}
	copy(key[:], content.GetGroupMasterKey())
	return key, content.GetInviteLinkPassword(), nil
}

func (a *account) groupLinkCommand(ctx context.Context, cli *signalmeow.Client, r command) (groupView, error) {
	key, password, err := decodeGroupInvite(r.Text)
	if err != nil {
		return groupView{}, err
	}
	invites, ok := any(cli).(groupInviteClient)
	if !ok {
		return groupView{}, errors.New("Ten build nie obsługuje linków do grup.")
	}
	if r.Op == "groupLinkPreview" {
		g, info, err := invites.PreviewGroupInvite(ctx, key, password)
		if err != nil {
			return groupView{}, errors.New("Nie udało się odczytać zaproszenia do grupy.")
		}
		state := "invited"
		if info.PendingAdminApproval {
			state = "requested"
		}
		return groupView{Peer: groupPeer(g.GroupIdentifier), Name: g.Title, Description: g.Description, State: state, LinkMode: int(info.GetAddFromInviteLink())}, nil
	}
	var g *signalmeow.Group
	var pending bool
	if patched, ok := any(cli).(interface {
		JoinGroupInviteWithChange(context.Context, libsignalgo.GroupMasterKey, []byte, func(*signalpb.GroupContextV2)) (*signalmeow.Group, bool, error)
	}); ok {
		g, pending, err = patched.JoinGroupInviteWithChange(ctx, key, password, a.ownGroupChange(cli, r.Owner))
	} else {
		g, pending, err = invites.JoinGroupInvite(ctx, key, password)
	}
	if err != nil {
		return groupView{}, errors.New("Nie udało się dołączyć do grupy.")
	}
	if pending && len(g.RequestingMembers) == 0 {
		g.RequestingMembers = []*signalmeow.RequestingMember{{ACI: cli.Store.ACI}}
	}
	return a.describeGroup(ctx, cli, g)
}

func (a *account) applyGroupAdminDelete(ctx context.Context, group *signalmeow.Group, refresh groupRefreshRequest) {
	_, admin := groupMemberState(group, refresh.sender, libsignalgo.EmptyServiceID)
	target := refresh.adminDelete.GetTargetSentTimestamp()
	author, err := uuid.FromBytes(refresh.adminDelete.GetTargetAuthorAciBinary())
	if !admin || err != nil || author == uuid.Nil || !validReceiptTime(target) || refresh.server < target ||
		refresh.server-target > uint64((24*time.Hour)/time.Millisecond) {
		return
	}
	owner, peer := refresh.client.Store.ACI.String(), groupPeer(group.GroupIdentifier)
	if err = a.deleteLocalMessage(ctx, owner, peer, author.String(), target); err == nil {
		a.changed()
	}
}
