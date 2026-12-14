import bb.cascades 1.4

CallPage {
    id: page
    property variant navigator
    property string requestId
    property string inviteLink
    property variant preview: null
    property bool pending: preview && preview.state === "requested"

    function request(op) {
        if (!requestId && navigator.online && link.text.trim())
            requestId = bridge.request(op, {owner:navigator.session.owner, text:link.text.trim()})
    }
    function result(id, op, data, error) {
        if (!requestId || id !== requestId) return
        requestId = ""
        if (navigator.top !== page) return
        if (error) { navigator.showNotice(error); return }
        if (op === "groupLinkPreview") preview = data
        else navigator.enterGroup(data,page)
    }
    onCreationCompleted: bridge.result.connect(page.result)

    titleBar: TitleBar { title: qsTr("Dołącz przez link") }
    ScrollView {
        Container {
            horizontalAlignment: HorizontalAlignment.Fill
            leftPadding: ui.du(2)
            rightPadding: ui.du(2)
            topPadding: ui.du(2)
            TextField {
                id: link
                hintText: qsTr("Wklej link do grupy Signal")
                text: page.inviteLink
                inputMode: TextFieldInputMode.Url
                enabled: !page.requestId
                onTextChanged: page.preview = null
                input.submitKey: SubmitKey.Go
                input.onSubmitted: page.request("groupLinkPreview")
            }
            Button {
                visible: !page.preview
                text: qsTr("Sprawdź zaproszenie")
                enabled: !page.requestId && !!link.text.trim() && page.navigator.online
                onClicked: page.request("groupLinkPreview")
            }
            Label {
                visible: !!page.preview
                text: page.preview ? page.preview.name : ""
                textFormat: TextFormat.Plain
                textStyle.base: SystemDefaults.TextStyles.BigText
            }
            Label {
                visible: !!page.preview && !!text
                text: page.preview ? page.preview.description || "" : ""
                textFormat: TextFormat.Plain
                multiline: true
            }
            Label { visible: !!page.pending; text: qsTr("Czekasz na zgodę administratora.") }
            Button {
                visible: !!page.preview && !page.pending
                text: page.preview && page.preview.linkMode === 3 ? qsTr("Poproś o dołączenie") : qsTr("Dołącz")
                enabled: !page.requestId && page.navigator.online
                onClicked: page.request("groupJoin")
            }
            ActivityIndicator { running: !!page.requestId; visible: running }
        }
    }
}
