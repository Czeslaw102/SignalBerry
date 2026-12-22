// Dialog layout adapted from HyperBerry's TranslateDialog.qml by Andrea Faggin (GPL-3.0).
import bb.cascades 1.4

Dialog {
    id: dialog
    property string title
    property string message
    property string confirmText
    property string closeText: qsTr("Zamknij")
    property bool confirmEnabled: true
    property bool confirmOnRight: false
    property bool highlightConfirm: false
    property bool pageOpen: true
    property alias body: customContent.controls
    property real screenHeight: 0
    property bool confirming: false
    signal confirmed()

    onOpened: {
        confirming = false
        if (pageOpen) closeButton.requestFocus()
        else close()
    }

    Container {
        horizontalAlignment: HorizontalAlignment.Fill
        verticalAlignment: VerticalAlignment.Fill
        layout: DockLayout {}

        Container {
            horizontalAlignment: HorizontalAlignment.Fill
            verticalAlignment: VerticalAlignment.Fill
            background: Color.create("#B3000000")
            gestureHandlers: TapHandler { onTapped: dialog.close() }
            attachedObjects: LayoutUpdateHandler {
                onLayoutFrameChanged: dialog.screenHeight = layoutFrame.height
            }
        }

        Container {
            horizontalAlignment: HorizontalAlignment.Fill
            verticalAlignment: VerticalAlignment.Center
            leftMargin: ui.du(2)
            rightMargin: ui.du(2)
            maxHeight: dialog.screenHeight > 0 ? dialog.screenHeight * 0.8 : 100000
            background: appSettings.theme === 0 && appSettings.greyBackground ? Color.create("#181818") : ui.palette.background
            topPadding: ui.du(2)
            bottomPadding: ui.du(2)
            leftPadding: ui.du(2)
            rightPadding: ui.du(2)

            Label {
                horizontalAlignment: HorizontalAlignment.Fill
                text: dialog.title
                textFormat: TextFormat.Plain
                multiline: true
                textStyle.fontSize: FontSize.PercentageValue
                textStyle.fontSizeValue: 1.1 * appSettings.textScale
                textStyle.fontWeight: FontWeight.W500
                textStyle.color: ui.palette.textOnPlain
            }
            ScrollView {
                horizontalAlignment: HorizontalAlignment.Fill
                layoutProperties: StackLayoutProperties { spaceQuota: 1 }
                scrollViewProperties.scrollMode: ScrollMode.Vertical
                Container {
                    horizontalAlignment: HorizontalAlignment.Fill
                    Label {
                        visible: !!dialog.message
                        horizontalAlignment: HorizontalAlignment.Fill
                        multiline: true
                        text: dialog.message
                        textFormat: TextFormat.Plain
                        textStyle.fontSize: FontSize.PercentageValue
                        textStyle.fontSizeValue: appSettings.textScale
                        textStyle.color: ui.palette.secondaryTextOnPlain
                    }
                    Container {
                        id: customContent
                        horizontalAlignment: HorizontalAlignment.Fill
                    }
                }
            }
            Container {
                horizontalAlignment: HorizontalAlignment.Fill
                topMargin: ui.du(2)
                layout: StackLayout {
                    orientation: dialog.confirmOnRight ? LayoutOrientation.RightToLeft : LayoutOrientation.LeftToRight
                }
                Button {
                    id: confirmButton
                    visible: !!dialog.confirmText
                    layoutProperties: StackLayoutProperties { spaceQuota: 1 }
                    text: dialog.confirmText
                    enabled: dialog.confirmEnabled && !dialog.confirming
                    appearance: dialog.highlightConfirm && confirmButton.enabled
                        ? ControlAppearance.Primary : ControlAppearance.Default
                    onClicked: {
                        dialog.confirming = true
                        dialog.confirmed()
                        dialog.close()
                    }
                }
                Button {
                    id: closeButton
                    layoutProperties: StackLayoutProperties { spaceQuota: 1 }
                    text: dialog.closeText
                    onClicked: dialog.close()
                }
            }
        }
    }
}
