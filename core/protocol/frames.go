package protocol

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const (
	ProtocolVersion     = 1
	ALPN                = "quictt/1"
	MaxControlFrameSize = 64 * 1024

	FrameIPPacket  byte = 0x01
	FrameNoisePing byte = 0x02
	FrameNoisePong byte = 0x03
	FramePathProbe byte = 0x04

	MsgTypeAuth   = "auth"
	MsgTypeAuthOK = "auth_ok"
	MsgTypeDenied = "denied"
	MsgTypePing   = "ping"
	MsgTypePong   = "pong"
)

type AuthRequest struct {
	Type            string `json:"type"`
	ProtocolVersion int    `json:"protocol_version"`
	DeviceID        string `json:"device_id"`
	Token           string `json:"token"`
	ClientMTU       int    `json:"client_mtu"`
	Mode            string `json:"mode"`
}

type AuthResponse struct {
	Type          string   `json:"type"`
	AssignedIP    string   `json:"assigned_ip"`
	SubnetMask    string   `json:"subnet_mask"`
	DNSServers    []string `json:"dns_servers"`
	MTU           int      `json:"mtu"`
	ServerVersion string   `json:"server_version"`
	KeepaliveSec  int      `json:"keepalive_sec"`
}

type DeniedResponse struct {
	Type    string `json:"type"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type PingMessage struct {
	Type       string `json:"type"`
	Seq        uint64 `json:"seq"`
	ClientTsMs int64  `json:"client_ts_ms"`
}

type PongMessage struct {
	Type          string `json:"type"`
	Seq           uint64 `json:"seq"`
	ClientTsMs    int64  `json:"client_ts_ms"`
	ActiveStreams int    `json:"active_streams"`
}

var (
	errEmptyFrame        = errors.New("protocol: empty control frame")
	errFrameTooLarge     = errors.New("protocol: control frame exceeds max size")
	errInvalidDatagram   = errors.New("protocol: invalid datagram")
	errInvalidIPPacket   = errors.New("protocol: invalid IPv4/IPv6 packet")
	errInvalidNoiseFrame = errors.New("protocol: invalid noise payload")
)

// WriteControlFrame writes a 4-byte big-endian length-prefixed JSON control message.
func WriteControlFrame(w io.Writer, msg any) error {
	raw, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("marshal control frame: %w", err)
	}
	if len(raw) == 0 {
		return errEmptyFrame
	}
	if len(raw) > MaxControlFrameSize {
		return errFrameTooLarge
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(raw)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err = w.Write(raw)
	return err
}

// ReadControlFrame reads a 4-byte big-endian length-prefixed JSON message into dst.
func ReadControlFrame(r io.Reader, dst any) error {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 {
		return errEmptyFrame
	}
	if n > MaxControlFrameSize {
		return errFrameTooLarge
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return err
	}
	if err := json.Unmarshal(buf, dst); err != nil {
		return fmt.Errorf("unmarshal control frame: %w", err)
	}
	return nil
}

// EncodeIPPacket validates an IPv4 or IPv6 packet and prepends FrameIPPacket (0x01).
func EncodeIPPacket(ip []byte) ([]byte, error) {
	if len(ip) < 20 {
		return nil, errInvalidIPPacket
	}
	ver := ip[0] >> 4
	switch ver {
	case 4:
		// minimum IPv4 header already checked (>= 20)
	case 6:
		if len(ip) < 40 {
			return nil, errInvalidIPPacket
		}
	default:
		return nil, errInvalidIPPacket
	}
	out := make([]byte, 1+len(ip))
	out[0] = FrameIPPacket
	copy(out[1:], ip)
	return out, nil
}

// EncodeNoisePing builds a FrameNoisePing (0x02) datagram with 8-byte timestamp + 17..57 random bytes.
func EncodeNoisePing(txUnixMs int64, padLen int) []byte {
	if padLen < 17 {
		padLen = 17
	}
	if padLen > 57 {
		padLen = 57
	}
	out := make([]byte, 1+8+padLen)
	out[0] = FrameNoisePing
	binary.BigEndian.PutUint64(out[1:9], uint64(txUnixMs))
	_, _ = rand.Read(out[9:])
	return out
}

// EncodeNoisePong builds a FrameNoisePong (0x03) datagram with 8-byte echoed timestamp + 17..37 random bytes.
func EncodeNoisePong(echoTxUnixMs int64, padLen int) []byte {
	if padLen < 17 {
		padLen = 17
	}
	if padLen > 37 {
		padLen = 37
	}
	out := make([]byte, 1+8+padLen)
	out[0] = FrameNoisePong
	binary.BigEndian.PutUint64(out[1:9], uint64(echoTxUnixMs))
	_, _ = rand.Read(out[9:])
	return out
}

// EncodePathProbe builds a FramePathProbe (0x04) datagram with probeID + 16 random bytes.
func EncodePathProbe(probeID uint64) []byte {
	out := make([]byte, 1+8+16)
	out[0] = FramePathProbe
	binary.BigEndian.PutUint64(out[1:9], probeID)
	_, _ = rand.Read(out[9:])
	return out
}

// DecodeDatagram splits a QUIC datagram into its 1-byte frame type and payload.
func DecodeDatagram(datagram []byte) (byte, []byte, error) {
	if len(datagram) < 2 {
		return 0, nil, errInvalidDatagram
	}
	return datagram[0], datagram[1:], nil
}

// ParseNoiseTimestamp extracts the int64 millisecond timestamp from a NoisePing or NoisePong payload.
func ParseNoiseTimestamp(payload []byte) (int64, error) {
	if len(payload) < 8 {
		return 0, errInvalidNoiseFrame
	}
	return int64(binary.BigEndian.Uint64(payload[:8])), nil
}
