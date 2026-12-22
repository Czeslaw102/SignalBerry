import bb.cascades 1.4
import "Presentation.js" as Format

ListView {
    id: list
    property variant people: []
    property variant navigator
    property variant appBridge: bridge
    property variant appearance: appSettings
    property bool canFetch: !!navigator && navigator.online && navigator.foreground
    property string query
    property string draftOwner
    property variant draftPreviews: ({})
    property bool historyOnly: true
    property bool showHistory: true
    property bool showReadReceipts: !!navigator && !!navigator.session.readReceipts
    property int count: 0
    property int modelRevision: 0
    property bool updatingRows: false
    property variant today: new Date()
    signal picked(variant person)

    function personAt(indexPath) {
        if (!indexPath || indexPath.length !== 1) return null
        var index = indexPath[0]
        return index >= 0 && index < model.size() ? model.value(index) : null
    }

    function acceptSearch() {
        var person = query.trim() ? personAt([0]) : null
        if (person) picked(person)
    }

    function samePerson(old, current) {
        return old.name === current.name && old.phone === current.phone && old.last === current.last &&
            old.avatar === current.avatar && old.preview === current.preview &&
            old.lastFiles === current.lastFiles && old.lastDelivery === current.lastDelivery && old.lastOwn === current.lastOwn &&
            old.group === current.group && old.groupState === current.groupState && old.groupAdmin === current.groupAdmin &&
            old.selected === current.selected && old.pendingText === current.pendingText &&
            (old.lastCall ? Format.callLabel(old.lastCall) : "") === (current.lastCall ? Format.callLabel(current.lastCall) : "")
    }

    function fill() {
        if (!list.dataModel) return
        var result = []
        var previews = {}
        for (var i = 0; i < people.length; i++) {
            var person = people[i]
            if (!Format.contactMatches(person, query, historyOnly)) continue
            var draft = draftPreview(person.peer)
            if (historyOnly && !person.last && !draft) continue
            if (draft) previews[person.peer] = draft
            result.push(person)
        }
        draftPreviews = previews
        updatingRows = true
        if (Format.updateRows(model, result, "peer", samePerson)) modelRevision += 1
        updatingRows = false
        count = result.length
        today = new Date()
        visibleAvatars()
    }

    function draftPreview(peer) {
        return draftOwner ? Format.excerpt(appBridge.draftText(draftOwner, peer)) : ""
    }

    function updateDraft(owner, peer) {
        if (!draftOwner || owner !== draftOwner) return
        var previous = draftPreviews[peer] || ""
        var current = draftPreview(peer)
        if (previous === current) return
        if (historyOnly && (!!previous !== !!current) &&
                people.some(function(person) { return person.peer === peer && !person.last })) {
            fill()
        } else {
            draftPreviews = Format.withEntry(draftPreviews, peer, current)
        }
    }

    function visiblePeople(limit) {
        if (updatingRows || !list.visible || !visibleRows || !model) return []
        var first = visibleRows.firstVisibleItem
        var start = first.length ? first[0] : 0
        var people = []
        for (var i = start; i < Math.min(model.size(), start + limit); ++i)
            people.push(model.value(i))
        return people
    }

    function visibleAvatars() {
        if (updatingRows || !canFetch || !list.visible || navigator.inHub) return
        navigator.queueAvatars(visiblePeople(9))
    }

    attachedObjects: ListScrollStateHandler {
        id: visibleRows
        onFirstVisibleItemChanged: {
            if (list.updatingRows) return
            list.visibleAvatars()
        }
    }
    onCanFetchChanged: visibleAvatars()
    onPeopleChanged: fill()
    onDraftOwnerChanged: fill()
    onQueryChanged: fill()
    onCreationCompleted: fill()
    dataModel: ArrayDataModel { id: model }

    listItemComponents: ListItemComponent {
        type: ""
        Container {
            id: row
            property variant appearance: row.ListItem.view ? row.ListItem.view.appearance : null
            property variant colors: appearance ? appearance.colors : null
            property bool compact: !!appearance && appearance.compact
            property int scale: appearance ? appearance.textScale : 100
            // Refresh recycled delegates from the same model used for selection.
            property variant person: row.ListItem.view && row.ListItem.view.modelRevision > 0
                ? (row.ListItem.view.personAt(row.ListItem.indexPath) || ({})) : ({})
            property string draft: displayedDraft()
            function displayedDraft() {
                var chatList = row.ListItem.view
                if (!chatList) return ""
                var preview = chatList.draftPreviews[person.peer] || ""
                if (preview && person.pendingText && chatList.appBridge.draftText(chatList.draftOwner, person.peer) === person.pendingText)
                    return ""
                return preview
            }
            property bool showHistory: row.ListItem.view ? row.ListItem.view.showHistory : true
            horizontalAlignment: HorizontalAlignment.Fill
            background: row.ListItem.active ? Color.create(row.colors ? row.colors.selected : "#253C5A") : Color.Transparent
            Container {
                horizontalAlignment: HorizontalAlignment.Fill
                minHeight: ui.du(row.compact ? 8.4 : 10.5)
                leftPadding: ui.du(1.8)
                rightPadding: ui.du(1.8)
                topPadding: ui.du(row.compact ? 0.6 : 1)
                bottomPadding: ui.du(row.compact ? 0.6 : 1)
                layout: StackLayout { orientation: LayoutOrientation.LeftToRight }
                Avatar {
                    size: ui.du(row.compact ? 5.8 : 7)
                    verticalAlignment: VerticalAlignment.Center
                    appBridge: row.ListItem.view ? row.ListItem.view.appBridge : null
                    name: row.person.name || ""
                    peer: row.person.peer || ""
                    path: row.ListItem.view && row.ListItem.view.navigator
                        ? row.ListItem.view.navigator.avatarPath(row.person) : ""
                }
                Container {
                    leftMargin: ui.du(1.5)
                    verticalAlignment: VerticalAlignment.Center
                    layoutProperties: StackLayoutProperties { spaceQuota: 1 }
                    Label {
                        text: (row.person.selected ? "✓  " : "") + (row.person.name || "")
                        textFormat: TextFormat.Plain
                        topMargin: 0
                        bottomMargin: 0
                        textStyle.fontWeight: FontWeight.W600
                        textStyle.fontSize: FontSize.PercentageValue
                        textStyle.fontSizeValue: row.scale
                        textStyle.color: Color.create(row.colors ? row.colors.text : "#EEF3FB")
                    }
                    Container {
                        visible: !!preview.text
                        horizontalAlignment: HorizontalAlignment.Fill
                        topMargin: ui.du(0.3)
                        bottomMargin: 0
                        layout: StackLayout { orientation: LayoutOrientation.LeftToRight }
                        DeliveryTicks {
                            colors: row.colors
                            stage: row.showHistory && !row.draft ? row.person.lastDelivery || 0 : 0
                            showReadReceipts: !!row.ListItem.view && row.ListItem.view.showReadReceipts
                            rightMargin: ui.du(0.6)
                        }
                        Label {
                            id: preview
                            text: row.draft ? qsTr("Szkic: %1").arg(row.draft)
                                : row.showHistory && row.person.groupState === "invited" ? qsTr("Zaproszenie do grupy")
                                    : row.showHistory && row.person.last ? Format.conversationPreview(row.person) : row.person.phone || ""
                            textFormat: TextFormat.Plain
                            topMargin: 0
                            bottomMargin: 0
                            layoutProperties: StackLayoutProperties { spaceQuota: 1 }
                            textStyle.base: row.ListItem.view && row.ListItem.view.navigator
                                ? row.ListItem.view.navigator.emojiTextStyle : SystemDefaults.TextStyles.SmallText
                            textStyle.fontSize: FontSize.PercentageValue
                            textStyle.fontSizeValue: 0.82 * row.scale
                            textStyle.color: Color.create(row.colors ? (row.draft ? row.colors.link : row.colors.muted) : "#AEBBCF")
                        }
                    }
                }
                Label {
                    visible: row.showHistory && !!row.person.last
                    verticalAlignment: VerticalAlignment.Top
                    leftMargin: ui.du(0.7)
                    topMargin: ui.du(0.7)
                    text: row.person.last ? Format.conversationTime(row.person.last,
                        row.ListItem.view ? row.ListItem.view.today : new Date(),
                        row.appearance && row.appearance.twelveHourClock) : ""
                    textStyle.fontSize: FontSize.PercentageValue
                    textStyle.fontSizeValue: 0.75 * row.scale
                    textStyle.color: Color.create(row.colors ? row.colors.muted : "#AEBBCF")
                }
            }
            Container {
                leftMargin: ui.du(row.compact ? 9.1 : 10.3)
                horizontalAlignment: HorizontalAlignment.Fill
                preferredHeight: ui.px(1)
                background: Color.create(row.colors ? row.colors.border : "#2A3648")
            }
        }
    }
    onTriggered: {
        var person = list.personAt(indexPath)
        if (person) list.picked(person)
    }
}
