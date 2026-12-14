// Adapted from HyperBerry's ChatTitleBar.qml by Andrea Faggin (GPL-3.0).
import bb.cascades 1.4

TitleBar {
    id: bar
    property variant person
    property string status
    property string avatarPath
    property variant appBridge: null
    property bool showCallTest: false
    property bool canCallTest: false
    signal back()
    signal profileRequested()
    signal callTestRequested()

    kind: TitleBarKind.FreeForm
    scrollBehavior: TitleBarScrollBehavior.Sticky
    kindProperties: FreeFormTitleBarKindProperties {
        Container {
            horizontalAlignment: HorizontalAlignment.Fill
            verticalAlignment: VerticalAlignment.Fill
            rightPadding: ui.du(1.3)
            layout: StackLayout { orientation: LayoutOrientation.LeftToRight }
            IconAction {
                title: qsTr("Wróć")
                icon: "asset:///images/back_action.png"
                size: ui.du(8)
                onTriggered: bar.back()
            }
            Container {
                verticalAlignment: VerticalAlignment.Fill
                layoutProperties: StackLayoutProperties { spaceQuota: 1 }
                layout: StackLayout { orientation: LayoutOrientation.LeftToRight }
                focusPolicy: FocusPolicy.KeyAndTouch
                accessibility.name: qsTr("Profil kontaktu")
                gestureHandlers: TapHandler { onTapped: if (bar.person) bar.profileRequested() }
                keyListeners: KeyListener {
                    onKeyReleased: {
                        if (bar.person && (event.key === 13 || event.key === 10 || event.keycap === 0xf00d))
                            bar.profileRequested()
                    }
                }
                Container {
                    verticalAlignment: VerticalAlignment.Center
                    layoutProperties: StackLayoutProperties { spaceQuota: 1 }
                    Label {
                        topMargin: 0
                        bottomMargin: 0
                        textStyle.fontSize: FontSize.PercentageValue
                        textStyle.fontSizeValue: appSettings.textScale
                        textStyle.fontWeight: FontWeight.W600
                        textFormat: TextFormat.Plain
                        text: bar.person ? bar.person.name : ""
                    }
                    Label {
                        visible: !!bar.status
                        topMargin: 0
                        bottomMargin: 0
                        textStyle.fontSize: FontSize.PercentageValue
                        textStyle.fontSizeValue: 0.72 * appSettings.textScale
                        textStyle.color: Color.create(appSettings.colors.muted)
                        text: bar.status
                        textFormat: TextFormat.Plain
                    }
                }
                Avatar {
                    size: ui.du(6.3)
                    appBridge: bar.appBridge
                    path: bar.avatarPath
                    verticalAlignment: VerticalAlignment.Center
                    name: bar.person ? bar.person.name : ""
                    peer: bar.person ? bar.person.peer : ""
                }
            }
            IconAction {
                visible: bar.showCallTest
                enabled: bar.canCallTest
                title: qsTr("Połączenie głosowe")
                icon: "file:///usr/share/icons/ic_phone.png"
                size: ui.du(7.4)
                onTriggered: bar.callTestRequested()
            }
        }
    }
}
