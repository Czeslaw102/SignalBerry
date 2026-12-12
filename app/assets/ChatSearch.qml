import bb.cascades 1.4

Container {
    id: bar
    property string owner
    property string peer
    property string searchId
    property variant matches: []
    property int current: -1
    property bool more: false
    property bool searched: false
    property string error
    signal matchRequested(real message)
    signal closed()
    visible: false
    horizontalAlignment: HorizontalAlignment.Fill
    background: Color.create(appSettings.colors.panel)

    function open() {
        visible = true
        field.requestFocus()
    }
    function reset() {
        searchId = error = ""
        matches = []
        current = -1
        searched = more = false
    }
    function close() {
        visible = false
        field.text = ""
        reset()
        closed()
    }
    function jump(position) {
        current = position
        matchRequested(matches[position])
    }
    function older() {
        if (!visible || searchId || !field.query.trim()) return
        if (current + 1 < matches.length) jump(current + 1)
        else if (!searched || more)
            searchId = bridge.request("searchMessages", {owner:owner, peer:peer, text:field.query,
                before:matches.length ? matches[matches.length - 1] : 0})
    }
    function acceptResult(id, data, failure) {
        if (id !== searchId || !searchId) return false
        searchId = ""
        error = failure || ""
        if (!failure) {
            searched = true
            matches = matches.concat(data.ids || [])
            more = data.more
            if (current + 1 < matches.length) jump(current + 1)
        }
        return true
    }

    Container {
        layout: StackLayout { orientation: LayoutOrientation.LeftToRight }
        horizontalAlignment: HorizontalAlignment.Fill
        SearchField {
            id: field
            hintText: qsTr("Szukaj w rozmowie")
            layoutProperties: StackLayoutProperties { spaceQuota: 1 }
            input.submitKeyFocusBehavior: SubmitKeyFocusBehavior.Keep
            onQueryChanged: bar.reset()
            onAccepted: bar.older()
        }
        Label {
            verticalAlignment: VerticalAlignment.Center
            text: bar.current >= 0 ? (bar.current + 1) + "/" + bar.matches.length + (bar.more ? "+" : "") : ""
        }
        IconAction {
            size: ui.du(5.5)
            title: qsTr("Starszy wynik")
            symbol: "▲"
            focusPolicy: FocusPolicy.Key
            enabled: !bar.searchId && !!field.query.trim() && (!bar.searched || bar.current + 1 < bar.matches.length || bar.more)
            onTriggered: bar.older()
        }
        IconAction {
            size: ui.du(5.5)
            title: qsTr("Nowszy wynik")
            symbol: "▼"
            focusPolicy: FocusPolicy.Key
            enabled: !bar.searchId && bar.current > 0
            onTriggered: bar.jump(bar.current - 1)
        }
        IconAction {
            size: ui.du(5.5)
            title: qsTr("Zamknij wyszukiwanie")
            symbol: "×"
            focusPolicy: FocusPolicy.Key
            onTriggered: bar.close()
        }
    }
    Label {
        visible: bar.visible && (!!bar.searchId || !!bar.error || (bar.searched && !bar.matches.length))
        horizontalAlignment: HorizontalAlignment.Center
        text: bar.searchId ? qsTr("Szukam wiadomości…") : bar.error || qsTr("Brak pasujących wiadomości.")
        multiline: true
        textStyle.color: Color.create(appSettings.colors.muted)
    }
}
