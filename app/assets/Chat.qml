import bb.cascades 1.4
import bb.cascades.pickers 1.0
import bb.system 1.2
import signalberry 1.0
import "Presentation.js" as Format

Page {
    id: page
    property variant navigator
    property variant person
    property variant appBridge: bridge
    property string peer: person ? person.peer : ""
    property real editing: 0
    property bool restoringDraft: false
    property bool pickingEmoji: false
    property string changeId
    property variant deletion: ({})
    property variant quoteEntry
    property variant reactionEntry
    property variant pins: []
    property string pinsId
    property real pinJump: 0
    property real pinClock: Date.now()
    property variant activePins: pins.filter(function(pin) { return !pin.expiry || pin.expiry > page.pinClock })
    property variant videoData: ({})
    property variant videoPosters: ({})
    property string photoId
    property bool photoAutomatic
    property variant photoRequest
    property variant photoQueue: []
    property variant photoPaths: ({})
    property variant photoFailures: ({})
    property variant pendingPhoto
    property real requestedFloor: 0
    property bool loadedOlder: false
    property string owner
    property bool opened: false
    property int conversationGeneration: 0
    property string readId
    property real readThrough: 0
    property bool readOnOpen: true
    property string historyId
    property string sendId
    property string fileId
    property string staged
    property string stagedPoster
    property string posterAttemptFor
    property bool preparingPoster: false
    property string posterId
    property string posterKey
    property variant incomingPosterItem
    property string incomingPosterPath
    property string historyError
    property real selectedFile: 0
    property real requestedBefore: 0
    property real olderRetryAt: 0
    property bool more: false
    property int rowCount: 0
    property bool refreshPending: false
    property bool updatingRows: false
    property variant messages: []
    property variant outgoing: navigator ? navigator.outgoing.filter(function(item) { return item.peer === page.peer }) : []
    property bool sending: !!sendId || outgoing.some(function(item) { return item.pending })
    property bool autoPhoto: !navigator || navigator.enginePrefs.autoPhoto
    property bool photoOnMobile: !navigator || navigator.enginePrefs.photoOnMobile
    onPhotoOnMobileChanged: {
        photoFailures = ({})
        prefetchPhotos()
    }
    property int cacheRevision: navigator ? navigator.cacheRevision : 0
    onAutoPhotoChanged: {
        photoFailures = ({})
        prefetchPhotos()
    }
    onCacheRevisionChanged: {
        photoPaths = ({})
        videoData = ({})
        videoPosters = ({})
        photoFailures = ({})
    }
    property real revision: navigator ? navigator.session.revision : 0
    property bool showReadReceipts: !!navigator && !!navigator.session.readReceipts
    property bool canSend: visibleChat && navigator.online && !sending && !fileId
        && !changeId && !preparingPoster && (!!composer.text.trim() || (!editing && !!staged))
    // -2 means no pending scroll. -1 means the latest message.
    property int nextScroll: -2
    property bool preserveScrollOffset: false

    function open(nav, contact) {
        resetConversation()
        ++conversationGeneration
        person = contact
        owner = nav.session.owner
        navigator = nav
        restoreDraft()
        opened = true
        if (outgoing.length) renderTimeline(false, true)
        load(0)
    }

    function resetConversation() {
        // The navigation pane has finished popping this page before it can be reused.
        // In-flight IPC requests keep their old IDs and are ignored after reopening.
        historyId = readId = sendId = changeId = fileId = pinsId = photoId = posterId = ""
        historyError = posterKey = incomingPosterPath = ""
        editing = pinJump = selectedFile = requestedBefore = requestedFloor = 0
        readThrough = 0
        olderRetryAt = 0
        readOnOpen = true
        nextScroll = -2
        preserveScrollOffset = false
        loadedOlder = more = refreshPending = photoAutomatic = false
        quoteEntry = reactionEntry = photoRequest = pendingPhoto = incomingPosterItem = null
        pinDuration.item = null
        pinChooser.itemsToShow = []
        deletion = ({})
        pins = []
        photoQueue = []
        photoPaths = ({})
        photoFailures = ({})
        videoData = ({})
        videoPosters = ({})
        staged = ""
        stagedPoster = posterAttemptFor = ""
        preparingPoster = false
        messages = []
        if (rows.size()) rows.clear()
        rowCount = 0
    }

    function closeConversation() {
        opened = false
        if (posterCapture.control) posterCapture.control.cancel()
        pickingEmoji = false
        readDelay.stop()
        olderDelay.stop()
        move.stop()
        pinTime.stop()
        if (pick.requestGeneration) pick.close()
        if (save.requestGeneration) save.close()
        if (confirmDelete.requestGeneration) confirmDelete.cancel()
        if (pinDuration.requestGeneration) pinDuration.cancel()
        if (pinChooser.requestGeneration) pinChooser.cancel()
        bridge.flushDrafts()
    }

    function restoreDraft() {
        restoringDraft = true
        var text = bridge.draftText(owner, peer)
        var beingSent = outgoing.some(function(item) { return item.pending && item.text === text })
        composer.restoreText(beingSent ? "" : text)
        restoringDraft = false
    }

    function draftWasSent(account, conversation) {
        if (opened && !editing && owner === account && peer === conversation)
            restoreDraft()
    }

    function rememberDraft(text) {
        if (opened && !restoringDraft && !editing)
            bridge.saveDraft(owner, peer, text)
    }

    function pickEmoji(emoji) {
        if (!opened) return
        if (reactionEntry) {
            var item = reactionEntry
            pickingEmoji = false
            detail("react", item, emoji, 0, item.myReaction === emoji)
        } else if (!sending) {
            composer.insertText(emoji)
            emojis.use(emoji)
        }
    }

    onPickingEmojiChanged: {
        if (pickingEmoji) {
            bridge.tracePage("emoji-open", page, navigator ? navigator.count() : 0)
            emojis.refresh(owner)
            pickerSlot.delegateActive = true
        } else {
            if (opened) bridge.tracePage("emoji-close", page, navigator ? navigator.count() : 0)
            reactionEntry = null
        }
        if (pickerSlot.control) pickerSlot.control.modelActive = visibleChat && pickingEmoji
        if (opened && scroll.atEnd) scrollTo(-1)
    }

    function load(before) {
        if (!opened || owner !== navigator.session.owner) return
        if (historyId) {
            if (!before) refreshPending = true
            return
        }
        requestedBefore = before
        requestedFloor = !before && loadedOlder && messages.length ? messages[messages.length - 1].id : 0
        historyId = bridge.request("history", {owner:owner, peer:page.peer, before:before, floor:requestedFloor})
    }

    function loadOlder() {
        if (more && messages.length)
            load(messages[messages.length - 1].id)
    }

    function nearOlderMessages() {
        if (!visibleChat || updatingRows || !more || !messages.length || historyId ||
                nextScroll !== -2 || pinJump || Date.now() < olderRetryAt)
            return false
        var first = scroll.firstVisibleItem
        return scroll.atBeginning || (first.length > 0 && first[0] <= 6)
    }

    function scheduleOlder() {
        if (nearOlderMessages() && !olderDelay.active) olderDelay.start()
    }

    function scrollTo(index, preserveOffset) {
        nextScroll = index
        preserveScrollOffset = !!preserveOffset
        move.start()
    }

    function applyHistory(data, before) {
        var follow = !before && (scroll.atEnd || !rows.size())
        var hasMore = data.length === 50
        if (before) {
            messages = messages.concat(data)
            loadedOlder = true
            more = hasMore
        } else {
            messages = data
            if (!requestedFloor) more = hasMore
        }
        navigator.clearConfirmedSends(peer, messages)
        renderTimeline(before, follow)
        if (!before) refreshPins()
        if (pinJump) revealPin()
    }

    function renderTimeline(before, follow) {
        var first = scroll.firstVisibleItem
        var anchor = first.length ? rows.data(first) : null
        if (before && anchor && anchor.day && first[0] + 1 < rows.size())
            anchor = rows.value(first[0] + 1)
        var next = Format.timeline(Format.withOutgoing(messages, outgoing), new Date())
        var previous = rows.size()
        var prefix = 0
        while (prefix < previous && prefix < next.length && rows.value(prefix).key === next[prefix].key)
            ++prefix
        var sameOrder = prefix === previous && previous === next.length
        var added = next.length - previous
        // Every old message row keeps its index relative to the others. The former
        // first day's header can move if the new page starts on that same day.
        var prepend = before && added > 0 && previous > 1 && !!rows.value(0).day
        for (var i = 1; prepend && i < previous; ++i)
            prepend = rows.value(i).key === next[added + i].key
        updatingRows = true
        if (!sameOrder) bridge.traceModel(true, previous, next.length, prefix)
        if (prefix === previous) {
            for (var j = 0; j < previous; ++j) {
                var current = rows.value(j)
                var incoming = next[j]
                if (current.body !== incoming.body || current.name !== incoming.name ||
                        current.day !== incoming.day || current.timeAt !== incoming.timeAt ||
                        current.photo !== incoming.photo || current.video !== incoming.video ||
                        current.ratio !== incoming.ratio || current.edited !== incoming.edited ||
                        current.message !== incoming.message || current.file !== incoming.file ||
                        current.pending !== incoming.pending || current.queuedFile !== incoming.queuedFile ||
                        current.original !== incoming.original || current.delivery !== incoming.delivery ||
                        current.myReaction !== incoming.myReaction || current.reactionLabel !== incoming.reactionLabel ||
                        JSON.stringify(current.quote) !== JSON.stringify(incoming.quote))
                    rows.replace(j, incoming)
            }
            if (next.length > previous) rows.append(next.slice(previous))
        } else if (prepend) {
            rows.insert(0, next.slice(0, added))
            if (rows.value(added).key !== next[added].key)
                rows.replace(added, next[added])
        } else {
            rows.clear()
            if (next.length) rows.append(next)
        }
        rowCount = next.length
        updatingRows = false
        if (!sameOrder) bridge.traceModel(false, previous, next.length, prefix)
        if (follow && next.length && !sameOrder) scrollTo(-1)
        else if (!sameOrder && anchor) {
            for (var k = 0; k < next.length; ++k) {
                if (next[k].key === anchor.key) {
                    scrollTo(k, prepend)
                    break
                }
            }
        }
        prefetchPhotos()
        scheduleRead()
        scheduleOlder()
    }

    function scheduleRead() {
        if (visibleChat && !readId && messages.length && (readOnOpen || scroll.atEnd) && nextScroll === -2)
            readDelay.start()
    }

    function markRead() {
        if (!opened || !visibleChat || readId || nextScroll !== -2 || owner !== navigator.session.owner)
            return
        if (!messages.length || (!readOnOpen && !scroll.atEnd)) return
        var through = messages[0].id
        if (readOnOpen || through !== readThrough || Format.newestPageHasUnread(messages)) {
            readOnOpen = false
            readThrough = through
            readId = bridge.request("read", {owner:owner, peer:peer, visible:true, through:through})
        }
    }

    function runPosterCapture() {
        if (!visibleChat || (!preparingPoster && !incomingPosterItem)) return
        if (!posterCapture.control) {
            posterCapture.delegateActive = true
            return
        }
        posterCapture.control.start(preparingPoster ? staged : incomingPosterPath)
    }

    function cancelIncomingPoster() {
        if (!incomingPosterItem) return
        if (posterCapture.control) posterCapture.control.cancel()
        incomingPosterItem = null
        incomingPosterPath = ""
    }

    function prepareStagedPoster() {
        if (!visibleChat || !/[.](mp4|m4v|mov|3gp|3g2|webm|mkv|avi|mpg|mpeg|mts)$/i.test(staged) ||
                posterAttemptFor === staged) return
        cancelIncomingPoster()
        posterAttemptFor = staged
        preparingPoster = true
        runPosterCapture()
    }

    function captureIncomingPoster(item, data) {
        if (!visibleChat || !autoPhoto || preparingPoster || incomingPosterItem || posterId ||
                pendingPhoto || !data.path || (data.poster && !data.provisional)) return
        incomingPosterItem = item
        incomingPosterPath = data.path
        runPosterCapture()
    }

    function posterCaptureReady(path, jpeg) {
        if (preparingPoster && path === staged) {
            stagedPoster = jpeg
            preparingPoster = false
        } else if (incomingPosterItem && path === incomingPosterPath) {
            var item = incomingPosterItem
            incomingPosterItem = null
            incomingPosterPath = ""
            if (!jpeg || !keepVideoPoster(item, jpeg)) fetchPhoto()
        }
    }

    onStagedChanged: {
        if (preparingPoster && posterCapture.control) posterCapture.control.cancel()
        posterAttemptFor = ""
        stagedPoster = ""
        preparingPoster = false
        prepareStagedPoster()
    }

    function keepVideoPoster(item, jpeg) {
        if (!opened || posterId || !item || !item.video) return false
        posterKey = item.video
        posterId = bridge.request("videoPoster", {owner:owner, peer:peer, attachment:item.file,
            token:item.video, poster:jpeg})
        return true
    }

    function send() {
        if (!canSend) return
        var text = composer.text
        rememberDraft(text)
        pickingEmoji = false
        if (editing) {
            sendId = bridge.request("edit", {owner:owner, peer:peer, message:editing, text:text})
            return
        }
        navigator.sendMessage({owner:owner, peer:peer, message:quoteEntry ? quoteEntry.message : 0,
            text:text, path:staged, poster:stagedPoster}, quoteEntry)
        restoringDraft = true
        composer.restoreText("")
        restoringDraft = false
        staged = ""
        quoteEntry = null
        renderTimeline(false, true)
    }

    function sentMessage(item, error) {
        if (!opened) return
        if (error) {
            restoreDraft()
            staged = item.path
            quoteEntry = item.quoted
        }
        renderTimeline(false, scroll.atEnd)
        load(0)
        if (visibleChat) focusComposer()
    }

    function quote(item) {
        if (editing) finishEdit()
        pickingEmoji = false
        quoteEntry = item
        focusComposer()
    }

    function react(item) {
        reactionEntry = item
        pickingEmoji = true
    }

    function detail(op, item, text, duration, remove) {
        if (!opened || !online || changeId || !item || !item.message) return
        changeId = bridge.request(op, {owner:owner, peer:peer, message:item.message,
            text:text || "", value:duration || 0, remove:!!remove})
    }

    function pinFor(messageID) {
        for (var i = 0; i < activePins.length; ++i) {
            if (activePins[i].id === messageID) return activePins[i]
        }
        return null
    }

    function choosePin(item) {
        if (pinFor(item.message)) {
            detail("unpin", item)
            return
        }
        if (pinDuration.requestGeneration) return
        pinDuration.item = item
        pinDuration.requestGeneration = conversationGeneration
        pinDuration.clearList()
        pinDuration.appendItem(qsTr("24 godziny"))
        pinDuration.appendItem(qsTr("7 dni"))
        pinDuration.appendItem(qsTr("30 dni"))
        pinDuration.appendItem(qsTr("Bezterminowo"))
        pinDuration.show()
    }

    function refreshPins() {
        pinClock = Date.now()
        if (!pinsId && opened) pinsId = bridge.request("pins", {owner:owner, peer:peer})
    }

    function showPins() {
        if (pinChooser.requestGeneration) return
        pinChooser.requestGeneration = conversationGeneration
        pinChooser.itemsToShow = activePins
        pinChooser.clearList()
        for (var i = 0; i < activePins.length; ++i)
            pinChooser.appendItem(Format.excerpt(activePins[i].text || qsTr("Załącznik")))
        pinChooser.show()
    }

    function revealPin() {
        for (var i = 0; i < rows.size(); ++i) {
            if (rows.value(i).message === pinJump) {
                pinJump = 0
                scrollTo(i)
                return
            }
        }
        if (more && messages.length) loadOlder()
        else {
            pinJump = 0
            navigator.showNotice(qsTr("Przypięta wiadomość jest niedostępna."))
        }
    }

    function focusComposer() { composer.focusEditor() }

    function canAmend(item, edit) {
        return item.message && item.own && navigator && navigator.online && !sending && !changeId &&
            (Date.now() - item.sent < 86400000 || (edit && peer === owner))
    }

    function editMessage(item) {
        if (!canAmend(item, true) || fileId) return
        quoteEntry = null
        editing = item.message
        composer.restoreText(item.original)
        focusComposer()
    }

    function finishEdit() {
        editing = 0
        restoreDraft()
    }

    function askDelete(item, remote) {
        if (confirmDelete.requestGeneration) return
        confirmDelete.requestGeneration = conversationGeneration
        deletion = {message:item.message, remote:remote}
        confirmDelete.body = remote ? qsTr("Usunąć wiadomość u wszystkich w tej rozmowie?")
            : qsTr("Usunąć wiadomość z historii na tym BlackBerry?")
        confirmDelete.show()
    }

    function saveFile(item) {
        if (!opened || !item.file || fileId || sending || save.requestGeneration) return
        selectedFile = item.file
        save.defaultSaveFileNames = [item.name]
        save.requestGeneration = conversationGeneration
        save.open()
    }

    function gotPhoto(item, path) {
        if (!navigator || owner !== navigator.session.owner || navigator.top !== page || !path) return
        navigator.showPhoto(path, item, page)
    }

    function mediaKey(item) { return item ? item.video || item.photo || "" : "" }

    function openFile(item) {
        cancelIncomingPoster()
        if (item.video) {
            var data = videoData[item.video]
            var poster = videoPosters[item.video]
            if (data && bridge.hasFile(data.path) && ((poster && bridge.hasFile(poster)) ||
                    photoFailures[item.video] > Date.now())) {
                navigator.showVideo(data, item, page)
                return
            }
            pendingPhoto = item
            fetchPhoto()
            return
        }
        if (!item.photo) {
            saveFile(item)
            return
        }
        if (photoPaths[item.photo] && bridge.hasFile(photoPaths[item.photo])) {
            gotPhoto(item, photoPaths[item.photo])
            return
        }
        pendingPhoto = item
        fetchPhoto()
    }

    function needsPreview(item) {
        var key = mediaKey(item)
        if (!key || photoFailures[key] > Date.now()) return false
        var preview = item.video ? videoPosters[key] : photoPaths[key]
        return !preview || !bridge.hasFile(preview)
    }

    function prefetchPhotos() {
        if (!opened || updatingRows || !scroll || !rows) return
        var first = scroll.firstVisibleItem
        var start = first.length ? first[0] : Math.max(0, rows.size() - 9)
        var queue = []
        for (var i = start; i < Math.min(rows.size(), start + 12); ++i) {
            var item = rows.value(i)
            if (needsPreview(item)) queue.push(item)
        }
        photoQueue = queue
        fetchPhoto()
    }

    function fetchPhoto() {
        if (!opened || photoId || !navigator || !navigator.foreground || navigator.top !== page ||
                owner !== navigator.session.owner)
            return
        var item = pendingPhoto
        if (!item) {
            if (incomingPosterItem || posterId) return
            var queue = photoQueue
            while (queue.length && !needsPreview(queue[0])) queue.shift()
            if (queue.length) item = queue.shift()
        }
        if (!item) return
        photoRequest = item
        photoAutomatic = !pendingPhoto
        photoId = bridge.request(item.video ? "video" : "photo", {owner:owner, peer:peer, attachment:item.file, token:mediaKey(item),
            automatic:photoAutomatic})
    }

    function handleResult(id, data, error) {
        if (!opened) return
        if (id === historyId) {
            historyId = ""
            historyError = error || ""
            if (!error) {
                olderRetryAt = 0
                applyHistory(data || [], requestedBefore)
            } else {
                if (requestedBefore) olderRetryAt = Date.now() + 3000
                pinJump = 0
            }
            if (refreshPending) {
                refreshPending = false
                load(0)
            }
        } else if (id === pinsId) {
            pinsId = ""
            if (!error) pins = data || []
        } else if (id === readId) {
            readId = ""
            if (error) {
                readThrough = 0
                readOnOpen = true
            } else if (data) load(0)
        } else if (id === sendId) {
            sendId = ""
            if (error) {
                navigator.showNotice(error)
            } else {
                finishEdit()
                load(0)
            }
            if (visibleChat) focusComposer()
        } else if (id === changeId) {
            changeId = ""
            if (error) navigator.showNotice(error)
            else {
                if (editing === deletion.message) finishEdit()
                load(0)
            }
        } else if (id === photoId) {
            var item = photoRequest
            photoId = ""
            photoRequest = null
            var key = mediaKey(item)
            var path = item.video ? (data ? data.path || "" : "") : data || ""
            if (item.video && data && data.poster)
                videoPosters = Format.withEntry(videoPosters, key, data.poster)
            if (path && !error) {
                if (item.video) videoData = Format.withEntry(videoData, key, data)
                else photoPaths = Format.withEntry(photoPaths, key, path)
            }
            if (error || (item.video ? !data || !data.poster : !path))
                photoFailures = Format.withEntry(photoFailures, key, Date.now() + 30000)

            if (pendingPhoto && pendingPhoto.file === item.file && (!photoAutomatic || path)) {
                pendingPhoto = null
                if (visibleChat) {
                    if (path && !error) {
                        if (item.video) navigator.showVideo(data, item, page)
                        else gotPhoto(item, path)
                    } else navigator.showNotice(error || qsTr("Nie udało się otworzyć załącznika."))
                }
            } else if (item.video && path && !error) {
                captureIncomingPoster(item, data)
            }
            fetchPhoto()
        } else if (id === posterId) {
            posterId = ""
            if (data && !error) {
                videoPosters = Format.withEntry(videoPosters, posterKey, data)
                var video = videoData[posterKey]
                if (video)
                    videoData = Format.withEntry(videoData, posterKey, {path:video.path, poster:data})
            }
            fetchPhoto()
        } else if (id === fileId) {
            fileId = ""
            navigator.showNotice(error || qsTr("Zapisano plik."))
        }
    }

    onRevisionChanged: if (opened) load(0)
    property bool visibleChat: opened && !!navigator && navigator.top === page && navigator.foreground
    onVisibleChatChanged: {
        if (pickerSlot.control) pickerSlot.control.modelActive = visibleChat && pickingEmoji
        if (visibleChat) {
            prepareStagedPoster()
            pinTime.start()
            prefetchPhotos()
            refreshPins()
            scheduleRead()
            scheduleOlder()
        } else if (opened) {
            olderDelay.stop()
            cancelIncomingPoster()
            if (preparingPoster && posterCapture.control) {
                posterCapture.control.cancel()
                preparingPoster = false
                posterAttemptFor = ""
            }
            pinTime.stop()
            bridge.flushDrafts()
        }
    }
    property bool online: !!navigator && navigator.online
    onOnlineChanged: if (online) {
        photoFailures = ({})
        prefetchPhotos()
    }
    keyListeners: KeyListener {
        onKeyPressed: {
            if (sending || composer.editorFocused) return
            var c = event.unicode
            if (!event.ctrlPressed && event.keycap < 0xe000 && c && c >= " " && c !== "\u007f")
                composer.appendText(c)
        }
    }
    actionBarVisibility: ChromeVisibility.Hidden

    titleBar: ChatTitleBar {
        person: page.person
        appBridge: page.appBridge
        avatarPath: page.navigator ? page.navigator.avatarPath(page.person) : ""
        status: page.navigator && !page.navigator.online ? qsTr("Łączenie z Signalem…")
            : ""
        onBack: if (page.navigator.top === page) page.navigator.pop()
        onProfileRequested: if (page.navigator && page.navigator.top === page) page.navigator.openProfile(page.person)
    }

    Container {
        horizontalAlignment: HorizontalAlignment.Fill
        verticalAlignment: VerticalAlignment.Fill
        background: Color.create(appSettings.colors.page)

        Button {
            visible: page.activePins.length > 0
            horizontalAlignment: HorizontalAlignment.Fill
            imageSource: "asset:///images/pin_action.png"
            text: page.activePins.length === 1 ? Format.excerpt(page.activePins[0].text || qsTr("Załącznik"))
                : qsTr("Przypięte wiadomości (%1)").arg(page.activePins.length)
            onClicked: {
                if (page.activePins.length === 1) {
                    page.pinJump = page.activePins[0].id
                    page.revealPin()
                } else page.showPins()
            }
        }

        Container {
            horizontalAlignment: HorizontalAlignment.Fill
            layoutProperties: StackLayoutProperties { spaceQuota: 1 }
            layout: DockLayout {}
            ListView {
                id: timeline
                property variant photos: page.photoPaths
                property variant videoPosters: page.videoPosters
                property variant chatPage: page
                property variant appBridge: page.appBridge
                property variant appearance: appSettings
                property real bubbleWidth: Math.min(ui.du(72), frame.layoutFrame.width * 0.81 || ui.du(56))
                horizontalAlignment: HorizontalAlignment.Fill
                verticalAlignment: VerticalAlignment.Fill
                dataModel: ArrayDataModel { id: rows }
                stickToEdgePolicy: ListViewStickToEdgePolicy.End

                attachedObjects: [
                    ListScrollStateHandler {
                        id: scroll
                        onFirstVisibleItemChanged: {
                            page.prefetchPhotos()
                            page.scheduleOlder()
                        }
                        onAtBeginningChanged: if (atBeginning) page.scheduleOlder()
                        onScrollingChanged: if (!scrolling) page.scheduleOlder()
                        onAtEndChanged: if (atEnd) page.scheduleRead()
                    },
                    LayoutUpdateHandler { id: frame }
                ]

                listItemComponents: ListItemComponent {
                    type: ""
                    MessageRow {
                        id: item
                        entry: ListItemData || ({})
                        active: item.ListItem.active
                        chat: item.ListItem.view ? item.ListItem.view.chatPage : null
                        appBridge: item.ListItem.view ? item.ListItem.view.appBridge : null
                        appearance: item.ListItem.view ? item.ListItem.view.appearance : null
                        emojiStyle: chat && chat.navigator ? chat.navigator.emojiTextStyle : null
                        photoPath: item.ListItem.view && entry.photo ? item.ListItem.view.photos[entry.photo] || "" : ""
                        videoPoster: item.ListItem.view && entry.video ? item.ListItem.view.videoPosters[entry.video] || "" : ""
                        bubbleWidth: item.ListItem.view ? item.ListItem.view.bubbleWidth : ui.du(56)
                    }
                }
                onTriggered: {
                    var item = rows.data(indexPath)
                    if (item && item.file) page.openFile(item)
                }
            }
            ActivityIndicator {
                running: !!page.historyId && page.requestedBefore > 0
                visible: running
                horizontalAlignment: HorizontalAlignment.Center
                verticalAlignment: VerticalAlignment.Top
                topMargin: ui.du(0.7)
                preferredWidth: ui.du(5)
                preferredHeight: ui.du(5)
                accessibility.name: qsTr("Wczytuję starsze wiadomości")
            }
            IconAction {
                visible: page.rowCount > 0 && !scroll.atEnd
                horizontalAlignment: HorizontalAlignment.Right
                verticalAlignment: VerticalAlignment.Bottom
                rightMargin: ui.du(1.5)
                bottomMargin: ui.du(1.1)
                emphasized: true
                size: ui.du(7)
                title: qsTr("Najnowsze wiadomości")
                icon: "asset:///images/bottom.png"
                onTriggered: page.scrollTo(-1)
            }
            Busy {
                running: !!page.historyId && !page.rowCount
                text: qsTr("Wczytuję rozmowę…")
            }
            Label {
                visible: !page.historyId && !page.rowCount && !page.historyError
                horizontalAlignment: HorizontalAlignment.Center
                verticalAlignment: VerticalAlignment.Center
                text: qsTr("Brak wiadomości")
                textStyle.fontSize: FontSize.PercentageValue
                textStyle.fontSizeValue: appSettings.textScale
                textStyle.color: Color.create(appSettings.colors.muted)
            }
        }
        Label {
            visible: !!text
            horizontalAlignment: HorizontalAlignment.Fill
            leftMargin: ui.du(1.2)
            rightMargin: ui.du(1.2)
            topMargin: 0
            bottomMargin: ui.du(0.35)
            multiline: true
            textFormat: TextFormat.Plain
            text: page.historyError || (page.fileId ? qsTr("Zapisywanie załącznika…")
                : page.preparingPoster ? qsTr("Przygotowuję miniaturę filmu…")
                : page.sendId ? qsTr("Zapisywanie edycji…") : page.pendingPhoto ? (page.pendingPhoto.video ? qsTr("Wczytuję film…") : qsTr("Otwieram zdjęcie…")) : "")
            textStyle.fontSize: FontSize.PercentageValue
            textStyle.fontSizeValue: 0.8 * appSettings.textScale
            textStyle.textAlign: TextAlign.Center
            textStyle.color: Color.create(appSettings.colors.muted)
        }
        Container {
            visible: !!page.reactionEntry && page.pickingEmoji
            horizontalAlignment: HorizontalAlignment.Fill
            leftPadding: ui.du(1.4)
            background: Color.create(appSettings.colors.panel)
            layout: StackLayout { orientation: LayoutOrientation.LeftToRight }
            Label {
                verticalAlignment: VerticalAlignment.Center
                layoutProperties: StackLayoutProperties { spaceQuota: 1 }
                text: qsTr("Wybierz reakcję")
                textStyle.fontSize: FontSize.PercentageValue
                textStyle.fontSizeValue: appSettings.textScale
            }
            Button {
                visible: !!page.reactionEntry && !!page.reactionEntry.myReaction
                text: qsTr("Usuń")
                onClicked: page.pickEmoji(page.reactionEntry.myReaction)
            }
            Button {
                text: "×"
                accessibility.name: qsTr("Zamknij wybór reakcji")
                onClicked: page.pickingEmoji = false
            }
        }

        ControlDelegate {
            id: posterCapture
            source: "VideoPosterCapture.qml"
            delegateActive: false
            visible: false
            onControlChanged: if (control) {
                control.completed.connect(page.posterCaptureReady)
                page.runPosterCapture()
            }
        }

        ControlDelegate {
            id: pickerSlot
            source: "EmojiPicker.qml"
            horizontalAlignment: HorizontalAlignment.Fill
            visible: page.pickingEmoji
            delegateActive: false
            onControlChanged: if (control) {
                control.modelActive = page.visibleChat && page.pickingEmoji
                control.picked.connect(page.pickEmoji)
            }
        }
        Container {
            visible: !!page.quoteEntry
            horizontalAlignment: HorizontalAlignment.Fill
            leftPadding: ui.du(1.4)
            background: Color.create(appSettings.colors.selected)
            layout: StackLayout { orientation: LayoutOrientation.LeftToRight }
            Container {
                verticalAlignment: VerticalAlignment.Center
                layoutProperties: StackLayoutProperties { spaceQuota: 1 }
                Label {
                    text: page.quoteEntry && page.quoteEntry.own ? qsTr("Odpowiedź do siebie") : qsTr("Cytowana wiadomość")
                    textStyle.fontSize: FontSize.PercentageValue
                    textStyle.fontSizeValue: 0.8 * appSettings.textScale
                    textStyle.color: Color.create(appSettings.colors.link)
                    bottomMargin: 0
                }
                Label {
                    textFormat: TextFormat.Plain
                    text: page.quoteEntry ? Format.excerpt(page.quoteEntry.original || page.quoteEntry.name) : ""
                    textStyle.base: composer.emojiStyle
                    textStyle.fontSize: FontSize.PercentageValue
                    textStyle.fontSizeValue: 0.8 * appSettings.textScale
                    topMargin: 0
                }
            }
            Button {
                text: "×"
                accessibility.name: qsTr("Usuń cytat")
                onClicked: page.quoteEntry = null
            }
        }
        Composer {
            id: composer
            emojiStyle: page.navigator ? page.navigator.emojiTextStyle : null
            picking: page.pickingEmoji
            attachment: page.staged
            sending: page.sending
            editing: !!page.editing
            canSend: page.canSend
            onToggleEmoji: page.pickingEmoji = !page.pickingEmoji
            onDraftChanged: page.rememberDraft(value)
            onPickFile: {
                if (!page.opened || pick.requestGeneration) return
                page.pickingEmoji = false
                pick.requestGeneration = page.conversationGeneration
                pick.open()
            }
            onClearFile: {
                if (page.editing) page.finishEdit()
                else page.staged = ""
            }
            onSubmit: page.send()
        }
    }

    attachedObjects: [
        SystemListDialog {
            id: pinDuration
            property variant item
            property int requestGeneration: 0
            title: qsTr("Przypnij na")
            confirmButton.label: qsTr("Przypnij")
            cancelButton.label: qsTr("Anuluj")
            onFinished: {
                var current = page.opened && requestGeneration === page.conversationGeneration
                requestGeneration = 0
                if (current && value === SystemUiResult.ConfirmButtonSelection && selectedIndices.length)
                    page.detail("pin", item, "", [86400, 604800, 2592000, 0][selectedIndices[0]])
            }
        },
        SystemListDialog {
            id: pinChooser
            property variant itemsToShow: []
            property int requestGeneration: 0
            title: qsTr("Przypięte wiadomości")
            confirmButton.label: ""
            cancelButton.label: qsTr("Zamknij")
            dismissOnSelection: true
            onFinished: {
                var current = page.opened && requestGeneration === page.conversationGeneration
                requestGeneration = 0
                if (current && value === SystemUiResult.ItemSelection && selectedIndices.length) {
                    page.pinJump = itemsToShow[selectedIndices[0]].id
                    page.revealPin()
                }
            }
        },
        PollTimer { id: pinTime; interval: 5000; onTimeout: page.pinClock = Date.now() },
        PollTimer { id: readDelay; singleShot: true; interval: 250; onTimeout: page.markRead() },
        PollTimer { id: olderDelay; singleShot: true; interval: 150; onTimeout: if (page.nearOlderMessages()) page.loadOlder() },
        PollTimer {
            id: move
            singleShot: true
            interval: 0
            onTimeout: {
                if (page.nextScroll === -1)
                    timeline.scrollToPosition(ScrollPosition.End, ScrollAnimation.None)
                else if (page.nextScroll >= 0) {
                    var first = scroll.firstVisibleItem
                    if (!page.preserveScrollOffset || !first.length || first[0] !== page.nextScroll)
                        timeline.scrollToItem([page.nextScroll], ScrollAnimation.None)
                }
                page.nextScroll = -2
                page.scheduleRead()
                page.scheduleOlder()
            }
        },
        SystemDialog {
            id: confirmDelete
            property int requestGeneration: 0
            title: qsTr("Usuń wiadomość")
            confirmButton.label: qsTr("Usuń")
            cancelButton.label: qsTr("Anuluj")
            onFinished: {
                var current = page.opened && requestGeneration === page.conversationGeneration
                requestGeneration = 0
                if (current && value === SystemUiResult.ConfirmButtonSelection && !page.changeId)
                    page.changeId = bridge.request(page.deletion.remote ? "deleteAll" : "deleteLocal",
                        {owner:page.owner, peer:page.peer, message:page.deletion.message})
            }
        },
        FilePicker {
            id: pick
            property int requestGeneration: 0
            mode: FilePickerMode.Picker
            title: qsTr("Dołącz plik do 90 MiB")
            type: FileType.Picture | FileType.Video | FileType.Music | FileType.Document | FileType.Other
            onPickerClosed: requestGeneration = 0
            onError: requestGeneration = 0
            onFileSelected: if (page.opened && requestGeneration === page.conversationGeneration && selectedFiles.length)
                page.staged = selectedFiles[0]
        },
        FilePicker {
            id: save
            property int requestGeneration: 0
            mode: FilePickerMode.Saver
            title: qsTr("Zapisz załącznik")
            onPickerClosed: requestGeneration = 0
            onError: requestGeneration = 0
            onFileSelected: {
                if (page.opened && requestGeneration === page.conversationGeneration && selectedFiles.length && !page.fileId)
                    page.fileId = bridge.request("download", {owner:page.owner, peer:page.person.peer,
                        attachment:page.selectedFile, path:selectedFiles[0]})
            }
        }
    ]
}
