import bb.cascades 1.4
import bb.cascades.pickers 1.0
import signalberry 1.0
import "Presentation.js" as Format

CallPage {
    id: page
    property variant navigator
    property variant person
    property variant appBridge: bridge
    property string peer: person ? person.peer : ""
    property bool canWriteInGroup: !person || !person.group || !person.groupState || person.groupState === "member"
    property real editing: 0
    property bool restoringDraft: false
    property bool pickingEmoji: false
    property string changeId
    property variant deletion: ({})
    property variant quoteEntry
    property variant reactionEntry
    property variant pins: []
    property string pinsId
    property real jumpTarget: 0
    property real highlightedMessage: 0
    property real requestedAround: 0
    property bool detachedHistory: false
    property string messageInfoId
    property string messageInfoError
    property real infoMessage: 0
    property int receiptPage: 0
    property int receiptsPerPage: 12
    property bool showCallTest: !!navigator && !navigator.inHub && !!navigator.session.callTest && !!peer && peer !== owner && peer.indexOf(":") < 0
    property string panelKind
    property variant panelInfo
    property bool groupReceiptInfo: panelKind === "info" && !!person && !!person.group && !!panelInfo && !!panelInfo.group && !!panelInfo.own
    property variant pinItem
    property bool panelConfirmed: false
    property real panelPinJump: 0
    property string videoChoicePath
    property bool videoOpeningEnter: false
    property real pinClock: Date.now()
    property variant activePins: pins.filter(function(pin) { return !pin.expiry || pin.expiry > page.pinClock })
    property variant videoData: ({})
    property variant videoPosters: ({})
    property string photoId
    property bool photoAutomatic
    property int photoConnection: 0
    property int photoRequestConnection: 0
    property variant photoRequest
    property variant photoQueue: []
    property variant photoPaths: ({})
    property variant photoFailures: ({})
    property variant unavailableMedia: ({})
    property variant pendingPhoto
    property real requestedFloor: 0
    property bool loadedOlder: false
    property string owner
    property bool opened: false
    property int conversationGeneration: 0
    property string readId
    property bool readOnOpen: true
    property string timelineEpoch: ""
    property real timelineCursor: 0
    property string historyId
    property real historyRevision: -1
    property bool historyReady: false
    property string sendId
    property string voiceDraft
    property real voiceDraftDuration: 0
    property string voiceRequest
    property string voiceLoading
    property real voiceSeek: -1
    property variant voiceDetails: ({})
    property string voicePlaying: voicePlayer.playingFile
    property real voiceDuration: voicePlayer.durationMs
    property real voicePosition: voicePlayer.shownPositionMs
    property bool voicePaused: voicePlayer.paused
    property bool voiceAvailable: visibleChat && navigator && !navigator.callState && !navigator.callRequest && !voiceRecorder.recording
    property bool canRecordVoice: voiceAvailable && online && canWriteInGroup && !sending &&
        !editing && !staged && !composer.text.trim() && !panelKind
    property string staged
    property string attachmentInfoId
    property bool stagedVideo: false
    property string cancellingVideo
    property string stagedPoster
    property string posterAttemptFor
    property bool preparingPoster: false
    property string posterId
    property string posterKey
    property variant incomingPosterItem
    property string incomingPosterPath
    property string historyError
    property real requestedBefore: 0
    property real olderRetryAt: 0
    property bool more: false
    property int rowCount: 0
    property bool refreshPending: false
    property bool updatingRows: false
    property variant messages: []
    property variant outgoing: navigator ? navigator.outgoing.filter(function(item) { return item.peer === page.peer }) : []
    property variant videoUpload: videoRequest && navigator ? navigator.videoUploads[videoRequest] : null
    property bool sending: !!sendId || outgoing.some(function(item) { return item.pending && !item.video })
    property bool attachmentBusy: !!navigator && navigator.videoSending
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
    property real revision: !navigator ? 0 : navigator.session.chatPeer === peer
        ? Number(navigator.session.chatRevision || 0) : navigator.session.revision
    property bool showReadReceipts: !!navigator && !!navigator.session.readReceipts
    property bool messageReady: visibleChat && navigator.online && canWriteInGroup && !sending
        && !changeId && !preparingPoster && !attachmentInfoId && (!staged || !attachmentBusy)
        && !voiceRecorder.recording && !voiceDraft
        && (!!composer.text.trim() || (!editing && !!staged))
    property bool canSend: messageReady && !panelKind && !videoOpeningEnter
    // -2 means no pending scroll. -1 means the latest message.
    property int nextScroll: -2

    function activeVideoUpload() {
        var uploads = navigator ? navigator.videoUploads : ({})
        for (var i = 0; i < outgoing.length; ++i) {
            if (uploads[outgoing[i].request]) return outgoing[i].request
        }
        return ""
    }
    property string videoRequest: activeVideoUpload()
    onVideoRequestChanged: if (cancellingVideo !== videoRequest) cancellingVideo = ""

    property bool hasHubOpenAction: false

    function open(nav, contact, initialHistory) {
        resetConversation()
        if (nav.inHub && !hasHubOpenAction) {
            addAction(hubOpenAction, ActionBarPlacement.InOverflow)
            hasHubOpenAction = true
        }
        ++conversationGeneration
        person = contact
        owner = nav.session.owner
        navigator = nav
        restoreDraft()
        opened = true
        if (initialHistory !== undefined) {
            applyHistory(initialHistory, 0, 0)
            if (!nav.inHub) load(0)
        } else {
            if (outgoing.length) renderTimeline()
            load(0)
        }
    }

    function resetConversation() {
        // The navigation pane has finished popping this page before it can be reused.
        // In-flight IPC requests keep their old IDs and are ignored after reopening.
        clearPickerRequest.stop()
        pick.requestGeneration = 0
        historyId = readId = sendId = changeId = pinsId = photoId = posterId =
            messageInfoId = attachmentInfoId = cancellingVideo = ""
        historyRevision = -1
        timelineEpoch = ""
        timelineCursor = 0
        historyReady = false
        historyDirty = false
        historyError = posterKey = incomingPosterPath = ""
        editing = jumpTarget = highlightedMessage = requestedAround = requestedBefore = requestedFloor = 0
        olderRetryAt = 0
        readOnOpen = true
        nextScroll = -2
        loadedOlder = more = refreshPending = photoAutomatic = detachedHistory = stagedVideo = false
        quoteEntry = reactionEntry = photoRequest = pendingPhoto = incomingPosterItem = null
        resetPanel()
        pinnedRows.removeAll()
        pins = []
        photoQueue = []
        photoPaths = ({})
        photoFailures = ({})
        videoData = ({})
        videoPosters = ({})
        voiceDetails = ({})
        staged = ""
        stagedPoster = posterAttemptFor = ""
        preparingPoster = false
        messages = []
        unavailableMedia = ({})
        if (rows.size()) rows.clear()
        rowCount = 0
    }

    function closeConversation() {
        discardVoice()
        stopVoicePlayback()
        opened = false
        chatSearch.close()
        if (posterCapture.control) posterCapture.control.cancel()
        pickingEmoji = false
        readDelay.stop()
        olderDelay.stop()
        move.stop()
        pinTime.stop()
        if (pick.requestGeneration) pick.close()
        videoOpeningEnter = panelConfirmed = false
        panelPinJump = 0
        if (panelKind) chatDialog.close()
        bridge.flushDrafts()
    }

    function addGroupMention(name) {
        if (opened && person.group && name) composer.insertText("@" + name + " ")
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
        if (opened && scroll.atBeginning) scrollTo(-1)
    }

    function load(before, around) {
        if (!opened || owner !== navigator.session.owner || (detachedHistory && !before && !around)) return
        if (historyId) {
            if (!before) refreshPending = true
            return
        }
        requestedBefore = before
        requestedAround = around || 0
        requestedFloor = !before && !around && loadedOlder && messages.length ? messages[messages.length - 1].id : 0
        historyRevision = navigator.session.revision
        historyId = bridge.request("history", {owner:owner, peer:page.peer, before:before, floor:requestedFloor, around:requestedAround,
            incremental:true, epoch:(!before && !around && historyReady) ? timelineEpoch : "", cursor:timelineCursor})
    }

    function catchUp(epoch, changedRevision) {
        if (!opened || detachedHistory) return
        if (epoch && epoch === timelineEpoch && timelineCursor >= changedRevision) return
        if (!visibleChat) {
            historyDirty = true
            return
        }
        load(0)
    }

    function loadOlder() {
        if (more && messages.length)
            load(messages[messages.length - 1].id)
    }

    function nearOlderMessages() {
        if (!visibleChat || updatingRows || !more || !messages.length || historyId ||
                nextScroll !== -2 || jumpTarget || Date.now() < olderRetryAt)
            return false
        var first = scroll.firstVisibleItem
        return scroll.atEnd || (first.length > 0 && first[0] >= rows.size() - 8)
    }

    function scheduleOlder() {
        if (nearOlderMessages() && !olderDelay.active) olderDelay.start()
    }

    function scrollTo(index) {
        nextScroll = index
        move.start()
    }

    function applyHistory(data, before, around) {
        var hasMore = data.length === 50
        if (before) {
            messages = messages.concat(data)
            loadedOlder = true
            more = hasMore
        } else if (around && data.length) {
            detachedHistory = true
            loadedOlder = false
            more = hasMore
            messages = data
        } else if (!around) {
            historyReady = true
            messages = data
            if (!requestedFloor) more = hasMore
        }
        navigator.clearConfirmedSends(peer, messages)
        renderTimeline()
        if (!before) refreshPins()
        if (jumpTarget) revealMessage(around)
    }

    function renderTimeline() {
        var next = Format.timeline(Format.withOutgoing(messages, outgoing), new Date())
        var previous = rows.size()
        var prefix = 0
        while (prefix < previous && prefix < next.length && rows.value(prefix).key === next[prefix].key)
            ++prefix
        var sameOrder = prefix === previous && previous === next.length
        var followNewest = previous > 0 && next.length > 0 && prefix === 0 &&
            visibleChat && !detachedHistory && !jumpTarget && nextScroll === -2 && scroll.atBeginning && !scroll.scrolling
        updatingRows = true
        if (!sameOrder) bridge.traceModel(true, previous, next.length, prefix)
        Format.updateRows(rows, next, "key", Format.sameTimelineRow)
        rowCount = next.length
        updatingRows = false
        if (!sameOrder) bridge.traceModel(false, previous, next.length, prefix)
        if (followNewest) scrollTo(-1)
        prefetchPhotos()
        scheduleRead()
        scheduleOlder()
    }

    function scheduleRead() {
        if (visibleChat && !detachedHistory && !updatingRows && !readId && !requestedAround &&
                messages.length && (readOnOpen || scroll.atBeginning) && nextScroll === -2)
            readDelay.start()
    }

    function markRead() {
        if (!opened || !visibleChat || detachedHistory || readId || requestedAround || nextScroll !== -2 || owner !== navigator.session.owner)
            return
        if (!messages.length || (!readOnOpen && !scroll.atBeginning)) return
        var through = 0
        for (var i = 0; i < messages.length; ++i) {
            if (messages[i].id > 0) {
                through = messages[i].id
                break
            }
        }
        if (!through) return
        if (readOnOpen || Format.newestPageHasUnread(messages)) {
            readOnOpen = false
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
        if (!visibleChat || !stagedVideo || !staged ||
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
        stagedVideo = false
        attachmentInfoId = opened && staged ? bridge.request("attachmentInfo", {owner:owner, path:staged}) : ""
    }

    function keepVideoPoster(item, jpeg) {
        if (!opened || posterId || !item || !item.video) return false
        posterKey = item.video
        posterId = bridge.request("videoPoster", {owner:owner, peer:peer, attachment:item.file,
            token:item.video, poster:jpeg})
        return true
    }

    function send(openingEnter) {
        if (!canSend) return
        if (!editing && stagedVideo) {
            if (appSettings.videoCompression === "ask") {
                pickingEmoji = false
                videoChoicePath = staged
                // Open after the composer's Enter has been released.
                if (openingEnter) videoOpeningEnter = true
                else openVideoChoice()
                return
            }
            submitMessage(appSettings.videoCompression)
        } else submitMessage("")
    }

    function openVideoChoice() {
        videoOpeningEnter = false
        if (!messageReady || panelKind || editing || !stagedVideo || staged !== videoChoicePath) return
        compressionChoice.selectedIndex = 0
        videoQualityChoice.selectedIndex = appSettings.videoQuality === "high" ? 1 : 0
        videoPreference.selectedIndex = 0
        showPanel("video")
    }

    function showPanel(kind) {
        panelKind = kind
        chatDialog.open()
    }

    function resetPanel() {
        panelKind = videoChoicePath = ""
        videoOpeningEnter = panelConfirmed = false
        panelPinJump = 0
        infoMessage = receiptPage = 0
        messageInfoId = messageInfoError = ""
        panelInfo = pinItem = null
        deletion = ({})
    }

    function panelClosed() {
        var kind = panelKind
        var confirm = panelConfirmed
        var jump = panelPinJump
        var file = videoChoicePath
        var item = pinItem
        var deleted = deletion
        resetPanel()
        if (kind === "video" && !confirm && staged === file) staged = ""
        if (!visibleChat || !kind) return
        if (jump) {
            pinClock = Date.now()
            if (pinFor(jump)) jumpToMessage(jump)
            else navigator.showNotice(qsTr("Wiadomość nie jest już dostępna."))
        } else if (!confirm) {
            if (chatSearch.visible) chatSearch.open()
            else focusComposer()
        } else if (kind === "video" && !editing && stagedVideo && staged === file) {
            var mode = compressionChoice.selectedOption.value
            var quality = mode === "compress" ? videoQualityChoice.selectedOption.value : ""
            if (submitMessage(mode, quality)) {
                var remember = videoPreference.selectedOption.value === "remember"
                if (remember && quality) appSettings.videoQuality = quality
                appSettings.videoCompression = remember ? mode : "ask"
            }
        } else if (kind === "pinDuration" && item && pinDurationChoice.selectedIndex > 0) {
            detail("pin", item, "", pinDurationChoice.selectedOption.value)
        } else if (kind === "delete" && deleted.message && !changeId) {
            changeId = bridge.request(deleted.remote ? "deleteAll" : "deleteLocal",
                {owner:owner, peer:peer, message:deleted.message})
        }
    }

    function submitMessage(mode, quality) {
        if (!messageReady || panelKind) return false
        if (stagedVideo && !editing && mode !== "compress" && mode !== "original") return false
        if (!stagedVideo) mode = ""
        var text = composer.text
        rememberDraft(text)
        pickingEmoji = false
        if (editing) {
            sendId = bridge.request("edit", {owner:owner, peer:peer, message:editing, text:text})
            return true
        }
        navigator.sendMessage({owner:owner, peer:peer, message:quoteEntry ? quoteEntry.message : 0,
            text:text, path:staged, poster:stagedPoster, videoCompression:mode,
            videoQuality:mode === "compress" ? (quality || appSettings.videoQuality) : ""}, quoteEntry)
        restoringDraft = true
        composer.restoreText("")
        restoringDraft = false
        staged = ""
        quoteEntry = null
        if (detachedHistory) showLatest()
        renderTimeline()
        if (!scroll.atBeginning) scrollTo(-1)
        return true
    }

    function sentMessage(item, error, cancelled) {
        if (!opened) return
        if (item.voice) {
            if (error && !voiceDraft && !voiceRecorder.recording) {
                voiceDraft = item.path
                voiceDraftDuration = item.voiceDuration
                if (!quoteEntry) quoteEntry = item.quoted
            } else bridge.discardVoiceRecording(item.path)
            renderTimeline()
            load(0)
            return
        }
        if (error && (!item.video || (!editing && !composer.text && !staged && !quoteEntry && !sending))) {
            restoreDraft()
            if (!cancelled) {
                staged = item.path
                quoteEntry = item.quoted
            }
        }
        renderTimeline()
        load(0)
        if (!item.video && visibleChat && !panelKind && !chatSearch.visible) focusComposer()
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
        if (!visibleChat || panelKind) return
        pinItem = item
        pinDurationChoice.selectedIndex = 0
        showPanel("pinDuration")
    }

    function refreshPins() {
        pinClock = Date.now()
        if (!pinsId && opened) pinsId = bridge.request("pins", {owner:owner, peer:peer})
    }

    function showPins() {
        if (!visibleChat || panelKind) return
        pinClock = Date.now()
        var items = activePins.slice().reverse()
        if (!items.length) {
            navigator.showNotice(qsTr("Brak przypiętych wiadomości."))
        } else if (items.length === 1) {
            jumpToMessage(items[0].id)
        } else {
            pinnedRows.removeAll()
            for (var j = 0; j < items.length; ++j) {
                var row = pinnedRowDef.createObject()
                if (row) {
                    row.messageId = items[j].id
                    pinnedRows.add(row)
                }
            }
            showPanel("pinnedList")
        }
    }

    function openPinnedMessage(id) {
        if (panelKind !== "pinnedList") return
        panelPinJump = id
        chatDialog.close()
    }

    function jumpToMessage(id) {
        jumpTarget = id
        revealMessage(0)
    }

    function revealMessage(loadedAround) {
        if (historyId) return
        for (var i = 0; i < rows.size(); ++i) {
            if (rows.value(i).message === jumpTarget) {
                highlightedMessage = jumpTarget
                jumpTarget = 0
                scrollTo(i)
                return
            }
        }
        if (loadedAround !== jumpTarget) load(0, jumpTarget)
        else {
            jumpTarget = 0
            navigator.showNotice(qsTr("Wiadomość nie jest już dostępna."))
        }
    }

    function showLatest() {
        jumpTarget = highlightedMessage = 0
        if (detachedHistory || requestedAround) {
            historyId = ""
            detachedHistory = loadedOlder = refreshPending = false
            timelineEpoch = ""
            readOnOpen = true
            load(0)
        }
        scrollTo(-1)
    }

    function showMessageInfo(item) {
        if (!visibleChat || !(item.message > 0) || panelKind) return
        infoMessage = item.message
        receiptPage = 0
        showPanel("info")
        refreshMessageInfo()
    }

    function refreshMessageInfo() {
        if (infoMessage && !messageInfoId)
            messageInfoId = bridge.request("messageInfo", {owner:owner, peer:peer, message:infoMessage})
    }

    function showMemberReceipts() {
        if (!groupReceiptInfo || !groupReceiptSection.control) return
        var memberReceipts = groupReceiptSection.control.rows
        memberReceipts.removeAll()
        var members = panelInfo && panelInfo.members ? panelInfo.members : []
        var start = receiptPage * receiptsPerPage
        for (var i = start; i < Math.min(start + receiptsPerPage, members.length); ++i) {
            var member = members[i]
            var detail = []
            if (member.read) detail.push(qsTr("Odczytano %1").arg(timestamp(member.read)))
            if (member.delivered) detail.push(qsTr("Doręczono %1").arg(timestamp(member.delivered)))
            var row = receiptRowDef.createObject()
            if (row) {
                row.title = member.name || member.peer
                row.detail = detail.length ? detail.join("\n") : qsTr("Brak potwierdzenia")
                memberReceipts.add(row)
            }
        }
    }

    function timestamp(ms) {
        if (!ms) return qsTr("Brak danych")
        return Qt.formatDate(new Date(ms), "dd.MM.yyyy") + " " + Format.clock(ms, appSettings.twelveHourClock)
    }

    function focusComposer() { composer.focusEditor() }

    function canAmend(item, edit) {
        return item.message && (item.own || (!edit && person && person.groupAdmin)) &&
            navigator && navigator.online && !sending && !changeId &&
            (Date.now() - item.sent < 86400000 || (edit && peer === owner))
    }

    function editMessage(item) {
        if (!canAmend(item, true)) return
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
        if (!visibleChat || panelKind || !item.message || changeId) return
        deletion = {message:item.message, remote:remote}
        showPanel("delete")
    }

    function saveFile(item) {
        if (mediaUnavailable(item) && navigator) {
            navigator.showNotice(qsTr("Plik załącznika nie jest dostępny w SignalBerry."))
            return
        }
        if (opened && navigator) navigator.saveAttachment(owner, peer, item, person)
    }

    function gotPhoto(item, path) {
        if (!navigator || owner !== navigator.session.owner || navigator.top !== page || !path) return
        navigator.showPhoto(path, item, page)
    }

    function mediaKey(item) { return item ? item.video || item.photo || "" : "" }
    function mediaUnavailable(item) { return !!item && (!!item.unavailable || !!unavailableMedia[item.file]) }

    function startVoice() {
        if (!canRecordVoice || voiceDraft) return
        pickingEmoji = false
        stopVoicePlayback()
        voiceRecorder.start()
    }

    function sendVoice() {
        if (voiceRecorder.recording) {
            voiceRecorder.finish()
            return
        }
        if (!voiceDraft || !voiceAvailable || !online || !canWriteInGroup || sending || panelKind) return
        navigator.sendMessage({owner:owner, peer:peer, message:quoteEntry ? quoteEntry.message : 0,
            text:"", path:voiceDraft, voice:true, voiceDuration:voiceDraftDuration}, quoteEntry)
        voiceDraft = ""
        voiceDraftDuration = 0
        quoteEntry = null
        if (detachedHistory) showLatest()
        renderTimeline()
        if (!scroll.atBeginning) scrollTo(-1)
    }

    function discardVoice() {
        voiceRecorder.discard()
        if (voiceDraft) bridge.discardVoiceRecording(voiceDraft)
        voiceDraft = ""
        voiceDraftDuration = 0
    }

    function stopVoicePlayback() {
        var request = voiceRequest
        voiceRequest = ""
        voiceLoading = ""
        if (request) bridge.cancelOpenRequest(request)
        voicePlayer.clear()
    }

    function playVoice(item, fraction) {
        if (mediaUnavailable(item) && navigator) {
            navigator.showNotice(qsTr("Plik załącznika nie jest dostępny w SignalBerry."))
            return
        }
        if (!voiceAvailable || panelKind || voiceRequest || !item.voice || !item.file) return
        var file = String(item.file)
        if (voicePlaying === file) {
            if (fraction >= 0) voicePlayer.seekFraction(fraction)
            else if (voicePaused) voicePlayer.play()
            else voicePlayer.pause()
            return
        }
        voicePlayer.clear()
        voiceLoading = file
        voiceSeek = fraction
        voiceRequest = bridge.request("voice", {owner:owner, peer:peer, attachment:item.file, token:item.voice})
    }

    function openFile(item) {
        if (mediaUnavailable(item)) {
            navigator.showNotice(qsTr("Plik załącznika nie jest dostępny w SignalBerry."))
            return
        }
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
            navigator.showNotice(qsTr("Pobieranie załącznika…"))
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
        navigator.showNotice(qsTr("Pobieranie załącznika…"))
        fetchPhoto()
    }

    function needsPreview(item) {
        var key = mediaKey(item)
        if (!key || mediaUnavailable(item) || photoFailures[key] > Date.now()) return false
        var preview = item.video ? videoPosters[key] : photoPaths[key]
        return !preview || !bridge.hasFile(preview)
    }

    function prefetchPhotos() {
        if (!opened || updatingRows || !scroll || !rows) return
        var first = scroll.firstVisibleItem
        var start = first.length ? Math.max(0, first[0] - 3) : 0
        var queue = []
        for (var i = start; i < Math.min(rows.size(), start + 12); ++i) {
            var item = rows.value(i)
            if (needsPreview(item)) queue.push(item)
        }
        photoQueue = queue
        fetchPhoto()
    }

    function fetchPhoto() {
        if (!visibleChat || photoId || owner !== navigator.session.owner)
            return
        var item = pendingPhoto
        if (!item) {
            if (!previewsOnline || incomingPosterItem || posterId) return
            var queue = photoQueue
            while (queue.length && !needsPreview(queue[0])) queue.shift()
            if (queue.length) item = queue.shift()
        }
        if (!item) return
        photoRequest = item
        photoAutomatic = !pendingPhoto
        photoRequestConnection = photoConnection
        photoId = bridge.request(item.video ? "video" : "photo", {owner:owner, peer:peer, attachment:item.file, token:mediaKey(item),
            automatic:photoAutomatic})
    }

    function handleResult(id, data, error) {
        if (!opened) return
        if (chatSearch.acceptResult(id, data, error)) return
        if (id === voiceRequest) {
            var file = voiceLoading
            voiceRequest = ""
            voiceLoading = ""
            if (!voiceAvailable) return
            if (error || !data || !data.path) navigator.showNotice(error || qsTr("Nie udało się odtworzyć nagrania."))
            else {
                voiceDetails = Format.withEntry(voiceDetails, file, {duration:data.duration, wave:data.wave})
                voicePlayer.startVoice(file, data.path, voiceSeek, Math.max(0, Number(data.duration) || 0) * 1000)
            }
        } else if (id === historyId) {
            historyId = ""
            historyError = error || ""
            var around = requestedAround
            requestedAround = 0
            if (!error) {
                olderRetryAt = 0
                var batch = data && data.epoch ? data : null
                var fresh = batch ? (batch.messages || []) : (data || [])
                if (batch && batch.delta) {
                    if (batch.ids && batch.ids.length) {
                        messages = Format.mergeHistoryChanges(messages, fresh, batch.ids, more)
                        if (!loadedOlder && messages.length > 50) {
                            more = true
                            messages = messages.slice(0, 50)
                        }
                        navigator.clearConfirmedSends(peer, messages)
                        renderTimeline()
                        refreshPins()
                    }
                } else {
                    if (batch && batch.truncated) more = true
                    applyHistory(fresh, requestedBefore, around)
                }
                if (!requestedBefore && !around && !navigator.inHub) {
                    if (messages.length) navigator.rememberPreview(peer, messages[0])
                    navigator.rememberChatStart(peer, historyRevision, messages)
                }
                if (batch && !requestedBefore && !around) {
                    timelineCursor = batch.revision
                    timelineEpoch = batch.epoch
                    if (batch.delta && !messages.length && more) {
                        timelineEpoch = ""
                        refreshPending = true
                    }
                }
            } else {
                if (requestedBefore) olderRetryAt = Date.now() + 3000
                jumpTarget = 0
            }
            if (refreshPending) {
                refreshPending = false
                if (visibleChat) load(0)
                else historyDirty = true
            }
        } else if (id === pinsId) {
            pinsId = ""
            if (!error) pins = data || []
        } else if (id === attachmentInfoId) {
            attachmentInfoId = ""
            if (error) {
                staged = ""
                navigator.showNotice(error)
            } else {
                stagedVideo = !!data
                prepareStagedPoster()
            }
        } else if (id === messageInfoId) {
            messageInfoId = ""
            if (!opened || !infoMessage || panelKind !== "info") return
            if (error || !data) {
                if (!panelInfo) messageInfoError = error || qsTr("Brak danych")
            } else if (!panelInfo || JSON.stringify(panelInfo) !== JSON.stringify(data)) {
                panelInfo = data
                messageInfoError = ""
                receiptPage = Math.min(receiptPage, Math.max(0, Math.ceil((data.members || []).length / receiptsPerPage) - 1))
                showMemberReceipts()
            }
        } else if (id === readId) {
            readId = ""
            if (error) {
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
            var unavailable = !!(data && data.unavailable)
            if (unavailable) unavailableMedia = Format.withEntry(unavailableMedia, item.file, true)
            var path = error ? "" : item.video ? (data ? data.path || "" : "") : data || ""
            if (item.video && data && data.poster)
                videoPosters = Format.withEntry(videoPosters, key, data.poster)
            if (path && !error) {
                if (item.video) videoData = Format.withEntry(videoData, key, data)
                else photoPaths = Format.withEntry(photoPaths, key, path)
            }
            if ((!photoAutomatic || (previewsOnline && photoConnection === photoRequestConnection)) &&
                    (error || (item.video ? !data || !data.poster : !path)))
                photoFailures = Format.withEntry(photoFailures, key, Date.now() + 30000)

            if (pendingPhoto && pendingPhoto.file === item.file && (!photoAutomatic || path || unavailable)) {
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
            if (photoAutomatic && previewsOnline && photoConnection !== photoRequestConnection && !path)
                prefetchPhotos()
            else fetchPhoto()
        } else if (id === posterId) {
            posterId = ""
            if (data && !error) {
                videoPosters = Format.withEntry(videoPosters, posterKey, data)
                var video = videoData[posterKey]
                if (video)
                    videoData = Format.withEntry(videoData, posterKey, {path:video.path, poster:data})
            }
            fetchPhoto()
        }
    }

    property bool historyDirty: false
    onRevisionChanged: if (opened) {
        if (!visibleChat) {
            historyDirty = true
            return
        }
        if (groupReceiptInfo) refreshMessageInfo()
        if (detachedHistory) refreshPins()
        else if (!navigator.session.timelineEpoch) load(0)
    }
    property bool visibleChat: opened && !!navigator && navigator.chatsVisible && navigator.top === page && navigator.foreground
    property bool voiceInterrupted: !visibleChat || !!(navigator && (navigator.callState || navigator.callRequest))
    onVoiceInterruptedChanged: if (voiceInterrupted) {
        voiceRecorder.discard()
        stopVoicePlayback()
    }
    onVisibleChatChanged: {
        if (pickerSlot.control) pickerSlot.control.modelActive = visibleChat && pickingEmoji
        if (visibleChat) {
            if (historyDirty) {
                historyDirty = false
                if (!detachedHistory) load(0)
                if (groupReceiptInfo) refreshMessageInfo()
            }
            prepareStagedPoster()
            pinTime.start()
            prefetchPhotos()
            refreshPins()
            scheduleRead()
            scheduleOlder()
        } else if (opened) {
            videoOpeningEnter = false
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
    property bool previewsOnline: online && !navigator.session.catchingUp
    onPreviewsOnlineChanged: {
        ++photoConnection
        if (previewsOnline) {
            photoFailures = ({})
            prefetchPhotos()
        }
    }
    keyListeners: KeyListener {
        onKeyPressed: {
            if (panelKind || sending || composer.editorFocused || chatSearch.visible) return
            var c = event.unicode
            if (!event.ctrlPressed && event.keycap < 0xe000 && c && c >= " " && c !== "\u007f")
                composer.appendText(c)
        }
        onKeyReleased: if (page.videoOpeningEnter && Format.isEnterKey(event)) page.openVideoChoice()
    }
    actionBarVisibility: ChromeVisibility.Hidden
    // The composer opens the native overflow without showing a second action bar.
    actions: [
        ActionItem {
            title: qsTr("Szukaj w rozmowie")
            imageSource: "asset:///images/search.png"
            ActionBar.placement: ActionBarPlacement.InOverflow
            enabled: page.visibleChat && !page.panelKind
            onTriggered: {
                page.pickingEmoji = false
                chatSearch.open()
            }
        },
        ActionItem {
            title: qsTr("Przypięte wiadomości")
            imageSource: "file:///usr/share/icons/bb_action_flag.png"
            ActionBar.placement: ActionBarPlacement.InOverflow
            enabled: page.visibleChat && !page.panelKind
            onTriggered: page.showPins()
        },
        ActionItem {
            title: qsTr("Nowa ankieta")
            ActionBar.placement: ActionBarPlacement.InOverflow
            enabled: page.visibleChat && page.online && page.person && page.person.group && page.canWriteInGroup
            onTriggered: page.navigator.openGroupPoll(page.peer, 0)
        }
    ]

    titleBar: ChatTitleBar {
        person: page.person
        appBridge: page.appBridge
        avatarPath: page.navigator ? page.navigator.avatarPath(page.person) : ""
        status: page.navigator && page.navigator.session.state === "serviceUnavailable" ? page.navigator.waitingForService
            : page.navigator && !page.navigator.online ? qsTr("Łączenie z Signalem…")
            : page.person && page.person.groupState === "invited" ? qsTr("Zaproszenie do grupy")
            : ""
        showCallTest: page.showCallTest
        canCallTest: page.visibleChat && page.navigator && page.navigator.online && !page.navigator.showVoiceCall && !page.panelKind
        onCallTestRequested: {
            page.pickingEmoji = false
            page.navigator.startVoiceCall(page.person)
        }
        onBack: if (page.navigator.top === page) {
            if (page.panelKind) chatDialog.close()
            else if (page.navigator.inHub) bridge.closeHubCard()
            else page.navigator.pop()
        }
        onProfileRequested: if (!page.panelKind && page.navigator && page.navigator.top === page) page.navigator.openProfile(page.person)
    }

    Container {
        horizontalAlignment: HorizontalAlignment.Fill
        verticalAlignment: VerticalAlignment.Fill
        layout: DockLayout {}

        Container {
            horizontalAlignment: HorizontalAlignment.Fill
            verticalAlignment: VerticalAlignment.Fill
            background: Color.create(appSettings.colors.page)
            enabled: !page.panelKind
            ChatSearch {
                id: chatSearch
                owner: page.owner
                peer: page.peer
                onMatchRequested: page.jumpToMessage(message)
                onClosed: {
                    page.highlightedMessage = 0
                    if (page.visibleChat) page.focusComposer()
                }
            }

            Button {
                visible: page.activePins.length > 0
                horizontalAlignment: HorizontalAlignment.Fill
                imageSource: "asset:///images/pin_action.png"
                text: page.activePins.length === 1 ? Format.excerpt(page.activePins[0].text || qsTr("Załącznik"))
                    : qsTr("Przypięte wiadomości (%1)").arg(page.activePins.length)
                onClicked: page.showPins()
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
                    property real bubbleWidth: frame.layoutFrame.width * 0.8 || ui.du(56)
                    horizontalAlignment: HorizontalAlignment.Fill
                    verticalAlignment: VerticalAlignment.Fill
                    dataModel: ArrayDataModel { id: rows }
                    // HyperBerry keeps index zero at the bottom, where new messages arrive.
                    layout: StackListLayout { orientation: LayoutOrientation.BottomToTop }
                    stickToEdgePolicy: ListViewStickToEdgePolicy.Beginning

                    attachedObjects: [
                        ListScrollStateHandler {
                            id: scroll
                            onFirstVisibleItemChanged: {
                                page.prefetchPhotos()
                                page.scheduleOlder()
                            }
                            onAtBeginningChanged: if (atBeginning) page.scheduleRead()
                            onScrollingChanged: if (!scrolling) page.scheduleOlder()
                            onAtEndChanged: if (atEnd) page.scheduleOlder()
                        },
                        LayoutUpdateHandler { id: frame }
                    ]

                    function itemType(data, indexPath) {
                        if (data && data.groupEvent) return "groupEvent"
                        return data && data.call ? "call" : "message"
                    }
                    listItemComponents: [
                        ListItemComponent {
                            type: "message"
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
                        },
                        ListItemComponent {
                            type: "call"
                            CallEventRow {
                                id: callRow
                                entry: ListItemData || ({})
                                appearance: callRow.ListItem.view ? callRow.ListItem.view.appearance : null
                            }
                        },
                        ListItemComponent {
                            type: "groupEvent"
                            GroupEventRow {
                                id: eventRow
                                entry: ListItemData || ({})
                                appearance: eventRow.ListItem.view ? eventRow.ListItem.view.appearance : null
                                owner: eventRow.ListItem.view ? eventRow.ListItem.view.chatPage.owner : ""
                            }
                        }
                    ]
                    onTriggered: {
                        var item = rows.data(indexPath)
                        if (item && item.poll) page.navigator.openGroupPoll(page.peer, item.message)
                        else if (item && item.file && (!item.voice || page.mediaUnavailable(item))) page.openFile(item)
                    }
                }
                ActivityIndicator {
                    running: !!page.historyId && page.requestedBefore !== 0
                    visible: running
                    horizontalAlignment: HorizontalAlignment.Center
                    verticalAlignment: VerticalAlignment.Top
                    topMargin: ui.du(0.7)
                    preferredWidth: ui.du(5)
                    preferredHeight: ui.du(5)
                    accessibility.name: qsTr("Wczytuję starsze wiadomości")
                }
                IconAction {
                    visible: page.rowCount > 0 && (page.detachedHistory || !scroll.atBeginning)
                    horizontalAlignment: HorizontalAlignment.Right
                    verticalAlignment: VerticalAlignment.Bottom
                    rightMargin: ui.du(1.5)
                    bottomMargin: ui.du(1.1)
                    emphasized: true
                    size: ui.du(7)
                    title: qsTr("Najnowsze wiadomości")
                    icon: "asset:///images/bottom.png"
                    onTriggered: page.showLatest()
                }
                Label {
                    visible: page.historyReady && !page.rowCount && !page.historyError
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
                text: page.historyError || (page.navigator && page.navigator.saveId ? qsTr("Zapisywanie załącznika…")
                    : page.preparingPoster ? qsTr("Przygotowuję miniaturę filmu…")
                    : page.sendId ? qsTr("Zapisywanie edycji…") : page.pendingPhoto ? (page.pendingPhoto.video ? qsTr("Wczytuję film…") : qsTr("Otwieram zdjęcie…")) : "")
                textStyle.fontSize: FontSize.PercentageValue
                textStyle.fontSizeValue: 0.8 * appSettings.textScale
                textStyle.textAlign: TextAlign.Center
                textStyle.color: Color.create(appSettings.colors.muted)
            }
            Container {
                visible: !!page.videoUpload
                horizontalAlignment: HorizontalAlignment.Fill
                leftPadding: ui.du(1.4)
                rightPadding: ui.du(1.4)
                bottomPadding: ui.du(0.35)
                Container {
                    horizontalAlignment: HorizontalAlignment.Fill
                    layout: StackLayout { orientation: LayoutOrientation.LeftToRight }
                    Label {
                        layoutProperties: StackLayoutProperties { spaceQuota: 1 }
                        verticalAlignment: VerticalAlignment.Center
                        multiline: true
                        text: !page.videoUpload ? "" : page.cancellingVideo ? qsTr("Anuluję wysyłanie filmu…")
                            : page.videoUpload.stage === "compressing" ? (page.videoUpload.total > 0
                                ? qsTr("Kompresja filmu · %1%").arg(Math.floor(100 * page.videoUpload.sent / page.videoUpload.total))
                                : qsTr("Kompresuję film…"))
                            : page.videoUpload.total > 0 ? (page.videoUpload.stage === "uploadingOriginal"
                                ? qsTr("Oryginał · %1 MB / %2 MB") : qsTr("Wysyłanie filmu · %1 MB / %2 MB"))
                                .arg((page.videoUpload.sent / 1000000).toFixed(1))
                                .arg((page.videoUpload.total / 1000000).toFixed(1))
                            : qsTr("Przygotowuję film do wysłania…")
                        textFormat: TextFormat.Plain
                        textStyle.fontSize: FontSize.PercentageValue
                        textStyle.fontSizeValue: 0.8 * appSettings.textScale
                        textStyle.color: Color.create(appSettings.colors.muted)
                    }
                    Button {
                        text: qsTr("Anuluj")
                        enabled: !!page.videoRequest && !page.cancellingVideo
                        onClicked: if (bridge.cancelVideo(page.videoRequest)) page.cancellingVideo = page.videoRequest
                    }
                }
                ProgressIndicator {
                    horizontalAlignment: HorizontalAlignment.Fill
                    topMargin: 0
                    bottomMargin: 0
                    fromValue: 0
                    toValue: 1
                    value: page.videoUpload && page.videoUpload.total > 0
                        ? page.videoUpload.sent / page.videoUpload.total : 0
                }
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
                attachmentBusy: page.attachmentBusy
                sending: page.sending
                editing: !!page.editing
                canSend: page.canSend
                canRecord: page.canRecordVoice
                recording: voiceRecorder.recording
                voiceDraft: !!page.voiceDraft
                voiceElapsed: voiceRecorder.recording ? voiceRecorder.duration : page.voiceDraftDuration
                canSendVoice: recording || (!!page.voiceDraft && page.voiceAvailable && page.online &&
                    page.canWriteInGroup && !page.sending && !page.panelKind)
                onStartVoice: page.startVoice()
                onSendVoice: page.sendVoice()
                onDiscardVoice: page.discardVoice()
                onToggleEmoji: page.pickingEmoji = !page.pickingEmoji
                onDraftChanged: page.rememberDraft(value)
                onPickFile: {
                    if (!page.opened || page.attachmentBusy || pick.requestGeneration) return
                    page.pickingEmoji = false
                    pick.requestGeneration = page.conversationGeneration
                    pick.open()
                }
                onClearFile: {
                    if (page.editing) page.finishEdit()
                    else page.staged = ""
                }
                onSubmit: page.send(openingEnter)
                onOpenMenu: if (page.visibleChat && !page.panelKind) page.openActionMenu()
            }
        }

    }

    attachedObjects: [
        ActionItem {
            id: hubOpenAction
            title: qsTr("Otwórz w SignalBerry")
            imageSource: "asset:///images/message.png"
            ActionBar.placement: ActionBarPlacement.InOverflow
            enabled: page.visibleChat && !page.panelKind
            onTriggered: bridge.openFromHub(page.owner, page.peer, "")
        },
        VoiceRecorder {
            id: voiceRecorder
            onFailed: if (page.visibleChat) page.navigator.showNotice(qsTr("Nie udało się uruchomić nagrywania."))
            onFinished: {
                page.voiceDraft = file
                page.voiceDraftDuration = milliseconds
                page.sendVoice()
            }
        },
        VoicePlayer {
            id: voicePlayer
            seekWatchdog: voiceSeekTimeout
            onFailed: if (page.visibleChat) page.navigator.showNotice(qsTr("Nie udało się odtworzyć nagrania."))
            onSeekFailed: if (page.visibleChat) page.navigator.showNotice(qsTr("Nie udało się przewinąć nagrania."))
        },
        PollTimer {
            id: voiceSeekTimeout
            interval: 1800
            singleShot: true
            onTimeout: voicePlayer.seekTimedOut()
        },
        ComponentDefinition {
            id: pinnedRowDef
            ChatPanelRow {
                id: pinnedRow
                property real messageId
                property variant pin: page.pinFor(messageId)
                visible: !!pin
                title: pin ? Format.excerpt(pin.text || qsTr("Załącznik")) : ""
                icon: "asset:///images/pin_action.png"
                onTriggered: page.openPinnedMessage(pinnedRow.messageId)
            }
        },
        AppDialog {
            id: chatDialog
            pageOpen: page.opened
            title: page.panelKind === "video" ? qsTr("Jak wysłać film?")
                : page.panelKind === "info" ? qsTr("Informacje o wiadomości")
                : page.panelKind === "pinnedList" ? qsTr("Przypięte wiadomości")
                : page.panelKind === "delete" ? qsTr("Usuń wiadomość")
                : qsTr("Przypnij na")
            message: page.panelKind === "delete"
                ? (page.deletion.remote ? qsTr("Usunąć wiadomość u wszystkich w tej rozmowie?")
                    : qsTr("Usunąć wiadomość z historii na tym BlackBerry?"))
                : page.panelKind === "info" && !page.panelInfo
                    ? page.messageInfoError || qsTr("Wczytywanie informacji…") : ""
            confirmText: page.panelKind === "video" ? qsTr("Wyślij film")
                : page.panelKind === "pinDuration" ? qsTr("Przypnij")
                : page.panelKind === "delete" ? qsTr("Usuń") : ""
            confirmOnRight: page.panelKind === "video"
            confirmEnabled: page.panelKind === "video" ? page.messageReady && page.stagedVideo && page.staged === page.videoChoicePath
                : page.panelKind === "pinDuration" ? pinDurationChoice.selectedIndex > 0 && page.online && !page.changeId
                : page.panelKind === "delete" && !page.changeId
            closeText: confirmText ? qsTr("Anuluj") : qsTr("Zamknij")
            onConfirmed: page.panelConfirmed = true
            onClosed: page.panelClosed()
            body: [
                Container {
                    visible: page.panelKind === "video"
                    horizontalAlignment: HorizontalAlignment.Fill
                    DropDown {
                        id: compressionChoice
                        horizontalAlignment: HorizontalAlignment.Fill
                        title: qsTr("Kompresja")
                        options: [
                            Option { text: qsTr("Skompresuj film"); value: "compress"; selected: true },
                            Option { text: qsTr("Wyślij bez kompresji"); value: "original" }
                        ]
                    }
                    DropDown {
                        id: videoQualityChoice
                        horizontalAlignment: HorizontalAlignment.Fill
                        visible: !!compressionChoice.selectedOption && compressionChoice.selectedOption.value === "compress"
                        title: qsTr("Jakość wysyłanych filmów")
                        options: [
                            Option { text: qsTr("Standardowa"); value: "standard"; selected: true },
                            Option { text: qsTr("Wysoka"); value: "high" }
                        ]
                    }
                    DropDown {
                        id: videoPreference
                        horizontalAlignment: HorizontalAlignment.Fill
                        title: qsTr("Kolejne filmy")
                        options: [
                            Option { text: qsTr("Pytaj za każdym razem"); value: "ask"; selected: true },
                            Option { text: qsTr("Zapamiętaj mój wybór"); value: "remember" }
                        ]
                    }
                },
                Container {
                    visible: page.panelKind === "info" && !!page.panelInfo
                    horizontalAlignment: HorizontalAlignment.Fill
                    ChatPanelRow {
                        title: qsTr("Wysłano")
                        detail: page.timestamp(page.panelInfo ? page.panelInfo.sent : 0)
                        interactive: false
                    }
                    ChatPanelRow {
                        visible: !!page.panelInfo && !page.panelInfo.own
                        title: qsTr("Odebrano")
                        detail: page.timestamp(page.panelInfo ? page.panelInfo.received : 0)
                        interactive: false
                    }
                    ChatPanelRow {
                        visible: !!page.panelInfo && page.panelInfo.own && !page.panelInfo.group && page.peer !== page.owner
                        title: qsTr("Potwierdzenie doręczenia")
                        detail: page.timestamp(page.panelInfo ? page.panelInfo.delivered : 0)
                        interactive: false
                    }
                    ChatPanelRow {
                        visible: !!page.panelInfo && page.panelInfo.own && !page.panelInfo.group && page.peer !== page.owner
                        title: qsTr("Potwierdzenie odczytu")
                        detail: page.timestamp(page.panelInfo ? page.panelInfo.read : 0)
                        interactive: false
                    }
                    ControlDelegate {
                        id: groupReceiptSection
                        visible: page.groupReceiptInfo
                        delegateActive: page.groupReceiptInfo
                        horizontalAlignment: HorizontalAlignment.Fill
                        onControlChanged: if (control) page.showMemberReceipts()
                        sourceComponent: ComponentDefinition {
                            Container {
                                property alias rows: memberReceipts
                                horizontalAlignment: HorizontalAlignment.Fill
                                ChatPanelRow {
                                    title: qsTr("Potwierdzenia członków grupy")
                                    detail: page.panelInfo && page.panelInfo.members && page.panelInfo.members.length
                                        ? "" : qsTr("Brak dostępnych potwierdzeń.")
                                    interactive: false
                                }
                                Container {
                                    id: memberReceipts
                                    horizontalAlignment: HorizontalAlignment.Fill
                                }
                                Container {
                                    visible: page.panelInfo && !!page.panelInfo.members && page.panelInfo.members.length > page.receiptsPerPage
                                    horizontalAlignment: HorizontalAlignment.Fill
                                    layout: StackLayout { orientation: LayoutOrientation.LeftToRight }
                                    Button {
                                        text: qsTr("Wstecz")
                                        enabled: page.receiptPage > 0
                                        layoutProperties: StackLayoutProperties { spaceQuota: 1 }
                                        onClicked: { page.receiptPage -= 1; page.showMemberReceipts() }
                                    }
                                    Button {
                                        text: qsTr("Dalej")
                                        enabled: page.panelInfo && !!page.panelInfo.members &&
                                            (page.receiptPage + 1) * page.receiptsPerPage < page.panelInfo.members.length
                                        layoutProperties: StackLayoutProperties { spaceQuota: 1 }
                                        onClicked: { page.receiptPage += 1; page.showMemberReceipts() }
                                    }
                                }
                            }
                        }
                    }
                },
                Container {
                    visible: page.panelKind === "pinnedList"
                    horizontalAlignment: HorizontalAlignment.Fill
                    Container {
                        id: pinnedRows
                        horizontalAlignment: HorizontalAlignment.Fill
                    }
                    ChatPanelRow {
                        visible: !page.activePins.length
                        title: qsTr("Brak przypiętych wiadomości.")
                        interactive: false
                    }
                },
                DropDown {
                    id: pinDurationChoice
                    visible: page.panelKind === "pinDuration"
                    horizontalAlignment: HorizontalAlignment.Fill
                    title: qsTr("Czas przypięcia")
                    options: [
                        Option { text: qsTr("Wybierz czas"); value: -1; selected: true },
                        Option { text: qsTr("24 godziny"); value: 86400 },
                        Option { text: qsTr("7 dni"); value: 604800 },
                        Option { text: qsTr("30 dni"); value: 2592000 },
                        Option { text: qsTr("Bezterminowo"); value: 0 }
                    ]
                }
            ]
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
                    timeline.scrollToPosition(ScrollPosition.Beginning, ScrollAnimation.None)
                else if (page.nextScroll >= 0)
                    timeline.scrollToItem([page.nextScroll], ScrollAnimation.None)
                page.nextScroll = -2
                page.scheduleRead()
                page.scheduleOlder()
            }
        },
        FilePicker {
            id: pick
            property int requestGeneration: 0
            mode: FilePickerMode.Picker
            title: qsTr("Dołącz plik")
            type: FileType.Picture | FileType.Video | FileType.Music | FileType.Document | FileType.Other
            onPickerClosed: if (requestGeneration) clearPickerRequest.start()
            onError: {
                var pending = requestGeneration
                clearPickerRequest.stop()
                requestGeneration = 0
                if (pending && page.opened && pending === page.conversationGeneration)
                    page.navigator.showNotice(qsTr("Nie udało się otworzyć okna wyboru pliku."))
            }
            onFileSelected: {
                var pending = requestGeneration
                clearPickerRequest.stop()
                requestGeneration = 0
                if (page.opened && !page.attachmentBusy && pending === page.conversationGeneration && selectedFiles.length)
                    page.staged = selectedFiles[0]
            }
        },
        PollTimer { id: clearPickerRequest; singleShot: true; interval: 250; onTimeout: pick.requestGeneration = 0 },
        ComponentDefinition { id: receiptRowDef; ChatPanelRow { interactive: false } }
    ]
}
