import bb.cascades 1.4
import bb.system 1.2

Page {
    id: page
    property variant navigator
    property variant person
    property variant safety: ({state:"loading"})
    property string requestId
    property string notice
    property int revision: navigator ? navigator.session.revision : 0
    property bool refreshing: false

    function request(op, token) {
        if (requestId || !navigator || navigator.top !== page || !person || !navigator.session.owner)
            return
        notice = ""
        requestId = bridge.request(op, {owner:navigator.session.owner, peer:person.peer, token:token || ""})
    }

    function safetyResult(id, data, error) {
        if (requestId !== id) return
        requestId = ""
        notice = error || ""
        if (!error && data) safety = data
        else if (safety.state === "loading") safety = ({state:"error"})
        if (refreshing) {
            refreshing = false
            if (!error) request("safety")
        }
    }

    onRevisionChanged: {
        if (navigator && navigator.top === page) {
            if (requestId) refreshing = true
            else request("safety")
        }
    }

    function numberLine(line) {
        if (!safety.number) return ""
        var start = line * 20
        return safety.number.substr(start, 5) + "  " + safety.number.substr(start + 5, 5) +
            "  " + safety.number.substr(start + 10, 5) + "  " + safety.number.substr(start + 15, 5)
    }

    titleBar: TitleBar { title: qsTr("Numer bezpieczeństwa") }

    actions: ActionItem {
        title: qsTr("Kopiuj numer")
        enabled: !!page.safety.number
        onTriggered: bridge.copyText(page.numberLine(0) + "\n" + page.numberLine(1) + "\n" + page.numberLine(2))
    }

    attachedObjects: SystemDialog {
        id: confirmation
        property string operation
        property string token
        confirmButton.label: qsTr("Potwierdź")
        cancelButton.label: qsTr("Anuluj")
        onFinished: if (value === SystemUiResult.ConfirmButtonSelection)
            page.request(confirmation.operation, confirmation.token)
    }

    Container {
        horizontalAlignment: HorizontalAlignment.Fill
        verticalAlignment: VerticalAlignment.Fill
        background: Color.create(appSettings.colors.page)
        ScrollView {
            horizontalAlignment: HorizontalAlignment.Fill
            verticalAlignment: VerticalAlignment.Fill
            Container {
                horizontalAlignment: HorizontalAlignment.Fill
                topPadding: ui.du(2.5)
                bottomPadding: ui.du(3)
                leftPadding: ui.du(2.5)
                rightPadding: ui.du(2.5)
                Label {
                    horizontalAlignment: HorizontalAlignment.Center
                    multiline: true
                    text: page.person ? page.person.name : ""
                    textFormat: TextFormat.Plain
                    textStyle.textAlign: TextAlign.Center
                    textStyle.fontWeight: FontWeight.W600
                    textStyle.color: Color.create(appSettings.colors.text)
                }
                Label {
                    horizontalAlignment: HorizontalAlignment.Center
                    multiline: true
                    text: page.safety.state === "verified" ? qsTr("Zweryfikowano na tym urządzeniu")
                        : page.safety.state === "changed" ? (page.safety.number
                            ? qsTr("Klucz się zmienił. Wysyłanie jest wstrzymane. Porównaj nowy numer.")
                            : qsTr("Klucz się zmienił. Wysyłanie jest wstrzymane. Odśwież klucz z Signal."))
                        : page.safety.state === "unverified" ? qsTr("Niezweryfikowany")
                        : page.safety.state === "missing" ? qsTr("Klucz kontaktu nie jest jeszcze zapisany. Pobierz go z Signal.")
                        : page.safety.state === "unavailable" ? qsTr("Numer bezpieczeństwa nie jest jeszcze dostępny dla tego kontaktu.")
                        : ""
                    visible: !!text
                    textStyle.textAlign: TextAlign.Center
                    textStyle.color: Color.create(page.safety.state === "changed" ? appSettings.colors.warning : appSettings.colors.link)
                }
                Busy { running: !!page.requestId && !page.safety.number; text: qsTr("Wczytuję klucz…") }
                ImageView {
                    visible: !!page.safety.qr
                    horizontalAlignment: HorizontalAlignment.Center
                    image: page.safety.qr ? qr.binaryImage(page.safety.qr, ui.du(26)) : null
                    scalingMethod: ScalingMethod.None
                    loadEffect: ImageViewLoadEffect.None
                    accessibility.name: qsTr("Kod QR numeru bezpieczeństwa")
                }
                Label {
                    visible: !!page.safety.number
                    horizontalAlignment: HorizontalAlignment.Center
                    multiline: true
                    text: page.numberLine(0) + "\n" + page.numberLine(1) + "\n" + page.numberLine(2)
                    textStyle.textAlign: TextAlign.Center
                    textStyle.fontFamily: "monospace"
                    textStyle.color: Color.create(appSettings.colors.text)
                }
                Label {
                    visible: !!page.safety.number
                    horizontalAlignment: HorizontalAlignment.Fill
                    multiline: true
                    text: qsTr("Porównajcie numer osobiście lub przez osobny, zaufany kanał. Kontakt może też zeskanować ten kod QR w oficjalnym Signal.")
                    textStyle.color: Color.create(appSettings.colors.muted)
                }
                Label {
                    visible: !!page.notice
                    horizontalAlignment: HorizontalAlignment.Fill
                    multiline: true
                    text: page.notice
                    textFormat: TextFormat.Plain
                    textStyle.color: Color.create(appSettings.colors.warning)
                }
                Button {
                    visible: !!page.safety.token && page.safety.state !== "verified"
                    horizontalAlignment: HorizontalAlignment.Fill
                    enabled: !page.requestId
                    text: qsTr("Oznacz jako zweryfikowany")
                    onClicked: {
                        confirmation.operation = "safetyVerify"
                        confirmation.token = page.safety.token
                        confirmation.title = qsTr("Potwierdź numer bezpieczeństwa")
                        confirmation.body = qsTr("Czy cały numer jest zgodny z numerem wyświetlanym u kontaktu?")
                        confirmation.show()
                    }
                }
                Button {
                    visible: page.safety.state === "verified" || page.safety.state === "changed"
                    horizontalAlignment: HorizontalAlignment.Fill
                    enabled: !page.requestId
                    text: qsTr("Usuń oznaczenie weryfikacji")
                    onClicked: {
                        confirmation.operation = "safetyClear"
                        confirmation.token = ""
                        confirmation.title = qsTr("Usunąć oznaczenie weryfikacji?")
                        confirmation.body = qsTr("SignalBerry zezwoli na wysyłanie bez uprzedniego potwierdzenia klucza.")
                        confirmation.show()
                    }
                }
                Button {
                    visible: page.safety.state !== "unavailable"
                    horizontalAlignment: HorizontalAlignment.Fill
                    enabled: !!page.navigator && page.navigator.online && !page.requestId
                    text: qsTr("Odśwież klucz z Signal")
                    onClicked: page.request("safetyRefresh")
                }
            }
        }
    }
}
