import bb.cascades 1.4

Dialog {
    id: dialog
    property string fileRequest
    property bool serviceBusy: false
    property bool busy: !!fileRequest || serviceBusy
    property variant progress: ({})
    property string stage: progress.stage || (fileRequest ? "preparing" : "waiting")
    property bool online: false
    property bool measured: progress.total > 0 && (stage === "importing" || stage === "verifying" || stage === "downloading")

    function update(status) {
        progress = status.fileImport || status.historyProgress || ({})
        online = status.state === "online"
        serviceBusy = !!status.fileImport || status.historyTransfer === "waiting" || status.historyTransfer === "importing"
    }

    onBusyChanged: {
        if (busy) open()
        else close()
    }
    onClosed: if (busy) open()
    onOpened: if (!busy) close()

    Container {
        horizontalAlignment: HorizontalAlignment.Fill
        verticalAlignment: VerticalAlignment.Fill
        layout: DockLayout {}
        background: ui.palette.background

        Container {
            horizontalAlignment: HorizontalAlignment.Fill
            verticalAlignment: VerticalAlignment.Center
            leftPadding: ui.du(3)
            rightPadding: ui.du(3)

            Label {
                text: qsTr("Import historii rozmów")
                multiline: true
                textStyle.fontSize: FontSize.Large
            }
            Label {
                multiline: true
                text: dialog.stage === "preparing" ? qsTr("Przygotowywanie importu…")
                    : dialog.stage === "downloading" ? qsTr("Pobieranie archiwum…")
                    : dialog.stage === "verifying" ? qsTr("Sprawdzanie archiwum…")
                    : dialog.stage === "importing" ? qsTr("Wczytywanie rozmów…")
                    : dialog.stage === "saving" ? qsTr("Zapisywanie historii…")
                    : dialog.online ? qsTr("Oczekiwanie na archiwum z telefonu głównego…")
                    : qsTr("Oczekiwanie na połączenie z Signalem…")
            }
            ProgressIndicator {
                visible: dialog.measured
                horizontalAlignment: HorizontalAlignment.Fill
                fromValue: 0
                toValue: 100
                value: dialog.measured ? Math.min(100, dialog.progress.done * 100 / dialog.progress.total) : 0
            }
            ActivityIndicator {
                visible: !dialog.measured
                running: dialog.busy && !dialog.measured
            }
            Label {
                visible: dialog.measured || (dialog.stage === "downloading" && dialog.progress.done > 0)
                multiline: true
                text: dialog.measured ? qsTr("%1% · %2 z %3 MiB")
                    .arg(Math.min(100, Math.floor(dialog.progress.done * 100 / dialog.progress.total)))
                    .arg((dialog.progress.done / 1048576).toFixed(1))
                    .arg((dialog.progress.total / 1048576).toFixed(1))
                    : qsTr("Pobrano %1 MiB").arg(((dialog.progress.done || 0) / 1048576).toFixed(1))
            }
            Label {
                visible: dialog.stage === "importing" || dialog.stage === "saving"
                multiline: true
                text: dialog.progress.rowsOnly ? qsTr("Przetworzone wpisy: %1").arg(dialog.progress.items || 0)
                    : qsTr("Przetworzone rozmowy: %1 · Wpisy: %2")
                    .arg(dialog.progress.chats || 0).arg(dialog.progress.items || 0)
            }
            Button {
                visible: !!dialog.fileRequest
                enabled: dialog.stage !== "saving"
                text: qsTr("Anuluj")
                onClicked: bridge.cancelOpenRequest(dialog.fileRequest)
            }
        }
    }
}
