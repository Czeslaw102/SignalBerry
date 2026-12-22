import bb.cascades 1.4
import bb.cascades.pickers 1.0
import signalberry 1.0

ScrollView {
    id: backup
    property variant navigator
    property string requestId
    property bool restoreConfirmed: false
    property bool restoring: false
    property bool signalFormat: false
    property string recoveryKey
    property bool linked: !!navigator && navigator.linked
    property bool picking: false
    property string chosenPath
    property string activity
    property real completed: 0
    property real total: 0
    property string feedback

    function start(restore, official) {
        restoring = restore
        signalFormat = !!official
        feedback = ""
        recoveryKey = ""
        chosenPath = ""
        password.text = ""
        confirmation.text = ""
        if (restore) {
            picking = true
            loadPicker.open()
        } else {
            options.open()
        }
    }
    function send(path) {
        if (!linked || requestId || !path || !options.confirmEnabled) {
            password.text = ""
            confirmation.text = ""
            return
        }
        activity = qsTr("Łączenie z usługą SignalBerry…")
        total = 0
        completed = 0
        var operation = signalFormat
            ? (restoring ? "importSignalBackup" : "exportSignalBackup")
            : (restoring ? "restoreBackup" : "createBackup")
        requestId = bridge.request(operation,
            {owner:navigator.session.owner, path:path, password:password.text, full:copyType.selectedIndex === 0})
        if (restoring && requestId) navigator.beginFileImport(requestId)
        password.text = ""
        confirmation.text = ""
        chosenPath = ""
    }
    function result(id, op, data, error) {
        if (!requestId || id !== requestId) return
        requestId = ""
        activity = ""
        if (error || !data) {
            feedback = error || qsTr("Operacja została przerwana.")
            return
        }
        feedback = (restoring
            ? qsTr("Odtworzono historię. Wiadomości: %1, połączenia: %2, załączniki: %3.")
            : qsTr("Zapisano kopię. Wiadomości: %1, połączenia: %2, załączniki: %3."))
            .arg(data.messages || 0).arg(data.calls || 0).arg(data.files || 0)
        if (data.missing)
            feedback += "\n" + qsTr("Niedostępne załączniki: %1.").arg(data.missing)
        if (data.skipped)
            feedback += "\n" + qsTr("Pominięte elementy historii: %1.").arg(data.skipped)
        if (data.folder) {
            feedback += "\n" + qsTr("Przenieś cały folder SignalBackups na Androida. Podczas konfiguracji Signal wybierz kopię na urządzeniu i podaj klucz pokazany poniżej.")
            feedback += "\n" + data.folder
            recoveryKey = data.recoveryKey || ""
        }
    }
    function progress(id, update) {
        if (!requestId || id !== requestId) return
        switch (update.stage) {
        case "backupHistory": activity = qsTr("Zapisywanie historii…"); break
        case "backupEncrypt": activity = qsTr("Szyfrowanie kopii…"); break
        case "backupMedia": activity = qsTr("Zapisywanie załączników…"); break
        case "backupVerify": activity = qsTr("Sprawdzanie archiwum…"); break
        case "backupRestore": activity = qsTr("Odtwarzanie historii…"); break
        }
        completed = Number(update.sent || 0)
        total = Number(update.total || 0)
    }
    onCreationCompleted: {
        bridge.result.connect(backup.result)
        bridge.uploadProgress.connect(backup.progress)
    }
    horizontalAlignment: HorizontalAlignment.Fill

    Container {
        horizontalAlignment: HorizontalAlignment.Fill
        leftPadding: ui.du(2)
        rightPadding: ui.du(2)
        topPadding: ui.du(2)
        bottomPadding: ui.du(2)
        Label {
            visible: !backup.linked
            multiline: true
            text: qsTr("Aby utworzyć lub odtworzyć kopię, połącz SignalBerry z kontem Signal.")
        }
        Label {
            multiline: true
            text: qsTr("Kopia zawiera historię rozmów i połączeń. Zapisz plik poza telefonem i zachowaj hasło.")
        }
        Button {
            horizontalAlignment: HorizontalAlignment.Fill
            enabled: backup.linked && !backup.requestId && !backup.picking
            text: qsTr("Utwórz kopię")
            onClicked: backup.start(false)
        }
        Button {
            horizontalAlignment: HorizontalAlignment.Fill
            enabled: backup.linked && !backup.requestId && !backup.picking
            text: qsTr("Odtwórz kopię")
            onClicked: backup.start(true)
        }
        Label {
            multiline: true
            text: qsTr("Kopie z oficjalnego Signal")
            textStyle.base: SystemDefaults.TextStyles.TitleText
        }
        Button {
            horizontalAlignment: HorizontalAlignment.Fill
            enabled: backup.linked && !backup.requestId && !backup.picking
            text: qsTr("Importuj kopię Signal")
            onClicked: backup.start(true, true)
        }
        Button {
            horizontalAlignment: HorizontalAlignment.Fill
            enabled: backup.linked && !backup.requestId && !backup.picking
            text: qsTr("Eksportuj na Androida")
            onClicked: backup.start(false, true)
        }
        Label {
            visible: !!backup.requestId
            multiline: true
            text: backup.total > 0
                ? qsTr("%1 (%2 z %3)").arg(backup.activity).arg(backup.completed).arg(backup.total)
                : backup.activity
        }
        ProgressIndicator {
            visible: !!backup.requestId
            horizontalAlignment: HorizontalAlignment.Fill
            fromValue: 0
            toValue: Math.max(backup.total, 1)
            value: backup.completed
        }
        Button {
            visible: !!backup.requestId
            horizontalAlignment: HorizontalAlignment.Fill
            text: qsTr("Anuluj")
            onClicked: bridge.cancelOpenRequest(backup.requestId)
        }
        Label {
            visible: !!backup.feedback
            multiline: true
            text: backup.feedback
        }
        TextArea {
            visible: !!backup.recoveryKey
            horizontalAlignment: HorizontalAlignment.Fill
            editable: false
            text: backup.recoveryKey
        }
        Button {
            visible: !!backup.recoveryKey
            text: qsTr("Ukryj klucz")
            onClicked: backup.recoveryKey = ""
        }
    }

    attachedObjects: [
        AppDialog {
            id: options
            title: backup.signalFormat
                ? (backup.restoring ? qsTr("Importuj kopię Signal") : qsTr("Eksportuj na Androida"))
                : (backup.restoring ? qsTr("Odtwórz kopię") : qsTr("Utwórz kopię"))
            message: backup.signalFormat
                ? (backup.restoring
                    ? qsTr("Podaj 64-znakowy klucz odzyskiwania tej kopii. Aplikacja połączy historię z tym samym kontem Signal.")
                    : qsTr("Zapisz zaszyfrowaną historię rozmów, połączeń i dostępne załączniki. Do odtworzenia na Androidzie potrzebny będzie klucz odzyskiwania. Zachowaj go w bezpiecznym miejscu."))
                : (backup.restoring
                    ? qsTr("Archiwum zostanie połączone z historią tego samego konta. Podaj hasło kopii.")
                    : qsTr("Wybierz zawartość kopii i ustaw hasło. Pełna kopia może pobrać brakujące pliki z Signala."))
            confirmText: backup.restoring
                ? (backup.signalFormat ? qsTr("Importuj") : qsTr("Odtwórz"))
                : qsTr("Wybierz miejsce zapisu")
            closeText: qsTr("Anuluj")
            confirmOnRight: true
            highlightConfirm: true
            confirmEnabled: backup.signalFormat
                ? (!backup.restoring || /^[a-zA-Z0-9]{64}$/.test(password.text.replace(/\s+/g, "")))
                : (password.text.length >= 8 && (backup.restoring || password.text === confirmation.text))
            onConfirmed: {
                if (backup.restoring) {
                    backup.restoreConfirmed = true
                } else {
                    var date = new Date()
                    savePicker.defaultSaveFileNames = backup.signalFormat ? ["SignalBackups"]
                        : ["SignalBerry-" + Qt.formatDateTime(date, "yyyyMMdd-hhmmss") + ".sbbackup"]
                    backup.picking = true
                    openSaver.start()
                }
            }
            onClosed: {
                if (backup.restoreConfirmed) {
                    backup.restoreConfirmed = false
                    backup.send(backup.chosenPath)
                }
            }
            body: [
                RadioGroup {
                    id: copyType
                    visible: !backup.restoring && !backup.signalFormat
                    horizontalAlignment: HorizontalAlignment.Fill
                    Option { text: qsTr("Pełna kopia z załącznikami"); selected: true }
                    Option { text: qsTr("Tylko historia tekstowa") }
                },
                TextField {
                    id: password
                    visible: !backup.signalFormat || backup.restoring
                    inputMode: TextFieldInputMode.Password
                    maximumLength: 128
                    hintText: backup.signalFormat ? qsTr("Klucz odzyskiwania Signal")
                        : qsTr("Hasło kopii (co najmniej 8 znaków)")
                },
                TextField {
                    id: confirmation
                    visible: !backup.restoring && !backup.signalFormat
                    inputMode: TextFieldInputMode.Password
                    maximumLength: 128
                    hintText: qsTr("Powtórz hasło")
                }
            ]
        },
        PollTimer { id: openSaver; interval: 0; singleShot: true; onTimeout: savePicker.open() },
        PollTimer {
            id: clearPassword
            interval: 250
            singleShot: true
            onTimeout: {
                backup.picking = false
                password.text = ""
                confirmation.text = ""
            }
        },
        FilePicker {
            id: savePicker
            mode: FilePickerMode.Saver
            type: FileType.Other
            title: backup.signalFormat ? qsTr("Wybierz katalog na kopię Signal") : qsTr("Zapisz kopię SignalBerry")
            onFileSelected: if (selectedFiles.length) {
                clearPassword.stop()
                backup.picking = false
                backup.send(selectedFiles[0])
            }
            onPickerClosed: if (backup.picking) clearPassword.start()
            onError: {
                backup.picking = false
                password.text = ""
                confirmation.text = ""
                backup.feedback = qsTr("Nie udało się otworzyć okna wyboru pliku.")
            }
        },
        FilePicker {
            id: loadPicker
            mode: FilePickerMode.Picker
            type: FileType.Document | FileType.Other
            filter: backup.signalFormat ? [] : ["*.sbbackup"]
            title: backup.signalFormat ? qsTr("Wybierz plik main lub metadata z folderu kopii Signal.")
                : qsTr("Wybierz kopię SignalBerry")
            onFileSelected: if (selectedFiles.length && backup.linked) {
                backup.chosenPath = selectedFiles[0]
                options.open()
            }
            onPickerClosed: backup.picking = false
            onError: {
                backup.picking = false
                backup.feedback = qsTr("Nie udało się otworzyć okna wyboru pliku.")
            }
        }
    ]
}
