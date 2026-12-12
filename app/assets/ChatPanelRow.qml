import bb.cascades 1.4
import "Presentation.js" as Format

Container {
    id: row
    property string title
    property string detail
    property string icon
    property bool interactive: true
    signal triggered()

    horizontalAlignment: HorizontalAlignment.Fill
    minHeight: ui.du(6.5)
    leftPadding: ui.du(1.1)
    rightPadding: ui.du(1.1)
    topPadding: ui.du(0.7)
    bottomPadding: ui.du(0.7)
    focusPolicy: interactive ? FocusPolicy.KeyAndTouch : FocusPolicy.None
    accessibility.name: title
    layout: StackLayout { orientation: LayoutOrientation.LeftToRight }
    background: !interactive ? Color.Transparent
        : focused ? Color.create(appSettings.theme === 1 ? "#DCDCDC" : "#464646") : ui.palette.plain
    bottomMargin: interactive ? ui.du(0.6) : 0

    ImageView {
        visible: !!row.icon
        imageSource: row.icon
        filterColor: ui.palette.textOnPlain
        verticalAlignment: VerticalAlignment.Center
        preferredWidth: ui.du(3.3)
        preferredHeight: ui.du(3.3)
        rightMargin: ui.du(1.2)
        scalingMethod: ScalingMethod.AspectFit
    }
    Container {
        verticalAlignment: VerticalAlignment.Center
        layoutProperties: StackLayoutProperties { spaceQuota: 1 }
        Label {
            text: row.title
            textFormat: TextFormat.Plain
            multiline: true
            topMargin: 0
            bottomMargin: 0
            textStyle.fontSize: FontSize.PercentageValue
            textStyle.fontSizeValue: appSettings.textScale
            textStyle.color: ui.palette.textOnPlain
        }
        Label {
            visible: !!row.detail
            text: row.detail
            textFormat: TextFormat.Plain
            multiline: true
            topMargin: 0
            bottomMargin: 0
            textStyle.fontSize: FontSize.PercentageValue
            textStyle.fontSizeValue: 0.85 * appSettings.textScale
            textStyle.color: ui.palette.secondaryTextOnPlain
        }
    }
    gestureHandlers: TapHandler { onTapped: if (row.interactive) row.triggered() }
    keyListeners: KeyListener {
        onKeyReleased: if (row.enabled && row.interactive && !event.shiftPressed && !event.ctrlPressed && !event.altPressed &&
            Format.isEnterKey(event)) row.triggered()
    }
}
