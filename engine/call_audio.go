package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

const (
	callOpusMaxBytes = 1275
	callSpeakerOff   = 0xff00
	callSpeakerOn    = 0xff01
)

type callAudioDevice struct {
	cancel   context.CancelFunc
	ended    chan struct{}
	capture  <-chan []byte
	playback chan []byte
	route    chan bool
	quality  *callQuality
}

func openCallAudio(parent context.Context, program string, quality *callQuality) (*callAudioDevice, error) {
	ctx, cancel := context.WithCancel(parent)
	var args []string
	if quality != nil {
		args = []string{"--diagnostics"}
	}
	cmd := exec.CommandContext(ctx, program, args...)
	in, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	// Let the helper release both AUDIO_TYPE_VOICE handles before killing it.
	cmd.Cancel = func() error {
		if err := in.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
			return err
		}
		return nil
	}
	cmd.WaitDelay = 1500 * time.Millisecond
	out, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		in.Close()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		in.Close()
		out.Close()
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		cancel()
		in.Close()
		out.Close()
		stderr.Close()
		return nil, err
	}
	frames := make(chan []byte, 4)
	d := &callAudioDevice{cancel: cancel, ended: make(chan struct{}), capture: frames, playback: make(chan []byte, 6), route: make(chan bool, 1), quality: quality}
	logsDone := make(chan struct{})
	go func() {
		defer close(logsDone)
		scanner := bufio.NewScanner(stderr)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "capture ") || strings.HasPrefix(line, "playback ") || strings.HasPrefix(line, "audio shutdown ") ||
				strings.HasPrefix(line, "route ") || strings.HasPrefix(line, "opus ") {
				diagnose(parent, "call audio device %s", line)
			}
		}
	}()
	go func() {
		// Keep draining stdout while native capture joins its worker on EOF.
		for {
			frame, err := readCallAudioFrame(out)
			if err != nil {
				break
			}
			if ctx.Err() != nil {
				continue
			}
			select {
			case frames <- frame:
			default: // Do not build a backlog if the network temporarily stalls.
				if quality != nil {
					quality.captureDrops.Add(1)
				}
			}
		}
		cancel()
		<-logsDone
		err := cmd.Wait()
		diagnose(parent, "call audio helper exited status=%s error=%s", cmd.ProcessState.String(), diagnosticError(err))
		close(frames)
		close(d.ended)
	}()
	go func() {
		for {
			var kind uint16
			var frame []byte
			select {
			case <-ctx.Done():
				return
			case speaker := <-d.route:
				kind = callSpeakerOff
				if speaker {
					kind = callSpeakerOn
				}
			case frame = <-d.playback:
				kind = uint16(len(frame))
			}
			var buffer [callOpusMaxBytes + 2]byte
			binary.BigEndian.PutUint16(buffer[:2], kind)
			copy(buffer[2:], frame)
			var started time.Time
			if quality != nil {
				started = time.Now()
			}
			if _, err := in.Write(buffer[:2+len(frame)]); err != nil {
				cancel()
				return
			}
			if quality != nil {
				duration := time.Since(started).Microseconds()
				// This goroutine is the only writer.
				if duration > quality.pipeWriteMaxUS.Load() {
					quality.pipeWriteMaxUS.Store(duration)
				}
			}
		}
	}()
	return d, nil
}

func readCallAudioFrame(r io.Reader) ([]byte, error) {
	var header [2]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err
	}
	length := int(binary.BigEndian.Uint16(header[:]))
	if length < 1 || length > callOpusMaxBytes {
		return nil, errors.New("invalid Opus frame length")
	}
	frame := make([]byte, length)
	_, err := io.ReadFull(r, frame)
	return frame, err
}

func (d *callAudioDevice) close() {
	d.cancel()
	<-d.ended
}

func (d *callAudioDevice) play(frame []byte) {
	select {
	case d.playback <- frame:
	default: // Preserve real-time playback during an overrun.
		select {
		case <-d.playback:
			if d.quality != nil {
				d.quality.playbackDrops.Add(1)
			}
		default:
		}
		d.playback <- frame
	}
}

func (d *callAudioDevice) setSpeaker(on bool) {
	select {
	case <-d.route:
	default:
	}
	d.route <- on
}
