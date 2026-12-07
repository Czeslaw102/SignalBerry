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
    property bool historyOnly: true
    property bool showHistory: true
    property bool showReadReceipts: !!navigator && !!navigator.session.readReceipts
    property int count: 0
    property variant today: new Date()
    signal picked(variant person)

    function acceptSearch() {
        if (query.trim() && count) picked(model.value(0))
    }

    function fill() {
        if (!list.dataModel) return
        var result = []
        for (var i = 0; i < people.length; i++) {
            var person = people[i]
            if (!Format.contactMatches(person, query, historyOnly)) continue
            var draft = draftOwner ? bridge.draftText(draftOwner, person.peer).replace(/\s+/g, " ").trim() : ""
            if (historyOnly && !person.last && !draft) continue
            result.push(Format.withEntry(person, "draft", draft))
        }
        var sameOrder = model.size() === result.length
        for (var j = 0; sameOrder && j < result.length; ++j)
            sameOrder = model.value(j).peer === result[j].peer
        if (!sameOrder) {
            model.clear()
            if (result.length) model.append(result)
        } else {
            for (var k = 0; k < result.length; ++k) {
                var old = model.value(k)
                var current = result[k]
                if (old.name !== current.name || old.phone !== current.phone || old.last !== current.last ||
                        old.avatar !== current.avatar || old.draft !== current.draft || old.preview !== current.preview ||
                        old.lastFiles !== current.lastFiles || old.lastDelivery !== current.lastDelivery || old.lastOwn !== current.lastOwn)
                    model.replace(k, current)
            }
        }
        count = result.length
        today = new Date()
        visibleAvatars()
    }

    function visibleAvatars() {
        if (!canFetch || !list.visible || !visibleRows || !model) return
        var first = visibleRows.firstVisibleItem
        var start = first.length ? first[0] : 0
        var queue = []
        for (var i = start; i < Math.min(model.size(), start + 9); ++i)
            queue.push(model.value(i))
        navigator.queueAvatars(queue)
    }

    attachedObjects: ListScrollStateHandler {
        id: visibleRows
        onFirstVisibleItemChanged: list.visibleAvatars()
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
            property variant person: ListItemData || ({})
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
                        text: row.person.name || ""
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
                            stage: row.showHistory && !row.person.draft ? row.person.lastDelivery || 0 : 0
                            showReadReceipts: !!row.ListItem.view && row.ListItem.view.showReadReceipts
                            rightMargin: ui.du(0.6)
                        }
                        Label {
                            id: preview
                            text: row.person.draft ? qsTr("Szkic: %1").arg(row.person.draft)
                                : row.showHistory && row.person.last
                                    ? Format.conversationPreview(row.person) : row.person.phone || ""
                            textFormat: TextFormat.Plain
                            topMargin: 0
                            bottomMargin: 0
                            layoutProperties: StackLayoutProperties { spaceQuota: 1 }
                            textStyle.base: row.ListItem.view && row.ListItem.view.navigator
                                ? row.ListItem.view.navigator.emojiTextStyle : SystemDefaults.TextStyles.SmallText
                            textStyle.fontSize: FontSize.PercentageValue
                            textStyle.fontSizeValue: 0.82 * row.scale
                            textStyle.color: Color.create(row.colors ? (row.person.draft ? row.colors.link : row.colors.muted) : "#AEBBCF")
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
    onTriggered: list.picked(model.data(indexPath))
}
