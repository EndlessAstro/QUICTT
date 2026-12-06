package protocol

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

func sampleHex64(ch string) string {
	return strings.Repeat(ch, 32)
}

func TestURIRoundTripDomainAndIP(t *testing.T) {
	cases := []Profile{
		{
			V:           1,
			Name:        "Home Netcraze",
			Host:        "myrouter.netcraze.pro",
			Port:        56000,
			Token:       "tok-secret-1",
			ObfsKey:     sampleHex64("ab"),
			CertPin:     sampleHex64("cd"),
			Mode:        "direct",
			MTU:         1280,
			DNS:         []string{"10.77.0.1"},
			TurnStreams: 6,
		},
		{
			V:           1,
			Name:        "Backup IP",
			Host:        "203.0.113.10",
			Port:        56000,
			Token:       "tok-secret-2",
			ObfsKey:     sampleHex64("12"),
			CertPin:     sampleHex64("34"),
			Mode:        "turn",
			MTU:         1220,
			DNS:         []string{"10.77.0.1", "1.1.1.1"},
			TurnStreams: 8,
		},
	}

	for _, want := range cases {
		uri, err := EncodeURI(want)
		if err != nil {
			t.Fatalf("EncodeURI(%s): %v", want.Name, err)
		}
		if !strings.HasPrefix(uri, "quictt://") {
			t.Fatalf("uri %q missing quictt:// prefix", uri)
		}
		if strings.Contains(uri, "=") {
			t.Fatalf("uri %q should not have base64 padding", uri)
		}
		got, err := DecodeURI(uri)
		if err != nil {
			t.Fatalf("DecodeURI(%s): %v", want.Name, err)
		}
		if got.Host != want.Host || got.Port != want.Port || got.Token != want.Token || got.Mode != want.Mode || got.MTU != want.MTU {
			t.Fatalf("mismatch: got %+v, want %+v", got, want)
		}
	}
}

func TestURIValidationRejectsBadInputs(t *testing.T) {
	base := Profile{
		V:           1,
		Name:        "Valid",
		Host:        "myrouter.netcraze.pro",
		Port:        56000,
		Token:       "tok",
		ObfsKey:     sampleHex64("ab"),
		CertPin:     sampleHex64("cd"),
		Mode:        "direct",
		MTU:         1280,
		TurnStreams: 6,
	}

	bad := base
	bad.MTU = 900
	if err := bad.Validate(); err == nil {
		t.Fatal("expected error for MTU < 1180")
	}

	bad = base
	bad.ObfsKey = "short"
	if err := bad.Validate(); err == nil {
		t.Fatal("expected error for short obfs_key")
	}

	bad = base
	bad.Mode = "unknown"
	if err := bad.Validate(); err == nil {
		t.Fatal("expected error for invalid mode")
	}

	if _, err := DecodeURI("wdtt://invalid"); err == nil {
		t.Fatal("expected error for non-quictt scheme")
	}
}

func TestURIEmbedsVKTeamsMarkerButRejectsCallLinks(t *testing.T) {
	base := Profile{
		V:           1,
		Name:        "VK",
		Host:        "myrouter.netcraze.pro",
		Port:        56000,
		Token:       "tok",
		ObfsKey:     sampleHex64("ab"),
		CertPin:     sampleHex64("cd"),
		Mode:        "turn",
		MTU:         1280,
		TurnStreams: DefaultTurnStreams,
	}

	p := base
	p.VK = VKTeamsMarkerValue
	uri, err := EncodeURI(p)
	if err != nil {
		t.Fatalf("EncodeURI(%q): %v", VKTeamsMarkerValue, err)
	}
	got, err := DecodeURI(uri)
	if err != nil {
		t.Fatalf("DecodeURI: %v", err)
	}
	if got.VK != VKTeamsMarkerValue {
		t.Fatalf("VK = %q, want %q", got.VK, VKTeamsMarkerValue)
	}

	for _, vk := range []string{
		"abcDEF123",
		"https://vk.com/call/join/abcDEF123",
		"https://m.vk.ru/call/join/abcDEF123?from=qr",
		"abcDEF123\nhttps://vk.com/call/join/xyz789",
		"https://oauth.vk.com/blank.html#access_token=vk1.a.secret",
		"https://example.com/token=abc",
		"not a hash",
		"https://vk.com/call/join/",
		"abcDEF123\naccess_token=leak",
	} {
		candidate := base
		candidate.VK = vk
		if err := candidate.Validate(); err == nil {
			t.Fatalf("expected %q to be rejected", vk)
		}
	}
}

func TestParseVKLinksAcceptsOnlyTeamsMarker(t *testing.T) {
	if links, err := ParseVKLinks(""); err != nil || len(links) != 0 {
		t.Fatalf("empty vk: links=%v err=%v", links, err)
	}
	links, err := ParseVKLinks(" " + VKTeamsMarkerValue + " ")
	if err != nil {
		t.Fatalf("ParseVKLinks: %v", err)
	}
	if len(links) != 1 || links[0] != VKTeamsMarkerValue {
		t.Fatalf("links = %v, want [%q]", links, VKTeamsMarkerValue)
	}
	if _, err := ParseVKLinks(VKTeamsMarkerValue + "\nabc123"); err == nil {
		t.Fatal("expected call hash next to the marker to be rejected")
	}
}

func TestControlFrameRoundTripAndMaxSize(t *testing.T) {
	var buf bytes.Buffer
	want := AuthRequest{
		Type:            MsgTypeAuth,
		ProtocolVersion: ProtocolVersion,
		DeviceID:        "dev-1",
		Token:           "secret",
		ClientMTU:       1280,
		Mode:            "direct",
	}
	if err := WriteControlFrame(&buf, want); err != nil {
		t.Fatalf("WriteControlFrame: %v", err)
	}
	var got AuthRequest
	if err := ReadControlFrame(&buf, &got); err != nil {
		t.Fatalf("ReadControlFrame: %v", err)
	}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}

	// Reject oversized control frame.
	var badBuf bytes.Buffer
	_ = binary.Write(&badBuf, binary.BigEndian, uint32(MaxControlFrameSize+1))
	if err := ReadControlFrame(&badBuf, &got); err == nil {
		t.Fatal("expected error for oversized frame")
	}
}

func TestDatagramFrameEncodersAndParsers(t *testing.T) {
	ip4 := make([]byte, 20)
	ip4[0] = 0x45
	dgram, err := EncodeIPPacket(ip4)
	if err != nil {
		t.Fatalf("EncodeIPPacket: %v", err)
	}
	ft, payload, err := DecodeDatagram(dgram)
	if err != nil || ft != FrameIPPacket || !bytes.Equal(payload, ip4) {
		t.Fatalf("DecodeDatagram IPv4 failed: ft=%#x err=%v", ft, err)
	}

	ping := EncodeNoisePing(1796400000123, 30)
	if len(ping) < 26 || len(ping) > 66 {
		t.Fatalf("unexpected ping length: %d", len(ping))
	}
	ft, payload, err = DecodeDatagram(ping)
	if err != nil || ft != FrameNoisePing {
		t.Fatalf("DecodeDatagram ping failed: ft=%#x err=%v", ft, err)
	}
	ts, err := ParseNoiseTimestamp(payload)
	if err != nil || ts != 1796400000123 {
		t.Fatalf("ParseNoiseTimestamp = %d, err=%v", ts, err)
	}

	pong := EncodeNoisePong(ts, 20)
	if len(pong) < 26 || len(pong) > 46 {
		t.Fatalf("unexpected pong length: %d", len(pong))
	}
	ft, payload, err = DecodeDatagram(pong)
	if err != nil || ft != FrameNoisePong {
		t.Fatalf("DecodeDatagram pong failed: ft=%#x err=%v", ft, err)
	}
	echoTs, err := ParseNoiseTimestamp(payload)
	if err != nil || echoTs != ts {
		t.Fatalf("ParseNoiseTimestamp pong = %d, want %d", echoTs, ts)
	}

	probe := EncodePathProbe(777)
	ft, payload, err = DecodeDatagram(probe)
	if err != nil || ft != FramePathProbe || len(payload) != 24 {
		t.Fatalf("DecodeDatagram probe failed: ft=%#x len=%d err=%v", ft, len(payload), err)
	}
}
