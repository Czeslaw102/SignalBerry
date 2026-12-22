// Recorder adapted from HyperBerry by Andrea Faggin (GPL-3.0).
import bb.multimedia 1.4

AudioRecorder {
    id: recorder
    property string path
    property bool recording: false
    signal failed()
    signal finished(string file, real milliseconds)
    statusInterval: 200
    onRecordingChanged: bridge.keepVoiceRecorderAwake(recording)

    function start() {
        if (recording) return
        path = bridge.voiceRecordingPath()
        if (!path) {
            failed()
            return
        }
        outputUrl = "file://" + path
        if (record() !== MediaError.None) {
            discard()
            failed()
            return
        }
        recording = true
    }

    function finish() {
        if (!recording) return
        var elapsed = Number(duration) || 0
        var file = path
        recording = false
        path = ""
        reset()
        if (elapsed >= 1000) finished(file, elapsed)
        else bridge.discardVoiceRecording(file)
    }

    function discard() {
        var file = path
        path = ""
        if (recording || file) {
            recording = false
            reset()
        }
        if (file) bridge.discardVoiceRecording(file)
    }

    onError: if (recording) {
        discard()
        failed()
    }
}
