import bb.cascades 1.4
import bb.system 1.2

Page {
    id: page
    property variant navigator
    property variant forwardItem
    property string forwardPeer
    property variant recipient

    attachedObjects: SystemDialog {
        id: confirm
        title: qsTr("Przekaż wiadomość")
        confirmButton.label: qsTr("Przekaż")
        cancelButton.label: qsTr("Anuluj")
        onFinished: if (value === SystemUiResult.ConfirmButtonSelection && page.navigator.top === page)
            page.navigator.forward(page.forwardItem, page.forwardPeer, page.recipient)
    }

    titleBar: TitleBar {
        title: page.forwardItem ? qsTr("Przekaż do") : qsTr("Nowa rozmowa")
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
            onAccepted: if (page.navigator && page.navigator.top === page) contacts.acceptSearch()
        }
        Container {
            horizontalAlignment: HorizontalAlignment.Fill
            layoutProperties: StackLayoutProperties { spaceQuota: 1 }
            layout: DockLayout {}
            ConversationList {
                id: contacts
                horizontalAlignment: HorizontalAlignment.Fill
                verticalAlignment: VerticalAlignment.Fill
                people: page.navigator ? page.navigator.people : []
                navigator: page.navigator
                query: search.query
                historyOnly: false
                showHistory: false
                onPicked: {
                    if (!page.navigator || !person) return
                    if (!page.forwardItem) page.navigator.openChat(person, page)
                    else if (page.navigator.online && !page.navigator.forwardId) {
                        page.recipient = person
                        confirm.body = qsTr("Przekazać wiadomość do %1?").arg(person.name)
                        confirm.show()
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
