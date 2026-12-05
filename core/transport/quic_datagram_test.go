package transport

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"

	"github.com/EndlessAstro/QUICTT/core/protocol"
	"github.com/quic-go/quic-go"
)

func TestQUICConfigSupports1280ByteIPPacketImmediately(t *testing.T) {
	cert, pin, err := GenerateSelfSignedCert()
	if err != nil {
		t.Fatalf("GenerateSelfSignedCert: %v", err)
	}
	srvTLS := ServerTLSConfig(cert)

	srvSock, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("ListenUDP: %v", err)
	}
	defer srvSock.Close()

	srvTr := &quic.Transport{Conn: srvSock}
	defer srvTr.Close()

	ln, err := srvTr.Listen(srvTLS, QUICConfig())
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()

	receivedCh := make(chan []byte, 1)
	errCh := make(chan error, 1)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	go func() {
		qConn, err := ln.Accept(ctx)
		if err != nil {
			errCh <- err
			return
		}
		stream, err := qConn.AcceptStream(ctx)
		if err != nil {
			errCh <- err
			return
		}
		var req protocol.AuthRequest
		if err := protocol.ReadControlFrame(stream, &req); err != nil {
			errCh <- err
			return
		}
		if err := protocol.WriteControlFrame(stream, protocol.AuthResponse{
			Type:       protocol.MsgTypeAuthOK,
			AssignedIP: "10.77.0.2",
			SubnetMask: "255.255.255.0",
			MTU:        1280,
		}); err != nil {
			errCh <- err
			return
		}
		_ = stream.Close()

		for {
			dgram, err := qConn.ReceiveDatagram(ctx)
			if err != nil {
				errCh <- err
				return
			}
			ft, payload, err := protocol.DecodeDatagram(dgram)
			if err == nil && ft == protocol.FrameIPPacket {
				receivedCh <- payload
				return
			}
		}
	}()

	cliSock, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("cli ListenUDP: %v", err)
	}
	defer cliSock.Close()

	cliTLS, err := ClientTLSConfig(pin)
	if err != nil {
		t.Fatalf("ClientTLSConfig: %v", err)
	}

	sess, err := DialSession(
		ctx,
		1,
		cliSock,
		cliSock,
		srvSock.LocalAddr(),
		cliTLS,
		protocol.AuthRequest{DeviceID: "test", ClientMTU: 1280, Mode: "direct"},
	)
	if err != nil {
		t.Fatalf("DialSession: %v", err)
	}
	defer sess.Close()

	// Build a full 1280-byte IPv4 packet and send immediately after handshake.
	pkt := make([]byte, 1280)
	pkt[0] = 0x45
	pkt[2] = byte(1280 >> 8)
	pkt[3] = byte(1280 & 0xff)
	copy(pkt[12:16], []byte{10, 77, 0, 2})
	copy(pkt[16:20], []byte{1, 1, 1, 1})
	for i := 20; i < len(pkt); i++ {
		pkt[i] = byte(i)
	}

	if err := sess.SendIPPacket(pkt); err != nil {
		t.Fatalf("SendIPPacket(1280 bytes) failed right after handshake: %v", err)
	}

	select {
	case got := <-receivedCh:
		if !bytes.Equal(got, pkt) {
			t.Fatalf("received packet mismatch: got %d bytes, want %d", len(got), len(pkt))
		}
	case err := <-errCh:
		t.Fatalf("server loop failed: %v", err)
	case <-ctx.Done():
		t.Fatalf("timed out waiting for 1280-byte IP datagram")
	}
}
