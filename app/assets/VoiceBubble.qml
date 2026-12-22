// Voice layout and waveform gestures adapted from HyperBerry (GPL-3.0).
import bb.cascades 1.4
import "Presentation.js" as Format

Container {
    id: bubble
    property variant chat
    property variant item
    property variant appBridge
    property variant colors
    property int textScale: 100
    property alias stamp: timestamp.sourceComponent
    property bool showStamp: false
    property string fileId: item && item.file ? String(item.file) : ""
    property bool current: !!chat && !!fileId && chat.voicePlaying === fileId
    property bool loading: !!chat && !!fileId && chat.voiceLoading === fileId
    property variant audio: item ? (chat && fileId ? chat.voiceDetails[fileId] || item.audio : item.audio) : null
    property real lengthMs: current && chat.voiceDuration > 0 ? chat.voiceDuration : audio ? (audio.duration || 0) * 1000 : 0
    property bool playable: !!chat && chat.voiceAvailable && !!fileId && !loading && !chat.panelKind
    property bool paused: current && chat.voicePaused
    property real playbackFraction: current && lengthMs > 0 ? clamp(chat.voicePosition / lengthMs) : 0
    property bool scrubbing: false
    property bool moved: false
    property bool holdingThumb: false
    property real fraction: scrubbing && (moved || holdingThumb) ? fingerFraction : playbackFraction
    property real fingerFraction: 0
    property int playedBars: Math.ceil(32 * fraction)
    property real waveWidth: 0
    property real thumbSize: ui.du(2.2)
    property real seekSpan: Math.max(0, waveWidth - thumbSize)
    property real grabOffset: 0
    property real downX: 0
    property real downY: 0
    property real waveLeft: 0
    property real downAt: 0

    layout: StackLayout { orientation: LayoutOrientation.LeftToRight }
    onFileIdChanged: resetScrub()
    onPlayableChanged: if (!playable) resetScrub()

    function clamp(value) {
        return Math.max(0, Math.min(1, value))
    }

    function resetScrub() {
        scrubbing = false
        moved = false
        holdingThumb = false
        grabOffset = 0
    }

    function positionAt(windowX) {
        return seekSpan > 0 ? clamp((windowX - waveLeft - thumbSize / 2 - grabOffset) / seekSpan) : 0
    }

    function touchWave(event) {
        if (event.isDown()) {
            if (!playable || seekSpan <= 0) return
            downX = event.windowX
            downY = event.windowY
            waveLeft = downX - event.localX
            downAt = Date.now()
            moved = false
            var thumbCenter = thumbSize / 2 + playbackFraction * seekSpan
            // Keep the point under the finger fixed when the thumb is grabbed off-centre.
            var distance = event.localX - thumbCenter
            holdingThumb = Math.abs(distance) <= ui.du(2.2)
            grabOffset = holdingThumb ? distance : 0
            fingerFraction = holdingThumb ? playbackFraction : positionAt(downX)
            scrubbing = true
        } else if (scrubbing && event.isMove()) {
            if (!moved) {
                var dx = Math.abs(event.windowX - downX)
                var dy = Math.abs(event.windowY - downY)
                if (Math.max(dx, dy) <= ui.du(holdingThumb ? 0.45 : 1)) return
                if (dy > dx) {
                    resetScrub()
                    return
                }
                moved = true
            }
            fingerFraction = positionAt(event.windowX)
        } else if (scrubbing && (event.isUp() || event.isCancel())) {
            // The list can cancel a release after a horizontal drag. A long
            // press or a vertical scroll must not start or seek a recording.
            var seek = moved || (!holdingThumb && event.isUp() && Date.now() - downAt < 500)
            var target = event.isUp() ? positionAt(event.windowX) : fingerFraction
            resetScrub()
            if (seek && playable) chat.playVoice(item, target)
        }
    }

    Container {
        preferredWidth: ui.du(8)
        preferredHeight: ui.du(8)
        minWidth: preferredWidth
        minHeight: preferredHeight
        verticalAlignment: VerticalAlignment.Center
        layout: DockLayout {}
        IconAction {
            size: ui.du(8)
            iconScale: 1
            visible: !bubble.loading
            enabled: bubble.playable
            title: bubble.current && !bubble.paused ? qsTr("Wstrzymaj nagranie") : qsTr("Odtwórz nagranie")
            icon: bubble.current && !bubble.paused ? "asset:///images/pause.png" : "asset:///images/play.png"
            onTriggered: bubble.chat.playVoice(bubble.item, -1)
        }
        ActivityIndicator {
            horizontalAlignment: HorizontalAlignment.Center
            verticalAlignment: VerticalAlignment.Center
            preferredWidth: ui.du(7)
            running: bubble.loading
            visible: running
        }
    }
    Container {
        layoutProperties: StackLayoutProperties { spaceQuota: 1 }
        verticalAlignment: VerticalAlignment.Center
        leftMargin: ui.du(1.2)
        Container {
            id: wave
            property variant artwork: bubble.appBridge ? bubble.appBridge.voiceWaveform(bubble.audio ? bubble.audio.wave || "" : "",
                bubble.playedBars, bubble.colors.muted, bubble.colors.link) : null
            horizontalAlignment: HorizontalAlignment.Fill
            minHeight: ui.du(5)
            preferredHeight: ui.du(5)
            layout: DockLayout {}
            accessibility.name: qsTr("Przewiń nagranie")
            attachedObjects: LayoutUpdateHandler { onLayoutFrameChanged: bubble.waveWidth = layoutFrame.width }
            onTouch: bubble.touchWave(event)
            ImageView {
                visible: !!wave.artwork
                horizontalAlignment: HorizontalAlignment.Fill
                verticalAlignment: VerticalAlignment.Fill
                preferredWidth: Math.max(1, bubble.preferredWidth - ui.du(9.2))
                preferredHeight: ui.du(5)
                scalingMethod: ScalingMethod.Fill
                loadEffect: ImageViewLoadEffect.None
                touchPropagationMode: TouchPropagationMode.None
                image: wave.artwork
            }
            Container {
                visible: !wave.artwork
                horizontalAlignment: HorizontalAlignment.Fill
                verticalAlignment: VerticalAlignment.Center
                preferredHeight: ui.du(0.35)
                touchPropagationMode: TouchPropagationMode.None
                background: Color.create(bubble.colors.muted)
            }
            ImageView {
                visible: bubble.seekSpan > 0
                opacity: bubble.playable ? 1 : 0.5
                horizontalAlignment: HorizontalAlignment.Left
                verticalAlignment: VerticalAlignment.Center
                preferredWidth: bubble.thumbSize
                preferredHeight: bubble.thumbSize
                translationX: bubble.fraction * bubble.seekSpan
                imageSource: "asset:///images/voice_seek_thumb.png"
                scalingMethod: ScalingMethod.AspectFit
                loadEffect: ImageViewLoadEffect.None
                touchPropagationMode: TouchPropagationMode.None
                attachedObjects: ImplicitAnimationController {
                    propertyName: "translationX"
                    enabled: false
                }
            }
        }
        Container {
            horizontalAlignment: HorizontalAlignment.Fill
            topMargin: ui.du(0.25)
            layout: StackLayout { orientation: LayoutOrientation.LeftToRight }
            ImageView {
                verticalAlignment: VerticalAlignment.Center
                preferredWidth: ui.du(2.7)
                preferredHeight: ui.du(2.7)
                imageSource: "asset:///images/voice_record.png"
                scalingMethod: ScalingMethod.AspectFit
                filterColor: Color.create(bubble.current ? bubble.colors.link : bubble.colors.muted)
                loadEffect: ImageViewLoadEffect.None
            }
            Label {
                layoutProperties: StackLayoutProperties { spaceQuota: 1 }
                verticalAlignment: VerticalAlignment.Center
                leftMargin: ui.du(0.45)
                topMargin: 0
                bottomMargin: 0
                text: bubble.lengthMs > 0
                    ? Format.audioClock(bubble.current || (bubble.scrubbing && bubble.moved) ? bubble.fraction * bubble.lengthMs : bubble.lengthMs)
                    : bubble.current ? Format.audioClock(bubble.chat.voicePosition) : qsTr("Wiadomość głosowa")
                textFormat: TextFormat.Plain
                textStyle.fontSize: FontSize.PercentageValue
                textStyle.fontSizeValue: 0.76 * bubble.textScale
                textStyle.color: Color.create(bubble.colors.tick)
            }
            ControlDelegate {
                id: timestamp
                delegateActive: bubble.showStamp
                verticalAlignment: VerticalAlignment.Center
            }
        }
    }
}
