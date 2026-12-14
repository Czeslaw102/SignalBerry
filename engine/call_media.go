package main

import (
	"context"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"net"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/srtp/v3"
	"google.golang.org/protobuf/encoding/protowire"
)

const (
	ringRTCAudioPT    = 102
	ringRTCDataPT     = 101
	ringRTCDataSSRC   = 13
	ringRTCCallerSSRC = 1002
	ringRTCCalleeSSRC = 2002
	callAudioRTPFrame = 2880 // Opus RTP uses a 48 kHz clock, even for 16 kHz PCM.
)

type callMediaConfig struct {
	private        *ecdh.PrivateKey
	caller, callee []byte
	audioProgram   string
	inbound        bool
}

type callMediaPacket struct {
	audio    []byte
	sequence uint16
	accepted bool
	hangup   bool
}

type callMedia struct {
	conn       net.Conn
	tx, rx     *srtp.Context
	incoming   chan callMediaPacket
	audioSeq   uint16
	controlSeq uint32
	audioTime  uint32
	frames     uint32
	octets     uint32
	localSSRC  uint32
	remoteSSRC uint32
	quality    *callQuality
}

func callMediaKeys(private *ecdh.PrivateKey, remote, caller, callee []byte) ([]byte, error) {
	// Signal Desktop omits the EC key type byte from both libsignal identities.
	if len(caller) != 32 || len(callee) != 32 {
		return nil, errors.New("invalid Signal call identity key")
	}
	public, err := ecdh.X25519().NewPublicKey(remote)
	if err != nil {
		return nil, err
	}
	shared, err := private.ECDH(public)
	if err != nil {
		return nil, err
	}
	defer clear(shared)
	info := "Signal_Calling_20200807_SignallingDH_SRTPKey_KDF" + string(caller) + string(callee)
	return hkdf.Key(sha256.New, shared, make([]byte, 32), info, 88)
}

func newCallMedia(conn net.Conn, config *callMediaConfig, remoteKey []byte) (*callMedia, error) {
	keys, err := callMediaKeys(config.private, remoteKey, config.caller, config.callee)
	if err != nil {
		return nil, err
	}
	defer clear(keys)
	const suite = srtp.ProtectionProfileAeadAes256Gcm
	send, receive := keys[:44], keys[44:]
	localSSRC, remoteSSRC := uint32(ringRTCCallerSSRC), uint32(ringRTCCalleeSSRC)
	if config.inbound {
		send, receive = receive, send
		localSSRC, remoteSSRC = remoteSSRC, localSSRC
	}
	tx, err := srtp.CreateContext(send[:32], send[32:], suite)
	if err != nil {
		return nil, err
	}
	rx, err := srtp.CreateContext(receive[:32], receive[32:], suite, srtp.SRTPReplayProtection(128), srtp.SRTCPReplayProtection(128))
	if err != nil {
		return nil, err
	}
	var seed [6]byte
	if _, err := rand.Read(seed[:]); err != nil {
		return nil, err
	}
	return &callMedia{conn: conn, tx: tx, rx: rx, incoming: make(chan callMediaPacket, 16), localSSRC: localSSRC, remoteSSRC: remoteSSRC,
		audioSeq: binary.BigEndian.Uint16(seed[:2]), audioTime: binary.BigEndian.Uint32(seed[2:])}, nil
}

func (m *callMedia) read(ctx context.Context, id uint64) {
	defer close(m.incoming)
	var buf [2048]byte
	bad := 0
	defer func() { diagnose(ctx, "call media reader ended rejected_packets=%d", bad) }()
	for {
		n, err := m.conn.Read(buf[:])
		if err != nil {
			return
		}
		if n < 12 || buf[0]>>6 != 2 {
			continue
		}
		if buf[1] >= 192 && buf[1] <= 223 {
			raw, err := m.rx.DecryptRTCP(nil, buf[:n], nil)
			if err != nil {
				bad++
			}
			if q := m.quality; q != nil {
				if err != nil {
					q.rtcpRejected.Add(1)
				} else {
					q.receiveRTCP(raw, m.localSSRC, time.Now())
				}
			}
			continue
		}
		var arrival time.Time
		if m.quality != nil {
			arrival = time.Now()
		}
		data, err := m.rx.DecryptRTP(nil, buf[:n], nil)
		var decrypt time.Duration
		if m.quality != nil {
			decrypt = time.Since(arrival)
		}
		var packet rtp.Packet
		if err != nil || packet.Unmarshal(data) != nil {
			bad++
			if m.quality != nil {
				m.quality.rtpRejected.Add(1)
			}
			continue
		}
		var event callMediaPacket
		switch {
		case packet.PayloadType == ringRTCDataPT && packet.SSRC == ringRTCDataSSRC:
			event.accepted = callRTPID(ringRTCBytes(packet.Payload, 1)) == id
			event.hangup = callRTPID(ringRTCBytes(packet.Payload, 2)) == id
			if !event.accepted && !event.hangup {
				continue
			}
		case packet.PayloadType == ringRTCAudioPT && packet.SSRC == m.remoteSSRC &&
			len(packet.Payload) > 0 && len(packet.Payload) <= callOpusMaxBytes:
			event.audio, event.sequence = packet.Payload, packet.SequenceNumber
			if q := m.quality; q != nil {
				q.rxMu.Lock()
				q.rx.observe(arrival, packet.SequenceNumber, packet.Timestamp, len(packet.Payload), decrypt)
				q.rxMu.Unlock()
			}
		default:
			continue
		}
		select {
		case m.incoming <- event:
		case <-ctx.Done():
			return
		}
	}
}

func callRTPVarint(dst []byte, field protowire.Number, value uint64) []byte {
	return protowire.AppendVarint(protowire.AppendTag(dst, field, protowire.VarintType), value)
}

func callRTPID(data []byte) uint64 {
	for len(data) != 0 {
		field, kind, n := protowire.ConsumeTag(data)
		if n < 0 {
			return 0
		}
		data = data[n:]
		if field == 1 && kind == protowire.VarintType {
			value, n := protowire.ConsumeVarint(data)
			if n > 0 {
				return value
			}
			return 0
		}
		n = protowire.ConsumeFieldValue(field, kind, data)
		if n < 0 {
			return 0
		}
		data = data[n:]
	}
	return 0
}

func (m *callMedia) sendRTP(header rtp.Header, payload []byte) error {
	packet := rtp.Packet{Header: header, Payload: payload}
	data, err := packet.Marshal()
	if err != nil {
		return err
	}
	q := m.quality
	measure := q != nil && header.PayloadType == ringRTCAudioPT
	var started time.Time
	if measure {
		started = time.Now()
	}
	wire, err := m.tx.EncryptRTP(nil, data, nil)
	if measure {
		now := time.Now()
		q.encrypt.observe(now.Sub(started))
		started = now
	}
	if err != nil {
		return err
	}
	_, err = m.conn.Write(wire)
	if measure {
		q.networkWrite.observe(time.Since(started))
	}
	return err
}

func (m *callMedia) sendAudio(frame []byte, muted bool) error {
	m.audioTime += callAudioRTPFrame
	if muted {
		if m.quality != nil {
			m.quality.mutedFrames++
		}
		return nil
	}
	m.audioSeq++
	err := m.sendRTP(rtp.Header{Version: 2, PayloadType: ringRTCAudioPT, SSRC: m.localSSRC,
		SequenceNumber: m.audioSeq, Timestamp: m.audioTime}, frame)
	if err == nil {
		m.frames++
		m.octets += uint32(len(frame))
	}
	return err
}

func (m *callMedia) sendControl(id uint64, hangup, muted bool) error {
	var control []byte
	message := callRTPVarint(nil, 1, id)
	if hangup {
		control = ringRTCField(nil, 2, message)
	} else {
		var audio uint64
		if !muted {
			audio = 1
		}
		message = callRTPVarint(message, 2, 0) // video_enabled
		message = callRTPVarint(message, 4, audio)
		control = ringRTCField(nil, 3, message)
	}
	return m.sendData(control)
}

func (m *callMedia) sendAccepted(id uint64) error {
	return m.sendData(ringRTCField(nil, 1, callRTPVarint(nil, 1, id)))
}

func (m *callMedia) sendData(control []byte) error {
	m.controlSeq++
	control = callRTPVarint(control, 4, uint64(m.controlSeq))
	return m.sendRTP(rtp.Header{Version: 2, PayloadType: ringRTCDataPT, SSRC: ringRTCDataSSRC,
		SequenceNumber: uint16(m.controlSeq), Timestamp: m.controlSeq}, control)
}

func (m *callMedia) sendReport(now time.Time) error {
	if m.frames == 0 {
		return nil
	}
	ntp := callNTPTime(now)
	report := &rtcp.SenderReport{SSRC: m.localSSRC, NTPTime: ntp, RTPTime: m.audioTime, PacketCount: m.frames, OctetCount: m.octets}
	packet, err := report.Marshal()
	if err != nil {
		return err
	}
	wire, err := m.tx.EncryptRTCP(nil, packet, nil)
	if err == nil {
		_, err = m.conn.Write(wire)
	}
	return err
}
