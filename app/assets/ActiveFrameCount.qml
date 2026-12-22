import bb.cascades 1.4

Container {
    id: counter
    property int count
    property string icon
    property string label
    property bool compact
    property real scale
    property variant tint: Color.create(count > 0 ? appSettings.colors.link : appSettings.colors.muted)
    horizontalAlignment: HorizontalAlignment.Fill
    verticalAlignment: VerticalAlignment.Center
    layoutProperties: StackLayoutProperties { spaceQuota: 1 }
    layout: StackLayout { orientation: counter.compact ? LayoutOrientation.TopToBottom : LayoutOrientation.LeftToRight }
    ImageView {
        verticalAlignment: VerticalAlignment.Center
        horizontalAlignment: HorizontalAlignment.Center
        preferredWidth: 42 * counter.scale
        preferredHeight: 42 * counter.scale
        rightMargin: counter.compact ? 0 : 12
        bottomMargin: 0
        scalingMethod: ScalingMethod.AspectFit
        imageSource: counter.icon
        filterColor: counter.tint
    }
    Label {
        visible: !counter.compact
        verticalAlignment: VerticalAlignment.Center
        layoutProperties: StackLayoutProperties { spaceQuota: 1 }
        text: counter.label
        textStyle.fontSize: FontSize.PercentageValue
        textStyle.fontSizeValue: 55 * counter.scale
        textStyle.color: Color.create(appSettings.colors.text)
        topMargin: 0
        bottomMargin: 0
    }
    Label {
        horizontalAlignment: HorizontalAlignment.Center
        verticalAlignment: VerticalAlignment.Center
        text: counter.count
        accessibility.name: counter.label + " " + counter.count
        textStyle.fontSize: FontSize.PercentageValue
        textStyle.fontSizeValue: (counter.count > 99 ? 100 : 140) * counter.scale
        textStyle.fontWeight: FontWeight.W600
        textStyle.color: counter.tint
        topMargin: 0
        bottomMargin: 0
    }
}
