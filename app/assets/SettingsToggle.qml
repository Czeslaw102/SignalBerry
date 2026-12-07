import bb.cascades 1.4

Container {
    id: row
    property string title
    property string description
    property alias checked: toggle.checked
    signal changed(bool value)

    horizontalAlignment: HorizontalAlignment.Fill
    bottomMargin: ui.du(2)
    layout: StackLayout { orientation: LayoutOrientation.LeftToRight }
    Container {
        verticalAlignment: VerticalAlignment.Center
        layoutProperties: StackLayoutProperties { spaceQuota: 1 }
        Label {
            text: row.title
            multiline: true
            bottomMargin: 0
        }
        Label {
            text: row.description
            visible: !!text
            multiline: true
            topMargin: 0
            textStyle.base: SystemDefaults.TextStyles.SubtitleText
            textStyle.color: Color.create(appSettings.colors.muted)
        }
    }
    ToggleButton {
        id: toggle
        verticalAlignment: VerticalAlignment.Center
        leftMargin: ui.du(1)
        accessibility.name: row.title
        onCheckedChanged: row.changed(checked)
    }
}
