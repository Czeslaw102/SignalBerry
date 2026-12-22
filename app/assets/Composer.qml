// Composer layout adapted from HyperBerry by Andrea Faggin (GPL-3.0).
import bb.cascades 1.4
import "Presentation.js" as Format

Container {
    id: composer
    // Cascades can emit textChanging before TextArea.text commits the input.
    property string text: ""
    property alias editorFocused: draft.focused
    property string attachment
    property bool attachmentBusy: false
    property variant emojiStyle
    property bool picking: false
    property bool editing: false
    function focusEditor() { draft.requestFocus() }
    function updateText(value) {
        if (composer.text === value) return
        composer.text = value
        composer.draftChanged(value)
    }
    function restoreText(value) {
        updateText(value)
        draft.text = value
        draft.editor.cursorPosition = value.length
    }
    function appendText(value) {
        restoreText(composer.text + value)
        focusEditor()
    }
    function insertText(value) {
        var current = composer.text
        var first = draft.editor.selectionStart
        var last = draft.editor.selectionEnd
        if (first === last) first = last = draft.editor.cursorPosition
        updateText(current.slice(0, first) + value + current.slice(last))
        draft.editor.insertPlainText(value)
        focusEditor()
    }
    property bool sending: false
    property bool canSend: false
    property bool canRecord: false
    property bool recording: false
    property bool voiceDraft: false
    property bool canSendVoice: false
    property real voiceElapsed: 0
    signal pickFile()
    signal toggleEmoji()
    signal draftChanged(string value)
    signal clearFile()
    signal submit(bool openingEnter)
    signal openMenu()
    signal startVoice()
    signal sendVoice()
    signal discardVoice()
    horizontalAlignment: HorizontalAlignment.Fill
    background: Color.create(appSettings.colors.panel)

    Container {
        horizontalAlignment: HorizontalAlignment.Fill
        preferredHeight: ui.px(1)
        background: Color.create(appSettings.colors.border)
    }
    Container {
        visible: composer.editing || !!composer.attachment
        horizontalAlignment: HorizontalAlignment.Fill
        background: Color.create(appSettings.colors.selected)
        layout: StackLayout { orientation: LayoutOrientation.LeftToRight }
        ImageView {
            verticalAlignment: VerticalAlignment.Center
            preferredWidth: ui.du(5)
            preferredHeight: ui.du(5)
            leftMargin: ui.du(1.5)
            rightMargin: ui.du(1)
            scalingMethod: ScalingMethod.AspectFit
            imageSource: "asset:///images/attach_action.png"
            filterColor: Color.create(appSettings.colors.link)
        }
        Label {
            verticalAlignment: VerticalAlignment.Center
            layoutProperties: StackLayoutProperties { spaceQuota: 1 }
            text: composer.editing ? qsTr("Edycja wiadomości") : composer.attachment.split("/").pop()
            textFormat: TextFormat.Plain
            textStyle.fontSize: FontSize.PercentageValue
            textStyle.fontSizeValue: 0.8 * appSettings.textScale
            textStyle.color: Color.create(appSettings.colors.text)
        }
        IconAction {
            title: composer.editing ? qsTr("Anuluj edycję") : qsTr("Usuń załącznik")
            icon: "file:///usr/share/icons/bb_action_delete.png"
            size: ui.du(7)
            enabled: !composer.sending
            onTriggered: composer.clearFile()
        }
    }
    Container {
        visible: composer.recording || composer.voiceDraft
        horizontalAlignment: HorizontalAlignment.Fill
        leftPadding: ui.du(0.6)
        rightPadding: ui.du(0.6)
        background: Color.create(appSettings.colors.panel)
        layout: StackLayout { orientation: LayoutOrientation.LeftToRight }
        IconAction {
            title: qsTr("Usuń nagranie")
            icon: "file:///usr/share/icons/bb_action_delete.png"
            onTriggered: composer.discardVoice()
        }
        Label {
            verticalAlignment: VerticalAlignment.Center
            layoutProperties: StackLayoutProperties { spaceQuota: 1 }
            text: composer.recording ? qsTr("● Nagrywanie %1").arg(Format.audioClock(composer.voiceElapsed))
                : qsTr("Nagranie %1").arg(Format.audioClock(composer.voiceElapsed))
            textFormat: TextFormat.Plain
            textStyle.fontSize: FontSize.PercentageValue
            textStyle.fontSizeValue: 0.88 * appSettings.textScale
            textStyle.color: composer.recording ? Color.create("#FF7474") : Color.create(appSettings.colors.text)
        }
        IconAction {
            title: qsTr("Wyślij nagranie")
            icon: "file:///usr/share/icons/bb_action_sendtextmessage.png"
            emphasized: true
            enabled: composer.canSendVoice
            onTriggered: composer.sendVoice()
        }
    }
    Container {
        visible: !composer.recording && !composer.voiceDraft
        horizontalAlignment: HorizontalAlignment.Fill
        layout: StackLayout { orientation: LayoutOrientation.LeftToRight }

        IconAction {
            size: ui.du(appSettings.compact ? 6.5 : 7.5)
            iconScale: 0.9
            title: composer.picking ? qsTr("Zamknij emoji") : qsTr("Emoji")
            icon: "asset:///images/emoji.png"
            emphasized: composer.picking
            enabled: !composer.sending
            focusPolicy: FocusPolicy.Key
            onTriggered: composer.toggleEmoji()
        }
        Container {
            layoutProperties: StackLayoutProperties { spaceQuota: 1 }
            verticalAlignment: VerticalAlignment.Fill
            background: Color.create(appSettings.colors.page)
            topPadding: ui.du(0.5)
            bottomPadding: ui.du(0.5)
            layout: StackLayout { orientation: LayoutOrientation.LeftToRight }

            TextArea {
                id: draft
                hintText: qsTr("Wiadomość")
                editable: !composer.sending
                textFormat: TextFormat.Plain
                inputMode: composer.picking ? TextAreaInputMode.Custom : TextAreaInputMode.Text
                focusRetentionPolicyFlags: FocusRetentionPolicy.LoseToFocusable
                keyListeners: KeyListener {
                    onKeyPressed: {
                        if (appSettings.enterSends && draft.focused && !event.shiftPressed && !event.ctrlPressed &&
                                !event.altPressed && Format.isEnterKey(event) && composer.canSend)
                            composer.submit(true)
                    }
                }
                autoSize.maxLineCount: 5
                layoutProperties: StackLayoutProperties { spaceQuota: 1 }
                verticalAlignment: VerticalAlignment.Center
                backgroundVisible: false
                focusHighlightEnabled: false
                textStyle.base: composer.emojiStyle
                textStyle.fontSize: FontSize.PercentageValue
                textStyle.fontSizeValue: appSettings.textScale
                textStyle.color: Color.create(appSettings.colors.text)
                onTextChanging: composer.updateText(text)
                onTextChanged: composer.updateText(draft.text)
                input {
                    flags: composer.picking ? TextInputFlag.VirtualKeyboardOff : TextInputFlag.Default
                    submitKey: appSettings.enterSends ? SubmitKey.Send : SubmitKey.EnterKey
                    submitKeyFocusBehavior: SubmitKeyFocusBehavior.Keep
                    onSubmitted: {
                        if (appSettings.enterSends) {
                            if (composer.canSend) composer.submit(false)
                        } else if (!composer.sending) {
                            composer.insertText("\n")
                        }
                    }
                }
            }
            IconAction {
                size: ui.du(appSettings.compact ? 7 : 8)
                iconScale: 0.75
                verticalAlignment: VerticalAlignment.Bottom
                title: qsTr("Dołącz plik")
                icon: "asset:///images/attach_action.png"
                enabled: !composer.sending && !composer.editing && !composer.attachmentBusy
                focusPolicy: FocusPolicy.Key
                onTriggered: composer.pickFile()
            }
            IconAction {
                size: ui.du(appSettings.compact ? 7 : 8)
                iconScale: 0.75
                verticalAlignment: VerticalAlignment.Bottom
                title: composer.canRecord ? qsTr("Nagraj wiadomość głosową") : qsTr("Wyślij")
                icon: composer.canRecord ? "asset:///images/voice_record.png" : "file:///usr/share/icons/bb_action_sendtextmessage.png"
                focusPolicy: FocusPolicy.Key
                emphasized: true
                enabled: composer.canSend || composer.canRecord
                onTriggered: composer.canRecord ? composer.startVoice() : composer.submit(false)
            }
        }
        IconAction {
            size: ui.du(appSettings.compact ? 8 : 9)
            title: qsTr("Menu rozmowy")
            icon: "asset:///images/overflow_action.png"
            focusPolicy: FocusPolicy.Key
            onTriggered: composer.openMenu()
        }
    }
}
