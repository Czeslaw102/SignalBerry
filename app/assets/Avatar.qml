import bb.cascades 1.4
import "Presentation.js" as Format

Container {
    id: avatar
    property string name
    property string peer
    property string path
    property variant appBridge: null
    property int portraitLimit: 160
    property variant portrait: path && appBridge ? appBridge.preview(path, portraitLimit, true) : null
    property real size: ui.du(7)
    preferredWidth: size
    preferredHeight: size
    minWidth: size
    minHeight: size
    maxWidth: size
    maxHeight: size
    layout: DockLayout {}

    ImageView {
        horizontalAlignment: HorizontalAlignment.Fill
        verticalAlignment: VerticalAlignment.Fill
        imageSource: "asset:///images/card.amd"
        loadEffect: ImageViewLoadEffect.None
        filterColor: Color.create(Format.tileColor(avatar.peer))
    }
    Label {
        horizontalAlignment: HorizontalAlignment.Center
        verticalAlignment: VerticalAlignment.Center
        topMargin: 0
        bottomMargin: 0
        visible: !avatar.portrait
        text: Format.initials(avatar.name)
        textFormat: TextFormat.Plain
        textStyle.fontWeight: FontWeight.W600
        textStyle.color: Color.White
    }
    ImageView {
        visible: !!avatar.portrait
        horizontalAlignment: HorizontalAlignment.Fill
        verticalAlignment: VerticalAlignment.Fill
        image: avatar.portrait
        scalingMethod: ScalingMethod.AspectFill
        loadEffect: ImageViewLoadEffect.None
    }
}
