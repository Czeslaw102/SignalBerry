package main

import (
	"context"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/rtcp"
)

const callQualityInterval = 5 * time.Second
const callRTPClock = 48000

type callTiming struct {
	count int
	total time.Duration
	peak  time.Duration
}

func (m *callTiming) observe(d time.Duration) {
	m.count++
	m.total += d
	m.peak = max(m.peak, d)
}

func (m callTiming) meanUS() int64 {
	if m.count == 0 {
		return 0
	}
	return (m.total / time.Duration(m.count)).Microseconds()
}

type callReceiveQuality struct {
	packets, bytes, gapEvents, skipped, reordered int
	gapMax                                        time.Duration
	stepMin, stepMax                              uint32
	lastArrival                                   time.Time
	lastSeq                                       uint16
	lastTimestamp                                 uint32
	jitterTicks                                   float64
	decrypt                                       callTiming
	reports                                       int
	peerLossPct, peerJitterMS, peerRTTMS          float64
}

func (r *callReceiveQuality) observe(arrival time.Time, seq uint16, stamp uint32, size int, decrypt time.Duration) {
	r.packets++
	r.bytes += size
	r.decrypt.observe(decrypt)
	if !r.lastArrival.IsZero() {
		distance := int16(seq - r.lastSeq)
		if distance <= 0 {
			r.reordered++
			return
		}
		gap := arrival.Sub(r.lastArrival)
		r.gapMax = max(r.gapMax, gap)
		step := stamp - r.lastTimestamp // RTP timestamp wrap is intentional.
		if distance > 1 {
			r.gapEvents++
			r.skipped += int(distance) - 1
		} else if step > 0 && step <= callRTPClock {
			if r.stepMin == 0 || step < r.stepMin {
				r.stepMin = step
			}
			r.stepMax = max(r.stepMax, step)
		}
		delta := math.Abs(gap.Seconds()*callRTPClock - float64(step))
		r.jitterTicks += (delta - r.jitterTicks) / 16
	}
	r.lastSeq, r.lastTimestamp, r.lastArrival = seq, stamp, arrival
}

type callQuality struct {
	logs                           chan callQualitySnapshot
	logsDone                       chan struct{}
	rxMu                           sync.Mutex
	rx                             callReceiveQuality
	rtpRejected, rtcpRejected      atomic.Uint64
	captureDrops, playbackDrops    atomic.Uint64
	pipeWriteMaxUS                 atomic.Int64
	encrypt, networkWrite          callTiming
	mutedFrames, concealmentFrames int
}

func newCallQuality(ctx context.Context, agent *ice.Agent) *callQuality {
	d, _ := ctx.Value(diagnosticsKey{}).(*serviceDiagnostics)
	if d == nil || uiSetting(d.dataDir, "collectLogs") != "true" {
		return nil
	}
	q := &callQuality{logs: make(chan callQualitySnapshot, 2), logsDone: make(chan struct{})}
	go func() {
		defer close(q.logsDone)
		for snapshot := range q.logs {
			snapshot.write(ctx, agent)
		}
	}()
	return q
}

func (q *callQuality) close() {
	close(q.logs)
	timer := time.NewTimer(300 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-q.logsDone:
	case <-timer.C:
	}
}

func (q *callQuality) receiveRTCP(raw []byte, localSSRC uint32, now time.Time) {
	packets, err := rtcp.Unmarshal(raw)
	if err != nil {
		q.rtcpRejected.Add(1)
		return
	}
	for _, packet := range packets {
		var reports []rtcp.ReceptionReport
		switch p := packet.(type) {
		case *rtcp.ReceiverReport:
			reports = p.Reports
		case *rtcp.SenderReport:
			reports = p.Reports
		}
		for _, report := range reports {
			if report.SSRC != localSSRC {
				continue
			}
			rtt := -1.0
			if report.LastSenderReport != 0 {
				elapsed := uint32(callNTPTime(now)>>16) - report.LastSenderReport - report.Delay
				if elapsed <= 60<<16 {
					rtt = float64(elapsed) * 1000 / 65536
				}
			}
			q.rxMu.Lock()
			q.rx.reports++
			q.rx.peerLossPct = float64(report.FractionLost) * 100 / 256
			q.rx.peerJitterMS = float64(report.Jitter) * 1000 / callRTPClock
			q.rx.peerRTTMS = rtt
			q.rxMu.Unlock()
		}
	}
}

func callNTPTime(now time.Time) uint64 {
	return uint64(now.Unix()+2208988800)<<32 | (uint64(now.Nanosecond())<<32)/1000000000
}

type callQualitySnapshot struct {
	phase                                   string
	since                                   time.Duration
	rx                                      callReceiveQuality
	txPackets, txBytes                      uint32
	rtpRejected, rtcpRejected               uint64
	captureDrops, playbackDrops             uint64
	captureQueued, playbackQueued, rxQueued int
	pipeWriteMaxUS                          int64
	encrypt, networkWrite                   callTiming
	mutedFrames, concealmentFrames          int
}

// Counts and peaks are cumulative so the final lines also cover short calls.
func (q *callQuality) report(phase string, since time.Duration, m *callMedia, audio *callAudioDevice) {
	q.rxMu.Lock()
	rx := q.rx
	q.rxMu.Unlock()
	s := callQualitySnapshot{
		phase: phase, since: since, rx: rx, txPackets: m.frames, txBytes: m.octets,
		rtpRejected: q.rtpRejected.Load(), rtcpRejected: q.rtcpRejected.Load(),
		captureDrops: q.captureDrops.Load(), playbackDrops: q.playbackDrops.Load(),
		captureQueued: len(audio.capture), playbackQueued: len(audio.playback), rxQueued: len(m.incoming), pipeWriteMaxUS: q.pipeWriteMaxUS.Load(),
		encrypt: q.encrypt, networkWrite: q.networkWrite, mutedFrames: q.mutedFrames, concealmentFrames: q.concealmentFrames,
	}
	if phase == "end" {
		select {
		case q.logs <- s:
			return
		default:
		}
		select {
		case <-q.logs:
		default:
		}
		q.logs <- s
		return
	}
	// Disk and ICE statistics must not block the frame loop.
	select {
	case q.logs <- s:
	default:
	}
}

func (s callQualitySnapshot) write(ctx context.Context, agent *ice.Agent) {
	rx := s.rx
	iceRTT := -1.0
	if pair, ok := agent.GetSelectedCandidatePairStats(); ok && pair.CurrentRoundTripTime > 0 {
		iceRTT = pair.CurrentRoundTripTime * 1000
	}
	peerLoss, peerJitter, peerRTT := -1.0, -1.0, -1.0
	if rx.reports != 0 {
		peerLoss, peerJitter, peerRTT = rx.peerLossPct, rx.peerJitterMS, rx.peerRTTMS
	}
	diagnose(ctx, "call quality network phase=%s elapsed_ms=%d tx_packets=%d tx_payload_bytes=%d rx_packets=%d rx_payload_bytes=%d rx_gap_events=%d rx_skipped=%d rx_reordered=%d rx_gap_max_ms=%d rx_step_min_ms=%.1f rx_step_max_ms=%.1f rx_jitter_ms=%.1f rtp_rejected=%d rtcp_rejected=%d ice_rtt_ms=%.1f peer_reports=%d peer_loss_pct=%.2f peer_jitter_ms=%.1f peer_rtt_ms=%.1f",
		s.phase, s.since.Milliseconds(), s.txPackets, s.txBytes, rx.packets, rx.bytes, rx.gapEvents, rx.skipped, rx.reordered, rx.gapMax.Milliseconds(),
		float64(rx.stepMin)*1000/callRTPClock, float64(rx.stepMax)*1000/callRTPClock, rx.jitterTicks*1000/callRTPClock,
		s.rtpRejected, s.rtcpRejected, iceRTT, rx.reports, peerLoss, peerJitter, peerRTT)
	diagnose(ctx, "call quality pipeline phase=%s muted_frames=%d concealment_frames=%d capture_drops=%d playback_drops=%d capture_queue=%d playback_queue=%d rx_queue=%d playback_pipe_us_max=%d srtp_encrypt_us_avg=%d srtp_encrypt_us_max=%d srtp_decrypt_us_avg=%d srtp_decrypt_us_max=%d socket_write_us_avg=%d socket_write_us_max=%d",
		s.phase, s.mutedFrames, s.concealmentFrames, s.captureDrops, s.playbackDrops, s.captureQueued, s.playbackQueued, s.rxQueued, s.pipeWriteMaxUS,
		s.encrypt.meanUS(), s.encrypt.peak.Microseconds(), rx.decrypt.meanUS(), rx.decrypt.peak.Microseconds(), s.networkWrite.meanUS(), s.networkWrite.peak.Microseconds())
}
