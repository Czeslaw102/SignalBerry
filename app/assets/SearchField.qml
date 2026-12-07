import bb.cascades 1.4

TextField {
    id: search
    property string query: ""
    signal accepted()
    onTextChanging: search.query = text
    onTextChanged: search.query = text
    input.onSubmitted: search.accepted()
    keyListeners: KeyListener {
        onKeyReleased: if (search.focused && !event.shiftPressed && !event.ctrlPressed &&
            (event.key === 13 || event.key === 10 || event.keycap === 0xf00d)) search.accepted()
    }
    horizontalAlignment: HorizontalAlignment.Fill
    leftMargin: ui.du(1.6)
    rightMargin: ui.du(1.6)
    topMargin: ui.du(1)
    bottomMargin: ui.du(1)
    input.submitKey: SubmitKey.Search
    clearButtonVisible: true
}
