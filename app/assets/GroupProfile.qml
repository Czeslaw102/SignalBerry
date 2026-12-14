import bb.cascades 1.4
import bb.cascades.pickers 1.0

CallPage {
    id: page
    property variant navigator
    property variant person
    property string owner: navigator ? navigator.session.owner || "" : ""
    property string peer: person ? person.peer : ""
    property variant group: ({})
    property variant currentGroup: navigator ? navigator.currentGroup(person) : person
    property string avatar: currentGroup && currentGroup.avatar !== undefined ? currentGroup.avatar || "" : group.avatar || ""
    property string requestId
    property bool connected: !!navigator && navigator.online && !requestId
    property variant selectedMember: null
    property string confirmationKey
    property string confirmationPeer

    function request(op, args) {
        if (!connected || !owner || !peer) return ""
        args.owner = owner
        args.peer = peer
        requestId = bridge.request(op, args)
        return requestId
    }
    function refresh() { request("groupInfo", {}) }
    function change(key, target, value) {
        return request("groupChange", {key:key, destination:target || "", value:value || 0})
    }
    function confirm(key, target, text) {
        confirmationKey = key
        confirmationPeer = target || ""
        confirmation.message = text
        confirmation.open()
    }
    function result(id, op, data, error) {
        if (id !== requestId) return
        requestId = ""
        if (error) { navigator.showNotice(error); return }
        group = data || ({})
        titleEdit.text = group.name || ""
        descriptionEdit.text = group.description || ""
        adminEdit.checked = !!group.adminEdit
        adminInvite.checked = !!group.adminInvite
        adminSend.checked = !!group.announcements
        linkMode.selectedIndex = group.linkMode || 0
        selectedMember = null
        memberPick.removeAll()
        var members = group.members || []
        for (var i = 0; i < members.length; ++i) {
            var option = memberOption.createObject()
            option.value = members[i]
            option.text = members[i].name + " · " + memberLabel(members[i])
            memberPick.add(option)
        }
        if (memberPick.count() > 0) memberPick.selectedIndex = 0
        navigator.groupChanged(group)
    }
    function memberLabel(m) {
        if (m.state === "invited") return qsTr("Zaproszenie wysłane")
        if (m.state === "requested") return qsTr("Prośba o dołączenie")
        if (m.state === "banned") return qsTr("Zablokowany w grupie")
        return m.admin ? qsTr("Administrator") : qsTr("Członek")
    }
    onCreationCompleted: bridge.result.connect(page.result)

    titleBar: TitleBar { title: qsTr("Informacje o grupie") }
    actions: ActionItem {
        title: qsTr("Odśwież")
        imageSource: "file:///usr/share/icons/bb_action_refresh.png"
        ActionBar.placement: ActionBarPlacement.OnBar
        enabled: page.connected
        onTriggered: page.refresh()
    }
    attachedObjects: [
        ComponentDefinition { id: memberOption; Option {} },
        FilePicker {
            id: photoPicker
            type: FileType.Picture
            mode: FilePickerMode.Picker
            onFileSelected: if (selectedFiles.length) page.request("groupChange", {key:"avatar", path:selectedFiles[0]})
        },
        AppDialog {
            id: confirmation
            title: qsTr("Potwierdź zmianę")
            confirmText: qsTr("Potwierdź")
            closeText: qsTr("Anuluj")
            onConfirmed: page.change(page.confirmationKey, page.confirmationPeer)
        },
        AppDialog {
            id: linkQr
            title: qsTr("Kod QR grupy")
            closeText: qsTr("Zamknij")
            body: ImageView {
                horizontalAlignment: HorizontalAlignment.Center
                preferredWidth: ui.du(38)
                preferredHeight: ui.du(38)
                image: page.group.link ? qr.image(page.group.link, ui.du(38)) : null
            }
        }
    ]
    ScrollView {
        Container {
            horizontalAlignment: HorizontalAlignment.Fill
            background: Color.create(appSettings.colors.page)
            leftPadding: ui.du(2)
            rightPadding: ui.du(2)
            topPadding: ui.du(2)
            bottomPadding: ui.du(2)
            Avatar {
                horizontalAlignment: HorizontalAlignment.Center
                size: ui.du(16)
                name: page.group.name || (page.person ? page.person.name : "")
                peer: page.peer
                path: page.avatar
                appBridge: bridge
                gestureHandlers: TapHandler {
                    onTapped: if (page.avatar) page.navigator.showPhoto(page.avatar, null, null)
                }
            }
            Label {
                horizontalAlignment: HorizontalAlignment.Center
                text: page.group.name || (page.person ? page.person.name : "")
                textFormat: TextFormat.Plain
                textStyle.base: SystemDefaults.TextStyles.BigText
            }
            ActivityIndicator {
                running: !!page.requestId
                visible: running
                horizontalAlignment: HorizontalAlignment.Center
            }
            Label {
                visible: page.group.state === "left" || page.group.state === "requested" || page.group.state === "invited"
                multiline: true
                text: page.group.state === "invited" ? qsTr("Masz zaproszenie do tej grupy.") :
                    page.group.state === "requested" ? qsTr("Czekasz na zgodę administratora.") : qsTr("Nie należysz do tej grupy.")
            }
            Container {
                visible: page.group.state === "invited"
                layout: StackLayout { orientation: LayoutOrientation.LeftToRight }
                Button { text: qsTr("Dołącz"); enabled: page.connected; onClicked: page.change("accept") }
                Button { text: qsTr("Odrzuć"); enabled: page.connected; onClicked: page.change("reject") }
            }
            Button {
                visible: page.group.state === "requested"
                text: qsTr("Anuluj prośbę")
                enabled: page.connected
                onClicked: page.change("cancelRequest")
            }
            Label {
                visible: !!page.group.description && !page.group.canEdit
                text: page.group.description || ""
                textFormat: TextFormat.Plain
                multiline: true
            }
            Container {
                visible: !!page.group.canEdit
                enabled: page.connected
                TextField { id: titleEdit; hintText: qsTr("Nazwa grupy"); maximumLength: 100 }
                TextArea { id: descriptionEdit; hintText: qsTr("Opis grupy"); maximumLength: 480 }
                Button {
                    text: qsTr("Zapisz nazwę i opis")
                    enabled: !!titleEdit.text.trim()
                    onClicked: page.request("groupChange", {key:"details",text:titleEdit.text,description:descriptionEdit.text})
                }
                Button { text: qsTr("Zmień zdjęcie"); onClicked: photoPicker.open() }
                Button { visible: !!page.group.avatar; text: qsTr("Usuń zdjęcie"); onClicked: page.change("clearAvatar") }
            }
            Button {
                visible: !!page.group.canInvite
                text: qsTr("Dodaj członków")
                enabled: page.connected
                onClicked: page.navigator.openGroupPicker(page)
            }
            DropDown {
                id: memberPick
                visible: !!page.group.members && page.group.members.length > 0
                title: qsTr("Członkowie i zaproszenia")
                onSelectedValueChanged: page.selectedMember = selectedValue
            }
            Button {
                visible: !!page.selectedMember && page.selectedMember.state === "member" &&
                    page.selectedMember.peer !== page.owner && page.selectedMember.name !== page.selectedMember.peer
                text: qsTr("Oznacz w czacie")
                onClicked: {
                    var conversation = page.navigator.activeChat
                    if (conversation && conversation.peer === page.peer) {
                        page.navigator.pop()
                        conversation.addGroupMention(page.selectedMember.name)
                    }
                }
            }
            Container {
                id: memberActions
                property variant member: page.selectedMember || ({})
                visible: !!member.peer && member.peer !== page.owner && !!page.group.admin
                enabled: page.connected
                Button {
                    visible: memberActions.member.state === "member"
                    text: memberActions.member.admin ? qsTr("Odbierz uprawnienia administratora") : qsTr("Nadaj uprawnienia administratora")
                    onClicked: page.change(memberActions.member.admin ? "member" : "admin", memberActions.member.peer)
                }
                Button {
                    visible: memberActions.member.state === "member" || memberActions.member.state === "invited"
                    text: memberActions.member.state === "member" ? qsTr("Usuń z grupy") : qsTr("Cofnij zaproszenie")
                    onClicked: page.confirm(memberActions.member.state === "member" ? "remove" : "revoke", memberActions.member.peer,
                        qsTr("Usunąć lub cofnąć zaproszenie dla %1?").arg(memberActions.member.name))
                }
                Button {
                    visible: memberActions.member.state === "member"
                    text: qsTr("Zablokuj w grupie")
                    onClicked: page.confirm("ban", memberActions.member.peer, qsTr("Zablokować %1 w grupie?").arg(memberActions.member.name))
                }
                Button { visible: memberActions.member.state === "requested"; text: qsTr("Zaakceptuj prośbę"); onClicked: page.change("approve", memberActions.member.peer) }
                Button { visible: memberActions.member.state === "requested"; text: qsTr("Odrzuć prośbę"); onClicked: page.change("deny", memberActions.member.peer) }
                Button { visible: memberActions.member.state === "banned"; text: qsTr("Odblokuj w grupie"); onClicked: page.change("unban", memberActions.member.peer) }
            }
            Container {
                visible: !!page.group.admin
                enabled: page.connected
                Header { title: qsTr("Uprawnienia grupy") }
                CheckBox { id: adminEdit; text: qsTr("Tylko administratorzy mogą zmieniać informacje") }
                CheckBox { id: adminInvite; text: qsTr("Tylko administratorzy mogą dodawać członków") }
                CheckBox { id: adminSend; text: qsTr("Tylko administratorzy mogą pisać") }
                Button {
                    text: qsTr("Zapisz uprawnienia")
                    onClicked: page.change("permissions", "", (adminEdit.checked ? 1 : 0) + (adminInvite.checked ? 2 : 0) + (adminSend.checked ? 4 : 0))
                }
                DropDown {
                    id: linkMode
                    title: qsTr("Link do grupy")
                    options: [
                        Option { text: qsTr("Wyłączony"); value: 0 },
                        Option { text: qsTr("Każdy z linkiem"); value: 1 },
                        Option { text: qsTr("Wymagana zgoda administratora"); value: 2 }
                    ]
                }
                Button { text: qsTr("Zapisz ustawienie linku"); onClicked: page.change("link","",linkMode.selectedValue) }
                Button { visible: !!page.group.link; text: qsTr("Zresetuj link"); onClicked: page.change("resetLink") }
            }
            Button { visible: !!page.group.link; text: qsTr("Kopiuj link do grupy"); onClicked: bridge.copyText(page.group.link) }
            Button { visible: !!page.group.link; text: qsTr("Pokaż kod QR"); onClicked: linkQr.open() }
            Button {
                visible: page.group.state === "member"
                text: qsTr("Opuść grupę")
                enabled: page.connected
                onClicked: page.confirm("leave", "", qsTr("Opuścić tę grupę?"))
            }
        }
    }
}
