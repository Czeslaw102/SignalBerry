import bb.cascades 1.4

Container {
    id: bar
    property variant controller: null

    visible: !!controller && controller.showCallBanner
    horizontalAlignment: HorizontalAlignment.Fill
    minHeight: ui.du(5.6)
    leftPadding: ui.du(1.5)
    rightPadding: ui.du(1.5)
    background: Color.create(focused ? "#296549" : "#214b37")
    focusPolicy: FocusPolicy.KeyAndTouch
    accessibility.name: qsTr("Wróć do połączenia")
    layout: StackLayout { orientation: LayoutOrientation.LeftToRight }

    ImageView {
        verticalAlignment: VerticalAlignment.Center
        preferredWidth: ui.du(2.5)
        preferredHeight: ui.du(2.5)
        imageSource: "file:///usr/share/icons/ic_phone.png"
        scalingMethod: ScalingMethod.AspectFit
    }

    Label {
        verticalAlignment: VerticalAlignment.Center
        leftMargin: ui.du(1)
        rightMargin: ui.du(1)
        layoutProperties: StackLayoutProperties { spaceQuota: 1 }
        text: bar.controller && bar.controller.voicePerson ? bar.controller.voicePerson.name : ""
        textFormat: TextFormat.Plain
        multiline: false
        textStyle.color: Color.White
        textStyle.fontSize: FontSize.PercentageValue
        textStyle.fontSizeValue: 0.9 * appSettings.textScale
    }

    Label {
        verticalAlignment: VerticalAlignment.Center
        text: !bar.controller || !bar.controller.callState ? ""
            : bar.controller.callIsActive ? bar.controller.callDuration
            : bar.controller.callState.stage === "incomingRinging" ? qsTr("Połączenie przychodzące")
            : bar.controller.callState.stage === "ringing" ? qsTr("Dzwonienie…")
            : qsTr("Łączenie…")
        textStyle.color: Color.White
        textStyle.fontSize: FontSize.PercentageValue
        textStyle.fontSizeValue: 0.75 * appSettings.textScale
    }

    gestureHandlers: TapHandler { onTapped: if (bar.controller) bar.controller.restoreVoiceCall() }
    keyListeners: KeyListener {
        onKeyReleased: if (bar.controller && (event.key === 13 || event.key === 10)) bar.controller.restoreVoiceCall()
    }
}
