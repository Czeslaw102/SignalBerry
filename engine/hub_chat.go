package main

import (
	"context"
	"database/sql"
	"errors"

	"go.mau.fi/mautrix-signal/pkg/libsignalgo"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
)

type hubChatOpening struct {
	Session status    `json:"session"`
	Person  contact   `json:"person"`
	History []message `json:"history"`
}

func (a *account) openHubChat(ctx context.Context, cli *signalmeow.Client, s status, r command) (hubChatOpening, error) {
	opening := hubChatOpening{Session: s}
	if cli == nil || s.Owner == "" || s.Owner != r.Owner {
		return opening, nil
	}
	person, err := a.hubChatPerson(ctx, s.Owner, r.Peer)
	if err != nil {
		return opening, err
	}
	opening.Person = person
	opening.History, err = a.historyWindow(ctx, s.Owner, r.Peer, a.receiptRecipient(ctx, cli, r.Peer), 0, 0, 0)
	return opening, err
}

// The Hub already supplies the chat's identifier. Read one recipient or group
// from SQLite without building the list of conversations and their previews.
func (a *account) hubChatPerson(ctx context.Context, owner, peer string) (contact, error) {
	person := contact{Peer: peer}
	if _, isGroup := groupID(peer); isGroup {
		person.Group, person.GroupState = true, "unknown"
		err := a.db.QueryRowContext(ctx, `SELECT title,joined,avatar,admin FROM signalberry_group
			WHERE owner=? AND peer=?`, owner, peer).
			Scan(&person.Name, &person.GroupState, &person.Avatar, &person.GroupAdmin)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		return person, err
	}

	id, err := libsignalgo.ServiceIDFromString(peer)
	if err != nil || id.IsEmpty() {
		return person, errors.New("Nieprawidłowa rozmowa.")
	}
	column := "aci_uuid"
	if id.Type == libsignalgo.ServiceIDTypePNI {
		column = "pni_uuid"
	}
	err = a.db.QueryRowContext(ctx, `SELECT
		coalesce(nullif(nickname,''),nullif(contact_name,''),nullif(profile_name,''),e164_number),e164_number
		FROM signalmeow_recipients WHERE account_id=? AND blocked=0 AND `+column+`=?`, owner, id.UUID.String()).
		Scan(&person.Name, &person.Phone)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && person.Name == "") {
		err = a.db.QueryRowContext(ctx, "SELECT name,phone FROM backup_contact WHERE owner=? AND peer=?", owner, peer).
			Scan(&person.Name, &person.Phone)
	}
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	person.Avatar = cachedAvatar(avatarBase(a.dir, owner, peer))
	return person, err
}
