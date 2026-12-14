import bb.cascades 1.4
import "Presentation.js" as Format

CallPage {
    id: page
    property variant navigator
    property string peer
    property real messageId: 0
    property string requestId
    property variant poll: null
    property variant choices: ({})
    property bool editable: navigator && navigator.online && !requestId && (!poll || !poll.closed)
    property real revision: navigator ? navigator.session.revision : 0

    function request(op, args) {
        if (!navigator || requestId || navigator.top !== page) return
        args.peer = peer
        args.owner = navigator.session.owner
        args.message = messageId
        requestId = bridge.request(op, args)
    }
    function result(id, op, data, error) {
        if (!requestId || id !== requestId) return
        requestId = ""
        if (navigator.top !== page) return
        if (error) { navigator.showNotice(error); return }
        if (op === "groupPollCreate") { navigator.pop(); return }
        poll = data
        var selected = {}
        var mine = poll.mine || []
        for (var i = 0; i < mine.length; ++i) selected[mine[i]] = true
        choices = selected
        rows.clear()
        var options = []
        for (var j = 0; j < poll.options.length; ++j) options.push({idx:j,text:poll.options[j],votes:poll.counts[j]})
        if (options.length) rows.append(options)
    }
    function toggle(index) {
        if (!editable || !poll) return
        var next = Format.withEntry(poll.multiple ? choices : {}, index, true)
        if (choices[index]) delete next[index]
        choices = next
    }
    function optionsForCreate() {
        return optionsInput.text.split("\n").map(function(line) { return line.trim() }).filter(function(line) { return !!line })
    }
    onRevisionChanged: if (messageId && !requestId && navigator && navigator.top === page) request("groupPollInfo", {})
    onCreationCompleted: bridge.result.connect(page.result)

    titleBar: TitleBar { title: page.messageId ? qsTr("Ankieta") : qsTr("Nowa ankieta") }
    actions: [
        ActionItem {
            title: page.messageId ? qsTr("Zapisz głos") : qsTr("Utwórz")
            imageSource: "asset:///images/tick.png"
            ActionBar.placement: ActionBarPlacement.Signature
            enabled: page.editable && (page.messageId ? !!page.poll : !!question.text.trim() && page.optionsForCreate().length >= 2)
            onTriggered: {
                if (page.messageId) page.request("groupPollVote", {votes:Object.keys(page.choices).map(function(value){ return Number(value) })})
                else page.request("groupPollCreate", {text:question.text.trim(), options:page.optionsForCreate(), multiple:multiple.checked})
            }
        },
        ActionItem {
            title: qsTr("Zakończ ankietę")
            enabled: page.editable && !!page.poll && page.poll.own
            onTriggered: endDialog.open()
        }
    ]
    attachedObjects: AppDialog {
        id: endDialog
        title: qsTr("Zakończ ankietę")
        message: qsTr("Zakończyć głosowanie w tej ankiecie?")
        confirmText: qsTr("Zakończ")
        onConfirmed: page.request("groupPollClose", {})
    }
    Container {
        background: Color.create(appSettings.colors.page)
        horizontalAlignment: HorizontalAlignment.Fill
        verticalAlignment: VerticalAlignment.Fill
        leftPadding: ui.du(2)
        rightPadding: ui.du(2)
        topPadding: ui.du(2)
        Container {
            visible: !page.messageId
            TextField { id: question; hintText: qsTr("Pytanie"); maximumLength: 512 }
            TextArea { id: optionsInput; hintText: qsTr("Każda odpowiedź w osobnym wierszu") }
            CheckBox { id: multiple; text: qsTr("Zezwól na wiele odpowiedzi") }
        }
        Label {
            visible: !!page.poll
            text: page.poll ? page.poll.question : ""
            textFormat: TextFormat.Plain
            multiline: true
            textStyle.base: SystemDefaults.TextStyles.BigText
        }
        Label { visible: !!page.poll && page.poll.closed; text: qsTr("Głosowanie zakończone") }
        ListView {
            id: list
            property variant pollPage: page
            visible: !!page.poll
            horizontalAlignment: HorizontalAlignment.Fill
            layoutProperties: StackLayoutProperties { spaceQuota: 1 }
            dataModel: ArrayDataModel { id: rows }
            onTriggered: {
                var item = rows.data(indexPath)
                if (item) page.toggle(item.idx)
            }
            listItemComponents: ListItemComponent {
                type: ""
                StandardListItem {
                    id: row
                    property variant pollPage: row.ListItem.view ? row.ListItem.view.pollPage : null
                    title: (pollPage && pollPage.choices[ListItemData.idx] ? "✓  " : "") + ListItemData.text
                    description: qsTr("Głosy: %1").arg(ListItemData.votes)
                }
            }
        }
        ActivityIndicator { visible: running; running: !!page.requestId; horizontalAlignment: HorizontalAlignment.Center }
    }
}
