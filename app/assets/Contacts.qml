import bb.cascades 1.4

CallPage {
    id: page
    property variant navigator
    property variant pane: navigator
    property bool forVoiceCall: false
    property variant forwardItem
    property string forwardPeer
    property variant recipient
    function focusSearch() { search.requestFocus() }

    keyListeners: KeyListener {
        onKeyPressed: {
            var key = event.unicode
            if (!search.focused && !event.ctrlPressed && event.keycap < 0xe000 && key && key >= " " && key !== "\u007f") {
                search.text = search.query + key
                search.requestFocus()
                search.editor.cursorPosition = search.text.length
            }
        }
    }

    attachedObjects: AppDialog {
        id: confirm
        title: qsTr("Przekaż wiadomość")
        confirmText: qsTr("Przekaż")
        closeText: qsTr("Anuluj")
        onConfirmed: if (page.navigator && page.navigator.top === page)
            page.navigator.forward(page.forwardItem, page.forwardPeer, page.recipient)
    }

    titleBar: TitleBar {
        title: page.forVoiceCall ? qsTr("Nowe połączenie") : page.forwardItem ? qsTr("Przekaż do") : qsTr("Nowa rozmowa")
        scrollBehavior: TitleBarScrollBehavior.Sticky
    }
    actions: ActionItem {
        title: qsTr("Synchronizuj kontakty")
        imageSource: "file:///usr/share/icons/bb_action_refresh.png"
        enabled: !!page.navigator && page.navigator.online && !page.navigator.syncId
        onTriggered: page.navigator.syncContacts()
    }

    Container {
        background: Color.create(appSettings.colors.page)
        horizontalAlignment: HorizontalAlignment.Fill
        verticalAlignment: VerticalAlignment.Fill

        SearchField {
            id: search
            hintText: qsTr("Szukaj kontaktu")
            onAccepted: if (page.pane && page.pane.top === page) contacts.acceptSearch()
        }
        Container {
            horizontalAlignment: HorizontalAlignment.Fill
            layoutProperties: StackLayoutProperties { spaceQuota: 1 }
            layout: DockLayout {}
            ConversationList {
                id: contacts
                horizontalAlignment: HorizontalAlignment.Fill
                verticalAlignment: VerticalAlignment.Fill
                people: !page.navigator ? [] : page.forVoiceCall ? page.navigator.people.filter(function(person) {
                    return person.peer && person.peer !== page.navigator.session.owner && person.peer.indexOf(":") < 0
                }) : page.navigator.people
                navigator: page.navigator
                query: search.query
                historyOnly: false
                showHistory: false
                onPicked: {
                    if (!page.navigator || !person) return
                    if (page.forVoiceCall) {
                        if (page.navigator.startVoiceCall(person)) page.pane.pop()
                    } else if (!page.forwardItem) page.navigator.openChat(person, page)
                    else if (page.navigator.online && !page.navigator.forwardId) {
                        page.recipient = person
                        confirm.message = qsTr("Przekazać wiadomość do %1?").arg(person.name)
                        confirm.open()
                    }
                }
            }
            Busy {
                running: !!page.forwardItem && !!page.navigator && !!page.navigator.forwardId
                text: qsTr("Przekazuję wiadomość…")
            }
            Label {
                visible: contacts.count === 0 && !(page.navigator && page.navigator.contactsId)
                horizontalAlignment: HorizontalAlignment.Center
                verticalAlignment: VerticalAlignment.Center
                leftMargin: ui.du(2)
                rightMargin: ui.du(2)
                multiline: true
                textStyle.textAlign: TextAlign.Center
                textStyle.color: Color.create(appSettings.colors.muted)
                text: search.query.trim() ? qsTr("Brak pasujących kontaktów.") : qsTr("Brak kontaktów.")
            }
        }
    }
}
