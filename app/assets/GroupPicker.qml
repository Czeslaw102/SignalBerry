import bb.cascades 1.4
import "Presentation.js" as Format

CallPage {
    id: picker
    property variant navigator
    property bool creating: true
    property variant excluded: ({})
    property variant selected: ({})
    property variant choices: picker.memberChoices()
    function memberChoices() {
        var result = []
        var people = navigator ? navigator.people : []
        for (var i = 0; i < people.length; ++i) {
            var p = people[i]
            if (p.group || p.peer === navigator.session.owner || excluded[p.peer]) continue
            result.push(Format.withEntry(p, "selected", !!selected[p.peer]))
        }
        return result
    }
    property string requestId
    signal ready(string name, variant members)
    titleBar: TitleBar { title: picker.creating ? qsTr("Nowa grupa") : qsTr("Dodaj członków") }
    actions: ActionItem {
        title: picker.creating ? qsTr("Utwórz") : qsTr("Zaproś")
        imageSource: "asset:///images/contacts_action.png"
        ActionBar.placement: ActionBarPlacement.Signature
        enabled: !!picker.navigator && picker.navigator.online && !picker.requestId &&
            (picker.creating ? !!name.text.trim() : Object.keys(picker.selected).length > 0)
        onTriggered: picker.ready(name.text.trim(), Object.keys(picker.selected))
    }
    Container {
        horizontalAlignment: HorizontalAlignment.Fill
        verticalAlignment: VerticalAlignment.Fill
        background: Color.create(appSettings.colors.page)
        TextField {
            id: name
            visible: picker.creating
            hintText: qsTr("Nazwa grupy")
            maximumLength: 100
        }
        SearchField {
            id: search
            hintText: qsTr("Szukaj kontaktu")
            onAccepted: contacts.acceptSearch()
        }
        ConversationList {
            id: contacts
            navigator: picker.navigator
            people: picker.choices
            query: search.query
            historyOnly: false
            showHistory: false
            layoutProperties: StackLayoutProperties { spaceQuota: 1 }
            onPicked: {
                if (!person || picker.requestId) return
                var next = Format.withEntry(picker.selected, person.peer, true)
                if (picker.selected[person.peer]) delete next[person.peer]
                picker.selected = next
            }
        }
        Label {
            visible: !picker.requestId
            text: qsTr("Wybrano: %1").arg(Object.keys(picker.selected).length)
            textStyle.color: Color.create(appSettings.colors.muted)
            leftMargin: ui.du(2)
        }
        ActivityIndicator {
            running: !!picker.requestId
            visible: running
            horizontalAlignment: HorizontalAlignment.Center
        }
    }
}
