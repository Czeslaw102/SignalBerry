package main

import (
	"context"
	"database/sql"
	"errors"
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
	TimelineEpoch     string                `json:"timelineEpoch,omitempty"`
	ChatPeer          string                `json:"chatPeer,omitempty"`
	ChatRevision      int64                 `json:"chatRevision,omitempty"`
	SyncStoreFailures int                   `json:"syncStoreFailures,omitempty"`
	PID               int                   `json:"pid,omitempty"`
	State             string                `json:"state"`
	QR                string                `json:"qr,omitempty"`
	Notice            string                `json:"notice,omitempty"`
	Owner             string                `json:"owner,omitempty"`
	Revision          int64                 `json:"revision"`
	ReadReceipts      bool                  `json:"readReceipts,omitempty"`
	SyncDelayed       bool                  `json:"syncDelayed,omitempty"`
	FileImport        historyImportProgress `json:"fileImport,omitzero"`
	HistoryProgress   historyImportProgress `json:"historyProgress,omitzero"`
	HistoryTransfer   string                `json:"historyTransfer,omitempty"`
	CatchingUp        bool                  `json:"catchingUp,omitempty"`
	AttachmentLimit   int64                 `json:"attachmentLimit"`
	CallTest          bool                  `json:"callTest,omitempty"`
	Call              *callView             `json:"call,omitempty"`
	Preferences       preferences           `json:"preferences"`
	Cover             *coverCounts          `json:"cover,omitempty"`
}
type chatWatch struct {
	peer              string
	through, revision int64
}

type account struct {
	mainWatch, cardWatch chatWatch
	timelineEpoch        string
	timelineWake         chan struct{}
	timelineJournal      [journalSize]timelineChange
	ctx                  context.Context
	cancel               context.CancelFunc
	wg                   sync.WaitGroup
	db                   *sql.DB
	snapshots            *sql.DB
	devices              *store.Container
	shared               string
	dir                  string
	mu                   sync.Mutex
	state                status
	client               *signalmeow.Client
	transfer             *semaphore.Weighted
	videoSend            sync.Mutex
	backupMu             sync.Mutex
	photoCommit          sync.Mutex
	videoDecode          sync.Mutex
	voiceDecode          sync.Mutex
	voiceSend            sync.Mutex
	videoRetry           map[string]time.Time
	attachmentFailuresMu sync.Mutex
	attachmentFailures   map[attachmentCDNLocation]time.Time
	prefsMu              sync.Mutex
	prefs                preferences
	transcriptWake       chan struct{}
	reads                readWorker
	hubWake              chan struct{}
	hubAlertMu           sync.Mutex
	callHubAlerts        int
	visiblePeer          string
	visibleUntil         time.Time
	cardPeer             string
	cardUntil            time.Time
	cover                coverSnapshot
	statusRefresh        chan statusRefresh
	lastForeground       time.Time
	resumeCheck          chan string
	unlink               chan unlinkRequest
	callProbe            *callProbe
	groupRefresh         chan groupRefreshRequest
}

func openAccount(parent context.Context, dir, shared string) (*account, error) {
	return openAccountWithCallProbe(parent, dir, shared, nil)
}

func openAccountWithCallProbe(parent context.Context, dir, shared string, probe *callProbe) (*account, error) {
	u := url.URL{Scheme: "file", Path: filepath.Join(dir, "signal.db"), RawQuery: "_foreign_keys=on&_journal_mode=WAL&_busy_timeout=5000&_secure_delete=on"}
	db, err := dbutil.NewWithDialect(u.String()+"&_txlock=immediate&_cache_size=-512", "sqlite3")
	if err != nil {
		return nil, err
	}
	// go-sqlite3 uses the DSN transaction mode even for ReadOnly transactions.
	// Keep long history and backup snapshots off the immediate-write connection pool.
	snapshots, err := sql.Open("sqlite3", u.String()+"&_query_only=on&_cache_size=-512")
	if err != nil {
		db.RawDB.Close()
		return nil, err
	}
	snapshots.SetMaxOpenConns(2)
	snapshots.SetMaxIdleConns(1)
	ctx, cancel := context.WithCancel(parent)
	a := &account{ctx: ctx, cancel: cancel, dir: dir, db: db.RawDB, snapshots: snapshots, timelineEpoch: uuid.NewString(), statusRefresh: make(chan statusRefresh, 1), devices: store.NewStore(db, nil), shared: shared, hubWake: make(chan struct{}, 1), transcriptWake: make(chan struct{}, 1), reads: readWorker{wake: make(chan struct{}, 1)}, resumeCheck: make(chan string, 1), state: status{State: "unlinked"}, transfer: semaphore.NewWeighted(1), callProbe: probe, groupRefresh: make(chan groupRefreshRequest, 128)}
	if err = a.initialize(); err != nil {
		a.close()
		return nil, err
	}
	a.wg.Add(5)
	go a.runStatusRefresh()
	go a.runTranscripts()
	go a.runNotifications()
	go a.runReads()
	go a.runGroupRefresh()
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
	if err := a.installConversationIndex(); err != nil {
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
	a.snapshots.Close()
	a.db.Close()
}

// Called under mu. A slow UI coalesces changes and catches up using its cursor.
func (a *account) notifyTimeline() {
	if a.timelineWake != nil {
		close(a.timelineWake)
		a.timelineWake = nil
	}
}
func (a *account) changed() {
	a.mu.Lock()
	a.state.Revision++
	a.notifyTimeline()
	a.mu.Unlock()
}

// Unscoped changes (including imports and receipts spanning multiple chats)
// still invalidate both windows. Only known changes to another peer are skipped.
func (a *account) changedChat(peer string) {
	a.recordTimelineChange(timelineChange{peer: peer})
}

func (a *account) recordTimelineChange(change timelineChange) {
	a.mu.Lock()
	previous := a.state.Revision
	a.state.Revision++
	change.revision = a.state.Revision
	a.timelineJournal[change.revision%journalSize] = change
	a.notifyTimeline()
	for _, w := range []*chatWatch{&a.mainWatch, &a.cardWatch} {
		if w.through != previous {
			w.revision = previous
		}
		if change.peer == "" || w.peer == change.peer {
			w.revision = a.state.Revision
		}
		w.through = a.state.Revision
	}
	a.mu.Unlock()
}

// Called under a.mu with the same snapshot as the global revision.
func (a *account) observeChat(s *status, r command) {
	if r.Owner != s.Owner || r.Peer == "" || r.Owner == "" {
		return
	}
	w := &a.mainWatch
	if r.HubCard {
		w = &a.cardWatch
	}
	if w.peer != r.Peer || w.through != s.Revision {
		*w = chatWatch{peer: r.Peer, through: s.Revision, revision: s.Revision}
	}
	s.ChatPeer, s.ChatRevision = w.peer, w.revision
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
	var cli *signalmeow.Client
	log := zerolog.New(syncDiagnostics{ctx: a.ctx}).Level(zerolog.WarnLevel)
	cli = signalmeow.NewClient(d, log, func(ev events.SignalEvent) bool {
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
				a.changedReceipts(e.Content.GetTimestamp())
			}
		case *events.ReadSelf:
			if err := a.recordReadSync(owner, e.Messages); err != nil {
				return false
			}
			var stamps []uint64
			for _, m := range e.Messages {
				stamps = append(stamps, m.GetTimestamp())
				if len(stamps) > maxDeltaKeys {
					break
				}
			}
			a.changedReceipts(stamps)
		case *events.ChatEvent:
			return a.recordChatEventForClient(cli, owner, e, time.Now().UnixMilli())
		}
		return true
	})
	if a.callProbe != nil {
		a.callProbe.attach(a, cli)
	}
	a.mu.Lock()
	a.client = cli
	a.unlink = unlink
	pendingHistory := d.EphemeralBackupKey != nil
	a.cover = coverSnapshot{}
	a.timelineEpoch = uuid.NewString()
	a.notifyTimeline()
	a.timelineJournal = [journalSize]timelineChange{}
	a.mainWatch, a.cardWatch = chatWatch{}, chatWatch{}
	a.state = status{State: "offline", Owner: owner, Revision: 1, CatchingUp: true}
	if pendingHistory {
		a.state.HistoryTransfer = "waiting"
	}
	a.lastForeground = time.Time{}
	a.visiblePeer, a.cardPeer = "", ""
	a.visibleUntil, a.cardUntil = time.Time{}, time.Time{}
	a.mu.Unlock()
	a.wakeHub()
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		historyCtx, cancelHistory := context.WithCancel(a.ctx)
		defer cancelHistory()
		receiveCtx := log.WithContext(a.ctx)
		var lastAttachmentConfig time.Time
		for a.ctx.Err() == nil {
			ch, err := cli.StartReceiveLoops(receiveCtx)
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
					if resumeOwner != owner || check.reply != nil {
						continue
					}
					a.mu.Lock()
					offline := a.state.Owner == owner && a.state.State == "offline"
					a.mu.Unlock()
					if offline {
						auth := cli.AuthedWS.RetryConnect()
						unauth := cli.UnauthedWS.RetryConnect()
						diagnose(a.ctx, "signal ui resume while offline retry_advanced_auth=%t retry_advanced_unauth=%t", auth, unauth)
					} else if a.canCheckReceive(owner) && cli.AuthedWS.IsConnected() {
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
						diagnose(a.ctx, "signal receive status channel closed")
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
						a.wakeTranscripts()
						if pendingHistory {
							pendingHistory = false
							a.wg.Go(func() { a.runSignalHistoryTransfer(historyCtx, cli, owner) })
						}
						a.wakeReads()
						if time.Since(lastAttachmentConfig) >= time.Hour {
							lastAttachmentConfig = time.Now()
							go a.refreshAttachmentLimit(cli, cli.AuthedWS)
						}
					}
				}
				a.mu.Lock()
				ready := a.state.State == "online" && !a.state.CatchingUp
				a.mu.Unlock()
				if ready && !requestedContacts {
					requestedContacts = true
					a.wg.Go(func() { a.refreshGroups(cli) })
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
		return nil, a.link(r.Full)
	}
	switch r.Op {
	case "callSignals", "callSignal":
		return a.handleCallProbe(ctx, r)
	case "startCallTest":
		return a.startCallTest(ctx, r)
	case "setCallAudio", "answerCall", "endCall", "dismissCallPrompt":
		return a.handleCallAction(r)
	case "missedCallOpened":
		return true, a.handleMissedCallOpened(ctx, r)
	case "hubRefreshActions":
		a.wakeHub()
		return true, nil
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
	case r.Op == "send" && r.Voice:
		if !a.voiceSend.TryLock() {
			return nil, errors.New("Trwa inna operacja. Spróbuj za chwilę.")
		}
		defer a.voiceSend.Unlock()
	case r.Op == "send" && r.Path == "":
		start := time.Now()
		if err := a.transfer.Acquire(ctx, 1); err != nil {
			return nil, err
		}
		diagnose(ctx, "text send queue elapsed_ms=%d", time.Since(start).Milliseconds())
		defer a.transfer.Release(1)
	default:
		switch r.Op {
		case "send", "sync", "forward", "groupCreate", "groupChange", "groupJoin", "groupPollCreate", "groupPollVote", "groupPollClose", "react", "pin", "unpin", "edit", "deleteAll", "deleteLocal", "safetyRefresh", "safetyVerify", "safetyClear":
			if !a.transfer.TryAcquire(1) {
				return nil, errors.New("Trwa inna operacja. Spróbuj za chwilę.")
			}
			defer a.transfer.Release(1)
		}
	}
	a.mu.Lock()
	s, cli, unlink := a.state, a.client, a.unlink
	if r.Op == "status" || r.Op == "openHubChat" {
		a.observeChat(&s, r)
		s.TimelineEpoch = a.timelineEpoch
	}
	a.mu.Unlock()
	if s.AttachmentLimit == 0 {
		s.AttachmentLimit = defaultUploadLimit
	}
	if r.Op == "status" || (r.Op == "openHubChat" && r.HubCard) {
		s.PID = os.Getpid()
		if a.callProbe != nil {
			s.CallTest = true
			s.Call = a.callProbe.view(cli)
		}
		s.Notice = r.Language.text(s.Notice)
		s.Preferences = a.preferences()
		if s.FileImport.Stage != "" || s.HistoryTransfer == "waiting" || s.HistoryTransfer == "importing" {
			r.Peer, r.CallsVisible = "", false
			a.setVisible(r)
			if r.Op == "openHubChat" {
				return hubChatOpening{Session: s}, nil
			}
			return s, nil
		}
		a.setVisible(r)
		if s.Owner != "" {
			a.mu.Lock()
			if r.Cover && a.cover.owner == s.Owner {
				counts := a.cover.counts
				s.Cover = &counts
			}
			a.mu.Unlock()
			select {
			case a.statusRefresh <- statusRefresh{owner: s.Owner, cover: r.Cover, calls: r.Owner == s.Owner && r.Visible && r.CallsVisible, requested: time.Now()}:
			default:
			}
		}
		if r.Op == "openHubChat" {
			return a.openHubChat(ctx, cli, s, r)
		}
		return s, nil
	}
	if cli == nil || s.Owner == "" || s.Owner != r.Owner {
		return nil, errors.New("Sesja uległa zmianie. Otwórz ponownie rozmowę.")
	}
	if r.Op == "contacts" && r.Incremental {
		return a.contactUpdates(ctx, r)
	}
	if r.Op == "contacts" {
		return a.contacts(ctx, s.Owner)
	}
	if r.Op == "hubChatPerson" && r.HubCard {
		return a.hubChatPerson(ctx, s.Owner, r.Peer)
	}
	if r.Op == "callHistory" {
		return a.recentCalls(ctx, s.Owner, r.Before)
	}
	if r.Op == "history" && r.Incremental {
		return a.timeline(ctx, r, a.receiptRecipient(ctx, cli, r.Peer))
	}
	if r.Op == "history" {
		return a.historyWindow(ctx, s.Owner, r.Peer, a.receiptRecipient(ctx, cli, r.Peer), r.Before, r.Floor, r.Around)
	}
	online := s.State == "online"
	if r.Op == "importSignalBackup" || r.Op == "exportSignalBackup" {
		return a.handleSignalBackup(ctx, cli, r, online)
	}
	if backupOperation(r.Op) {
		return a.handleBackup(ctx, r, online)
	}
	switch r.Op {
	case "safety", "safetyRefresh", "safetyVerify", "safetyClear":
		return a.safety(ctx, cli, r, online)
	case "read":
		var affected []int64
		r.affectedIDs = &affected
		changed, err := a.markVisibleRead(ctx, r)
		if changed && err == nil {
			a.recordTimelineChange(timelineChange{peer: r.Peer, ids: affected})
			a.wakeReads()
		}
		if err == nil && (changed || r.Through > 0) {
			a.wakeHub()
		}
		return changed, err
	case "profile":
		return a.ownProfile(ctx, cli, s.Owner, online), nil
	case "groupsInCommon":
		return a.groupsInCommon(ctx, s.Owner, a.receiptRecipient(ctx, cli, r.Peer))
	case "groupPollInfo":
		view, _, _, _, err := a.groupPoll(ctx, r)
		return view, err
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
	case "voice":
		return a.voice(ctx, r, online)
	case "photo":
		return a.photo(ctx, r, online)
	case "avatar":
		return a.avatar(ctx, cli, r, online)
	case "download":
		return a.download(ctx, s.Owner, r, online)
	}
	if !online && r.Op != "deleteLocal" {
		return nil, errors.New("Brak połączenia z Signalem.")
	}
	switch r.Op {
	case "groupPollCreate", "groupPollVote", "groupPollClose":
		return a.sendGroupPoll(ctx, cli, r)
	case "groupLinkPreview", "groupJoin":
		return a.groupLinkCommand(ctx, cli, r)
	case "groupCreate", "groupInfo", "groupChange":
		return a.groupCommand(ctx, cli, r)
	case "unlink":
		return nil, requestUnlink(ctx, unlink)
	case "sync":
		cli.QueueStorageSync(a.ctx)
		return nil, cli.SendContactSyncRequest(ctx)
	case "send":
		return a.send(ctx, cli, r, s.AttachmentLimit)
	case "forward":
		return nil, a.forward(ctx, cli, r, s.AttachmentLimit)
	case "react", "pin", "unpin", "edit", "deleteLocal", "deleteAll":
		var err error
		switch r.Op {
		case "react", "pin", "unpin":
			err = a.sendDetail(ctx, cli, r)
		default:
			err = a.messageAction(ctx, cli, r)
		}
		if err == nil {
			a.recordTimelineChange(timelineChange{peer: r.Peer, ids: []int64{r.Message}})
		}
		return nil, err
	}
	return nil, errors.New("Nieznane polecenie.")
}
