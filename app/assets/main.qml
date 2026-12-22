import bb.cascades 1.4
import bb.system 1.2
import signalberry 1.0
import "Presentation.js" as Format

// Uses the native Cascades side menu as in HyperBerry's main.qml.
TabbedPane {
    id: root
    property variant coverCounts: ({})
    showTabsOnActionBar: false
    // A minimized call can be controlled from the active application's other pages.
    shortcuts: [
        DeviceShortcut {
            type: DeviceShortcuts.SendTap
            enabled: !!nav && nav.foreground && nav.showCallBanner && nav.callState.inbound &&
                nav.callState.stage === "incomingRinging" && !nav.callCommand && !voiceCall.answering
            onTriggered: voiceCall.reply()
        },
        DeviceShortcut {
            type: DeviceShortcuts.EndTap
            enabled: !!nav && nav.foreground && nav.showCallBanner && nav.callState.stage !== "ending"
            onTriggered: nav.endVoiceCall()
        }
    ]
    peekEnabled: !!nav && nav.linked && (activeTab !== chatsTab || !nav.top || !nav.top.noPeek)
    onActiveTabChanged: if (nav && nav.linked) {
        nav.poll()
    }
    onCreationCompleted: {
        var cover = (wideCover ? passportCover : standardCover).createObject()
        if (cover) Application.setCover(cover)
    }

    Menu.definition: MenuDefinition {
        settingsAction: SettingsActionItem { enabled: !historyImport.busy; onTriggered: nav.openSettings("") }
        actions: [
            ActionItem {
                title: qsTr("Profil")
                imageSource: "asset:///images/contacts_action.png"
                enabled: nav.linked && !historyImport.busy
                onTriggered: nav.openOwnProfile()
            },
            ActionItem {
                title: qsTr("O aplikacji")
                enabled: !historyImport.busy
                imageSource: "asset:///images/help_action.png"
                onTriggered: nav.openSettings("about")
            }
        ]
    }

    attachedObjects: [
        HistoryTransferDialog { id: historyImport },
        ComponentDefinition {
            id: standardCover
            ActiveFrame { counts: root.coverCounts; linked: nav.linked }
        },
        ComponentDefinition {
            id: passportCover
            PassportFrame { counts: root.coverCounts; linked: nav.linked }
        },
        CallScreen {
            id: voiceCall
            person: nav.callScreenPerson
            avatarPath: person ? nav.avatarPath(person) : ""
            appBridge: bridge
            checkingAlert: nav.checkingCallAlert
            phoneKeysEnabled: nav.foreground && !nav.callSheetClosing &&
                (nav.checkingCallAlert || (nav.showVoiceCall && !nav.callMinimized && stage !== "ending"))
            stage: nav.callState && (!nav.checkingCallAlert || nav.callMatchesAlert) ? nav.callState.stage : ""
            durationText: nav.callDuration
            onAnswered: {
                if (nav.callCommand) return
                var alert = nav.incomingCallAlert
                nav.callCommand = nav.checkingCallAlert && alert
                    ? bridge.request("answerCall", {owner:alert.owner, peer:alert.peer, token:alert.token})
                    : nav.callAction("answerCall")
                voiceCall.answering = !!nav.callCommand
            }
            onHangup: nav.endVoiceCall()
            onMinimizeRequested: nav.minimizeVoiceCall()
            onMessageRequested: nav.messageDuringCall()
            onAudioChanged: nav.callAction("setCallAudio", key, value)
            onClosed: {
                if (nav.callSheetClosing) {
                    nav.callSheetClosing = false
                    nav.syncVoiceScreen()
                    return
                }
                if (nav.checkingCallAlert || !nav.showVoiceCall || !nav.foreground || nav.callMinimized) return
                if (nav.callState) nav.minimizeVoiceCall()
                else nav.endVoiceCall()
            }
        }
    ]

    Tab {
        id: chatsTab
        title: qsTr("Rozmowy")
        imageSource: "asset:///images/message.png"
        content: ConversationPane {
            id: nav
            property variant people: []
            property variant reusableChat: null
            property bool chatPopping: false
            property variant queuedChat: null
            property variant chatStarts: []
            property string pollId
            property variant recentPreviews: ({})
            property int previewVersion: 0
            property int contactsPreviewVersion: 0
            property string contactsEpoch: ""
            property real contactsCursor: 0
            property string contactsId
            property bool refreshContacts: false
            property bool contactsDeferred: false
            property bool deferContactList: !foreground || (!!activeChat && top === activeChat && activeChat.person && !activeChat.person.group)
            onDeferContactListChanged: if (!deferContactList && contactsDeferred) loadContacts()
            property bool retryContacts: false
            property string linkId
            property string syncId
            property string notifiedOwner
            property string notifiedPeer
            property variant incomingCallAlert: null
            property bool missedStatusReply: false
            property real contactsRetryAt: 0
            property string callAlertPoll
            property bool checkingCallAlert: !!incomingCallAlert &&
                (!linked || incomingCallAlert.owner === session.owner)
            property string notice
            property bool linked: !!session.owner
            property variant callState: null
            property bool callMatchesAlert: !!incomingCallAlert && !!callState && callState.inbound &&
                callState.id === incomingCallAlert.token && callState.peer === incomingCallAlert.peer
            property variant dialingPerson: null
            property string callRequest
            property string callCommand
            property string dismissedCall
            property string minimizedCall
            property string dismissedPreviewCall
            property bool callSheetClosing: false
            property bool showVoiceCall: !!dialingPerson || !!(callState && callState.inbound &&
                callState.id !== dismissedCall && callState.stage !== "incomingPreparing" && callState.stage !== "ending")
            property bool callMinimized: !!minimizedCall && (!callState || callState.id === minimizedCall)
            property bool showCallBanner: showVoiceCall && !!callState && callMinimized
            property bool callIsActive: !!callState && callState.stage === "active"
            property real callNow: Date.now()
            property int callSeconds: callIsActive && callState.startedAt
                ? Math.max(0, Math.floor((callNow - callState.startedAt) / 1000)) : 0
            property string callDuration: Math.floor(callSeconds / 60) + ":" + (callSeconds % 60 < 10 ? "0" : "") + callSeconds % 60
            property variant voicePerson: dialingPerson || (callState ? personForCall(callState) : null)
            property variant callScreenPerson: incomingCallAlert && checkingCallAlert && !callMatchesAlert
                ? personForCall(incomingCallAlert) : voicePerson
            property bool searching: false
            property bool chatsVisible: root.activeTab === chatsTab
            peekEnabled: !top || !top.noPeek
            property variant avatars: ({})
            property variant checkedAvatars: ({})
            property variant avatarQueue: []
            property string avatarId
            property string avatarPeer
            property string unlinkId
            property string stalePrefsPoll
            property string profileId
            property string preferenceId
            property string cacheId
            property bool settingsReady: false
            property real cacheBytes: -1

            function personForCall(call) {
                for (var i = 0; i < people.length; ++i)
                    if (people[i].peer === call.peer) return people[i]
                return {peer:call.peer, name:call.name || qsTr("Nieznany rozmówca")}
            }

            function syncVoiceScreen() {
                if (!voiceCall || callSheetClosing) return
                var showCall = showVoiceCall && !callMinimized
                var ringing = showCall && callState && callState.inbound && callState.stage === "incomingRinging"
                // Prepare the sheet in the background, but leave the system preview alive until handoff.
                if (checkingCallAlert || (showCall && (foreground || ringing))) {
                    if (!voiceCall.opened) voiceCall.open()
                    if (foreground && ringing && !checkingCallAlert && dismissedPreviewCall !== callState.id) {
                        dismissedPreviewCall = callState.id
                        callAction("dismissCallPrompt")
                    }
                } else if (voiceCall.opened && !showCall) {
                    callSheetClosing = true
                    voiceCall.close()
                }
            }

            onCheckingCallAlertChanged: syncVoiceScreen()
            onShowVoiceCallChanged: syncVoiceScreen()
            onCallMinimizedChanged: syncVoiceScreen()
            onCallIsActiveChanged: {
                callNow = Date.now()
                if (callIsActive) callClock.start()
                else callClock.stop()
            }

            function minimizeVoiceCall() {
                if (callState) minimizedCall = callState.id
            }

            function restoreVoiceCall() {
                minimizedCall = ""
            }

            function messageDuringCall() {
                if (!callState || !linked) return
                var person = personForCall(callState)
                minimizeVoiceCall()
                root.activeTab = chatsTab
                if (activeChat && top === activeChat && activeChat.peer === person.peer) {
                    activeChat.focusComposer()
                    return
                }
                clearPages()
                openChat(person, null)
            }

            function startVoiceCall(person) {
                if (!online || !session.callTest || !person || callState || callRequest) return false
                voiceCall.reset()
                callRequest = bridge.request("startCallTest", {owner:session.owner, peer:person.peer})
                dialingPerson = person
                return true
            }

            function callAction(op, key, value) {
                if (!callState || !session.owner) return ""
                return bridge.request(op, {owner:session.owner, peer:callState.peer, token:callState.id, key:key || "", value:value ? 1 : 0})
            }

            function endVoiceCall() {
                if (checkingCallAlert && incomingCallAlert) {
                    var alert = incomingCallAlert
                    callCommand = bridge.request("endCall", {owner:alert.owner, peer:alert.peer, token:alert.token})
                    dismissedCall = alert.token
                    incomingCallAlert = null
                    syncVoiceScreen()
                    return
                }
                if (callRequest) {
                    var pending = callRequest
                    if (callState && !callState.inbound)
                        callAction("endCall")
                    callRequest = ""
                    dialingPerson = null
                    bridge.cancelOpenRequest(pending)
                } else if (callState && callState.inbound && callState.id !== dismissedCall) {
                    callCommand = callAction("endCall")
                    dismissedCall = callState.id
                }
            }

            function beginFileImport(id) {
                historyImport.fileRequest = id
                poll()
            }

            function openSettings(section) {
                root.activeTab = chatsTab
                if (top && top.settingsSection === section) return
                var page = settingsDef.createObject()
                if (!page) return
                page.navigator = nav
                page.settingsSection = section
                pushPage(page, "settings")
                if (section === "storage") refreshCache(false)
            }

            function openOwnProfile() {
                root.activeTab = chatsTab
                if (!linked || (top && top.own)) return
                var profile = profileFactory.createObject()
                if (!profile) return
                profile.navigator = nav
                profile.own = true
                profile.person = {peer:session.owner, name:"SignalBerry"}
                pushPage(profile, "profile")
                if (!profileId) profileId = bridge.request("profile", {owner:session.owner})
            }

            function unlinkDevice() {
                if (online && !unlinkId) unlinkId = bridge.request("unlink", {owner:session.owner})
            }

            function setPreference(key, value) {
                if (!settingsReady || preferenceId || enginePrefs[key] === value) return
                stalePrefsPoll = pollId
                preferenceId = bridge.request("preference", {key:key, value:Number(value)})
                enginePrefs = Format.withEntry(enginePrefs, key, value)
            }

            function refreshCache(clear) {
                if (!cacheId) cacheId = bridge.request(clear ? "clearCache" : "cacheInfo", {})
            }

            function poll() {
                if (pollId) return
                var args = {cover:!foreground, owner:session.owner || "", visible:foreground,
                    peer:chatsVisible && top && top.peer ? top.peer : "",
                    callsVisible:root.activeTab === callsTab && callsNav.top === history}
                pollId = bridge.request("status", args)
                if (incomingCallAlert) callAlertPoll = pollId
            }

            function rememberPreview(peer, message) {
                if (!message || message.groupEvents) return
                var previous = recentPreviews[peer]
                var at = message.displayAt || message.sent
                if (previous && (previous.message.displayAt || previous.message.sent) > at) return
                // Retain only preview fields, never the full message or its attachments.
                var summary = {sent:at, text:(message.text || "").slice(0,160), own:!!message.own,
                    path:!!message.path || !!(message.files && message.files.length),
                    call:message.call || null, delivery:message.delivery || 0}
                if (previous && JSON.stringify(previous.message) === JSON.stringify(summary)) return
                recentPreviews = Format.withEntry(recentPreviews, peer, {version:++previewVersion, message:summary})
            }

            function loadContacts() {
                if (historyImport.busy || !linked || (retryContacts && Date.now() < contactsRetryAt)) return
                if (deferContactList && people.length && !notifiedPeer) {
                    contactsDeferred = true
                    return
                }
                contactsDeferred = false
                if (contactsId) {
                    refreshContacts = true
                    return
                }
                contactsPreviewVersion = previewVersion
                contactsId = bridge.request("contacts", {owner:session.owner, incremental:true, epoch:notifiedPeer ? "" : contactsEpoch, cursor:contactsCursor})
            }

            function openContacts() {
                var page = contactsDef.createObject()
                if (!page) return
                page.navigator = nav
                pushPage(page, "contacts")
                page.focusSearch()
            }

            function cachedChatStart(peer) {
                if (session.revision < 0) return undefined
                for (var i = 0; i < chatStarts.length; ++i) {
                    var entry = chatStarts[i]
                    if (entry.peer === peer && entry.revision === session.revision)
                        return entry.messages
                }
                return undefined
            }

            function rememberChatStart(peer, revision, messages) {
                if (!linked || revision < 0 || revision !== session.revision) return
                var recent = chatStarts.filter(function(entry) { return entry.peer !== peer && entry.revision === revision })
                chatStarts = [{peer:peer, revision:revision, messages:messages.slice(0, 50)}].concat(recent.slice(0, 5))
            }

            function openChat(person, picker) {
                if (!linked || !person || activeChat) return
                if (chatPopping) {
                    queuedChat = {person:person, picker:picker || null, owner:session.owner}
                    return
                }
                if (!reusableChat) {
                    reusableChat = chatDef.createObject()
                    if (!reusableChat) return
                    reusableChat.objectName = "chat"
                }
                var page = reusableChat
                bridge.tracePage("chat-open", page, count())
                var initial = cachedChatStart(person.peer)
                activeChat = page
                page.open(nav, person, initial)
                pushPage(page, "chat")
                page.focusComposer()
                if (picker && remove(picker)) retirePage(picker)
                searching = false
                search.text = ""
            }

            function openQueuedChat() {
                var pending = queuedChat
                queuedChat = null
                if (pending && pending.owner === session.owner)
                    openChat(pending.person, pending.picker && indexOf(pending.picker) >= 0 ? pending.picker : null)
            }

            function openGroupJoin(link) {
                if (!online) return
                var join = groupJoinDef.createObject()
                if (!join) return
                join.navigator = nav
                join.inviteLink = link || ""
                pushPage(join, "group-join")
                if (link) join.request("groupLinkPreview")
            }

            function enterGroup(data, picker) {
                var contact = {peer:data.peer,name:data.name,group:true,avatar:data.avatar,
                    groupState:data.state,groupAdmin:!!data.admin}
                if (activeChat && activeChat.peer === data.peer) {
                    if (top === picker) pop()
                    groupChanged(data)
                } else {
                    if (activeChat) { clearPages(); picker = null }
                    openChat(contact,picker)
                }
            }

            function queueNotification(owner, peer) {
                incomingCallAlert = null
                notifiedOwner = owner
                notifiedPeer = peer
                if (!openNotifiedChat() && linked && !contactsId) loadContacts()
            }

            function refreshHubActions() {
                bridge.request("hubRefreshActions", {})
            }

            function queueCallNotification(owner, peer, token) {
                notifiedPeer = ""
                callAlertPoll = ""
                incomingCallAlert = {owner:owner, peer:peer, token:token}
                poll()
            }

            function resolveCallNotification() {
                var alert = incomingCallAlert
                if (!alert) return
                if (!linked && session.state !== "unlinked") return
                if (alert.owner !== session.owner) {
                    incomingCallAlert = null
                    return
                }
                if (callMatchesAlert) {
                    if (callState.stage === "incomingPreparing" || callState.stage === "ending" ||
                            callState.id === dismissedCall) return
                    restoreVoiceCall()
                    incomingCallAlert = null
                    return
                }
                bridge.request("missedCallOpened", alert)
                queueNotification(alert.owner, alert.peer)
            }

            function openNotifiedChat() {
                if (historyImport.busy || !linked || !notifiedPeer) return false
                if (notifiedOwner !== session.owner) {
                    notifiedPeer = ""
                    return true
                }
                if (top && top === activeChat && top.peer === notifiedPeer) {
                    root.activeTab = chatsTab
                    notifiedPeer = ""
                    return true
                }
                for (var i = 0; i < people.length; ++i) {
                    if (people[i].peer === notifiedPeer) {
                        var person = people[i]
                        notifiedPeer = ""
                        root.activeTab = chatsTab
                        clearPages()
                        openChat(person, null)
                        return true
                    }
                }
                return false
            }

            function clearPages() {
                while (top && top !== home) {
                    var old = top
                    if (!remove(old)) break
                    retirePage(old)
                }
            }

            function retirePage(page) {
                if (!page || indexOf(page) >= 0) return
                if (page === reusableChat) {
                    closePoppedChat()
                    chatPopping = false
                    bridge.tracePage("chat-parked", page, count())
                    if (queuedChat) resumeChat.start()
                    return
                }
                bridge.tracePage("retire", page, count())
                if (page.releasePlayback) page.releasePlayback()
                bridge.retirePage(page)
            }

            function closePoppedChat() {
                if (!activeChat || indexOf(activeChat) >= 0) return
                var closed = activeChat
                activeChat = null
                chatPopping = true
                closed.closeConversation()
            }

            function draftWasSent(owner, peer) {
                if (activeChat) activeChat.draftWasSent(owner, peer)
            }

            function draftChanged(owner, peer) {
                if (inbox) inbox.updateDraft(owner, peer)
            }

            function avatarPath(person) {
                if (!person) return ""
                if (person.group) return person.avatar || ""
                if (person.avatar && /[.]contact$/.test(person.avatar)) return person.avatar
                return avatars[person.peer] === undefined ? person.avatar || "" : avatars[person.peer]
            }

            function queueAvatars(peopleOnScreen) {
                if (!online || !foreground || !linked) return
                avatarQueue = peopleOnScreen
                nextAvatar()
            }

            function nextAvatar() {
                if (avatarId || !online || !foreground) return
                var queue = avatarQueue.slice()
                var now = Date.now()
                while (queue.length) {
                    var person = queue.shift()
                    if (!person.peer || person.group || checkedAvatars[person.peer] > now) continue
                    // Qt 4 can return a copy of a variant. Assign both properties to persist the changes.
                    avatarQueue = queue
                    avatarPeer = person.peer
                    checkedAvatars = Format.withEntry(checkedAvatars, avatarPeer, now + 300000)
                    avatarId = bridge.request("avatar", {owner:session.owner, peer:avatarPeer})
                    return
                }
                if (avatarQueue.length) avatarQueue = []
            }

            onForegroundChanged: {
                if (foreground) syncVoiceScreen()
                if (timer && timer.active) {
                    poll()
                    if (foreground) {
                        if (top === home && inbox) inbox.fill()
                        if (!contactsId) loadContacts()
                        nextAvatar()
                    }
                }
            }

            function syncContacts() {
                if (online && !syncId) syncId = bridge.request("sync", {owner:session.owner})
            }

            function result(id, op, data, error) {
                if (op === "groupsInCommon") { deliverCommonGroups(id, data, error); return }
                if (id && id === historyImport.fileRequest) {
                    historyImport.fileRequest = ""
                    if (!error && data && !historyImport.busy) loadContacts()
                    poll()
                }
                if (resultSave(id, data, error)) return
                if (op === "groupCreate") {
                    loadContacts()
                    if (!top || top.objectName !== "group-picker" || top.requestId !== id) return
                    top.requestId = ""
                    if (error) showNotice(error)
                    else enterGroup(data,top)
                    return
                }
                if (id === callRequest) {
                    callRequest = ""
                    dialingPerson = null
                    if (!callState) minimizedCall = ""
                    if (error) showNotice(error)
                    else if (data === "busy") showNotice(qsTr("Kontakt jest zajęty."))
                    else if (data === "ended") showNotice(qsTr("Rozmówca zakończył połączenie."))
                    else if (data === "timeout") showNotice(qsTr("Upłynął czas na zestawienie połączenia."))
                } else if (id === callCommand) {
                    callCommand = ""
                    if (error && op === "answerCall") {
                        voiceCall.answering = false
                        showNotice(error)
                    }
                    poll()
                } else if (id === pollId) {
                    pollId = ""
                    // The status request must have been sent after this alert was opened.
                    if (incomingCallAlert && id !== callAlertPoll) {
                        poll()
                        return
                    }
                    var prev = session
                    if (error) {
                        // A busy UI or service can miss one poll while Hub delivery continues.
                        if (prev.pid && !missedStatusReply) {
                            missedStatusReply = true
                            return
                        }
                        if (session.owner) serviceTimedOut()
                        else session = {state:"starting"}
                        notice = error
                        return
                    }
                    missedStatusReply = false
                    var importWasBusy = historyImport.busy
                    historyImport.update(data)
                    if (!preferenceId && id !== stalePrefsPoll && data.preferences) {
                        var prefs = data.preferences
                        if (!settingsReady || prefs.preview !== enginePrefs.preview || prefs.alerts !== enginePrefs.alerts ||
                                prefs.autoPhoto !== enginePrefs.autoPhoto || prefs.photoOnMobile !== enginePrefs.photoOnMobile ||
                                prefs.cacheMiB !== enginePrefs.cacheMiB)
                            enginePrefs = prefs
                        settingsReady = true
                    }
                    var ownerChanged = (data.owner || "") !== (prev.owner || "")
                    var serviceChanged = data.pid !== prev.pid || data.timelineEpoch !== prev.timelineEpoch
                    if (ownerChanged || serviceChanged) {
                        chatStarts = []
                    }
                    if (data.cover || ownerChanged) root.coverCounts = data.cover || ({})
                    if (ownerChanged) {
                        root.activeTab = chatsTab
                    while (callsNav.count() > 1) {
                        var picker = callsNav.top
                        if (!callsNav.remove(picker)) break
                        bridge.retirePage(picker)
                    }
                        recentPreviews = ({})
                        people = []
                        outgoing = []
                        videoUploads = ({})
                        contactsId = ""
                        contactsEpoch = ""
                        contactsCursor = 0
                        refreshContacts = false
                        retryContacts = false
                        contactsDeferred = false
                        syncId = ""
                        profileId = ""
                        avatarId = ""
                        avatarQueue = []
                        avatars = ({})
                        checkedAvatars = ({})
                        searching = false
                        search.text = ""
                        queuedChat = null
                        clearPages()
                    }
                    if (data.syncStoreFailures && data.syncStoreFailures !== prev.syncStoreFailures)
                        showNotice(qsTr("Wiadomość wysłana. Nie udało się zapisać kopii dla Twoich urządzeń. Sprawdź wolne miejsce."))
                    if (data.syncStoreFailures !== prev.syncStoreFailures || data.state !== prev.state || ownerChanged || serviceChanged || data.revision !== prev.revision ||
                            data.chatPeer !== prev.chatPeer || data.chatRevision !== prev.chatRevision || data.syncDelayed !== prev.syncDelayed || data.qr !== prev.qr || data.notice !== prev.notice ||
                            data.callTest !== prev.callTest ||
                            data.catchingUp !== prev.catchingUp || data.historyTransfer !== prev.historyTransfer ||
                            data.readReceipts !== prev.readReceipts ||
                            data.attachmentLimit !== prev.attachmentLimit) session = data
                    if (activeChat && !historyImport.busy && data.chatPeer === activeChat.peer)
                        activeChat.catchUp(data.timelineEpoch, data.chatRevision || 0)
                    var nextCall = data.call || null
                    if (nextCall && nextCall.inbound && (!callState || callState.id !== nextCall.id))
                        voiceCall.reset()
                    callState = nextCall
                    if (!callState) {
                        dismissedCall = ""
                        dismissedPreviewCall = ""
                        if (!callRequest) minimizedCall = ""
                    }
                    if (prev.state === "starting" || prev.state === "serviceUnavailable" || prev.revision === -1 || ownerChanged) notice = ""
                    if (data.owner && ((importWasBusy && !historyImport.busy) || ownerChanged || serviceChanged || data.revision !== prev.revision ||
                            (data.state === "online" && prev.state !== "online") || (retryContacts && !contactsId)))
                        loadContacts()
                    resolveCallNotification()
                    syncVoiceScreen()
                } else if (id === unlinkId) {
                    unlinkId = ""
                    if (error) nav.showNotice(error)
                    poll()
                } else if (id === profileId) {
                    profileId = ""
                    if (!error && top && top.own && data.peer === session.owner) {
                        top.person = data
                        queueAvatars([data])
                    } else if (error) showNotice(error)
                } else if (id === preferenceId) {
                    preferenceId = ""
                    if (error) {
                        settingsReady = false
                        showNotice(error)
                        poll()
                    } else {
                        enginePrefs = data
                        if (top && top.settingsSection === "storage") refreshCache(false)
                    }
                } else if (id === cacheId) {
                    cacheId = ""
                    if (error) showNotice(error)
                    else {
                        cacheBytes = data === undefined || data === null ? 0 : data
                        if (op === "clearCache") cacheRevision += 1
                    }
                } else if (id === contactsId) {
                    contactsId = ""
                    if (error) {
                        if (!retryContacts) showNotice(error)
                        retryContacts = true
                        contactsRetryAt = Date.now() + 5000
                        refreshContacts = false
                        return
                    }
                    retryContacts = false
                    var batch = data && data.epoch ? data : null
                    if (batch) {
                        contactsEpoch = batch.epoch
                        contactsCursor = batch.revision
                    }
                    if (!batch || !batch.delta) people = batch ? (batch.people || []) : (data || [])
                    else if (batch.peers && batch.peers.length) people = Format.mergeContactChanges(people, batch.people || [], batch.peers)
                    var retained = {}
                    for (var peerKey in recentPreviews)
                        if (recentPreviews[peerKey].version > contactsPreviewVersion ||
                                (batch && batch.delta && (!batch.peers || batch.peers.indexOf(peerKey) < 0)))
                            retained[peerKey] = recentPreviews[peerKey]
                    recentPreviews = retained
                    if (activeChat && activeChat.person && activeChat.person.group) {
                        var group = currentGroup(activeChat.person)
                        var previous = activeChat.person
                        if (group.avatar !== previous.avatar || group.name !== previous.name ||
                                group.groupState !== previous.groupState || group.groupAdmin !== previous.groupAdmin)
                            activeChat.person = group
                    }
                    if (notifiedPeer && !openNotifiedChat() && !refreshContacts) {
                        notifiedPeer = ""
                        showNotice(qsTr("Rozmowa z powiadomienia jest niedostępna."))
                    }
                    if (refreshContacts) {
                        refreshContacts = false
                        loadContacts()
                    }
                } else if (id === avatarId) {
                    avatarId = ""
                    if (!error && avatars[avatarPeer] !== (data || ""))
                        avatars = Format.withEntry(avatars, avatarPeer, data || "")
                    nextAvatar()
                } else if (id === linkId) {
                    linkId = ""
                    notice = error || ""
                    poll()
                } else if (id === forwardId) {
                    forwardId = ""
                    if (error) showNotice(error)
                    else {
                        if (top && top.forwardItem) pop()
                        showNotice(qsTr("Przekazano wiadomość."))
                    }
                } else if (id === syncId) {
                    syncId = ""
                    if (error) showNotice(error)
                    else {
                        showNotice(qsTr("Poproszono o synchronizację kontaktów."))
                        loadContacts()
                    }
                } else if (op === "send") {
                    if (!error) {
                        for (var ix = 0; ix < outgoing.length; ++ix) {
                            if (outgoing[ix].request === id) {
                                rememberPreview(outgoing[ix].peer, Format.withEntry(outgoing[ix], "sent", Number(data) || outgoing[ix].sent))
                                break
                            }
                        }
                    }
                    sendResult(id, data, error)
                    if (!error) poll()
                } else if (op.indexOf("safety") === 0 && top && top.safetyResult) {
                    top.safetyResult(id, data, error)
                } else if (activeChat) {
                    activeChat.handleResult(id, data, error)
                }
            }

            onCreationCompleted: {
                bridge.timelineChanged.connect(nav.timelineNotice)
                bridge.result.connect(nav.result)
                bridge.uploadProgress.connect(nav.uploadProgress)
                bridge.notificationOpened.connect(nav.queueNotification)
                bridge.callNotificationOpened.connect(nav.queueCallNotification)
                appSettings.languageChanged.connect(nav.refreshHubActions)
                bridge.draftChanged.connect(nav.draftChanged)
                bridge.draftSent.connect(nav.draftWasSent)
                bridge.systemVideoError.connect(nav.showSystemVideoError)
                bridge.webLinkError.connect(nav.showWebLinkError)
                timer.start()
                poll()
            }
            onTopChanged: {
                closePoppedChat()
                bridge.tracePage("top", top || null, count())
                if (timer && timer.active) poll()
                if (top === home && inbox) {
                    inbox.fill()
                }
            }
            onPushTransitionEnded: {
                bridge.tracePage("pushed", page || null, count())
                if (page && page.startPlayback && top === page) page.startPlayback()
                if (page && page.focusSearch && top === page) page.focusSearch()
            }
            onPopTransitionEnded: {
                bridge.tracePage("popped", page || null, count())
                closePoppedChat()
                retirePage(page)
            }

            attachedObjects: [
                PollTimer { id: timer; interval: historyImport.busy ? 650 : 2000; onTimeout: nav.poll() },
                PollTimer { id: callClock; interval: 1000; onTimeout: nav.callNow = Date.now() },
                PollTimer { id: resumeChat; singleShot: true; interval: 0; onTimeout: nav.openQueuedChat() },
                ComponentDefinition { id: settingsDef; source: "Settings.qml" },
                ComponentDefinition { id: chatDef; source: "Chat.qml" },
                ComponentDefinition { id: groupJoinDef; source: "GroupJoin.qml" },
                ComponentDefinition { id: contactsDef; source: "Contacts.qml" }
            ]

            CallPage {
                id: home
                callBannerController: nav
                objectName: "conversations"
                actionBarVisibility: nav.linked ? ChromeVisibility.Visible : ChromeVisibility.Hidden
                titleBar: TitleBar {
                    title: !nav.linked ? "SignalBerry" : nav.session.state === "serviceUnavailable" ? nav.waitingForService : !nav.online ? qsTr("Łączenie…")
                        : nav.session.historyTransfer === "waiting" ? qsTr("Oczekiwanie na historię…")
                        : nav.session.historyTransfer === "importing" ? qsTr("Importowanie historii…")
                        : nav.session.syncDelayed ? qsTr("Oczekiwanie na synchronizację urządzeń…")
                        : qsTr("Rozmowy")
                    scrollBehavior: TitleBarScrollBehavior.Sticky
                }

                actions: [
                    ActionItem {
                        title: qsTr("Szukaj")
                        imageSource: "asset:///images/search.png"
                        enabled: nav.linked
                        ActionBar.placement: ActionBarPlacement.OnBar
                        shortcuts: SystemShortcut { type: SystemShortcuts.Search }
                        onTriggered: {
                            nav.searching = !nav.searching
                            if (nav.searching) search.requestFocus()
                            else search.text = ""
                        }
                    },
                    ActionItem {
                        title: qsTr("Nowa rozmowa")
                        imageSource: "asset:///images/message.png"
                        enabled: nav.linked
                        ActionBar.placement: ActionBarPlacement.Signature
                        shortcuts: SystemShortcut { type: SystemShortcuts.CreateNew }
                        onTriggered: nav.openContacts()
                    },
                    ActionItem {
                        title: qsTr("Nowa grupa")
                        imageSource: "asset:///images/contacts_action.png"
                        enabled: nav.online
                        onTriggered: nav.openGroupPicker(null)
                    },
                    ActionItem {
                        title: qsTr("Dołącz przez link")
                        enabled: nav.online
                        onTriggered: nav.openGroupJoin("")
                    },
                    ActionItem {
                        title: qsTr("Synchronizuj kontakty")
                        imageSource: "file:///usr/share/icons/bb_action_refresh.png"
                        enabled: nav.online && !nav.syncId
                        onTriggered: nav.syncContacts()
                    },
                    ActionItem {
                        title: qsTr("Eksportuj logi")
                        onTriggered: {
                            var report = bridge.exportLogs()
                            nav.showNotice(report ? qsTr("Zapisano w Pobranych: %1").arg(report)
                                : qsTr("Nie udało się wyeksportować logów do Pobranych."))
                        }
                    }
                ]

                Container {
                    background: Color.create(appSettings.colors.page)
                    horizontalAlignment: HorizontalAlignment.Fill
                    verticalAlignment: VerticalAlignment.Fill
                    layout: DockLayout {}

                    LinkPanel {
                        id: linkPanel
                        visible: !nav.linked
                        state: nav.session.state || "starting"
                        code: nav.session.qr || ""
                        notice: nav.notice || nav.session.notice || ""
                        requesting: !!nav.linkId
                        onRetryRequested: {
                            bridge.retryService()
                            nav.poll()
                        }
                        onLinkRequested: {
                            nav.notice = ""
                            nav.linkId = bridge.request("link", {full:linkPanel.transferHistory})
                        }
                    }

                    Container {
                        visible: nav.linked
                        horizontalAlignment: HorizontalAlignment.Fill
                        verticalAlignment: VerticalAlignment.Fill
                        Label {
                            visible: nav.session.historyTransfer === "failed"
                            multiline: true
                            text: qsTr("Transfer historii nie został ukończony.")
                        }

                        SearchField {
                            id: search
                            visible: nav.searching
                            hintText: qsTr("Szukaj rozmowy")
                            onAccepted: if (nav.top === home && nav.searching) inbox.acceptSearch()
                        }

                        Container {
                            horizontalAlignment: HorizontalAlignment.Fill
                            layoutProperties: StackLayoutProperties { spaceQuota: 1 }
                            layout: DockLayout {}

                            ConversationList {
                                id: inbox
                                horizontalAlignment: HorizontalAlignment.Fill
                                verticalAlignment: VerticalAlignment.Fill
                                people: Format.inboxPeople(nav.people, nav.recentPreviews, nav.outgoing)
                                navigator: nav
                                draftOwner: nav.session.owner || ""
                                query: search.query
                                onPicked: if (person) nav.openChat(person, null)
                            }

                            Busy {
                                running: nav.linked && inbox.count === 0 &&
                                    (!!nav.contactsId || (nav.online && !!nav.session.catchingUp))
                                text: nav.online && nav.session.catchingUp ? qsTr("Odbieram zaległe wiadomości…")
                                    : qsTr("Wczytuję rozmowy…")
                            }

                            Container {
                                visible: nav.linked && !nav.contactsId && inbox.count === 0 &&
                                    !(nav.online && nav.session.catchingUp)
                                horizontalAlignment: HorizontalAlignment.Center
                                verticalAlignment: VerticalAlignment.Center
                                leftPadding: ui.du(2)
                                rightPadding: ui.du(2)
                                Label {
                                    horizontalAlignment: HorizontalAlignment.Center
                                    multiline: true
                                    text: search.query.trim() ? qsTr("Brak pasujących rozmów.") : qsTr("Brak rozmów")
                                    textStyle.textAlign: TextAlign.Center
                                    textStyle.color: Color.create(appSettings.colors.muted)
                                }
                                Button {
                                    visible: !search.query.trim()
                                    horizontalAlignment: HorizontalAlignment.Center
                                    text: qsTr("Nowa rozmowa")
                                    onClicked: nav.openContacts()
                                }
                            }
                        }
                    }
                }
            }
        }
    }
    Tab {
        id: callsTab
        title: qsTr("Połączenia")
        imageSource: "file:///usr/share/icons/ic_phone.png"
        enabled: nav.linked
        content: NavigationPane {
            id: callsNav
            onPopTransitionEnded: if (page) bridge.retirePage(page)

            CallsPage {
                id: history
                navigator: nav
                callBannerController: nav
                active: root.activeTab === callsTab
                onPicked: {
                    root.activeTab = chatsTab
                    if (!nav.top || nav.top.peer !== person.peer) {
                        nav.clearPages()
                        nav.openChat(person, null)
                    }
                }
                onNewCallRequested: {
                    var picker = contactsDef.createObject()
                    if (!picker) return
                    picker.navigator = nav
                    picker.pane = callsNav
                    picker.callBannerController = nav
                    picker.forVoiceCall = true
                    callsNav.push(picker)
                    picker.focusSearch()
                }
            }
        }
    }
}
