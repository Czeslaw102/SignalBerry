// Profile layout adapted from HyperBerry by Andrea Faggin (GPL-3.0).
import bb.cascades 1.4

CallPage {
    id: profile
    property variant navigator
    property variant person
    property bool own: false
    property string avatarPath: navigator && person ? navigator.avatarPath(person) : ""

    property string groupsRequest
    property bool hasGroups: false

    function loadGroups() {
        if (!own && person && person.peer && navigator && person.peer !== navigator.session.owner)
            groupsRequest = bridge.request("groupsInCommon", {owner:navigator.session.owner, peer:person.peer})
    }

    function groupsResult(id, op, data, error) {
        if (!groupsRequest || id !== groupsRequest) return
        groupsRequest = ""
        if (error) {
            if (navigator && navigator.top === profile) navigator.showNotice(error)
            return
        }
        for (var i = 0; data && i < data.length; ++i) {
            var row = commonGroupRow.createObject()
            if (!row) continue
            row.groupContact = data[i]
            groupRows.add(row)
            hasGroups = true
        }
    }

    function openAvatar() {
        if (navigator && navigator.top === profile && picture.portrait)
            navigator.showPhoto(avatarPath)
    }

    titleBar: TitleBar { title: profile.own ? qsTr("Mój profil") : qsTr("Profil kontaktu") }

    attachedObjects: [
        ComponentDefinition {
            id: commonGroupRow
            ChatPanelRow {
                property variant groupContact
                title: groupContact ? groupContact.name : ""
                onTriggered: if (groupContact && profile.navigator && profile.navigator.top === profile)
                    profile.navigator.openProfile(groupContact)
            }
        },
        AppDialog {
            id: unlinkDialog
            title: qsTr("Odłączyć urządzenie?")
            message: qsTr("SignalBerry przestanie odbierać wiadomości. Ponowne połączenie będzie wymagało zeskanowania kodu QR.")
            confirmText: qsTr("Odłącz")
            closeText: qsTr("Anuluj")
            onConfirmed: if (profile.navigator && profile.navigator.top === profile)
                profile.navigator.unlinkDevice()
        }
    ]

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
                    onClicked: unlinkDialog.open()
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
                Container {
                    visible: profile.hasGroups && !profile.own
                    horizontalAlignment: HorizontalAlignment.Fill
                    topMargin: ui.du(3)
                    Label {
                        text: qsTr("Wspólne grupy")
                        textStyle.base: SystemDefaults.TextStyles.TitleText
                        textStyle.color: Color.create(appSettings.colors.text)
                    }
                    Container {
                        id: groupRows
                        horizontalAlignment: HorizontalAlignment.Fill
                    }
                }
            }
        }
    }
}
