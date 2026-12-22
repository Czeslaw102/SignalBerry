// Voice layout adapted from HyperBerry's CallSheet.qml, CallRinging.qml and CallPanel.qml.
import bb.cascades 1.4

Sheet {
    id: screen
    property variant person
    property variant appBridge
    property string avatarPath
    property string stage
    property bool checkingAlert: false
    property bool ringing: stage === "incomingRinging" || (checkingAlert && stage !== "active")
    property bool live: stage === "active"
    property bool hasPhoto: !!avatarPath && !!appBridge && appBridge.hasFile(avatarPath)
    property bool muted: false
    property bool speaker: false
    property bool answering: false
    property bool phoneKeysEnabled: false
    property string durationText: "0:00"
    property real widthPx: 720
    property real heightPx: 720
    property real stageWidth: Math.min(widthPx, heightPx)
    property real extra: Math.max(0, heightPx - stageWidth)
    property real lift: Math.min(extra, px(ringing ? 274 : 192))
    property real shift: extra - lift
    property bool tall: lift > 0
    property bool endPressed: false
    signal hangup()
    signal answered()
    signal minimizeRequested()
    signal messageRequested()
    signal audioChanged(string key, bool value)

    peekEnabled: false

    function px(n) { return n * stageWidth / 720 }

    function reset() {
        speaker = muted = answering = false
    }

    function reply() {
        if (answering || !ringing) return
        answered()
    }

    onStageChanged: if (stage === "active" || stage === "incomingRinging") answering = false

    Page {
        actionBarVisibility: ChromeVisibility.Hidden
        shortcuts: [
            DeviceShortcut {
                type: DeviceShortcuts.SendTap
                enabled: screen.phoneKeysEnabled && screen.ringing && !screen.answering
                onTriggered: screen.reply()
            },
            DeviceShortcut {
                type: DeviceShortcuts.EndTap
                enabled: screen.phoneKeysEnabled
                onTriggered: screen.hangup()
            }
        ]
        Container {
            horizontalAlignment: HorizontalAlignment.Fill
            verticalAlignment: VerticalAlignment.Fill
            background: Color.Black
            layout: DockLayout {}
            attachedObjects: LayoutUpdateHandler {
                onLayoutFrameChanged: if (layoutFrame.width > 0 && layoutFrame.height > 0) {
                    screen.widthPx = layoutFrame.width
                    screen.heightPx = layoutFrame.height
                }
            }

            Container {
                horizontalAlignment: HorizontalAlignment.Center
                verticalAlignment: VerticalAlignment.Bottom
                preferredWidth: screen.px(720)
                preferredHeight: screen.px(720) + screen.extra
                layout: AbsoluteLayout {}

                Container {
                    visible: screen.shift > 0
                    preferredWidth: screen.px(720)
                    preferredHeight: screen.shift
                    background: Color.create("#132a1c")
                }
                ImageView {
                    layoutProperties: AbsoluteLayoutProperties { positionY: screen.shift }
                    preferredWidth: screen.px(720)
                    preferredHeight: screen.px(720)
                    imageSource: "asset:///images/signal_call_bg.png"
                    scalingMethod: ScalingMethod.AspectFit
                    loadEffect: ImageViewLoadEffect.None
                }
                ImageView {
                    visible: screen.hasPhoto
                    preferredWidth: screen.px(720)
                    preferredHeight: screen.px(screen.ringing ? 510 : 415) + screen.shift
                    imageSource: screen.hasPhoto ? "file://" + screen.avatarPath : ""
                    scalingMethod: ScalingMethod.AspectFill
                    loadEffect: ImageViewLoadEffect.None
                }
                ImageView {
                    visible: screen.hasPhoto
                    layoutProperties: AbsoluteLayoutProperties { positionY: screen.px(screen.ringing ? 250 : 155) + screen.shift }
                    preferredWidth: screen.px(720)
                    preferredHeight: screen.px(260)
                    imageSource: "asset:///images/signal_call_fade.png"
                    scalingMethod: ScalingMethod.AspectFit
                }
                Label {
                    layoutProperties: AbsoluteLayoutProperties {
                        positionX: screen.px(30)
                        positionY: screen.px(screen.ringing ? 284 : 312) + screen.shift
                    }
                    preferredWidth: screen.px(screen.live ? 450 : 650)
                    multiline: false
                    text: screen.person ? screen.person.name : ""
                    textFormat: TextFormat.Plain
                    textStyle.color: Color.White
                    textStyle.fontSize: FontSize.PercentageValue
                    textStyle.fontSizeValue: (screen.ringing ? 2 : 1.7) * appSettings.textScale
                }
                Label {
                    layoutProperties: AbsoluteLayoutProperties {
                        positionX: screen.px(29)
                        positionY: screen.px(screen.ringing ? 360 : 372) + screen.shift
                    }
                    preferredWidth: screen.px(screen.live ? 420 : 650)
                    text: screen.live ? qsTr("Połączono") : screen.answering ? qsTr("Łączenie…") : screen.checkingAlert && screen.stage !== "incomingRinging" ? qsTr("Łączenie…")
                        : screen.ringing ? qsTr("Przychodzące połączenie głosowe")
                        : screen.stage === "ringing" ? qsTr("Dzwonienie…") : qsTr("Łączenie…")
                    textStyle.color: Color.White
                }
                Label {
                    visible: screen.live
                    layoutProperties: AbsoluteLayoutProperties {
                        positionX: screen.px(467)
                        positionY: screen.px(373) + screen.shift
                    }
                    preferredWidth: screen.px(220)
                    text: screen.durationText
                    textStyle.fontSize: FontSize.PercentageValue
                    textStyle.fontSizeValue: 0.95 * appSettings.textScale
                    textStyle.textAlign: TextAlign.Right
                    textStyle.color: Color.White
                }
                CallRoundButton {
                    visible: screen.stage === "incomingRinging"
                    enabled: !screen.checkingAlert
                    layoutProperties: AbsoluteLayoutProperties {
                        positionX: screen.px(588)
                        positionY: screen.px(419) + screen.shift
                    }
                    size: screen.px(104)
                    accessibility.name: qsTr("Napisz wiadomość")
                    icon: "asset:///images/signal_call_message.png"
                    onTapped: screen.messageRequested()
                }
                CallSlider {
                    visible: screen.ringing
                    enabled: !screen.answering
                    stageWidth: screen.stageWidth
                    layoutProperties: AbsoluteLayoutProperties {
                        positionX: screen.px(27)
                        positionY: screen.px(554) + screen.shift
                    }
                    onAnswered: screen.reply()
                    onDeclined: screen.hangup()
                }
                Container {
                    visible: !screen.ringing
                    layoutProperties: AbsoluteLayoutProperties { positionY: screen.px(screen.tall ? 223 : 415) + screen.extra }
                    preferredWidth: screen.px(720)
                    preferredHeight: screen.px(screen.tall ? 497 : 305)
                    background: Color.Black
                }
                CallToggle {
                    visible: !screen.ringing
                    enabled: screen.live && !screen.checkingAlert
                    stageWidth: screen.stageWidth
                    stacked: screen.tall
                    layoutProperties: AbsoluteLayoutProperties {
                        positionX: screen.px(screen.tall ? 0 : 18)
                        positionY: screen.px(screen.tall ? 240 : 432) + screen.extra
                    }
                    icon: "asset:///images/signal_call_speaker.png"
                    text: qsTr("Głośnik")
                    on: screen.speaker
                    onTapped: {
                        screen.speaker = !screen.speaker
                        screen.audioChanged("speaker", screen.speaker)
                    }
                }
                CallToggle {
                    visible: !screen.ringing
                    enabled: screen.live && !screen.checkingAlert
                    stageWidth: screen.stageWidth
                    stacked: screen.tall
                    layoutProperties: AbsoluteLayoutProperties {
                        positionX: screen.px(screen.tall ? 240 : 249)
                        positionY: screen.px(screen.tall ? 240 : 432) + screen.extra
                    }
                    icon: "asset:///images/signal_call_mute.png"
                    text: qsTr("Wycisz mikrofon")
                    iconOn: "asset:///images/signal_call_unmute.png"
                    textOn: qsTr("Włącz mikrofon")
                    on: screen.muted
                    onTapped: {
                        screen.muted = !screen.muted
                        screen.audioChanged("muted", screen.muted)
                    }
                }
                CallRoundButton {
                    visible: screen.stage !== "" && screen.stage !== "ending"
                    enabled: !screen.checkingAlert
                    layoutProperties: AbsoluteLayoutProperties {
                        positionX: screen.px(screen.ringing ? 464 : 548)
                        positionY: screen.ringing ? screen.px(419) + screen.shift
                            : screen.px(screen.tall ? 258 : 427) + screen.extra
                    }
                    size: screen.px(104)
                    accessibility.name: qsTr("Zwiń połączenie")
                    icon: "asset:///images/signal_call_minimize.png"
                    onTapped: screen.minimizeRequested()
                }
                Container {
                    id: endBar
                    visible: !screen.ringing
                    enabled: !screen.checkingAlert
                    layoutProperties: AbsoluteLayoutProperties {
                        positionX: screen.px(screen.tall ? 12 : 18)
                        positionY: screen.px(screen.tall ? 530 : 610) + screen.extra
                    }
                    preferredWidth: screen.px(screen.tall ? 696 : 684)
                    preferredHeight: screen.px(screen.tall ? 181 : 93)
                    leftPadding: screen.tall ? 0 : screen.px(14)
                    topPadding: screen.tall ? screen.px(48) : 0
                    focusPolicy: FocusPolicy.KeyAndTouch
                    accessibility.name: qsTr("Zakończ rozmowę")
                    background: screen.endPressed || endBar.focused ? Color.create("#b3181a") : Color.create("#ff3334")
                    layout: StackLayout { orientation: screen.tall ? LayoutOrientation.TopToBottom : LayoutOrientation.LeftToRight }
                    ImageView {
                        horizontalAlignment: HorizontalAlignment.Center
                        verticalAlignment: VerticalAlignment.Center
                        preferredWidth: screen.px(60)
                        preferredHeight: screen.px(32)
                        scalingMethod: ScalingMethod.AspectFit
                        imageSource: "asset:///images/signal_call_end.png"
                    }
                    Label {
                        horizontalAlignment: HorizontalAlignment.Center
                        verticalAlignment: VerticalAlignment.Center
                        leftMargin: screen.tall ? 0 : screen.px(20)
                        topMargin: screen.tall ? screen.px(24) : 0
                        text: qsTr("Zakończ rozmowę")
                        textStyle.color: Color.White
                        textStyle.fontSize: FontSize.PercentageValue
                        textStyle.fontSizeValue: 0.8 * appSettings.textScale
                    }
                    onTouch: screen.endPressed = event.isDown() || event.isMove()
                    onTouchExit: screen.endPressed = false
                    gestureHandlers: TapHandler { onTapped: screen.hangup() }
                    keyListeners: KeyListener {
                        onKeyReleased: if (event.key === 13 || event.key === 10) screen.hangup()
                    }
                }
            }
            Container {
                horizontalAlignment: HorizontalAlignment.Fill
                verticalAlignment: VerticalAlignment.Top
                preferredHeight: screen.px(55)
                leftPadding: screen.px(30)
                background: Color.create("#0b1910")
                layout: DockLayout {}
                Label {
                    verticalAlignment: VerticalAlignment.Center
                    preferredWidth: screen.widthPx - screen.px(60)
                    text: qsTr("Signal: połączenie głosowe")
                    multiline: false
                    textStyle.color: Color.create("#e8e8e8")
                    textStyle.fontSize: FontSize.PercentageValue
                    textStyle.fontSizeValue: 0.85 * appSettings.textScale
                }
            }
        }
    }
}
