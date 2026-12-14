package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"net"
	"testing"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/srtp/v3"
)

func TestCallQualityObservesRTPGapsAndWrap(t *testing.T) {
	var stats callReceiveQuality
	start := time.Now()
	stats.observe(start, 65534, ^uint32(0)-479, 20, 25*time.Microsecond)
	stats.observe(start.Add(20*time.Millisecond), 65535, 480, 20, 15*time.Microsecond)
	stats.observe(start.Add(60*time.Millisecond), 1, 2400, 20, 35*time.Microsecond)
	stats.observe(start.Add(70*time.Millisecond), 0, 1440, 20, 25*time.Microsecond)
	if stats.packets != 4 || stats.bytes != 80 || stats.gapEvents != 1 || stats.skipped != 1 || stats.reordered != 1 ||
		stats.stepMin != 960 || stats.stepMax != 960 || stats.lastSeq != 1 || stats.gapMax != 40*time.Millisecond ||
		stats.jitterTicks > 0.001 || stats.decrypt.meanUS() != 25 {
		t.Fatalf("unexpected RTP stats: %+v", stats)
	}
	stats.observe(start.Add(100*time.Millisecond), 2, 3360, 20, 25*time.Microsecond)
	if stats.jitterTicks <= 0 {
		t.Fatal("a late packet did not increase the jitter estimate")
	}
}

func TestCallQualityReadsPeerReceptionReport(t *testing.T) {
	now := time.Now()
	last := uint32(callNTPTime(now)>>16) - 16384 // Sent 250 ms ago.
	wire, err := (&rtcp.ReceiverReport{Reports: []rtcp.ReceptionReport{
		{SSRC: 99, FractionLost: 255},
		{SSRC: 42, FractionLost: 16, Jitter: 960, LastSenderReport: last, Delay: 8192},
	}}).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	q := &callQuality{}
	q.receiveRTCP(wire, 42, now)
	q.receiveRTCP([]byte{0xff}, 42, now)
	if q.rx.reports != 1 || q.rx.peerLossPct != 6.25 || q.rx.peerJitterMS != 20 || q.rx.peerRTTMS != 125 ||
		q.rtcpRejected.Load() != 1 {
		t.Fatalf("unexpected RTCP stats: %+v", q.rx)
	}
}

func TestCallMediaAuthenticatesAcceptanceAndAudio(t *testing.T) {
	curve := ecdh.X25519()
	caller, err := curve.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	callee, err := curve.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	config := &callMediaConfig{private: caller, caller: bytes.Repeat([]byte{1}, 32), callee: bytes.Repeat([]byte{2}, 32)}
	conn, peer := net.Pipe()
	defer conn.Close()
	defer peer.Close()
	_ = peer.SetDeadline(time.Now().Add(2 * time.Second))
	media, err := newCallMedia(conn, config, callee.PublicKey().Bytes())
	if err != nil {
		t.Fatal(err)
	}
	keys, err := callMediaKeys(callee, caller.PublicKey().Bytes(), config.caller, config.callee)
	if err != nil {
		t.Fatal(err)
	}
	remote, err := srtp.CreateContext(keys[44:76], keys[76:], srtp.ProtectionProfileAeadAes256Gcm)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	const callID uint64 = 0x8877665544332211
	go media.read(ctx, callID)
	packet := func(pt uint8, ssrc uint32, seq uint16, payload []byte) []byte {
		t.Helper()
		head := rtp.Header{Version: 2, PayloadType: pt, SSRC: ssrc, SequenceNumber: seq}
		raw, err := (&rtp.Packet{Header: head, Payload: payload}).Marshal()
		if err != nil {
			t.Fatal(err)
		}
		wire, err := remote.EncryptRTP(nil, raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		return wire
	}
	offerAccept := ringRTCField(nil, 1, callRTPVarint(nil, 1, callID))
	tampered := packet(ringRTCDataPT, ringRTCDataSSRC, 1, offerAccept)
	tampered[len(tampered)-1] ^= 1
	wrongID := ringRTCField(nil, 1, callRTPVarint(nil, 1, callID+1))
	opus := []byte{0xd8, 0xff, 0xfe}
	for _, wire := range [][]byte{tampered,
		packet(ringRTCDataPT, ringRTCDataSSRC, 2, wrongID),
		packet(ringRTCDataPT, ringRTCDataSSRC, 3, offerAccept),
		packet(ringRTCAudioPT, ringRTCCalleeSSRC, 1, opus),
	} {
		if _, err := peer.Write(wire); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 2 {
		select {
		case event := <-media.incoming:
			if i == 0 && !event.accepted || i == 1 && !bytes.Equal(event.audio, opus) {
				t.Fatal("unexpected authenticated media packet")
			}
		case <-ctx.Done():
			t.Fatal("authenticated media packet not delivered")
		}
	}
	// Muting advances the RTP clock but must keep microphone frames off the wire.
	initialTimestamp := media.audioTime
	if err := media.sendAudio(opus, true); err != nil || media.frames != 0 {
		t.Fatal("muted capture was sent")
	}
	sent := make(chan error, 1)
	go func() { sent <- media.sendAudio(opus, false) }()
	var wire [2048]byte
	n, err := peer.Read(wire[:])
	if err != nil {
		t.Fatal(err)
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	remoteRX, err := srtp.CreateContext(keys[:32], keys[32:44], srtp.ProtectionProfileAeadAes256Gcm)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := remoteRX.DecryptRTP(nil, wire[:n], nil)
	if err != nil {
		t.Fatal(err)
	}
	var outgoing rtp.Packet
	if err := outgoing.Unmarshal(raw); err != nil || outgoing.SSRC != ringRTCCallerSSRC ||
		outgoing.PayloadType != ringRTCAudioPT || outgoing.Timestamp != initialTimestamp+2*callAudioRTPFrame ||
		!bytes.Equal(outgoing.Payload, opus) {
		t.Fatal("outbound Opus did not authenticate with the caller's key")
	}
}
