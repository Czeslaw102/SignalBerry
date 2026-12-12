import bb.cascades 1.4
import bb.system 1.2
import signalberry 1.0
import "Presentation.js" as Format

NavigationPane {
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
    property string notice
    property bool linked: !!session.owner
    property bool online: session.state === "online"
    property bool searching: false
    property bool foreground: bridge.foreground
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
    property variant enginePrefs: ({preview:true, alerts:true, autoPhoto:true, photoOnMobile:true, cacheMiB:64})
    property real cacheBytes: -1
    property int cacheRevision: 0

    function pushPage(page, kind) {
        page.objectName = kind
        bridge.tracePage("push", page, count())
        push(page)
    }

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

    function openSettings(section) {
        if (top && top.settingsSection === section) return
        var page = settingsDef.createObject()
        if (!page) return
        page.navigator = nav
        page.settingsSection = section
        pushPage(page, "settings")
        if (section === "storage") refreshCache(false)
    }

    function openOwnProfile() {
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
        var args = linked ? {owner:session.owner, visible:foreground, peer:top && top.peer ? top.peer : ""} : {}
        pollId = bridge.request("status", args)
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

    function openProfile(person) {
        if (!person) return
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
        notifiedOwner = owner
        notifiedPeer = peer
        if (!openNotifiedChat() && linked && !contactsId) loadContacts()
    }

    function openNotifiedChat() {
        if (!linked || !notifiedPeer) return false
        if (notifiedOwner !== session.owner) {
            notifiedPeer = ""
            return true
        }
        if (top && top.peer === notifiedPeer) {
            notifiedPeer = ""
            return true
        }
        for (var i = 0; i < people.length; ++i) {
            if (people[i].peer === notifiedPeer) {
                var person = people[i]
                notifiedPeer = ""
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
            if (!person.peer || checkedAvatars[person.peer] > Date.now()) continue
            avatarPeer = person.peer
            checkedAvatars[person.peer] = Date.now() + 300000
            avatarId = bridge.request("avatar", {owner:session.owner, peer:avatarPeer})
            return
        }
    }

    onForegroundChanged: {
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

    function showNotice(text) {
        toast.body = text
        toast.show()
    }

    function result(id, op, data, error) {
        if (id === pollId) {
            pollId = ""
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
                    data.catchingUp !== prev.catchingUp ||
                    data.readReceipts !== prev.readReceipts) session = data
            if (prev.state === "starting" || prev.revision === -1 || ownerChanged) notice = ""
            if (data.owner && (ownerChanged || data.revision !== prev.revision ||
                    (data.state === "online" && prev.state !== "online") || (retryContacts && !contactsId)))
                loadContacts()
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
        bridge.draftSent.connect(nav.draftWasSent)
        bridge.systemVideoError.connect(nav.showSystemVideoError)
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
        PollTimer { id: resumeChat; singleShot: true; interval: 0; onTimeout: nav.openQueuedChat() },
        ComponentDefinition { id: settingsDef; source: "Settings.qml" },
        ComponentDefinition { id: chatDef; source: "Chat.qml" },
        ComponentDefinition { id: videoDef; source: "VideoViewer.qml" },
        ComponentDefinition { id: photoDef; source: "PhotoViewer.qml" },
        ComponentDefinition { id: profileDef; source: "ContactProfile.qml" },
        ComponentDefinition { id: safetyDef; source: "SafetyNumber.qml" },
        ComponentDefinition { id: contactsDef; source: "Contacts.qml" },
        SystemToast { id: toast }
    ]

    Page {
        id: home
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
