import bb.cascades 1.4
import "Presentation.js" as Format

Container {
    id: row
    property variant entry: ({})
    property variant appearance
    property variant call: entry.call || ({})
    horizontalAlignment: HorizontalAlignment.Fill
    topPadding: ui.du(0.7)
    bottomPadding: ui.du(0.7)
    leftPadding: ui.du(2)
    rightPadding: ui.du(2)

    Container {
        horizontalAlignment: HorizontalAlignment.Center
        layout: StackLayout { orientation: LayoutOrientation.LeftToRight }
        ImageView {
            verticalAlignment: VerticalAlignment.Center
            preferredWidth: ui.du(3.2)
            preferredHeight: ui.du(3.2)
            imageSource: "file:///usr/share/icons/ic_phone.png"
            filterColor: Color.create(row.call.outcome === "missed"
                ? (row.appearance && row.appearance.theme === 1 ? "#A32735" : "#FF858C")
                : (row.appearance ? row.appearance.colors.link : "#94C4FF"))
        }
        Label {
            verticalAlignment: VerticalAlignment.Center
            leftMargin: ui.du(0.9)
            multiline: true
            text: Format.callLabel(row.call) + (row.call.outcome === "completed" ? " · " + Format.callDuration(row.call.seconds) : "")
                + (row.entry.timeAt ? " · " + Format.clock(row.entry.timeAt, row.appearance && row.appearance.twelveHourClock) : "")
            textFormat: TextFormat.Plain
            textStyle.fontSize: FontSize.PercentageValue
            textStyle.fontSizeValue: row.appearance ? 0.82 * row.appearance.textScale : 82
            textStyle.color: Color.create(row.appearance ? row.appearance.colors.muted : "#AEBBCF")
        }
    }
}
