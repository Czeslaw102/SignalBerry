// Previewer lifecycle adapted from HyperBerry's HubChat.qml (GPL-3.0).
import bb.cascades 1.4
import signalberry 1.0

ConversationPane {
    id: nav
    inHub: true
    peekEnabled: false
    property bool chatsVisible: !!requestedPeer
    property string requestedOwner
    property string requestedPeer
    property string missedToken
    property string openingId
    property string pollId
    property string personId
    property string contactsId
    property string syncId
    property bool contactsLoaded: false
    property real openedAt: 0
    property bool openingStopped: false
    property variant reusableChat: null
    property variant errorPage: null
    property variant people: []
    property variant callState: null
    property string callRequest

    function open(owner, peer, token) {
        clearCard()
        requestedOwner = owner
        requestedPeer = peer
        missedToken = token || ""
        openedAt = Date.now()
        requestOpening()
    }

    function clearCard() {
        historyImport.update({})
        retry.stop()
        pollTimer.stop()
        requestedOwner = requestedPeer = missedToken = openingId = pollId = personId = contactsId = syncId = ""
        contactsLoaded = openingStopped = false
        openedAt = 0
        var chat = activeChat
        activeChat = null
        if (chat) chat.closeConversation()
        while (top) {
            var old = top
            if (!remove(old)) break
            if (old.releasePlayback) old.releasePlayback()
            if (old !== reusableChat) bridge.retirePage(old)
        }
        errorPage = null
        if (reusableChat) {
            reusableChat.resetConversation()
            reusableChat.person = null
            reusableChat.owner = ""
            reusableChat.navigator = null
        }
        people = []
        callState = null
        session = {state:"starting", owner:"", revision:0}
    }

    function requestOpening() {
        if (requestedOwner && foreground && !openingStopped && !openingId && !activeChat)
            openingId = bridge.request("openHubChat", {hubCard:true, owner:requestedOwner, peer:requestedPeer})
    }

    function showFailure(text) {
        if (!errorPage) {
            errorPage = failureDef.createObject()
            if (!errorPage) return
            errorPage.detail = text
            insert(0, errorPage)
        } else {
            errorPage.detail = text
        }
    }

    function showChat(data) {
        if (!reusableChat) {
            reusableChat = chatDef.createObject()
            if (!reusableChat) {
                openingStopped = true
                showFailure(qsTr("Rozmowa z powiadomienia jest niedostępna."))
                return
            }
            reusableChat.objectName = "chat"
        }
        var old = errorPage
        errorPage = null
        var person = data.person
        if (!person.name) person.name = qsTr("Rozmowa")
        session = data.session
        if (data.session.preferences) enginePrefs = data.session.preferences
        callState = data.session.call || null
        var chat = reusableChat
        activeChat = chat
        chat.open(nav, person, data.history || [])
        insert(count(), chat)
        if (old && remove(old)) bridge.retirePage(old)
        bridge.tracePage("chat-open", chat, count())
        pollTimer.start()
        poll()
        if (missedToken) {
            bridge.request("missedCallOpened", {owner:requestedOwner, peer:requestedPeer, token:missedToken})
            missedToken = ""
        }
    }

    function poll() {
        if (pollId || !requestedOwner || !foreground || (!activeChat && !historyImport.busy)) return
        pollId = bridge.request("status", {hubCard:true, owner:requestedOwner,
            visible:top === activeChat, peer:requestedPeer})
    }

    function visibilityChanged() {
        if (foreground) {
            if (activeChat) poll()
            else requestOpening()
        } else if (requestedOwner) {
            bridge.request("status", {hubCard:true, owner:requestedOwner})
        }
    }

    function loadContacts() {
        if (!contactsId) contactsId = bridge.request("contacts", {owner:requestedOwner})
    }

    function updatePerson(person) {
        if (!activeChat || !person || person.peer !== requestedPeer) return
        if (!person.name) person.name = qsTr("Rozmowa")
        if (person.group && people.length) {
            var next = people.slice()
            for (var i = 0; i < next.length; ++i) {
                if (next[i].peer !== person.peer) continue
                next[i] = person
                people = next
                break
            }
        }
        var old = activeChat.person
        if (old.name !== person.name || old.avatar !== person.avatar || old.phone !== person.phone ||
                old.groupState !== person.groupState || old.groupAdmin !== person.groupAdmin)
            activeChat.person = person
    }

    function avatarPath(person) {
        return person ? person.avatar || "" : ""
    }

    function syncContacts() {
        if (online && !syncId) syncId = bridge.request("sync", {owner:requestedOwner})
    }

    function result(id, op, data, error) {
        if (op === "groupsInCommon") { deliverCommonGroups(id, data, error); return }
        if (op === "send") {
            sendResult(id, data, error)
            return
        }
        if (resultSave(id, data, error)) return
        if (id === openingId) {
            openingId = ""
            if (error) {
                if (Date.now() - openedAt >= 5000) showFailure(error)
                retry.start()
                return
            }
            if (data && data.session && data.session.owner === requestedOwner) {
                historyImport.update(data.session)
                if (historyImport.busy) {
                    pollTimer.start()
                    return
                }
            }
            if (!data || !data.session || data.session.owner !== requestedOwner || !data.person || !data.person.peer) {
                openingStopped = true
                showFailure(qsTr("Rozmowa z powiadomienia jest niedostępna."))
                return
            }
            showChat(data)
        } else if (id === pollId) {
            pollId = ""
            if (error) {
                serviceTimedOut()
                return
            }
            if (data.owner !== requestedOwner) {
                clearCard()
                showFailure(qsTr("Rozmowa z powiadomienia jest niedostępna."))
                return
            }
            historyImport.update(data)
            if (historyImport.busy) return
            if (!activeChat) {
                requestOpening()
                return
            }
            var restarted = data.pid !== session.pid || data.timelineEpoch !== session.timelineEpoch
            var changed = restarted || session.revision !== data.revision
            if (changed || session.state !== data.state || data.chatPeer !== session.chatPeer || data.chatRevision !== session.chatRevision || session.catchingUp !== data.catchingUp ||
                    session.readReceipts !== data.readReceipts) session = data
            if (data.chatPeer === activeChat.peer)
                activeChat.catchUp(data.timelineEpoch, data.chatRevision || 0)
            if (data.preferences) enginePrefs = data.preferences
            callState = data.call || null
            if (changed && activeChat.person.group && !personId)
                personId = bridge.request("hubChatPerson", {hubCard:true, owner:requestedOwner, peer:requestedPeer})
        } else if (id === personId) {
            personId = ""
            if (!error) updatePerson(data)
        } else if (id === contactsId) {
            contactsId = ""
            if (error) { showNotice(error); return }
            people = data || []
            contactsLoaded = true
            updatePerson(people.filter(function(person) { return person.peer === requestedPeer })[0])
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
            else if (requestedOwner) loadContacts()
        } else if (op.indexOf("safety") === 0 && top && top.safetyResult)
            top.safetyResult(id, data, error)
        else if (activeChat) activeChat.handleResult(id, data, error)
    }

    onCreationCompleted: {
        bridge.notificationOpened.connect(nav.open)
        bridge.hubMissedCallOpened.connect(nav.open)
        bridge.hubCardPooled.connect(nav.clearCard)
        bridge.timelineChanged.connect(nav.timelineNotice)
        bridge.result.connect(nav.result)
        bridge.uploadProgress.connect(nav.uploadProgress)
        bridge.foregroundChanged.connect(nav.visibilityChanged)
        bridge.systemVideoError.connect(nav.showSystemVideoError)
        bridge.webLinkError.connect(nav.showWebLinkError)
        bridge.hubOpenError.connect(function() { nav.showNotice(qsTr("Nie udało się otworzyć SignalBerry.")) })
    }
    onTopChanged: {
        poll()
        if (top && top.forwardItem && !contactsLoaded) loadContacts()
    }
    onPushTransitionEnded: {
        if (page && page.startPlayback && top === page) page.startPlayback()
        if (page && page.focusSearch && top === page) page.focusSearch()
    }
    onPopTransitionEnded: {
        if (!page) return
        if (page === activeChat) {
            activeChat = null
            page.closeConversation()
            bridge.closeHubCard()
        }
        if (page.releasePlayback) page.releasePlayback()
        if (page !== reusableChat) bridge.retirePage(page)
    }

    attachedObjects: [
        HistoryTransferDialog { id: historyImport },
        PollTimer { id: pollTimer; interval: 2000; onTimeout: nav.poll() },
        PollTimer { id: retry; singleShot: true; interval: 450; onTimeout: nav.requestOpening() },
        ComponentDefinition { id: chatDef; source: "Chat.qml" },
        ComponentDefinition {
            id: failureDef
            Page {
                id: failure
                property string detail
                titleBar: TitleBar { title: "SignalBerry" }
                actions: ActionItem {
                    title: qsTr("Zamknij")
                    ActionBar.placement: ActionBarPlacement.OnBar
                    onTriggered: bridge.closeHubCard()
                }
                Container {
                    horizontalAlignment: HorizontalAlignment.Fill
                    verticalAlignment: VerticalAlignment.Fill
                    layout: DockLayout {}
                    Label {
                        horizontalAlignment: HorizontalAlignment.Center
                        verticalAlignment: VerticalAlignment.Center
                        text: failure.detail
                        multiline: true
                    }
                }
            }
        }
    ]
}
