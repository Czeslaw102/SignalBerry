// Single player per chat, adapted from HyperBerry (GPL-3.0).
import bb.multimedia 1.4

MediaPlayer {
    id: player
    property string playingFile
    property variant seekWatchdog
    property real metadataMs: 0
    property real positionMs: Math.max(0, Number(position) || 0)
    property real durationMs: Math.max(0, Number(duration) || 0) || metadataMs
    property real pendingFraction: -1
    property real seekTargetMs: -1
    property bool attemptingSeek: false
    property real shownPositionMs: seekTargetMs >= 0 ? seekTargetMs
        : pendingFraction >= 0 && durationMs > 0 ? pendingFraction * durationMs : positionMs
    property bool paused: mediaState === MediaState.Paused
    signal failed()
    signal seekFailed()
    statusInterval: 100

    function clearSeek() {
        pendingFraction = -1
        seekTargetMs = -1
        if (seekWatchdog) seekWatchdog.stop()
    }

    function clear() {
        clearSeek()
        metadataMs = 0
        if (!playingFile) return
        playingFile = ""
        reset()
    }

    function startVoice(file, path, fraction, lengthMs) {
        clear()
        sourceUrl = "file://" + path
        metadataMs = lengthMs
        playingFile = file
        if (play() !== MediaError.None) {
            clear()
            failed()
        } else if (fraction >= 0 && playingFile) {
            seekFraction(fraction)
        }
    }

    function seekFraction(fraction) {
        if (!playingFile || !isFinite(fraction)) return
        pendingFraction = Math.max(0, Math.min(1, fraction))
        seekTargetMs = -1
        if (seekWatchdog) seekWatchdog.start()
        applySeek()
    }

    function applySeek() {
        if (!playingFile || attemptingSeek || pendingFraction < 0 || durationMs <= 0 ||
                (mediaState !== MediaState.Started && mediaState !== MediaState.Paused)) return
        var fraction = pendingFraction
        var at = Math.max(0, Math.min(Math.ceil(durationMs) - 1, Math.round(fraction * durationMs)))
        // Set the preview before seeking: the renderer can report the new position immediately.
        pendingFraction = -1
        seekTargetMs = at
        attemptingSeek = true
        var result = seekTime(at)
        attemptingSeek = false
        if (result !== MediaError.None) {
            seekTargetMs = -1
            pendingFraction = fraction
        }
    }

    function seekTimedOut() {
        var failedToSeek = pendingFraction >= 0 || seekTargetMs >= 0
        clearSeek()
        if (failedToSeek && playingFile) seekFailed()
    }

    onPositionMsChanged: {
        if (seekTargetMs >= 0 && Math.abs(positionMs - seekTargetMs) <= 350) clearSeek()
        if (seekable) applySeek()
    }
    onSeekableChanged: applySeek()
    onDurationMsChanged: applySeek()
    onMediaStateChanged: applySeek()
    onPlaybackCompleted: clear()
    onError: if (playingFile && !attemptingSeek) {
        if ((pendingFraction >= 0 || seekTargetMs >= 0) && (mediaError === MediaError.InvalidState ||
                mediaError === MediaError.InvalidParameter || mediaError === MediaError.UnsupportedOperation ||
                mediaError === MediaError.CommandFailed)) return
        clear()
        failed()
    }
}
