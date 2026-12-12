package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/google/uuid"
	_ "github.com/mattn/go-sqlite3"
	"github.com/rs/zerolog"
	"go.mau.fi/mautrix-signal/pkg/libsignalgo"
	"go.mau.fi/mautrix-signal/pkg/signalmeow"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/events"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/store"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/types"
	"go.mau.fi/util/dbutil"
	"golang.org/x/sync/semaphore"
)

type status struct {
	PID          int         `json:"pid,omitempty"`
	State        string      `json:"state"`
	QR           string      `json:"qr,omitempty"`
	Notice       string      `json:"notice,omitempty"`
	Owner        string      `json:"owner,omitempty"`
	Revision     int64       `json:"revision"`
	ReadReceipts bool        `json:"readReceipts,omitempty"`
	CatchingUp   bool        `json:"catchingUp,omitempty"`
	Preferences  preferences `json:"preferences"`
}
type account struct {
	ctx            context.Context
	cancel         context.CancelFunc
	wg             sync.WaitGroup
	db             *sql.DB
	devices        *store.Container
	shared         string
	dir            string
	mu             sync.Mutex
	state          status
	client         *signalmeow.Client
	transfer       *semaphore.Weighted
	videoSend      sync.Mutex
	photoCommit    sync.Mutex
	videoDecode    sync.Mutex
	videoRetry     map[string]time.Time
	prefsMu        sync.Mutex
	prefs          preferences
	reads          readWorker
	hubWake        chan struct{}
	visiblePeer    string
	visibleUntil   time.Time
	lastForeground time.Time
	resumeCheck    chan string
	unlink         chan unlinkRequest
}

func openAccount(parent context.Context, dir, shared string) (*account, error) {
	u := url.URL{Scheme: "file", Path: filepath.Join(dir, "signal.db"), RawQuery: "_foreign_keys=on&_journal_mode=WAL&_busy_timeout=5000&_secure_delete=on"}
	db, err := dbutil.NewWithDialect(u.String(), "sqlite3")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	a := &account{ctx: ctx, cancel: cancel, dir: dir, db: db.RawDB, devices: store.NewStore(db, nil), shared: shared, hubWake: make(chan struct{}, 1), reads: readWorker{wake: make(chan struct{}, 1)}, resumeCheck: make(chan string, 1), state: status{State: "unlinked"}, transfer: semaphore.NewWeighted(1)}
	if err = a.initialize(); err != nil {
		a.close()
		return nil, err
	}
	a.wg.Add(2)
	go a.runNotifications()
	go a.runReads()
	return a, nil
}
func (a *account) initialize() error {
	if err := a.devices.Upgrade(a.ctx); err != nil {
		return err
	}
	if _, err := a.db.Exec(schema); err != nil {
		return err
	}
	if err := a.upgradeTimeline(); err != nil {
		return err
	}
	if err := a.upgradeHubQueue(); err != nil {
		return err
	}
	if err := a.loadPreferences(a.ctx); err != nil {
		return err
	}
	devices, err := a.devices.GetAllDevices(a.ctx)
	if err != nil {
		return err
	}
	for _, d := range devices {
		if d.IsDeviceLoggedIn() {
			a.start(d)
			break
		}
	}
	return nil
}
func (a *account) close() {
	a.cancel()
	a.wg.Wait()
	a.db.Close()
}
func (a *account) changed() {
	a.mu.Lock()
	a.state.Revision++
	a.mu.Unlock()
}

func (a *account) finishCatchUp(owner string) {
	a.mu.Lock()
	finished := a.state.Owner == owner && a.state.CatchingUp
	if finished {
		a.state.CatchingUp = false
		a.state.Revision++
	}
	a.mu.Unlock()
	if finished {
		a.wakeReads()
	}
}

func (a *account) start(d *store.Device) {
	owner := d.ACI.String()
	localKey, _ := d.ACIIdentityKeyPair.GetPublicKey().Serialize()
	d.ACIIdentityStore = &verifiedIdentityStore{IdentityKeyStore: d.ACIIdentityStore, account: a, owner: owner, local: localKey}
	revoked := make(chan struct{}, 1)
	drained := make(chan struct{}, 1)
	unlink := make(chan unlinkRequest)
	cli := signalmeow.NewClient(d, zerolog.Nop(), func(ev events.SignalEvent) bool {
		switch e := ev.(type) {
		case *events.LoggedOut:
			select {
			case revoked <- struct{}{}:
			default:
			}
		case *events.ContactList:
			a.saveContactAvatars(owner, e.Contacts)
			a.changed()
		case *events.QueueEmpty:
			diagnose(a.ctx, "signal receive queue empty")
			a.finishCatchUp(owner)
			select {
			case drained <- struct{}{}:
			default:
			}
		case *events.ACIFound, *events.IdentityChange:
			a.changed()
		case *events.Receipt:
			changed, err := a.recordReceipt(owner, e)
			if err != nil {
				return false
			}
			if changed {
				a.changed()
			}
		case *events.ReadSelf:
			if err := a.recordReadSync(owner, e.Messages); err != nil {
				return false
			}
			a.changed()
		case *events.ChatEvent:
			peer, err := libsignalgo.ServiceIDFromString(e.Info.ChatID)
			if err != nil || peer.IsEmpty() {
				break
			}
			sender := e.Info.Sender.String()
			switch m := e.Event.(type) {
			case *signalpb.DataMessage:
				if m.GetGroupV2() != nil {
					break
				}
				inserted, err := a.recordIncoming(owner, peer.String(), sender, m)
				if err != nil {
					diagnose(a.ctx, "signal incoming message store failed error=%s", diagnosticError(err))
					return false
				}
				if inserted || m.GetDelete() != nil || m.GetReaction() != nil || m.GetPinMessage() != nil || m.GetUnpinMessage() != nil {
					a.changed()
				}
			case *signalpb.EditMessage:
				if err := a.recordEdit(owner, peer.String(), sender, m); err != nil {
					return false
				}
				a.changed()
			}
		}
		return true
	})
	a.mu.Lock()
	a.client = cli
	a.unlink = unlink
	a.state = status{State: "offline", Owner: owner, Revision: 1, CatchingUp: true}
	a.lastForeground = time.Time{}
	a.mu.Unlock()
	a.wakeHub()
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		for a.ctx.Err() == nil {
			ch, err := cli.StartReceiveLoops(a.ctx)
			if err != nil {
				diagnose(a.ctx, "signal receive start failed error=%s", diagnosticError(err))
			}
			loggedOut, requestedContacts := false, false
			var check receiveHealthCheck
			for err == nil && ch != nil && !loggedOut {
				select {
				case req := <-unlink:
					if a.unlinkDevice(cli, req) {
						check.clear()
						return
					}
				case resumeOwner := <-a.resumeCheck:
					if resumeOwner == owner && check.reply == nil && a.canCheckReceive(owner) && cli.AuthedWS.IsConnected() {
						check = checkReceiveConnection(a.ctx, cli.AuthedWS.SendRequest)
					}
				case probeErr := <-check.reply:
					check.clear()
					a.receiveCheckFinished(owner, probeErr, cli.AuthedWS.ForceReconnect)
				case <-check.deadline:
					// Prefer an actual reply if it arrived just as the timer expired.
					probeErr := context.DeadlineExceeded
					select {
					case probeErr = <-check.reply:
					default:
					}
					check.clear()
					a.receiveCheckFinished(owner, probeErr, cli.AuthedWS.ForceReconnect)
				case <-drained:
					// Contact sync can now run, once the queued messages have been handled.
				case evt, ok := <-ch:
					if !ok {
						ch = nil
						continue
					}
					if evt.Event != signalmeow.SignalConnectionEventConnected {
						check.clear()
					}
					diagnose(a.ctx, "signal connection event=%s error=%s", evt.Event, diagnosticError(evt.Err))
					a.mu.Lock()
					switch evt.Event {
					case signalmeow.SignalConnectionEventConnected:
						a.state.State = "online"
					case signalmeow.SignalConnectionEventLoggedOut:
						loggedOut = true
						a.state.State = "offline"
					default:
						a.state.State = "offline"
					}
					a.mu.Unlock()
					if evt.Event == signalmeow.SignalConnectionEventConnected {
						a.wakeReads()
					}
				}
				a.mu.Lock()
				ready := a.state.State == "online" && !a.state.CatchingUp
				a.mu.Unlock()
				if ready && !requestedContacts {
					requestedContacts = true
					_ = a.transfer.Acquire(context.Background(), 1)
					ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
					cli.SendContactSyncRequest(ctx)
					cancel()
					cli.QueueStorageSync(a.ctx)
					a.transfer.Release(1)
				}
			}
			check.clear()
			if loggedOut {
				// Stop further use of the old session before allowing a new QR.
				_ = a.transfer.Acquire(context.Background(), 1)
				a.reads.send.Lock()
				err := cli.ClearKeysAndDisconnect(a.ctx)
				a.reads.send.Unlock()
				a.mu.Lock()
				if err == nil {
					a.client = nil
					a.unlink = nil
					a.state = status{State: "unlinked", Notice: "Telefon główny odłączył to urządzenie."}
				} else {
					a.state.Notice = "Nie udało się zamknąć sesji. Uruchom usługę ponownie."
				}
				a.mu.Unlock()
				a.transfer.Release(1)
				return
			}
			a.mu.Lock()
			a.state.State = "offline"
			a.state.CatchingUp = true
			a.mu.Unlock()
			_ = a.transfer.Acquire(context.Background(), 1)
			a.reads.send.Lock()
			cli.StopReceiveLoops()
			a.reads.send.Unlock()
			a.transfer.Release(1)
			select {
			case <-a.ctx.Done():
				return
			case <-revoked:
				a.mu.Lock()
				a.client = nil
				a.unlink = nil
				a.state = status{State: "unlinked", Notice: "Urządzenie zostało odłączone."}
				a.mu.Unlock()
				return
			case <-time.After(5 * time.Second):
			}
		}
	}()
}

// The Signal store exposes the PNI loader on the underlying SQLite store.
func (a *account) receiptRecipient(ctx context.Context, cli *signalmeow.Client, peer string) string {
	id, err := libsignalgo.ServiceIDFromString(peer)
	if err != nil || id.Type != libsignalgo.ServiceIDTypePNI {
		return peer
	}
	loader, ok := cli.Store.RecipientStore.(interface {
		LoadRecipientByPNI(context.Context, uuid.UUID) (*types.Recipient, error)
	})
	if ok {
		if r, err := loader.LoadRecipientByPNI(ctx, id.UUID); err == nil && r != nil && r.ACI != uuid.Nil {
			return r.ACI.String()
		}
	}
	return peer
}

func (a *account) handle(ctx context.Context, r command) (any, error) {
	if r.Op == "link" {
		return nil, a.link()
	}
	switch r.Op {
	case "preference":
		p, err := a.setPreference(ctx, r.Key, r.Value)
		if err == nil && r.Key == "cacheMiB" {
			a.photoCache(true)
		}
		return p, err
	case "cacheInfo":
		return a.photoCache(false)
	case "clearCache":
		return a.clearPhotoCache()
	}
	switch {
	case r.cancellableVideo():
		if !a.videoSend.TryLock() {
			return nil, errors.New("Trwa inna operacja. Spróbuj za chwilę.")
		}
		defer a.videoSend.Unlock()
	case r.Op == "send" && r.Path == "":
		if err := a.transfer.Acquire(ctx, 1); err != nil {
			return nil, err
		}
		defer a.transfer.Release(1)
	default:
		switch r.Op {
		case "send", "download", "sync", "forward", "react", "pin", "unpin", "edit", "deleteAll", "deleteLocal", "safetyRefresh", "safetyVerify", "safetyClear":
			if !a.transfer.TryAcquire(1) {
				return nil, errors.New("Trwa inna operacja. Spróbuj za chwilę.")
			}
			defer a.transfer.Release(1)
		}
	}
	a.mu.Lock()
	s, cli, unlink := a.state, a.client, a.unlink
	a.mu.Unlock()
	if r.Op == "status" {
		s.PID = os.Getpid()
		s.Notice = r.Language.text(s.Notice)
		a.setVisible(r)
		s.Preferences = a.preferences()
		if s.Owner != "" {
			s.ReadReceipts, _ = a.readPolicy(ctx, s.Owner)
		}
		return s, nil
	}
	if cli == nil || s.Owner == "" || s.Owner != r.Owner {
		return nil, errors.New("Sesja uległa zmianie. Otwórz ponownie rozmowę.")
	}
	if r.Op == "contacts" {
		return a.contacts(ctx, cli, s.Owner)
	}
	if r.Op == "history" {
		return a.historyWindow(ctx, s.Owner, r.Peer, a.receiptRecipient(ctx, cli, r.Peer), r.Before, r.Floor, r.Around)
	}
	online := s.State == "online"
	switch r.Op {
	case "safety", "safetyRefresh", "safetyVerify", "safetyClear":
		return a.safety(ctx, cli, r, online)
	case "read":
		changed, err := a.markVisibleRead(ctx, r)
		if changed && err == nil {
			a.changed()
			a.wakeReads()
		}
		if err == nil && (changed || r.Through > 0) {
			a.wakeHub()
		}
		return changed, err
	case "profile":
		return a.ownProfile(ctx, cli, s.Owner, online), nil
	case "pins":
		return a.pinned(ctx, s.Owner, r.Peer)
	case "messageInfo":
		return a.messageInfo(ctx, s.Owner, r.Peer, a.receiptRecipient(ctx, cli, r.Peer), r.Message)
	case "searchMessages":
		return a.searchMessages(ctx, s.Owner, r.Peer, r.Text, r.Before)
	case "attachmentInfo":
		file, _, kind, err := a.openOutgoingAttachment(r.Path)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		return videoExtension(&signalpb.AttachmentPointer{ContentType: &kind}, file.Name()) != "", nil
	case "videoPoster":
		return a.keepVideoPoster(ctx, r)
	case "video":
		return a.video(ctx, r, online)
	case "photo":
		return a.photo(ctx, r, online)
	case "avatar":
		return a.avatar(ctx, cli, r, online)
	case "download":
		return nil, a.download(ctx, s.Owner, r, online)
	}
	if !online && r.Op != "deleteLocal" {
		return nil, errors.New("Brak połączenia z Signalem.")
	}
	switch r.Op {
	case "unlink":
		return nil, requestUnlink(ctx, unlink)
	case "sync":
		cli.QueueStorageSync(a.ctx)
		return nil, cli.SendContactSyncRequest(ctx)
	case "send":
		id, err := libsignalgo.ServiceIDFromString(r.Peer)
		if err != nil || id.UUID == uuid.Nil {
			return nil, fmt.Errorf("Nieprawidłowy odbiorca.")
		}
		return a.send(ctx, cli, id, r)
	case "forward":
		return nil, a.forward(ctx, cli, r)
	case "react", "pin", "unpin", "edit", "deleteLocal", "deleteAll":
		peer, err := libsignalgo.ServiceIDFromString(r.Peer)
		if err != nil || peer.IsEmpty() {
			return nil, errors.New("Nieprawidłowa rozmowa.")
		}
		switch r.Op {
		case "react", "pin", "unpin":
			err = a.sendDetail(ctx, cli, peer, r)
		default:
			err = a.messageAction(ctx, cli, peer, r)
		}
		if err == nil {
			a.changed()
		}
		return nil, err
	}
	return nil, errors.New("Nieznane polecenie.")
}
