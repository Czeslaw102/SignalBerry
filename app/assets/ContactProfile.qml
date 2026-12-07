// Profile layout adapted from HyperBerry by Andrea Faggin (GPL-3.0).
import bb.cascades 1.4
import bb.system 1.2

Page {
    id: profile
    property variant navigator
    property variant person
    property bool own: false
    property string avatarPath: navigator && person ? navigator.avatarPath(person) : ""

    function openAvatar() {
        if (navigator && navigator.top === profile && picture.portrait)
            navigator.showPhoto(avatarPath)
    }

    titleBar: TitleBar { title: profile.own ? qsTr("Mój profil") : qsTr("Profil kontaktu") }

    attachedObjects: SystemDialog {
        id: unlinkDialog
        title: qsTr("Odłączyć urządzenie?")
        body: qsTr("SignalBerry przestanie odbierać wiadomości. Ponowne połączenie będzie wymagało zeskanowania kodu QR.")
        confirmButton.label: qsTr("Odłącz")
        cancelButton.label: qsTr("Anuluj")
        onFinished: if (value === SystemUiResult.ConfirmButtonSelection && profile.navigator)
            profile.navigator.unlinkDevice()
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
                topPadding: ui.du(4)
                bottomPadding: ui.du(4)
                leftPadding: ui.du(3)
                rightPadding: ui.du(3)
                Avatar {
                    id: picture
                    horizontalAlignment: HorizontalAlignment.Center
                    size: ui.du(24)
                    portraitLimit: 480
                    appBridge: bridge
                    name: profile.person ? profile.person.name : ""
                    peer: profile.person ? profile.person.peer : ""
                    path: profile.avatarPath
                    accessibility.name: qsTr("Zdjęcie profilowe")
                    focusPolicy: FocusPolicy.KeyAndTouch
                    gestureHandlers: TapHandler { onTapped: profile.openAvatar() }
                    keyListeners: KeyListener {
                        onKeyReleased: {
                            if (event.key === 13 || event.key === 10 || event.keycap === 0xf00d)
                                profile.openAvatar()
                        }
                    }
                }
                Label {
                    horizontalAlignment: HorizontalAlignment.Center
                    topMargin: ui.du(2)
                    multiline: true
                    textFormat: TextFormat.Plain
                    text: profile.person ? profile.person.name : ""
                    textStyle.textAlign: TextAlign.Center
                    textStyle.fontWeight: FontWeight.W600
                    textStyle.color: Color.create(appSettings.colors.text)
                }
                Label {
                    horizontalAlignment: HorizontalAlignment.Center
                    topMargin: ui.du(1)
                    textFormat: TextFormat.Plain
                    text: profile.person && profile.person.phone ? profile.person.phone : qsTr("Numer niedostępny")
                    textStyle.color: Color.create(appSettings.colors.muted)
                }
                Label {
                    visible: !!text
                    horizontalAlignment: HorizontalAlignment.Center
                    topMargin: ui.du(1)
                    multiline: true
                    textFormat: TextFormat.Plain
                    text: profile.person ? profile.person.about || "" : ""
                    textStyle.base: profile.navigator ? profile.navigator.emojiTextStyle : SystemDefaults.TextStyles.BodyText
                    textStyle.textAlign: TextAlign.Center
                    textStyle.color: Color.create(appSettings.colors.muted)
                }
                Button {
                    visible: profile.own
                    horizontalAlignment: HorizontalAlignment.Fill
                    topMargin: ui.du(3)
                    text: qsTr("Synchronizuj kontakty")
                    enabled: !!profile.navigator && profile.navigator.online && !profile.navigator.syncId
                    onClicked: profile.navigator.syncContacts()
                }
                Button {
                    visible: profile.own
                    horizontalAlignment: HorizontalAlignment.Fill
                    text: qsTr("Odłącz urządzenie")
                    enabled: !!profile.navigator && profile.navigator.online && !profile.navigator.unlinkId
                    onClicked: unlinkDialog.show()
                }
                Button {
                    visible: !profile.own
                    horizontalAlignment: HorizontalAlignment.Fill
                    topMargin: ui.du(3)
                    text: qsTr("Numer bezpieczeństwa")
                    enabled: !!profile.person && !!profile.navigator &&
                        profile.person.peer !== profile.navigator.session.owner
                    onClicked: if (profile.navigator.top === profile) profile.navigator.openSafety(profile.person)
                }
            }
        }
    }
}
