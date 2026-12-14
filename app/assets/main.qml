import bb.cascades 1.4
import bb.system 1.2
import signalberry 1.0
import "Presentation.js" as Format

// Uses the native Cascades side menu as in HyperBerry's main.qml.
TabbedPane {
    id: root
    showTabsOnActionBar: false
    peekEnabled: !!nav && nav.linked && (activeTab !== chatsTab || !nav.top || !nav.top.noPeek)
    onActiveTabChanged: if (nav && nav.linked) nav.poll()

    Menu.definition: MenuDefinition {
        settingsAction: SettingsActionItem { onTriggered: nav.openSettings("") }
        actions: [
            ActionItem {
                title: qsTr("Profil")
                imageSource: "asset:///images/contacts_action.png"
                enabled: nav.linked
                onTriggered: nav.openOwnProfile()
            },
            ActionItem {
                title: qsTr("O aplikacji")
                imageSource: "asset:///images/help_action.png"
                onTriggered: nav.openSettings("about")
            }
        ]
    }

    attachedObjects: [
        CallScreen {
            id: voiceCall
            person: nav.callScreenPerson
            avatarPath: person ? nav.avatarPath(person) : ""
            appBridge: bridge
            checkingAlert: nav.checkingCallAlert
            stage: nav.callState && (!nav.checkingCallAlert || nav.callMatchesAlert) ? nav.callState.stage : ""
            durationText: nav.callDuration
            onAnswered: if (!nav.callCommand) nav.callCommand = nav.callAction("answerCall")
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
        content: NavigationPane {
            id: nav
            property variant emojiTextStyle: emojiStyle.style
            property variant session: ({state:"starting", owner:"", revision:0})
            property variant people: []
            property variant activeChat: null
            property variant reusableChat: null
            property bool chatPopping: false
            property variant queuedChat: null
            property string pollId
            property string contactsId
            property bool refreshContacts: false
            property bool retryContacts: false
            property string linkId
            property string syncId
            property string forwardId
            property variant outgoing: []
            property variant videoUploads: ({})
            property bool videoSending: outgoing.some(function(item) { return item.pending && item.video })
            property string notifiedOwner
            property string notifiedPeer
            property variant incomingCallAlert: null
            property string callAlertPoll
            property bool checkingCallAlert: !!incomingCallAlert &&
                (!linked || incomingCallAlert.owner === session.owner)
            property string notice
            property bool linked: !!session.owner
            property bool online: session.state === "online"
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
            property bool foreground: bridge.foreground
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
            property string saveId
            property variant enginePrefs: ({preview:true, alerts:true, autoPhoto:true, photoOnMobile:true, cacheMiB:64})
            property real cacheBytes: -1
            property int cacheRevision: 0

            function pushPage(page, kind) {
                page.objectName = kind
                page.callBannerController = nav
                bridge.tracePage("push", page, count())
                push(page)
            }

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
                if (callRequest) {
                    var pending = callRequest
                    if (callState && !callState.inbound)
                        callAction("endCall")
                    callRequest = ""
                    dialingPerson = null
                    bridge.cancelCallTest(pending)
                } else if (callState && callState.inbound && callState.id !== dismissedCall) {
                    callCommand = callAction("endCall")
                    dismissedCall = callState.id
                }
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
                var profile = profileDef.createObject()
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
                var args = linked ? {owner:session.owner, visible:foreground, peer:chatsVisible && top && top.peer ? top.peer : ""} : {}
                pollId = bridge.request("status", args)
                if (incomingCallAlert) callAlertPoll = pollId
            }

            function loadContacts() {
                if (!linked) return
                if (contactsId) {
                    refreshContacts = true
                    return
                }
                contactsId = bridge.request("contacts", {owner:session.owner})
            }

            function openContacts() {
                var page = contactsDef.createObject()
                if (!page) return
                page.navigator = nav
                pushPage(page, "contacts")
                page.focusSearch()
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
                activeChat = page
                page.open(nav, person)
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

            function openForward(chatPage, item) {
                var page = contactsDef.createObject()
                if (!page) return
                page.navigator = nav
                page.forwardItem = item
                page.forwardPeer = chatPage.peer
                pushPage(page, "forward")
                page.focusSearch()
            }

            function forward(item, source, destination) {
                if (forwardId || !online) return
                forwardId = bridge.request("forward", {owner:session.owner, peer:source,
                    message:item.message, destination:destination.peer})
            }

            function sendMessage(request, quoted) {
                var message = bridge.queueMessage(request)
                outgoing = outgoing.concat([{
                    request: message.id, peer: request.peer, own: true, queued: true, pending: true,
                    sent: Number(message.sent), text: request.text, path: request.path, quoted: quoted,
                    video: request.videoCompression === "compress" || request.videoCompression === "original",
                    quote: quoted ? {own: quoted.own, text: quoted.original || quoted.name} : null
                }])
            }

            function clearConfirmedSends(peer, messages) {
                var remaining = outgoing.filter(function(item) {
                    return item.peer !== peer || item.pending || !Format.hasOutgoing(messages, item.sent)
                })
                if (remaining.length !== outgoing.length) outgoing = remaining
            }

            function uploadProgress(id, update) {
                if (outgoing.some(function(item) { return item.request === id && item.pending }))
                    videoUploads = Format.withEntry(videoUploads, id, update)
            }

            function sendResult(id, data, error) {
                var originalVideo = videoUploads[id] && videoUploads[id].stage === "uploadingOriginal"
                if (videoUploads[id]) {
                    var uploads = Format.withEntry(videoUploads, id, null)
                    delete uploads[id]
                    videoUploads = uploads
                }
                for (var i = 0; i < outgoing.length; ++i) {
                    var item = outgoing[i]
                    if (item.request !== id) continue
                    var next = outgoing.slice()
                    if (error) next.splice(i, 1)
                    else {
                        next[i] = Format.withEntry(item, "pending", false)
                        if (data > 0) next[i].sent = Number(data)
                    }
                    outgoing = next
                    if (activeChat && activeChat.peer === item.peer)
                        activeChat.sentMessage(item, error, !!(error && data && data.cancelled))
                    if (error) showNotice(error)
                    else if (originalVideo) showNotice(qsTr("Wysłano film w oryginalnym rozmiarze."))
                    break
                }
            }

            function showVideo(data, item, chatPage) {
                var viewer = videoDef.createObject()
                if (!viewer) return
                viewer.navigator = nav
                viewer.chat = chatPage
                viewer.item = item
                viewer.path = data.path
                var poster = chatPage.videoPosters[item.video] || data.poster
                viewer.posterImage = poster ? bridge.preview(poster, 720, false) : null
                viewer.needsPoster = !viewer.posterImage || !!data.provisional
                if (item.ratio > 0) viewer.ratio = item.ratio
                pushPage(viewer, "video")
            }

            function showPhoto(path, item, chatPage) {
                var viewer = photoDef.createObject()
                if (!viewer) return
                viewer.path = path
                if (item && chatPage) viewer.setAttachment(item, chatPage)
                pushPage(viewer, "photo")
            }

            function saveAttachment(owner, peer, item) {
                if (!item || !item.file || owner !== session.owner) return
                if (saveId) {
                    showNotice(qsTr("Zapisywanie załącznika…"))
                    return
                }
                saveId = bridge.request("download", {owner:owner, peer:peer, attachment:item.file})
            }

            function currentGroup(person) {
                if (!person || !person.group) return person
                for (var i = 0; i < people.length; ++i)
                    if (people[i].peer === person.peer) return people[i]
                return person
            }

            function groupChanged(group) {
                if (!group || !group.peer) return
                if (activeChat && activeChat.peer === group.peer) {
                    var contact = Format.withEntry(activeChat.person, "name", group.name)
                    contact.avatar = group.avatar || ""
                    contact.groupState = group.state
                    contact.groupAdmin = !!group.admin
                    activeChat.person = contact
                }
                loadContacts()
            }

            function openGroupPicker(profile) {
                var picker = groupPickerDef.createObject()
                if (!picker) return
                picker.navigator = nav
                picker.creating = !profile
                if (profile) {
                    var excluded = {}
                    var members = profile.group.members || []
                    for (var i = 0; i < members.length; ++i) excluded[members[i].peer] = true
                    picker.excluded = excluded
                }
                picker.ready.connect(function(name, members) {
                    if (profile) {
                        profile.request("groupChange", {key:"invite", members:members})
                        nav.pop()
                    } else {
                        picker.requestId = bridge.request("groupCreate", {owner:nav.session.owner,text:name,members:members})
                    }
                })
                pushPage(picker, "group-picker")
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

            function openGroupPoll(peer, messageId) {
                var poll = groupPollDef.createObject()
                if (!poll) return
                poll.navigator = nav
                poll.peer = peer
                poll.messageId = messageId || 0
                pushPage(poll, "group-poll")
                if (messageId) poll.request("groupPollInfo", {})
            }

            function openProfile(person) {
                if (!person) return
                if (person.group) {
                    var group = groupProfileDef.createObject()
                    if (!group) return
                    group.navigator = nav
                    group.person = person
                    pushPage(group, "group-profile")
                    group.refresh()
                    return
                }
                var profile = profileDef.createObject()
                if (!profile) return
                profile.navigator = nav
                profile.person = person
                pushPage(profile, "profile")
                queueAvatars([person])
            }

            function openSafety(person) {
                var page = safetyDef.createObject()
                if (!page) return
                page.navigator = nav
                page.person = person
                pushPage(page, "safety")
                page.request("safety")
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
                if (!linked || !notifiedPeer) return false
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
                if (owner === session.owner && top === home) inbox.fill()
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
                var queue = avatarQueue
                while (queue.length) {
                    var person = queue.shift()
                    if (!person.peer || person.group || checkedAvatars[person.peer] > Date.now()) continue
                    avatarPeer = person.peer
                    checkedAvatars[person.peer] = Date.now() + 300000
                    avatarId = bridge.request("avatar", {owner:session.owner, peer:avatarPeer})
                    return
                }
            }

            onForegroundChanged: {
                if (foreground) syncVoiceScreen()
                if (timer && timer.active) {
                    poll()
                    if (foreground) {
                        loadContacts()
                        nextAvatar()
                    }
                }
            }

            function syncContacts() {
                if (online && !syncId) syncId = bridge.request("sync", {owner:session.owner})
            }

            function showSystemVideoError() {
                showNotice(qsTr("BlackBerry nie otworzył filmu w odtwarzaczu systemowym."))
            }

            function showWebLinkError() {
                showNotice(qsTr("Nie udało się otworzyć linku."))
            }

            function showNotice(text) {
                toast.body = text
                toast.show()
            }

            function result(id, op, data, error) {
                if (id === saveId) {
                    saveId = ""
                    if (error) showNotice(error)
                    else if (data && data.folder === "photos") showNotice(qsTr("Zapisano w albumie SignalBerry: %1").arg(data.name))
                    else if (data && data.folder === "downloads") showNotice(qsTr("Zapisano w Pobranych: %1").arg(data.name))
                    else showNotice(qsTr("Zapisano plik."))
                    return
                }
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
                } else if (id === pollId) {
                    pollId = ""
                    // The status request must have been sent after this alert was opened.
                    if (incomingCallAlert && id !== callAlertPoll) {
                        poll()
                        return
                    }
                    var prev = session
                    if (error) {
                        if (session.owner) session = {owner:session.owner, revision:-1, state:"offline",
                            readReceipts:prev.readReceipts}
                        else session = {state:"starting"}
                        notice = error
                        return
                    }
                    if (!preferenceId && id !== stalePrefsPoll && data.preferences) {
                        var prefs = data.preferences
                        if (!settingsReady || prefs.preview !== enginePrefs.preview || prefs.alerts !== enginePrefs.alerts ||
                                prefs.autoPhoto !== enginePrefs.autoPhoto || prefs.photoOnMobile !== enginePrefs.photoOnMobile ||
                                prefs.cacheMiB !== enginePrefs.cacheMiB)
                            enginePrefs = prefs
                        settingsReady = true
                    }
                    var ownerChanged = (data.owner || "") !== (prev.owner || "")
                    if (ownerChanged) {
                        root.activeTab = chatsTab
                    while (callsNav.count() > 1) {
                        var picker = callsNav.top
                        if (!callsNav.remove(picker)) break
                        bridge.retirePage(picker)
                    }
                        people = []
                        outgoing = []
                        videoUploads = ({})
                        contactsId = ""
                        refreshContacts = false
                        retryContacts = false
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
                    if (data.state !== prev.state || ownerChanged || data.revision !== prev.revision ||
                            data.qr !== prev.qr || data.notice !== prev.notice ||
                            data.callTest !== prev.callTest ||
                            data.catchingUp !== prev.catchingUp ||
                            data.readReceipts !== prev.readReceipts ||
                            data.attachmentLimit !== prev.attachmentLimit) session = data
                    var nextCall = data.call || null
                    if (nextCall && nextCall.inbound && (!callState || callState.id !== nextCall.id))
                        voiceCall.reset()
                    callState = nextCall
                    if (!callState) {
                        dismissedCall = ""
                        dismissedPreviewCall = ""
                        if (!callRequest) minimizedCall = ""
                    }
                    if (prev.state === "starting" || prev.revision === -1 || ownerChanged) notice = ""
                    if (data.owner && (ownerChanged || data.revision !== prev.revision ||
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
                        refreshContacts = false
                        return
                    }
                    retryContacts = false
                    people = data || []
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
                    if (!error) avatars = Format.withEntry(avatars, avatarPeer, data || "")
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
                    sendResult(id, data, error)
                } else if (op.indexOf("safety") === 0 && top && top.safetyResult) {
                    top.safetyResult(id, data, error)
                } else if (activeChat) {
                    activeChat.handleResult(id, data, error)
                }
            }

            onCreationCompleted: {
                bridge.result.connect(nav.result)
                bridge.uploadProgress.connect(nav.uploadProgress)
                bridge.notificationOpened.connect(nav.queueNotification)
                bridge.callNotificationOpened.connect(nav.queueCallNotification)
                appSettings.languageChanged.connect(nav.refreshHubActions)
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
                if (top === home && inbox) inbox.fill()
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
                TextStyleDefinition {
                    id: emojiStyle
                    fontFamily: "sans-serif, SBEmoji"
                    rules: FontFaceRule {
                        source: "asset:///fonts/SignalBerryEmoji.ttf"
                        fontFamily: "SBEmoji"
                    }
                },
                PollTimer { id: timer; interval: 2000; onTimeout: nav.poll() },
                PollTimer { id: callClock; interval: 1000; onTimeout: nav.callNow = Date.now() },
                PollTimer { id: resumeChat; singleShot: true; interval: 0; onTimeout: nav.openQueuedChat() },
                ComponentDefinition { id: settingsDef; source: "Settings.qml" },
                ComponentDefinition { id: chatDef; source: "Chat.qml" },
                ComponentDefinition { id: videoDef; source: "VideoViewer.qml" },
                ComponentDefinition { id: photoDef; source: "PhotoViewer.qml" },
                ComponentDefinition { id: profileDef; source: "ContactProfile.qml" },
                ComponentDefinition { id: groupProfileDef; source: "GroupProfile.qml" },
                ComponentDefinition { id: groupPickerDef; source: "GroupPicker.qml" },
                ComponentDefinition { id: groupJoinDef; source: "GroupJoin.qml" },
                ComponentDefinition { id: groupPollDef; source: "GroupPoll.qml" },
                ComponentDefinition { id: safetyDef; source: "SafetyNumber.qml" },
                ComponentDefinition { id: contactsDef; source: "Contacts.qml" },
                SystemToast { id: toast }
            ]

            CallPage {
                id: home
                callBannerController: nav
                objectName: "conversations"
                actionBarVisibility: nav.linked ? ChromeVisibility.Visible : ChromeVisibility.Hidden
                titleBar: TitleBar {
                    title: !nav.linked ? "SignalBerry" : nav.online ? qsTr("Rozmowy") : qsTr("Łączenie…")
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
                            nav.linkId = bridge.request("link", {})
                        }
                    }

                    Container {
                        visible: nav.linked
                        horizontalAlignment: HorizontalAlignment.Fill
                        verticalAlignment: VerticalAlignment.Fill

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
                                people: nav.people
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
