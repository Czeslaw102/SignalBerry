// Counter layout adapted from the HyperBerry Active Frame (GPL-3.0).
import bb.cascades 1.4

Container {
    id: frame
    property variant counts: ({})
    property bool linked: false
    property bool compact: false
    property real scale: wideCover ? 1.3 : 1
    property int unread: counts.messages || 0
    property int missed: counts.missed || 0
    horizontalAlignment: HorizontalAlignment.Fill
    verticalAlignment: VerticalAlignment.Fill
    preferredWidth: wideCover ? 440 : 310
    preferredHeight: wideCover ? (compact ? 195 : 486) : 211
    background: Color.create(appSettings.colors.page)
    layout: DockLayout {}

    Container {
        visible: frame.linked
        horizontalAlignment: HorizontalAlignment.Fill
        verticalAlignment: VerticalAlignment.Fill
        leftPadding: 12 * frame.scale
        rightPadding: 12 * frame.scale
        layout: StackLayout {
            orientation: frame.compact ? LayoutOrientation.LeftToRight : LayoutOrientation.TopToBottom
        }
        ActiveFrameCount {
            count: frame.unread
            icon: "asset:///images/message.png"
            label: qsTr("Nieprzeczytane")
            compact: frame.compact
            scale: frame.scale
        }
        Container {
            visible: !frame.compact
            horizontalAlignment: HorizontalAlignment.Fill
            minHeight: 2
            maxHeight: 2
            background: Color.create(appSettings.colors.border)
        }
        ActiveFrameCount {
            count: frame.missed
            icon: "file:///usr/share/icons/ic_phone.png"
            label: qsTr("Nieodebrane")
            compact: frame.compact
            scale: frame.scale
        }
    }
    Label {
        visible: !frame.linked
        horizontalAlignment: HorizontalAlignment.Center
        verticalAlignment: VerticalAlignment.Center
        text: "SignalBerry"
        textStyle.color: Color.create(appSettings.colors.text)
    }
}
