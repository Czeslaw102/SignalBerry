package main

import (
	"context"
	"errors"
	"regexp"
	"testing"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-signal/pkg/libsignalgo"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/store"
)

type acceptingIdentityStore struct{ libsignalgo.IdentityKeyStore }

func (acceptingIdentityStore) IsTrustedIdentity(context.Context, libsignalgo.ServiceID, *libsignalgo.IdentityKey, libsignalgo.SignalDirection) (bool, error) {
	return true, nil
}

func makeSafetyTestKey(t *testing.T) (*libsignalgo.IdentityKeyPair, []byte) {
	t.Helper()
	pair, err := libsignalgo.GenerateIdentityKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	key, err := pair.GetPublicKey().Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return pair, key
}

func TestSafetyNumberAndPeerQRMatchWithACIBytes(t *testing.T) {
	alice, bob := uuid.New(), uuid.New()
	aliceKeys, _ := makeSafetyTestKey(t)
	bobKeys, bobKey := makeSafetyTestKey(t)
	first, err := signalFingerprint(alice, bob, aliceKeys.GetPublicKey(), bobKey)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Destroy()
	second, err := libsignalgo.NewFingerprint(5200, libsignalgo.FingerprintVersionV2,
		bob[:], bobKeys.GetPublicKey(), alice[:], aliceKeys.GetPublicKey())
	if err != nil {
		t.Fatal(err)
	}
	defer second.Destroy()
	number, err := first.DisplayString()
	if err != nil || !regexp.MustCompile(`^[0-9]{60}$`).MatchString(number) {
		t.Fatalf("invalid safety number length or encoding: %v", err)
	}
	remoteNumber, err := second.DisplayString()
	if err != nil || number != remoteNumber {
		t.Fatal("both peers should get the same number", err)
	}
	qr, err := first.ScannableEncoding()
	if err != nil {
		t.Fatal(err)
	}
	remoteQR, err := second.ScannableEncoding()
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := first.Compare(qr, remoteQR); !ok || err != nil {
		t.Fatalf("QR comparison = %t, %v", ok, err)
	}
}

func TestSafetyPinBlocksChangedKeyAndStaleConfirmation(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := openAccount(ctx, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	owner, peer, pni := uuid.New(), uuid.New(), uuid.New()
	localPair, local := makeSafetyTestKey(t)
	oldPair, old := makeSafetyTestKey(t)
	newPair, rotated := makeSafetyTestKey(t)
	cli := &signalmeow.Client{Store: &store.Device{DeviceData: store.DeviceData{ACI: owner, ACIIdentityKeyPair: localPair}}}
	guard := &verifiedIdentityStore{IdentityKeyStore: acceptingIdentityStore{}, account: a, owner: owner.String(), local: local}
	id := libsignalgo.NewACIServiceID(peer)
	alias := libsignalgo.NewPNIServiceID(pni)
	if _, err = a.db.Exec(`INSERT INTO signalmeow_device(aci_uuid,aci_identity_key_pair,registration_id,
		pni_uuid,pni_identity_key_pair,pni_registration_id,device_id) VALUES(?,x'',0,?,x'',0,2)`, owner.String(), uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	if _, err = a.db.Exec("INSERT INTO signalmeow_recipients(account_id,aci_uuid,pni_uuid) VALUES(?,?,?)",
		owner.String(), peer.String(), pni.String()); err != nil {
		t.Fatal(err)
	}
	if _, err = a.db.Exec("INSERT INTO signalmeow_identity_keys VALUES(?,?,?,?)",
		owner.String(), peer.String(), old, "TRUSTED_UNVERIFIED"); err != nil {
		t.Fatal(err)
	}
	request := command{Owner: owner.String(), Peer: alias.String(), Op: "safety"}
	view, err := a.safety(ctx, cli, request, false)
	if err != nil || view.State != "unverified" || view.Number == "" {
		t.Fatalf("unverified safety view = %s, %v", view.State, err)
	}
	request.Op, request.Token = "safetyVerify", view.Token
	if view, err = a.safety(ctx, cli, request, false); err != nil || view.State != "verified" {
		t.Fatalf("verify = %s, %v", view.State, err)
	}
	if target, err := a.verifiedDestination(ctx, cli, alias); err != nil || target != id {
		t.Fatalf("verified PNI alias should use ACI = %s, %v", target, err)
	}
	if ok, err := guard.IsTrustedIdentity(ctx, id, oldPair.GetIdentityKey(), libsignalgo.SignalDirectionSending); !ok || err != nil {
		t.Fatalf("pinned key should be trusted: %t, %v", ok, err)
	}
	if ok, err := guard.IsTrustedIdentity(ctx, id, newPair.GetIdentityKey(), libsignalgo.SignalDirectionSending); ok || !errors.Is(err, errSafetyChanged) {
		t.Fatalf("different key appeared during encryption: %t, %v", ok, err)
	}
	if _, err = a.safety(ctx, cli, request, false); !errors.Is(err, errSafetyChanged) {
		t.Fatalf("confirmation from before key rotation was accepted: %v", err)
	}
	if _, err = a.verifiedDestination(ctx, cli, id); !errors.Is(err, errSafetyChanged) {
		t.Fatalf("message not blocked after rotation: %v", err)
	}
	if ok, err := guard.IsTrustedIdentity(ctx, id, newPair.GetIdentityKey(), libsignalgo.SignalDirectionReceiving); !ok || err != nil {
		t.Fatalf("incoming key should pass through to the existing store: %t, %v", ok, err)
	}
	// Simulate the identity update performed by a completed refresh.
	if _, err = a.db.Exec("UPDATE signalmeow_identity_keys SET key=? WHERE account_id=? AND their_service_id=?",
		rotated, owner.String(), peer.String()); err != nil {
		t.Fatal(err)
	}
	if _, err = a.db.Exec("UPDATE verified_identity SET refresh_needed=0 WHERE owner=? AND peer=?",
		owner.String(), peer.String()); err != nil {
		t.Fatal(err)
	}
	if _, err = a.safety(ctx, cli, request, false); !errors.Is(err, errSafetyChanged) {
		t.Fatalf("old token accepted with the new key: %v", err)
	}
	request.Op = "safety"
	view, err = a.safety(ctx, cli, request, false)
	if err != nil || view.State != "changed" || view.Token == "" {
		t.Fatalf("new key available for comparison = %s, %v", view.State, err)
	}
	request.Op, request.Token = "safetyVerify", view.Token
	if view, err = a.safety(ctx, cli, request, false); err != nil || view.State != "verified" {
		t.Fatalf("reverify = %s, %v", view.State, err)
	}
	request.Op = "safetyClear"
	if view, err = a.safety(ctx, cli, request, false); err != nil || view.State != "unverified" {
		t.Fatalf("clear verification = %s, %v", view.State, err)
	}
}
