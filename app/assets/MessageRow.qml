// Card, accent bar and tail layout adapted from HyperBerry (GPL-3.0).
import bb.cascades 1.4
import "Presentation.js" as Format

Container {
    id: row
    property variant entry: ({})
    property real bubbleWidth: ui.du(60)
    property bool active: false
    property variant chat
    property variant appBridge: null
    property variant appearance: null
    property variant colors: appearance ? appearance.colors : null
    property bool compact: !!appearance && appearance.compact
    property int textScale: appearance ? appearance.textScale : 100
    property real cardInset: mediaPreview ? 0 : ui.du(1.5 * textScale / 100) + ui.px(2)
    property variant emojiStyle
    property string photoPath
    property string videoPoster
    property bool pinned: !!chat && !!chat.pinFor(entry.message)
    property variant videoImage: videoPoster && appBridge ? appBridge.preview(videoPoster, 480, false) : null
    property variant thumb: photoPath && appBridge ? appBridge.preview(photoPath, 480, false) : null
    property bool fileUnavailable: !!entry.unavailable || (!!chat && chat.mediaUnavailable(entry))
    property bool voicePreview: !!entry.voice && !fileUnavailable
    property bool photoPreview: !!entry.photo && !entry.video && !fileUnavailable
    property bool mediaPreview: photoPreview || (!!entry.video && !fileUnavailable)
    property string clockText: entry.timeAt ? Format.clock(entry.timeAt, row.appearance && row.appearance.twelveHourClock) : ""
    property string footerText: entry.edited ? qsTr("Edytowano · %1").arg(clockText) : clockText
    // HyperBerry reserves room for the time and ticks at the end of the body label.
    // Reserve the wider tick while sending so a receipt does not reflow the text.
    property int footerCells: clockText ? Math.ceil(
        (footerText.length * 1.55 * textScale / 100 + (entry.own ? 1 + 3.6 * textScale / 100 : 0)
         + (pinned ? 2.8 : 0)) / (3.1 * 1.05 * textScale / 100)) : 0
    property string menuEntryKey
    property bool menuShortcuts: !!menuEntryKey && menuEntryKey === entry.key
    // Cascades can still report Hidden while it is populating the menu.
    // Keep shortcuts registered for the same row until the menu is depopulated.
    contextMenuHandler: ContextMenuHandler {
        onPopulating: row.menuEntryKey = row.entry.message ? row.entry.key : ""
        onDepopulated: row.menuEntryKey = ""
    }

    attachedObjects: ComponentDefinition {
        id: messageStamp
        Container {
            horizontalAlignment: HorizontalAlignment.Right
            verticalAlignment: VerticalAlignment.Bottom
            topPadding: row.entry.body || row.voicePreview ? 0 : ui.du(0.25)
            layout: StackLayout { orientation: LayoutOrientation.LeftToRight }
            ImageView {
                visible: row.pinned
                verticalAlignment: VerticalAlignment.Center
                preferredWidth: ui.du(2.4)
                preferredHeight: ui.du(2.4)
                rightMargin: ui.du(0.4)
                scalingMethod: ScalingMethod.AspectFit
                imageSource: "asset:///images/pin_action.png"
                filterColor: Color.create(row.colors ? row.colors.tick : "#BCCDE2")
            }
            Label {
                verticalAlignment: VerticalAlignment.Center
                text: row.footerText
                topMargin: 0
                bottomMargin: 0
                textStyle.fontSize: FontSize.PercentageValue
                textStyle.fontSizeValue: 0.75 * row.textScale
                textStyle.color: Color.create(row.colors ? row.colors.tick : "#BCCDE2")
            }
            ImageView {
                visible: !!row.entry.pending
                verticalAlignment: VerticalAlignment.Center
                preferredWidth: ui.du(2.4)
                preferredHeight: ui.du(2.4)
                leftMargin: ui.du(0.4)
                image: visible && row.appBridge ? row.appBridge.sendingIcon() : null
                filterColor: Color.create(row.colors ? row.colors.tick : "#BCCDE2")
                scalingMethod: ScalingMethod.AspectFit
                loadEffect: ImageViewLoadEffect.None
                accessibility.name: qsTr("Wysyłanie wiadomości")
            }
            DeliveryTicks {
                colors: row.colors
                leftMargin: ui.du(0.4)
                stage: row.entry.delivery || 0
                showReadReceipts: !!row.chat && row.chat.showReadReceipts
            }
        }
    }

    contextActions: [
        ActionSet {
            title: qsTr("Wiadomość")
            ActionItem {
                id: infoAction
                title: qsTr("Informacje")
                shortcuts: Shortcut { key: "i"; enabled: row.menuShortcuts && infoAction.enabled }
                imageSource: "asset:///images/help_action.png"
                enabled: !!row.chat && row.entry.message > 0
                onTriggered: row.chat.showMessageInfo(row.entry)
            }
            ActionItem {
                id: quoteAction
                title: qsTr("Cytuj")
                shortcuts: Shortcut { key: "r"; enabled: row.menuShortcuts && quoteAction.enabled }
                imageSource: "file:///usr/share/icons/bb_action_reply.png"
                enabled: !!row.chat && !!row.entry.message && !row.chat.sending
                onTriggered: row.chat.quote(row.entry)
            }
            ActionItem {
                id: reactionAction
                title: qsTr("Reakcja")
                shortcuts: Shortcut { key: "a"; enabled: row.menuShortcuts && reactionAction.enabled }
                imageSource: "asset:///images/emoji.png"
                enabled: !!row.chat && !!row.entry.message && row.chat.online && !row.chat.changeId
                onTriggered: row.chat.react(row.entry)
            }
            ActionItem {
                id: forwardAction
                title: qsTr("Przekaż")
                shortcuts: Shortcut { key: "f"; enabled: row.menuShortcuts && forwardAction.enabled }
                imageSource: "file:///usr/share/icons/bb_action_forward.png"
                enabled: !!row.chat && !!row.entry.message && row.chat.online && !row.chat.navigator.forwardId
                onTriggered: row.chat.navigator.openForward(row.chat, row.entry)
            }
            ActionItem {
                id: pinAction
                title: row.pinned ? qsTr("Odepnij") : qsTr("Przypnij")
                shortcuts: Shortcut { key: "p"; enabled: row.menuShortcuts && pinAction.enabled }
                imageSource: "asset:///images/pin_action.png"
                enabled: !!row.chat && !!row.entry.message && row.chat.online && !row.chat.changeId
                onTriggered: row.chat.choosePin(row.entry)
            }
            ActionItem {
                id: copyAction
                title: qsTr("Kopiuj tekst")
                shortcuts: Shortcut { key: "c"; enabled: row.menuShortcuts && copyAction.enabled }
                imageSource: "asset:///images/copy.png"
                enabled: !!row.appBridge && !!row.entry.original
                onTriggered: if (row.appBridge) row.appBridge.copyText(row.entry.original)
            }
            ActionItem {
                id: editAction
                title: qsTr("Edytuj")
                shortcuts: Shortcut { key: "e"; enabled: row.menuShortcuts && editAction.enabled }
                imageSource: "file:///usr/share/icons/ic_edit.png"
                enabled: !!row.chat && !row.entry.poll && !!row.entry.original && row.chat.canAmend(row.entry, true)
                onTriggered: row.chat.editMessage(row.entry)
            }
            ActionItem {
                id: saveAction
                title: qsTr("Zapisz załącznik")
                shortcuts: Shortcut { key: "s"; enabled: row.menuShortcuts && saveAction.enabled }
                imageSource: "file:///usr/share/icons/bb_action_save.png"
                enabled: !!row.chat && !!row.entry.file
                onTriggered: row.chat.saveFile(row.entry)
            }
            ActionItem {
                id: revokeAction
                title: qsTr("Usuń u wszystkich")
                shortcuts: Shortcut { key: "x"; enabled: row.menuShortcuts && revokeAction.enabled }
                imageSource: "file:///usr/share/icons/bb_action_delete.png"
                enabled: !!row.chat && row.chat.canAmend(row.entry, false)
                onTriggered: row.chat.askDelete(row.entry, true)
            }
            DeleteActionItem {
                id: deleteAction
                title: qsTr("Usuń na tym urządzeniu")
                shortcuts: Shortcut { key: "d"; enabled: row.menuShortcuts && deleteAction.enabled }
                enabled: !!row.chat && !!row.entry.message && !row.chat.changeId
                onTriggered: row.chat.askDelete(row.entry, false)
            }
        }
    ]
    property variant cardTint: active && entry.file ? Color.create(row.colors ? row.colors.attachmentFocus : "#37567C")
        : entry.own ? Color.create(row.colors ? row.colors.outgoing : "#183C67") : Color.create(row.colors ? row.colors.incoming : "#253345")
    horizontalAlignment: HorizontalAlignment.Fill

    Container {
        visible: !!row.entry.day
        horizontalAlignment: HorizontalAlignment.Center
        topPadding: ui.du(1.4)
        bottomPadding: ui.du(1.2)
        Label {
            text: row.entry.day || ""
            textStyle.fontSize: FontSize.PercentageValue
            textStyle.fontSizeValue: 0.9 * row.textScale
            textStyle.fontWeight: FontWeight.W600
            textStyle.color: Color.create(row.colors ? row.colors.muted : "#AEBBCF")
            topMargin: 0
            bottomMargin: 0
        }
    }

    Container {
        visible: !row.entry.day
        background: row.chat && row.chat.highlightedMessage && row.entry.message === row.chat.highlightedMessage
            ? Color.create(row.colors ? row.colors.focus : "#315586") : Color.Transparent
        horizontalAlignment: HorizontalAlignment.Fill
        leftPadding: ui.du(1.3)
        rightPadding: ui.du(1.3)
        topPadding: ui.du(row.compact ? 0.2 : 0.4)
        bottomPadding: ui.du(row.compact ? 0.2 : 0.5)
        layout: StackLayout { orientation: LayoutOrientation.LeftToRight }

        Container {
            visible: !!row.entry.own
            layoutProperties: StackLayoutProperties { spaceQuota: 1 }
        }

        Container {
            Label {
                visible: !!row.entry.author
                text: row.entry.author || ""
                textFormat: TextFormat.Plain
                maxWidth: row.bubbleWidth
                leftMargin: ui.du(1)
                bottomMargin: ui.du(0.25)
                textStyle.fontSize: FontSize.PercentageValue
                textStyle.fontSizeValue: 0.78 * row.textScale
                textStyle.color: Color.create(row.colors ? row.colors.link : "#94C4FF")
            }
            Container {
                horizontalAlignment: HorizontalAlignment.Fill
                layout: DockLayout {}
                ImageView {
                    visible: !row.mediaPreview
                    imageSource: "asset:///images/card.amd"
                    horizontalAlignment: HorizontalAlignment.Fill
                    verticalAlignment: VerticalAlignment.Fill
                    filterColor: row.cardTint
                    loadEffect: ImageViewLoadEffect.None
                }
                Container {
                    horizontalAlignment: HorizontalAlignment.Fill
                    leftPadding: row.cardInset
                    rightPadding: row.cardInset
                    layout: StackLayout { orientation: LayoutOrientation.LeftToRight }
                    topPadding: row.mediaPreview ? 0 : ui.du(row.compact ? 0.55 : 0.85)
                    bottomPadding: ui.du(0.35)

                    // Constrain the column, then let the native label size the card within it.
                    Container {
                        maxWidth: Math.max(1, row.bubbleWidth - 2 * row.cardInset)
                        Label {
                            visible: !!row.entry.poll
                            text: qsTr("Ankieta · dotknij, aby otworzyć")
                            textStyle.color: Color.create(row.colors ? row.colors.link : "#94C4FF")
                            textStyle.fontSize: FontSize.PercentageValue
                            textStyle.fontSizeValue: 0.8 * row.textScale
                        }
                        Container {
                            visible: !!row.entry.quote
                            horizontalAlignment: HorizontalAlignment.Fill
                            leftPadding: ui.du(0.8)
                            topPadding: ui.du(0.4)
                            bottomPadding: ui.du(0.45)
                            bottomMargin: ui.du(0.5)
                            background: Color.create(row.colors ? row.colors.selected : "#23354D")
                            Label {
                                text: row.entry.quote && row.entry.quote.own ? qsTr("Ty")
                                    : row.chat && row.chat.person ? row.chat.person.name || "" : ""
                                textFormat: TextFormat.Plain
                                textStyle.fontSize: FontSize.PercentageValue
                                textStyle.fontSizeValue: 0.8 * row.textScale
                                textStyle.color: Color.create(row.colors ? row.colors.link : "#94C4FF")
                                bottomMargin: 0
                            }
                            Label {
                                text: row.entry.quote ? Format.excerpt(row.entry.quote.text || qsTr("Załącznik")) : ""
                                textFormat: TextFormat.Plain
                                textStyle.base: row.emojiStyle
                                textStyle.fontSize: FontSize.PercentageValue
                                textStyle.fontSizeValue: 0.8 * row.textScale
                                topMargin: 0
                                textStyle.color: Color.create(row.colors ? row.colors.text : "#F4F7FD")
                            }
                        }

                        Container {
                            id: photoTile
                            visible: row.photoPreview
                            horizontalAlignment: HorizontalAlignment.Fill
                            preferredWidth: Math.min(ui.du(47), row.bubbleWidth)
                            preferredHeight: ui.du(26)
                            layout: DockLayout {}
                            background: row.thumb ? Color.Transparent : Color.create(row.colors ? row.colors.panel : "#1D2631")
                            accessibility.name: qsTr("Otwórz zdjęcie")
                            ImageView {
                                visible: !!row.thumb
                                horizontalAlignment: HorizontalAlignment.Fill
                                verticalAlignment: VerticalAlignment.Fill
                                preferredWidth: photoTile.preferredWidth
                                preferredHeight: photoTile.preferredHeight
                                image: row.thumb
                                loadEffect: ImageViewLoadEffect.None
                                scalingMethod: ScalingMethod.AspectFill
                            }
                            ImageView {
                                visible: !row.thumb
                                horizontalAlignment: HorizontalAlignment.Center
                                verticalAlignment: VerticalAlignment.Center
                                preferredWidth: ui.du(5)
                                preferredHeight: ui.du(5)
                                imageSource: "asset:///images/attach_action.png"
                                scalingMethod: ScalingMethod.AspectFit
                                filterColor: Color.create(row.colors ? row.colors.muted : "#AEBBCF")
                            }
                        }
                        Container {
                            id: videoTile
                            visible: !!row.entry.video && !row.fileUnavailable
                            horizontalAlignment: HorizontalAlignment.Left
                            property real ratio: row.entry.ratio > 0 ? row.entry.ratio : 9 / 16
                            preferredWidth: Math.min(ui.du(47), row.bubbleWidth, ui.du(40) / ratio)
                            preferredHeight: Math.max(ui.du(7), preferredWidth * ratio)
                            layout: DockLayout {}
                            background: row.videoImage ? Color.Transparent : Color.create(row.colors ? row.colors.panel : "#1D2631")
                            accessibility.name: qsTr("Odtwórz film")
                            ImageView {
                                horizontalAlignment: HorizontalAlignment.Fill
                                verticalAlignment: VerticalAlignment.Fill
                                preferredWidth: videoTile.preferredWidth
                                preferredHeight: videoTile.preferredHeight
                                scalingMethod: ScalingMethod.AspectFit
                                loadEffect: ImageViewLoadEffect.None
                                image: row.videoImage
                            }
                            Container {
                                horizontalAlignment: HorizontalAlignment.Center
                                verticalAlignment: VerticalAlignment.Center
                                preferredWidth: ui.du(8)
                                preferredHeight: ui.du(8)
                                background: Color.create("#B0000000")
                                layout: DockLayout {}
                                ImageView {
                                    horizontalAlignment: HorizontalAlignment.Center
                                    verticalAlignment: VerticalAlignment.Center
                                    preferredWidth: ui.du(5)
                                    preferredHeight: ui.du(5)
                                    scalingMethod: ScalingMethod.AspectFit
                                    imageSource: "asset:///images/play.png"
                                    filterColor: Color.White
                                }
                            }
                        }
                        Container {
                            visible: (!!row.entry.file || !!row.entry.queuedFile) && !row.mediaPreview &&
                                (!row.entry.voice || row.fileUnavailable)
                            horizontalAlignment: HorizontalAlignment.Fill
                            layout: StackLayout { orientation: LayoutOrientation.LeftToRight }
                            ImageView {
                                verticalAlignment: VerticalAlignment.Center
                                preferredWidth: ui.du(4)
                                preferredHeight: ui.du(4)
                                rightMargin: ui.du(0.8)
                                imageSource: "asset:///images/attach_action.png"
                                scalingMethod: ScalingMethod.AspectFit
                                filterColor: Color.create(row.colors ? row.colors.link : "#94C4FF")
                            }
                            Container {
                                verticalAlignment: VerticalAlignment.Center
                                layoutProperties: StackLayoutProperties { spaceQuota: 1 }
                                Label {
                                    horizontalAlignment: HorizontalAlignment.Fill
                                    text: row.entry.name || ""
                                    textFormat: TextFormat.Plain
                                    topMargin: 0
                                    bottomMargin: 0
                                    textStyle.fontSize: FontSize.PercentageValue
                                    textStyle.fontSizeValue: row.textScale
                                    textStyle.fontWeight: FontWeight.W600
                                    textStyle.color: Color.create(row.colors ? row.colors.text : "#F4F7FD")
                                }
                                Label {
                                    visible: !row.entry.queuedFile
                                    text: row.fileUnavailable ? qsTr("Plik niedostępny") : qsTr("Zapisz załącznik")
                                    topMargin: 0
                                    bottomMargin: 0
                                    textStyle.fontSize: FontSize.PercentageValue
                                    textStyle.fontSizeValue: 0.8 * row.textScale
                                    textStyle.color: Color.create(row.colors ? row.colors.link : "#94C4FF")
                                }
                            }
                        }
                        ControlDelegate {
                            delegateActive: row.voicePreview
                            sourceComponent: ComponentDefinition {
                                VoiceBubble {
                                    chat: row.chat
                                    item: row.entry
                                    colors: row.colors || appSettings.colors
                                    appBridge: row.appBridge
                                    textScale: row.textScale
                                    showStamp: !!row.clockText
                                    stamp: messageStamp
                                    preferredWidth: Math.max(1, Math.min(ui.du(52), row.bubbleWidth - 2 * row.cardInset))
                                }
                            }
                        }
                        Container {
                            horizontalAlignment: HorizontalAlignment.Fill
                            visible: !!row.entry.body || (!!row.clockText && !row.voicePreview)
                            layout: DockLayout {}
                            Label {
                                visible: !!row.entry.body
                                text: row.entry.body && row.appBridge
                                    ? row.appBridge.messageDisplayText(row.entry.body, row.footerCells)
                                    : row.entry.body || ""
                                textStyle.base: row.emojiStyle
                                textStyle.fontSize: FontSize.PercentageValue
                                textStyle.fontSizeValue: Math.round(1.05 * row.textScale)
                                textFormat: TextFormat.Plain
                                content.flags: TextContentFlag.ActiveText
                                activeTextHandler: ActiveTextHandler {
                                    onTriggered: {
                                        if (!row.chat || !row.chat.visibleChat || row.chat.panelKind || !row.appBridge) {
                                            event.abort()
                                            return
                                        }
                                        var href = event.href.toString()
                                        if (/^https:\/\/signal\.group\/?#/i.test(href) && row.chat.navigator.online) {
                                            row.chat.navigator.openGroupJoin(href)
                                            event.abort()
                                            return
                                        }
                                        var youtubeTarget = row.appearance ? row.appearance.youtubeLinkTarget : ""
                                        var webTarget = row.appearance ? row.appearance.webLinkTarget : ""
                                        if (row.appBridge.openWebLink(event.href, event.text, youtubeTarget, webTarget)) event.abort()
                                    }
                                }
                                multiline: true
                                topMargin: 0
                                bottomMargin: 0
                                leftMargin: 0
                                rightMargin: 0
                                textStyle.color: Color.create(row.colors ? row.colors.text : "#F4F7FD")
                            }
                            ControlDelegate {
                                delegateActive: !!row.clockText && !row.voicePreview
                                horizontalAlignment: HorizontalAlignment.Right
                                verticalAlignment: VerticalAlignment.Bottom
                                sourceComponent: messageStamp
                            }
                        }
                        Label {
                            visible: !!text
                            horizontalAlignment: HorizontalAlignment.Left
                            text: row.entry.reactionLabel || ""
                            textStyle.base: row.emojiStyle
                            textStyle.fontSize: FontSize.PercentageValue
                            textStyle.fontSizeValue: row.textScale
                            textStyle.color: Color.create(row.colors ? row.colors.text : "#F4F7FD")
                            topMargin: ui.du(0.35)
                            bottomMargin: 0
                        }
                    }
                }
            }

            Container {
                visible: !row.mediaPreview
                topMargin: 0
                horizontalAlignment: HorizontalAlignment.Fill
                preferredHeight: ui.du(0.8)
                layout: DockLayout {}
                ImageView {
                    imageSource: row.entry.own ? "asset:///images/bar_r.amd" : "asset:///images/bar_l.amd"
                    horizontalAlignment: HorizontalAlignment.Fill
                    verticalAlignment: VerticalAlignment.Fill
                    loadEffect: ImageViewLoadEffect.None
                    filterColor: row.entry.own ? Color.create("#5595F8") : Color.create("#59748F")
                }
                ImageView {
                    imageSource: row.entry.own ? "asset:///images/tail_r.png" : "asset:///images/tail_l.png"
                    horizontalAlignment: row.entry.own ? HorizontalAlignment.Right : HorizontalAlignment.Left
                    preferredWidth: ui.du(1.8)
                    preferredHeight: ui.du(0.8)
                    loadEffect: ImageViewLoadEffect.None
                    filterColor: row.cardTint
                }
            }
        }

        Container {
            visible: !row.entry.own
            layoutProperties: StackLayoutProperties { spaceQuota: 1 }
        }
    }
}
