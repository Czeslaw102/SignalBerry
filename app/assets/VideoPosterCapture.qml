// Silent, bounded preview using the same BlackBerry decoder as the player.
import bb.cascades 1.4
import bb.multimedia 1.4
import signalberry 1.0

Container {
    id: capture
    visible: false
    property string job
    property int lastAttempt: -1
    property bool decoding: false
    property string pendingJPEG
    signal completed(string path, string jpeg)

    function start(path) {
        cancel()
        job = path
        lastAttempt = -1
        deadline.start()
        startPlayer()
    }

    function startPlayer() {
        if (!job || decoding || !surface.windowGroup) return
        decoding = true
        if (bridge.playVideo(player, job, true) !== 0) finish("")
    }

    function cancel() {
        if (!job) return
        job = ""
        deadline.stop()
        captureTimer.stop()
        finishTimer.stop()
        if (decoding) {
            decoding = false
            bridge.videoError("reset-poster", 0)
            player.reset()
        }
    }

    function finish(jpeg) {
        if (!job) return
        var path = job
        cancel()
        completed(path, jpeg)
    }

    function scheduleFinish(jpeg) {
        if (!job || finishTimer.active) return
        pendingJPEG = jpeg
        finishTimer.start()
    }

    function readFrame() {
        if (!job || !surface.boundToWindow || player.position <= 0 || player.position === lastAttempt)
            return
        lastAttempt = player.position
        var jpeg = bridge.captureVideoFrame(surface, player.videoDimensions)
        if (jpeg) finish(jpeg)
    }

    ForeignWindowControl {
        id: surface
        windowId: bridge.newVideoWindowId(true)
        onWindowGroupChanged: capture.startPlayer()
        visible: false
        updatedProperties: WindowProperty.Visible
    }

    attachedObjects: [
        PollTimer { id: deadline; singleShot: true; interval: 2600; onTimeout: capture.finish("") },
        PollTimer { id: finishTimer; singleShot: true; interval: 0; onTimeout: capture.finish(capture.pendingJPEG) },
        PollTimer { id: captureTimer; singleShot: true; interval: 0; onTimeout: capture.readFrame() },
        MediaPlayer {
            id: player
            videoOutput: VideoOutput.PrimaryDisplay
            windowId: surface.windowId
            windowGroupId: surface.windowGroup
            statusInterval: 200
            onPositionChanged: if (capture.job && player.position > 0 && !captureTimer.active)
                captureTimer.start()
            onPlaybackCompleted: capture.scheduleFinish("")
            onError: {
                bridge.videoError("preview-error", Number(mediaError))
                capture.scheduleFinish("")
            }
        }
    ]
}
