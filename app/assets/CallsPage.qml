import bb.cascades 1.4
import "Presentation.js" as Format

CallPage {
    id: page
    property variant navigator
    property variant appBridge: bridge
    property variant appearance: appSettings
    property bool active: false
    property string owner: navigator ? navigator.session.owner || "" : ""
    property real revision: navigator ? navigator.session.revision || 0 : 0
    property string requestId
    property real before: 0
    property bool more: false
    property bool refreshPending: false
    property string loadError
    property int count: 0
    signal picked(variant person)
    signal newCallRequested()

    function load(cursor) {
        if (!active || !owner) return
        if (requestId) {
            if (!cursor) refreshPending = true
            return
        }
        before = cursor
        loadError = ""
        requestId = appBridge.request("callHistory", {owner:owner, before:cursor})
    }

    function apply(data) {
        if (!before) {
            // Keep any older pages already shown, after the last row of the
            // refreshed page. Call records are immutable once written.
            var tail = data.length === 50 ? data[data.length - 1] : null
            var existing = model.size()
            if (existing === data.length && (!existing || (model.value(0).id === data[0].id &&
                    model.value(existing - 1).id === data[data.length - 1].id))) return
            var rows = data.slice()
            for (var i = 0; tail && i < existing; ++i) {
                var entry = model.value(i)
                if (entry.sent < tail.sent || (entry.sent === tail.sent && entry.id < tail.id)) rows.push(entry)
            }
            if (rows.length === data.length || !tail) more = !!tail
            model.clear()
            if (rows.length) model.append(rows)
        } else {
            if (data.length) model.append(data)
            more = data.length === 50
        }
    }

    function result(id, op, data, error) {
        if (id !== requestId) return
        if (error) loadError = error
        else apply(data || [])
        count = model.size()
        requestId = ""
        if (refreshPending) {
            refreshPending = false
            load(0)
        }
    }

    function loadOlder() {
        if (more && !requestId && count) load(model.value(count - 1).id)
    }

    onActiveChanged: if (active) load(0)
    onRevisionChanged: load(0)
    onOwnerChanged: {
        requestId = ""
        refreshPending = more = false
        count = 0
        if (model && model.size()) model.clear()
        if (model) load(0)
    }
    onCreationCompleted: {
        appBridge.result.connect(page.result)
        load(0)
    }

    titleBar: TitleBar {
        title: qsTr("Połączenia")
        scrollBehavior: TitleBarScrollBehavior.Sticky
    }
    actions: [
        ActionItem {
            title: qsTr("Nowe połączenie")
            imageSource: "file:///usr/share/icons/ic_phone.png"
            ActionBar.placement: ActionBarPlacement.Signature
            enabled: page.navigator && page.navigator.online && page.navigator.session.callTest
            shortcuts: SystemShortcut { type: SystemShortcuts.CreateNew }
            onTriggered: page.newCallRequested()
        },
        ActionItem {
            title: qsTr("Starsze połączenia")
            enabled: page.more && !page.requestId
            onTriggered: page.loadOlder()
        }
    ]

    Container {
        horizontalAlignment: HorizontalAlignment.Fill
        verticalAlignment: VerticalAlignment.Fill
        background: Color.create(page.appearance.colors.page)
        layout: DockLayout {}

        ListView {
            id: calls
            property variant historyPage: page
            horizontalAlignment: HorizontalAlignment.Fill
            verticalAlignment: VerticalAlignment.Fill
            dataModel: ArrayDataModel { id: model }
            attachedObjects: ListScrollStateHandler { onAtEndChanged: if (atEnd) page.loadOlder() }
            onTriggered: {
                var call = model.data(indexPath)
                if (call) page.picked(page.navigator.personForCall(call))
            }
            listItemComponents: ListItemComponent {
                type: ""
                Container {
                    id: row
                    property variant call: ListItemData || ({})
                    property variant historyPage: row.ListItem.view ? row.ListItem.view.historyPage : null
                    property variant nav: historyPage ? historyPage.navigator : null
                    property variant person: nav && call.peer ? nav.personForCall(call) : ({})
                    property variant settings: historyPage ? historyPage.appearance : null
                    property variant colors: settings ? settings.colors : null
                    horizontalAlignment: HorizontalAlignment.Fill
                    background: row.ListItem.active && colors ? Color.create(colors.selected) : Color.Transparent

                    Container {
                        horizontalAlignment: HorizontalAlignment.Fill
                        leftPadding: ui.du(1.8)
                        rightPadding: ui.du(1.8)
                        topPadding: ui.du(0.9)
                        bottomPadding: ui.du(0.9)
                        layout: StackLayout { orientation: LayoutOrientation.LeftToRight }
                        Avatar {
                            size: ui.du(7)
                            verticalAlignment: VerticalAlignment.Center
                            appBridge: row.historyPage ? row.historyPage.appBridge : null
                            name: row.person.name || ""
                            peer: row.call.peer || ""
                            path: row.nav ? row.nav.avatarPath(row.person) : ""
                        }
                        Container {
                            verticalAlignment: VerticalAlignment.Center
                            leftMargin: ui.du(1.5)
                            layoutProperties: StackLayoutProperties { spaceQuota: 1 }
                            Label {
                                text: row.person.name || ""
                                textFormat: TextFormat.Plain
                                textStyle.fontWeight: FontWeight.W600
                                textStyle.fontSize: FontSize.PercentageValue
                                textStyle.fontSizeValue: row.settings ? row.settings.textScale : 100
                                textStyle.color: Color.create(row.colors ? row.colors.text : "#F4F7FD")
                                bottomMargin: 0
                            }
                            Label {
                                text: Format.callLabel(row.call) + (row.call.outcome === "completed"
                                    ? " · " + Format.callDuration(row.call.seconds) : "")
                                textStyle.fontSize: FontSize.PercentageValue
                                textStyle.fontSizeValue: row.settings ? 0.82 * row.settings.textScale : 82
                                textStyle.color: Color.create(row.call.outcome === "missed"
                                    ? (row.settings && row.settings.theme === 1 ? "#A32735" : "#FF858C")
                                    : (row.colors ? row.colors.muted : "#AEBBCF"))
                                topMargin: 0
                            }
                        }
                        Label {
                            verticalAlignment: VerticalAlignment.Top
                            text: row.call.sent ? Format.conversationTime(row.call.sent, new Date(),
                                row.settings && row.settings.twelveHourClock) : ""
                            textStyle.fontSize: FontSize.PercentageValue
                            textStyle.fontSizeValue: row.settings ? 0.75 * row.settings.textScale : 75
                            textStyle.color: Color.create(row.colors ? row.colors.muted : "#AEBBCF")
                        }
                    }
                    Container {
                        horizontalAlignment: HorizontalAlignment.Fill
                        preferredHeight: ui.px(1)
                        background: Color.create(row.colors ? row.colors.border : "#35475E")
                    }
                }
            }
        }
        Label {
            visible: !page.count && (!page.requestId || !!page.loadError)
            horizontalAlignment: HorizontalAlignment.Center
            verticalAlignment: VerticalAlignment.Center
            text: page.loadError || qsTr("Brak połączeń")
            textStyle.color: Color.create(page.appearance.colors.muted)
        }
    }
}
