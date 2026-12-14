// Native video surface adapted from HyperBerry (GPL-3.0).
import bb.cascades 1.4
import bb.multimedia 1.4
import signalberry 1.0

CallPage {
    id: viewer
    property variant navigator
    property variant chat
    property variant item
    property string path
    property variant posterImage
    property bool frameReady: false
    property bool needsPoster: false
    property bool ready: false
    property bool started: false
    property real lastCapture: -200
    property int captureAttempts: 0
    property bool showPoster: !!posterImage && (!surface.boundToWindow || !frameReady || ended || failed)
    property real ratio: 0.75
    property bool noPeek: true
    property bool active: !!navigator && navigator.top === viewer && navigator.foreground
    property bool playing: player.mediaState === MediaState.Started
    property bool failed: false
    property bool ended: false
    property real progress: ended ? 1 : player.duration > 0 ? Math.min(1, player.position / player.duration) : 0

    function startPlayback() {
        ready = true
        beginPlayback()
    }

    function beginPlayback() {
        if (!ready || started || !active || !surface.windowGroup) return
        started = true
        frameReady = false
        failed = bridge.playVideo(player, path, false) !== 0
    }

    function releasePlayback() {
        ready = false
        captureTimer.stop()
        if (!started) return
        started = false
        bridge.videoError("reset-view", 0)
        player.reset()
    }

    function keepFrame() {
        var position = player.position
        if (!active || !needsPoster || !surface.boundToWindow || captureAttempts >= 4 ||
                position <= 0 || position - lastCapture < 200)
            return
        lastCapture = position
        captureAttempts += 1
        var jpeg = bridge.captureVideoFrame(surface, player.videoDimensions)
        if (jpeg && chat && chat.keepVideoPoster(item, jpeg)) needsPoster = false
    }

    function clock(value) {
        var seconds = Math.max(0, Math.floor(value / 1000))
        return Math.floor(seconds / 60) + ":" + ("0" + seconds % 60).slice(-2)
    }

    onActiveChanged: {
        if (active) beginPlayback()
        else if (navigator && navigator.top !== viewer) releasePlayback()
        else if (playing) player.pause()
    }

    attachedObjects: [
        PollTimer { id: captureTimer; singleShot: true; interval: 0; onTimeout: viewer.keepFrame() },
        MediaPlayer {
            id: player
            videoOutput: VideoOutput.PrimaryDisplay
            windowId: surface.windowId
            windowGroupId: surface.windowGroup
            statusInterval: 250
            onPositionChanged: {
                if (player.position > 0 && !viewer.ended) {
                    viewer.frameReady = true
                    if (viewer.needsPoster && !captureTimer.active) captureTimer.start()
                }
            }
            onPlaybackCompleted: viewer.ended = true
            onVideoDimensionsChanged: {
                if (videoDimensions.width > 0 && videoDimensions.height > 0)
                    viewer.ratio = videoDimensions.height / videoDimensions.width
            }
            onError: if (viewer.started) {
                viewer.failed = true
                bridge.videoError("error", Number(mediaError))
            }
        }
    ]

    actions: ActionItem {
        title: qsTr("Zapisz film")
        imageSource: "file:///usr/share/icons/bb_action_save.png"
        onTriggered: if (viewer.chat) viewer.chat.saveFile(viewer.item)
    }

    Container {
        horizontalAlignment: HorizontalAlignment.Fill
        verticalAlignment: VerticalAlignment.Fill
        background: Color.Black

        Container {
            horizontalAlignment: HorizontalAlignment.Fill
            layoutProperties: StackLayoutProperties { spaceQuota: 1 }
            layout: DockLayout {}
            attachedObjects: LayoutUpdateHandler { id: area }

            ForeignWindowControl {
                id: surface
                visible: boundToWindow && !viewer.failed && !viewer.ended
                windowId: bridge.newVideoWindowId(false)
                onWindowGroupChanged: viewer.beginPlayback()
                horizontalAlignment: HorizontalAlignment.Center
                verticalAlignment: VerticalAlignment.Center
                property real fit: Math.min(area.layoutFrame.width, area.layoutFrame.height / viewer.ratio)
                preferredWidth: fit
                preferredHeight: fit * viewer.ratio
                updatedProperties: WindowProperty.Size | WindowProperty.Position | WindowProperty.Visible
            }

            // Binding to the native window can happen before it has shown a frame.
            ImageView {
                visible: viewer.showPoster
                horizontalAlignment: HorizontalAlignment.Center
                verticalAlignment: VerticalAlignment.Center
                preferredWidth: area.layoutFrame.width
                preferredHeight: area.layoutFrame.height
                scalingMethod: ScalingMethod.AspectFit
                loadEffect: ImageViewLoadEffect.None
                image: viewer.posterImage
            }

            Container {
                visible: viewer.failed
                horizontalAlignment: HorizontalAlignment.Center
                verticalAlignment: VerticalAlignment.Center
                Label {
                    horizontalAlignment: HorizontalAlignment.Center
                    multiline: true
                    text: qsTr("Film nie uruchomił się w SignalBerry.")
                    textStyle.textAlign: TextAlign.Center
                    textStyle.color: Color.White
                }
                Button {
                    horizontalAlignment: HorizontalAlignment.Center
                    text: qsTr("Odtwarzacz systemowy")
                    onClicked: if (!bridge.openSystemVideo(viewer.path)) viewer.navigator.showSystemVideoError()
                }
            }
        }

        Container {
            visible: !viewer.failed
            horizontalAlignment: HorizontalAlignment.Fill
            leftPadding: ui.du(2)
            rightPadding: ui.du(2)

            Container {
                id: seek
                horizontalAlignment: HorizontalAlignment.Fill
                preferredHeight: ui.du(5)
                layout: DockLayout {}
                attachedObjects: LayoutUpdateHandler { id: track }
                gestureHandlers: TapHandler {
                    onTapped: if (player.duration > 0 && track.layoutFrame.width > 0) {
                        viewer.ended = false
                        player.seekTime(Math.round(player.duration *
                            Math.max(0, Math.min(1, event.x / track.layoutFrame.width))))
                    }
                }
                Container {
                    horizontalAlignment: HorizontalAlignment.Fill
                    verticalAlignment: VerticalAlignment.Center
                    preferredHeight: ui.du(0.55)
                    background: Color.create("#47617E")
                }
                Container {
                    verticalAlignment: VerticalAlignment.Center
                    preferredHeight: ui.du(0.55)
                    preferredWidth: track.layoutFrame.width * viewer.progress
                    background: Color.create("#90BFFF")
                }
            }

            Container {
                layout: StackLayout { orientation: LayoutOrientation.LeftToRight }
                IconAction {
                    title: viewer.playing ? qsTr("Wstrzymaj") : qsTr("Odtwórz")
                    icon: viewer.playing ? "asset:///images/pause.png" : "asset:///images/play.png"
                    emphasized: true
                    onTriggered: {
                        if (viewer.playing) player.pause()
                        else {
                            if (viewer.ended) viewer.frameReady = false
                            viewer.ended = false
                            var code = Number(player.play())
                            viewer.failed = code !== 0
                            bridge.videoError("resume", code)
                        }
                    }
                }
                Label {
                    verticalAlignment: VerticalAlignment.Center
                    leftMargin: ui.du(1)
                    text: viewer.clock(player.position) + " / " + viewer.clock(player.duration)
                    textStyle.color: Color.White
                }
            }
        }
    }
}
