import bb.cascades 1.4
import bb.system 1.2
import "Presentation.js" as Format

// Shared composer, attachments and viewers for the main app and Hub card.
NavigationPane {
    id: nav
    property bool inHub: false
    property alias profileFactory: profileDef
    property variant session: ({state:"starting", owner:"", revision:0})
    property bool online: session.state === "online"
    property bool foreground: bridge.foreground
    property variant activeChat: null
    property variant enginePrefs: ({preview:true, alerts:true, autoPhoto:true, photoOnMobile:true, cacheMiB:64})
    property int cacheRevision: 0
    property variant emojiTextStyle: emojiStyle.style
    property string forwardId
    property string saveId
    property variant outgoing: []
    property variant videoUploads: ({})
    property bool videoSending: outgoing.some(function(item) { return item.pending && item.video })

    function timelineNotice(epoch, revision, peer) {
        if (activeChat && (!peer || activeChat.peer === peer))
            activeChat.catchUp(epoch, revision)
        nav.poll()
    }

    function pushPage(page, kind) {
        page.objectName = kind
        if (!inHub) page.callBannerController = nav
        bridge.tracePage("push", page, count())
        push(page)
    }

    function openForward(chatPage, item) {
        var page = forwardContactsDef.createObject()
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
            voice: !!request.voice, voiceDuration: request.voiceDuration || 0,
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
            if (activeChat && activeChat.opened && activeChat.peer === item.peer)
                activeChat.sentMessage(item, error, !!(error && data && data.cancelled))
            else if (item.voice) bridge.discardVoiceRecording(item.path)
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

    function saveAttachment(owner, peer, item, person) {
        if (!item || !item.file || owner !== session.owner) return
        if (saveId) {
            showNotice(qsTr("Zapisywanie załącznika…"))
            return
        }
        var args = {owner:owner, peer:peer, attachment:item.file}
        if (item.voice && item.sent > 0) {
            var title = person && (person.name || person.phone) || "SignalBerry"
            var stamp = Qt.formatDateTime(new Date(item.sent), "yyyy-MM-dd_HH-mm-ss")
            if (stamp) args.exportName = Format.voiceExportName(title, stamp)
        }
        saveId = bridge.request("download", args)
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
        nav.loadContacts()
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

    function deliverCommonGroups(id, data, error) {
        for (var i = count() - 1; i >= 0; --i) {
            var page = at(i)
            if (page && page.objectName === "profile" && page.groupsRequest === id) {
                page.groupsResult(id, "groupsInCommon", data, error)
                return
            }
        }
    }

    property string waitingForService: qsTr("Oczekiwanie na usługę SignalBerry…")

    function serviceTimedOut() {
        if (session.owner && session.state !== "serviceUnavailable")
            session = Format.withEntry(session, "state", "serviceUnavailable")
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
        profile.loadGroups()
        if (!inHub) nav.queueAvatars([person])
    }

    function openSafety(person) {
        var page = safetyDef.createObject()
        if (!page) return
        page.navigator = nav
        page.person = person
        pushPage(page, "safety")
        page.request("safety")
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

    function resultSave(id, data, error) {
        if (id === saveId) {
            saveId = ""
            if (error) showNotice(error)
            else if (data && data.folder === "photos") showNotice(qsTr("Zapisano w albumie SignalBerry: %1").arg(data.name))
            else if (data && data.folder === "downloads") showNotice(qsTr("Zapisano w Pobranych: %1").arg(data.name))
            else showNotice(qsTr("Zapisano plik."))
            return true
        }
        return false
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
        ComponentDefinition { id: videoDef; source: "VideoViewer.qml" },
        ComponentDefinition { id: photoDef; source: "PhotoViewer.qml" },
        ComponentDefinition { id: groupPollDef; source: "GroupPoll.qml" },
        ComponentDefinition { id: forwardContactsDef; source: "Contacts.qml" },
        ComponentDefinition { id: profileDef; source: "ContactProfile.qml" },
        ComponentDefinition { id: groupProfileDef; source: "GroupProfile.qml" },
        ComponentDefinition { id: groupPickerDef; source: "GroupPicker.qml" },
        ComponentDefinition { id: safetyDef; source: "SafetyNumber.qml" },
        SystemToast { id: toast }
    ]
}
