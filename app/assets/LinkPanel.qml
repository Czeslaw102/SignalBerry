import bb.cascades 1.4

ScrollView {
    id: panel
    property string state
    property string code
    property string notice
    property bool requesting
    property alias transferHistory: transferHistoryCheck.checked
    signal linkRequested()
    signal retryRequested()

    horizontalAlignment: HorizontalAlignment.Fill
    verticalAlignment: VerticalAlignment.Fill

    Container {
        horizontalAlignment: HorizontalAlignment.Fill
        topPadding: ui.du(3)
        bottomPadding: ui.du(3)
        leftPadding: ui.du(3)
        rightPadding: ui.du(3)

        ImageView {
            visible: panel.state !== "qr"
            horizontalAlignment: HorizontalAlignment.Center
            preferredWidth: ui.du(11)
            preferredHeight: ui.du(11)
            imageSource: "asset:///images/icon-144.png"
            scalingMethod: ScalingMethod.AspectFit
            loadEffect: ImageViewLoadEffect.None
        }
        Label {
            topMargin: ui.du(1)
            bottomMargin: ui.du(1.5)
            horizontalAlignment: HorizontalAlignment.Center
            text: qsTr("Połącz z Signalem")
            textStyle.base: SystemDefaults.TextStyles.BigText
            textStyle.color: Color.create(appSettings.colors.text)
        }
        Label {
            horizontalAlignment: HorizontalAlignment.Fill
            multiline: true
            text: qsTr("Na głównym telefonie otwórz Signal, wybierz Ustawienia, a następnie Połączone urządzenia. Dodaj urządzenie i zeskanuj kod.")
            textStyle.textAlign: TextAlign.Center
            textStyle.color: Color.create(appSettings.colors.muted)
        }
        ImageView {
            visible: !!panel.code && panel.state === "qr"
            topMargin: ui.du(2)
            horizontalAlignment: HorizontalAlignment.Center
            image: qr.image(panel.code, ui.du(46))
            scalingMethod: ScalingMethod.None
            loadEffect: ImageViewLoadEffect.None
        }
        CheckBox {
            id: transferHistoryCheck
            visible: panel.state === "unlinked" && !panel.requesting
            horizontalAlignment: HorizontalAlignment.Center
            topMargin: ui.du(2)
            text: qsTr("Przenieś historię wiadomości")
        }
        Label {
            visible: transferHistoryCheck.visible && transferHistoryCheck.checked
            horizontalAlignment: HorizontalAlignment.Fill
            multiline: true
            text: qsTr("Po zeskanowaniu kodu wybierz przeniesienie historii w Signal na głównym telefonie.")
        }
        Button {
            visible: panel.state === "unlinked" && !panel.requesting
            horizontalAlignment: HorizontalAlignment.Center
            topMargin: ui.du(2)
            text: qsTr("Pokaż kod QR")
            onClicked: panel.linkRequested()
        }
        Button {
            visible: panel.state === "starting" && !!panel.notice
            horizontalAlignment: HorizontalAlignment.Center
            topMargin: ui.du(2)
            text: qsTr("Ponów połączenie z usługą")
            onClicked: panel.retryRequested()
        }
        Busy {
            running: panel.requesting || (panel.state === "starting" && !panel.notice) || panel.state === "linking"
            text: panel.state === "starting" ? qsTr("Uruchamiam SignalBerry…") : qsTr("Pobieram kod QR…")
        }
        Label {
            visible: !!panel.notice
            horizontalAlignment: HorizontalAlignment.Fill
            multiline: true
            textFormat: TextFormat.Plain
            text: panel.notice
            textStyle.textAlign: TextAlign.Center
            textStyle.color: Color.create(appSettings.colors.warning)
        }
    }
}
