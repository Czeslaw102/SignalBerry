.pragma library

function isEnterKey(event) {
    return event.key === 13 || event.key === 10 || event.keycap === 0xf00d || event.keycap === 0xf08d
}

function initials(name) {
    var parts = String(name || "").trim().split(/\s+/)
    if (parts[0].charAt(0) === "+" || !parts[0]) return "#"
    var first = firstLetter(parts[0])
    return first + (parts.length > 1 ? firstLetter(parts[parts.length - 1]) : "")
}

function firstLetter(word) {
    var length = word.charCodeAt(0) >= 0xd800 && word.charCodeAt(0) <= 0xdbff ? 2 : 1
    return word.substr(0, length).toUpperCase()
}

function tileColor(peer) {
    var hash = 0
    peer = String(peer || "")
    for (var i = 0; i < peer.length; i++) hash = (hash * 31 + peer.charCodeAt(i)) >>> 0
    return ["#315a8b", "#53713a", "#8f4e47", "#77558a", "#2b7375", "#8a603b"][hash % 6]
}

function contactMatches(person, query, prefixOnly) {
    var q = query.trim().toLowerCase()
    var nameIndex = (person.name || "").toLowerCase().indexOf(q)
    return !q || (prefixOnly ? nameIndex === 0 : nameIndex !== -1) || (person.phone || "").indexOf(q) !== -1
}

// Apply local evidence only to the inbox. Address book entries keep their server metadata.
function inboxPeople(people, recent, outgoing) {
    var previews = {}
    var changed = false
    for (var peer in recent) {
        previews[peer] = recent[peer].message
        changed = true
    }
    for (var i = 0; i < outgoing.length; ++i) {
        var item = outgoing[i]
        if (!item.pending) continue
        var prior = previews[item.peer]
        if (!prior || item.sent >= (prior.displayAt || prior.sent)) previews[item.peer] = item
        changed = true
    }
    if (!changed) return people
    var result = people.slice()
    for (var j = 0; j < result.length; ++j) {
        var person = result[j]
        var message = previews[person.peer]
        if (!message) continue
        var at = message.displayAt || message.sent
        if (at < (person.last || 0)) continue
        var row = withEntry(person, "last", at)
        row.preview = message.text || ""
        row.lastOwn = !!message.own
        row.lastFiles = !!message.path || !!(message.files && message.files.length)
        row.lastCall = message.call || null
        row.pendingText = message.pending ? message.text || "" : ""
        row.lastDelivery = row.lastOwn ? (message.delivery || (message.pending ? 0 : 1)) : 0
        if (row.lastOwn && person.lastOwn && at === person.last)
            row.lastDelivery = Math.max(row.lastDelivery, person.lastDelivery || 0)
        result[j] = row
    }
    return result.sort(function(a, b) {
        return (b.last || 0) - (a.last || 0) || (a.name < b.name ? -1 : a.name > b.name ? 1 :
            a.peer < b.peer ? -1 : a.peer > b.peer ? 1 : 0)
    })
}

function conversationPreview(person) {
    if (person.lastCall) return callLabel(person.lastCall)
    var preview = (person.preview || "").replace(/\s+/g, " ").trim()
    if (!preview) preview = person.lastFiles ? qsTranslate("Presentation", "Załącznik") : qsTranslate("Presentation", "Rozmowa")
    return person.lastOwn && !person.lastDelivery ? qsTranslate("Presentation", "Ty: %1").arg(preview) : preview
}

function callLabel(call) {
    switch (call.outcome) {
    case "missed": return qsTranslate("Presentation", "Nieodebrane połączenie")
    case "declined": return qsTranslate("Presentation", "Odrzucone połączenie")
    case "canceled": return qsTranslate("Presentation", "Anulowane połączenie")
    case "unanswered": return qsTranslate("Presentation", "Połączenie bez odpowiedzi")
    case "busy": return qsTranslate("Presentation", "Linia zajęta")
    case "failed": return qsTranslate("Presentation", "Nieudane połączenie")
    case "answeredElsewhere": return qsTranslate("Presentation", "Odebrano na innym urządzeniu")
    default: return call.inbound ? qsTranslate("Presentation", "Połączenie przychodzące")
        : qsTranslate("Presentation", "Połączenie wychodzące")
    }
}

function callDuration(seconds) {
    var minutes = Math.floor(seconds / 60)
    var remaining = seconds % 60
    return minutes + ":" + (remaining < 10 ? "0" : "") + remaining
}

function audioClock(milliseconds) {
    return callDuration(Math.floor(Math.max(0, milliseconds) / 1000))
}

function clock(ms, twelveHour) {
    return Qt.formatTime(new Date(ms), twelveHour ? "h:mm AP" : "HH:mm")
}

function sameDay(a, b) {
    return a.getDate() === b.getDate() && a.getMonth() === b.getMonth() && a.getFullYear() === b.getFullYear()
}

function dayLabel(ms, now) {
    var date = new Date(ms)
    if (sameDay(date, now)) return qsTranslate("Presentation", "Dzisiaj")
    var yesterday = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1)
    if (sameDay(date, yesterday)) return qsTranslate("Presentation", "Wczoraj")
    return Qt.formatDate(date, date.getFullYear() === now.getFullYear() ? "d MMMM" : "d MMM yyyy")
}

function conversationTime(ms, now, twelveHour) {
    if (sameDay(new Date(ms), now)) return clock(ms, twelveHour)
    return dayLabel(ms, now)
}

function deliveryLabel(stage) {
    if (stage === 3) return qsTranslate("Presentation", "Odczytano")
    if (stage === 2) return qsTranslate("Presentation", "Doręczono")
    if (stage === 1) return qsTranslate("Presentation", "Wysłano")
    return ""
}

function newestPageHasUnread(messages) {
    for (var i = 0; i < Math.min(messages.length, 50); ++i) {
        if (messages[i].unreadAt) return true
    }
    return false
}

function hasOutgoing(messages, sent) {
    return messages.some(function(message) { return message.id > 0 && message.own && message.sent === sent })
}

function withOutgoing(messages, outgoing) {
    if (!outgoing.length) return messages
    var merged = messages.slice()
    for (var i = 0; i < outgoing.length; ++i) {
        var item = outgoing[i]
        if (hasOutgoing(merged, item.sent)) continue
        var index = 0
        while (index < merged.length && (merged[index].displayAt || merged[index].sent) > item.sent) ++index
        merged.splice(index, 0, item)
    }
    return merged
}

function timeline(messages, now) {
    var rows = []
    var lastDay
    var header
    var dateGroups = {}
    // The view lays out from bottom to top, including each message's pieces.
    for (var i = 0; i < messages.length; ++i) {
        var message = messages[i]
        var shownAt = message.displayAt || message.sent
        var date = new Date(shownAt)
        var messageKey = message.own ? "outgoing:" + message.sent : message.id
        if (!lastDay || !sameDay(lastDay, date)) {
            if (header) rows.push(header)
            var dateKey = "day:" + date.getFullYear() + "/" + date.getMonth() + "/" + date.getDate()
            var group = dateGroups[dateKey] || 0
            dateGroups[dateKey] = group + 1
            header = {key:dateKey + ":" + group, day:dayLabel(shownAt, now)}
            lastDay = date
        }
        if (message.call) {
            rows.push({key:"call:" + message.id, call:message.call, timeAt:shownAt})
            continue
        }
        if (message.groupEvents) {
            for (var eventIndex = message.groupEvents.length - 1; eventIndex >= 0; --eventIndex)
                rows.push({key:"group:" + message.id + ":" + eventIndex, groupEvent:message.groupEvents[eventIndex], timeAt:shownAt})
            continue
        }
        var files = message.files || []
        var pieces = []
        if (message.text) pieces.push({ key:"text:" + messageKey, body:message.text })
        if (message.queued && message.path)
            pieces.push({ key:"file:" + messageKey + ":0", queuedFile:true, voice:message.voice ? "pending" : "",
                audio: message.voice ? {duration:(message.voiceDuration || 0) / 1000} : null,
                name:message.voice ? qsTranslate("Presentation", "Wiadomość głosowa") : message.path.split("/").pop() })
        for (var j = 0; j < files.length; ++j) {
            var fileKey = message.own ? messageKey + ":" + j : files[j].id
            pieces.push({ key:"file:" + fileKey, file:files[j].id,
                name:files[j].voice ? qsTranslate("Presentation", "Wiadomość głosowa") : files[j].name,
                photo:files[j].photo || "", video:files[j].video || "", ratio:files[j].ratio || 0,
                voice:files[j].voice || "", audio:files[j].audio || null, unavailable:!!files[j].unavailable })
        }
        for (var k = pieces.length - 1; k >= 0; --k) {
            pieces[k].own = message.own
            pieces[k].author = k === 0 ? message.author || "" : ""
            pieces[k].poll = !!message.poll
            pieces[k].quote = k === 0 && message.quote ? message.quote : null
            pieces[k].reactions = k === pieces.length - 1 ? message.reactions || [] : []
            pieces[k].myReaction = ""
            var reactions = message.reactions || []
            for (var n = 0; n < reactions.length; ++n) {
                if (reactions[n].own) pieces[k].myReaction = reactions[n].emoji
            }
            pieces[k].reactionLabel = reactionLabel(pieces[k].reactions)
            pieces[k].message = message.id
            pieces[k].sent = message.sent
            pieces[k].original = message.text || ""
            pieces[k].edited = !!message.edited && k === pieces.length - 1
            pieces[k].pending = !!message.pending && k === pieces.length - 1
            pieces[k].delivery = k === pieces.length - 1 ? message.delivery || (message.queued && !message.pending ? 1 : 0) : 0
            pieces[k].timeAt = k === pieces.length - 1 ? shownAt : 0
            rows.push(pieces[k])
        }
    }
    if (header) rows.push(header)
    return rows
}

function sameTimelineRow(current, incoming) {
    if (current.groupEvent || incoming.groupEvent) {
        if (!current.groupEvent || !incoming.groupEvent || current.timeAt !== incoming.timeAt) return false
        var a = current.groupEvent
        var b = incoming.groupEvent
        return a.kind === b.kind && a.actor === b.actor && a.target === b.target &&
            a.actorName === b.actorName && a.targetName === b.targetName && a.text === b.text
    }
    if (current.call || incoming.call) {
        return current.call && incoming.call && current.timeAt === incoming.timeAt &&
            current.call.outcome === incoming.call.outcome && current.call.seconds === incoming.call.seconds &&
            current.call.inbound === incoming.call.inbound
    }
    var oldQuote = current.quote
    var newQuote = incoming.quote
    var oldAudio = current.audio
    var newAudio = incoming.audio
    return current.body === incoming.body && current.name === incoming.name && current.author === incoming.author && current.poll === incoming.poll &&
        current.day === incoming.day && current.timeAt === incoming.timeAt &&
        current.photo === incoming.photo && current.video === incoming.video && current.voice === incoming.voice &&
        ((!oldAudio && !newAudio) || (oldAudio && newAudio && oldAudio.wave === newAudio.wave && oldAudio.duration === newAudio.duration)) &&
        current.ratio === incoming.ratio && current.edited === incoming.edited &&
        current.message === incoming.message && current.file === incoming.file && current.unavailable === incoming.unavailable &&
        current.own === incoming.own && current.sent === incoming.sent &&
        current.pending === incoming.pending && current.queuedFile === incoming.queuedFile &&
        current.original === incoming.original && current.delivery === incoming.delivery &&
        current.myReaction === incoming.myReaction && current.reactionLabel === incoming.reactionLabel &&
        ((!oldQuote && !newQuote) || (oldQuote && newQuote &&
         oldQuote.own === newQuote.own && oldQuote.text === newQuote.text))
}

// Adapted from HyperBerry's keyed message model. Keep rows attached to their
// identity when the order changes.
function updateRows(model, next, keyField, sameRow) {
    var wanted = {}
    for (var i = 0; i < next.length; ++i) wanted[next[i][keyField]] = true

    var changed = false
    var kept = []
    var previous = {}
    for (var old = model.size() - 1; old >= 0; --old) {
        var row = model.value(old)
        var key = row[keyField]
        if (wanted[key]) {
            kept.push(key)
            previous[key] = row
        } else {
            model.removeAt(old)
            changed = true
        }
    }
    kept.reverse()

    var cursor = 0
    for (var index = 0; index < next.length;) {
        var incoming = next[index]
        var incomingKey = incoming[keyField]
        if (!previous[incomingKey]) {
            var end = index + 1
            while (end < next.length && !previous[next[end][keyField]]) ++end
            var added = next.slice(index, end)
            if (index === model.size()) model.append(added)
            else model.insert(index, added)
            changed = true
            index = end
            continue
        }
        if (kept[cursor] !== incomingKey) {
            var from = kept.indexOf(incomingKey, cursor + 1)
            model.move(index + from - cursor, index)
            kept.splice(cursor, 0, kept.splice(from, 1)[0])
            changed = true
        }
        if (!sameRow(previous[incomingKey], incoming)) {
            model.replace(index, incoming)
            changed = true
        }
        ++cursor
        ++index
    }
    return changed
}

function excerpt(text) {
    var line = (text || "").replace(/\s+/g, " ").trim()
    return line.length > 120 ? line.slice(0, 120) + "…" : line
}

function reactionLabel(reactions) {
    if (reactions.length === 2 && reactions[0].emoji === reactions[1].emoji)
        return reactions[0].emoji + " 2"
    var labels = []
    for (var i = 0; i < reactions.length; ++i) labels.push(reactions[i].emoji)
    return labels.join("   ")
}

function voiceExportName(title, stamp) {
    var shortTitle = String(title).trim().slice(0, 48).replace(/[\uD800-\uDBFF]$/, "").trim()
    return (shortTitle || "SignalBerry") + " - " + stamp
}

function withEntry(entries, key, value) {
    var next = {}
    for (var name in entries) next[name] = entries[name]
    next[key] = value
    return next
}

// Preserve the oldest loaded boundary when an edit or a delayed receipt concerns
// an older page. Remember removed IDs even when SQLite returns no live row.
function mergeHistoryChanges(current, fresh, ids, more) {
    var changed = {}
    for (var i = 0; i < ids.length; ++i) changed[ids[i]] = true
    var oldest = more && current.length ? current[current.length - 1] : null
    function newestFirst(a, b) {
        return Number(b.displayAt || b.sent) - Number(a.displayAt || a.sent) || Number(b.id) - Number(a.id)
    }
    // Both the stored page and SQLite reply are already in timeline order.
    var next = [], j = 0
    for (i = 0; i < current.length; ++i) {
        if (changed[current[i].id]) continue
        while (j < fresh.length && newestFirst(fresh[j], current[i]) <= 0)
            next.push(fresh[j++])
        next.push(current[i])
    }
    while (j < fresh.length && (!oldest || newestFirst(fresh[j], oldest) <= 0))
        next.push(fresh[j++])
    return next
}

function mergeContactChanges(current, fresh, peers) {
    var changed = {}
    for (var i = 0; i < peers.length; ++i) changed[peers[i]] = true
    var next = current.filter(function(person) { return !changed[person.peer] }).concat(fresh)
    return next.sort(function(a, b) {
        if (a.last !== b.last) return b.last - a.last
        if (a.name !== b.name) return a.name < b.name ? -1 : 1
        return a.peer < b.peer ? -1 : a.peer > b.peer ? 1 : 0
    })
}
