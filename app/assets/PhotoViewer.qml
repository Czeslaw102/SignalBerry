// Full-screen layout and pinch zoom adapted from HyperBerry (GPL-3.0).
import bb.cascades 1.4

CallPage {
    id: viewer
    property string path
    property variant item
    property variant chat
    property variant photo: path ? bridge.preview(path, 1440, false) : null

    function setAttachment(attachment, conversation) {
        item = attachment
        chat = conversation
        addAction(saveAction, ActionBarPlacement.OnBar)
    }

    attachedObjects: ActionItem {
        id: saveAction
        title: qsTr("Zapisz zdjęcie")
        imageSource: "file:///usr/share/icons/bb_action_save.png"
        onTriggered: if (viewer.chat) viewer.chat.saveFile(viewer.item)
    }

    Container {
        id: frame
        property real width: 0
        property real height: 0
        horizontalAlignment: HorizontalAlignment.Fill
        verticalAlignment: VerticalAlignment.Fill
        background: Color.Black
        layout: DockLayout {}
        attachedObjects: LayoutUpdateHandler {
            onLayoutFrameChanged: {
                frame.width = layoutFrame.width
                frame.height = layoutFrame.height
            }
        }
        ScrollView {
            visible: !!viewer.photo
            horizontalAlignment: HorizontalAlignment.Fill
            verticalAlignment: VerticalAlignment.Fill
            scrollViewProperties {
                scrollMode: ScrollMode.Both
                pinchToZoomEnabled: true
                minContentScale: 1
                maxContentScale: 4
            }
            ImageView {
                preferredWidth: frame.width
                preferredHeight: frame.height
                image: viewer.photo
                scalingMethod: ScalingMethod.AspectFit
                loadEffect: ImageViewLoadEffect.None
            }
        }
        Label {
            visible: !viewer.photo
            horizontalAlignment: HorizontalAlignment.Center
            verticalAlignment: VerticalAlignment.Center
            multiline: true
            text: viewer.item ? qsTr("Podgląd jest niedostępny. Użyj opcji Zapisz zdjęcie.")
                : qsTr("Podgląd zdjęcia jest niedostępny.")
        }
    }
}
