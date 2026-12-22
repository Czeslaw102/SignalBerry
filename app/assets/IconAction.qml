import bb.cascades 1.4

Container {
    id: button
    property alias icon: glyph.imageSource
    property string symbol
    property string title
    property real size: ui.du(9)
    property real iconScale: 0.6
    property bool emphasized: false
    signal triggered()

    preferredWidth: size
    preferredHeight: size
    minWidth: size
    minHeight: size
    verticalAlignment: VerticalAlignment.Center
    layout: DockLayout {}
    background: button.focused ? Color.create(appSettings.colors.focus)
        : button.emphasized && button.enabled ? Color.create("#2456A4") : Color.Transparent
    opacity: enabled ? 1 : 0.40
    focusPolicy: FocusPolicy.KeyAndTouch
    accessibility.name: title

    ImageView {
        id: glyph
        visible: !button.symbol
        horizontalAlignment: HorizontalAlignment.Center
        verticalAlignment: VerticalAlignment.Center
        preferredWidth: button.size * button.iconScale
        preferredHeight: button.size * button.iconScale
        scalingMethod: ScalingMethod.AspectFit
        loadEffect: ImageViewLoadEffect.None
        filterColor: button.emphasized && !button.focused ? Color.White : Color.create(appSettings.colors.text)
    }
    Label {
        visible: !!button.symbol
        horizontalAlignment: HorizontalAlignment.Center
        verticalAlignment: VerticalAlignment.Center
        text: button.symbol
        textStyle.color: Color.create(appSettings.colors.text)
    }
    gestureHandlers: TapHandler {
        onTapped: if (button.enabled) button.triggered()
    }
    keyListeners: KeyListener {
        onKeyReleased: {
            if (button.enabled && (event.key === 13 || event.key === 10)) {
                button.triggered()
            }
        }
    }
}
