import bb.cascades 1.4

Container {
    id: button
    property real size: 104
    property string icon
    signal tapped()

    preferredWidth: size
    preferredHeight: size
    focusPolicy: FocusPolicy.KeyAndTouch
    layout: DockLayout {}

    ImageView {
        preferredWidth: button.size
        preferredHeight: button.size
        imageSource: "asset:///images/signal_call_btn.png"
        opacity: button.focused ? 1 : 0.8
    }
    ImageView {
        horizontalAlignment: HorizontalAlignment.Center
        verticalAlignment: VerticalAlignment.Center
        preferredWidth: button.size * 50 / 104
        preferredHeight: button.size * 50 / 104
        imageSource: button.icon
    }

    gestureHandlers: TapHandler { onTapped: button.tapped() }
    keyListeners: KeyListener {
        onKeyReleased: if (event.key === 13 || event.key === 10) button.tapped()
    }
}
