package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/libsignalgo"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
)

const safetySchema = `
CREATE TABLE IF NOT EXISTS verified_identity (
 owner TEXT NOT NULL, peer TEXT NOT NULL, fingerprint BLOB NOT NULL, refresh_needed INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(owner,peer));
`

var errSafetyChanged = errors.New("Klucz bezpieczeństwa kontaktu się zmienił. Otwórz jego profil, odśwież klucz i porównaj numer bezpieczeństwa.")

type safetyNumber struct {
	State  string `json:"state"`
	Number string `json:"number,omitempty"`
	QR     []byte `json:"qr,omitempty"`
	Token  string `json:"token,omitempty"`
}

type safetyRefreshKey struct{}

func (a *account) safetyACI(ctx context.Context, owner string, peer libsignalgo.ServiceID) (libsignalgo.ServiceID, error) {
	if peer.Type != libsignalgo.ServiceIDTypePNI {
		return peer, nil
	}
	var aci uuid.UUID
	err := a.db.QueryRowContext(ctx, `SELECT aci_uuid FROM signalmeow_recipients
		WHERE account_id=? AND pni_uuid=? AND aci_uuid IS NOT NULL`, owner, peer.UUID.String()).Scan(&aci)
	if errors.Is(err, sql.ErrNoRows) {
		return libsignalgo.EmptyServiceID, nil
	}
	return libsignalgo.NewACIServiceID(aci), err
}

func (a *account) safetyKeys(ctx context.Context, owner, peer string) (key, pin []byte, refreshNeeded bool, err error) {
	err = a.db.QueryRowContext(ctx, `SELECT k.key,v.fingerprint,coalesce(v.refresh_needed,0) FROM (SELECT 1)
		LEFT JOIN signalmeow_identity_keys k ON k.account_id=?1 AND k.their_service_id=?2
		LEFT JOIN verified_identity v ON v.owner=?1 AND v.peer=?2`, owner, peer).Scan(&key, &pin, &refreshNeeded)
	return
}

func safetyPin(local, remote []byte) []byte {
	digest := sha256.New()
	digest.Write(local)
	digest.Write(remote)
	return digest.Sum(nil)
}

func signalFingerprint(owner, peer uuid.UUID, localKey *libsignalgo.PublicKey, remote []byte) (*libsignalgo.Fingerprint, error) {
	remoteKey, err := libsignalgo.DeserializePublicKey(remote)
	if err != nil {
		return nil, err
	}
	defer remoteKey.Destroy()
	// Signal's ACI safety number uses raw UUID bytes (16 bytes per party).
	return libsignalgo.NewFingerprint(5200, libsignalgo.FingerprintVersionV2, owner[:], localKey, peer[:], remoteKey)
}

func (a *account) safety(ctx context.Context, cli *signalmeow.Client, r command, online bool) (safetyNumber, error) {
	peer, err := libsignalgo.ServiceIDFromString(r.Peer)
	if err != nil || peer.IsEmpty() || peer == cli.Store.ACIServiceID() {
		return safetyNumber{State: "unavailable"}, nil
	}
	aci, err := a.safetyACI(ctx, r.Owner, peer)
	if err != nil {
		return safetyNumber{}, err
	}
	if aci.IsEmpty() || aci == cli.Store.ACIServiceID() {
		return safetyNumber{State: "unavailable"}, nil
	}
	if r.Op == "safetyRefresh" {
		if !online {
			return safetyNumber{}, errors.New("Brak połączenia z Signalem.")
		}
		// FetchAndProcessPreKey can update local sessions but does not send a message.
		refresh, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		refresh = context.WithValue(refresh, safetyRefreshKey{}, aci)
		if err = cli.FetchAndProcessPreKey(refresh, aci, 1); err != nil {
			return safetyNumber{}, errors.New("Nie udało się pobrać klucza kontaktu z Signal.")
		}
		if _, err = a.db.ExecContext(ctx, "UPDATE verified_identity SET refresh_needed=0 WHERE owner=? AND peer=?",
			r.Owner, aci.String()); err != nil {
			return safetyNumber{}, err
		}
		a.changed()
	}
	localKey := cli.Store.ACIIdentityKeyPair.GetPublicKey()
	local, err := localKey.Serialize()
	if err != nil {
		return safetyNumber{}, err
	}
	remote, pin, refreshNeeded, err := a.safetyKeys(ctx, r.Owner, aci.String())
	if err != nil {
		return safetyNumber{}, err
	}
	current := safetyPin(local, remote)
	if r.Op == "safetyClear" {
		if _, err = a.db.ExecContext(ctx, "DELETE FROM verified_identity WHERE owner=? AND peer=?", r.Owner, aci.String()); err != nil {
			return safetyNumber{}, err
		}
		a.changed()
		pin = nil
		refreshNeeded = false
	}
	if refreshNeeded {
		if r.Op == "safetyVerify" {
			return safetyNumber{}, errSafetyChanged
		}
		return safetyNumber{State: "changed"}, nil
	}
	if len(remote) == 0 {
		if r.Op == "safetyVerify" {
			return safetyNumber{}, errSafetyChanged
		}
		if len(pin) != 0 {
			return safetyNumber{State: "changed"}, nil
		}
		return safetyNumber{State: "missing"}, nil
	}

	fingerprint, err := signalFingerprint(cli.Store.ACI, aci.UUID, localKey, remote)
	if err != nil {
		return safetyNumber{}, err
	}
	defer fingerprint.Destroy()
	number, err := fingerprint.DisplayString()
	if err != nil {
		return safetyNumber{}, err
	}
	qr, err := fingerprint.ScannableEncoding()
	if err != nil {
		return safetyNumber{}, err
	}
	result := safetyNumber{State: "unverified", Number: number, QR: qr, Token: hex.EncodeToString(current)}
	if r.Op == "safetyVerify" {
		if r.Token != result.Token {
			return safetyNumber{}, errSafetyChanged
		}
		// Write the pin only if the identity displayed when confirming still exists.
		res, err := a.db.ExecContext(ctx, `INSERT INTO verified_identity(owner,peer,fingerprint)
			SELECT account_id,their_service_id,?3 FROM signalmeow_identity_keys
			WHERE account_id=?1 AND their_service_id=?2 AND key=?4
			ON CONFLICT(owner,peer) DO UPDATE SET fingerprint=excluded.fingerprint
			WHERE verified_identity.refresh_needed=0`,
			r.Owner, aci.String(), current, remote)
		if err != nil {
			return safetyNumber{}, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return safetyNumber{}, err
		}
		if n != 1 {
			return safetyNumber{}, errSafetyChanged
		}
		pin = current
		a.changed()
	}
	if len(pin) != 0 {
		result.State = "changed"
		if bytes.Equal(pin, current) {
			result.State = "verified"
		}
	}
	return result, nil
}

// Reject stale pins before upload and address verified PNI contacts through their ACI.
func (a *account) verifiedDestination(ctx context.Context, cli *signalmeow.Client, peer libsignalgo.ServiceID) (libsignalgo.ServiceID, error) {
	owner := cli.Store.ACI.String()
	aci, err := a.safetyACI(ctx, owner, peer)
	if err != nil || aci.IsEmpty() {
		return peer, err
	}
	remote, pin, refreshNeeded, err := a.safetyKeys(ctx, owner, aci.String())
	if err != nil || len(pin) == 0 {
		return peer, err
	}
	local, err := cli.Store.ACIIdentityKeyPair.GetPublicKey().Serialize()
	if err != nil {
		return peer, err
	}
	if refreshNeeded || len(remote) == 0 || !bytes.Equal(pin, safetyPin(local, remote)) {
		return peer, errSafetyChanged
	}
	return aci, nil
}

// Signalling can discover a changed key during a send, after the UI-level check.
// Check the identity that libsignal actually encrypts for in its trust callback.
type verifiedIdentityStore struct {
	libsignalgo.IdentityKeyStore
	account *account
	owner   string
	local   []byte
}

func (s *verifiedIdentityStore) IsTrustedIdentity(ctx context.Context, peer libsignalgo.ServiceID, key *libsignalgo.IdentityKey, direction libsignalgo.SignalDirection) (bool, error) {
	if direction == libsignalgo.SignalDirectionSending && ctx.Value(safetyRefreshKey{}) != peer {
		aci, err := s.account.safetyACI(ctx, s.owner, peer)
		if err != nil {
			return false, err
		}
		if !aci.IsEmpty() {
			remote, pin, refreshNeeded, err := s.account.safetyKeys(ctx, s.owner, aci.String())
			if err != nil {
				return false, err
			}
			if len(pin) != 0 {
				if refreshNeeded || aci != peer {
					return false, errSafetyChanged
				}
				candidate, err := key.Serialize()
				if err != nil {
					return false, err
				}
				if !bytes.Equal(remote, candidate) || !bytes.Equal(pin, safetyPin(s.local, candidate)) {
					res, err := s.account.db.ExecContext(ctx, `UPDATE verified_identity SET refresh_needed=1
						WHERE owner=? AND peer=? AND fingerprint=? AND refresh_needed=0`, s.owner, aci.String(), pin)
					if err == nil {
						if n, _ := res.RowsAffected(); n != 0 {
							s.account.changed()
						}
					}
					return false, errSafetyChanged
				}
			}
		}
	}
	return s.IdentityKeyStore.IsTrustedIdentity(ctx, peer, key, direction)
}
