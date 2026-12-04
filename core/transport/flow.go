package transport

import "encoding/binary"

// FlowKey uniquely identifies an IP transport 5-tuple for sticky stream pinning.
type FlowKey struct {
	Version uint8
	Proto   uint8
	SrcIP   [16]byte
	DstIP   [16]byte
	SrcPort uint16
	DstPort uint16
}

// ExtractFlowKey parses the 5-tuple from a raw IPv4 or IPv6 packet.
func ExtractFlowKey(pkt []byte) (FlowKey, bool) {
	if len(pkt) < 20 {
		return FlowKey{}, false
	}
	ver := pkt[0] >> 4
	switch ver {
	case 4:
		ihl := int(pkt[0]&0x0F) * 4
		if ihl < 20 || len(pkt) < ihl {
			return FlowKey{}, false
		}
		var fk FlowKey
		fk.Version = 4
		fk.Proto = pkt[9]
		copy(fk.SrcIP[12:16], pkt[12:16])
		copy(fk.DstIP[12:16], pkt[16:20])
		if (fk.Proto == 6 || fk.Proto == 17) && len(pkt) >= ihl+4 {
			fk.SrcPort = binary.BigEndian.Uint16(pkt[ihl : ihl+2])
			fk.DstPort = binary.BigEndian.Uint16(pkt[ihl+2 : ihl+4])
		}
		return fk, true

	case 6:
		if len(pkt) < 40 {
			return FlowKey{}, false
		}
		var fk FlowKey
		fk.Version = 6
		fk.Proto = pkt[6]
		copy(fk.SrcIP[:], pkt[8:24])
		copy(fk.DstIP[:], pkt[24:40])
		if (fk.Proto == 6 || fk.Proto == 17) && len(pkt) >= 44 {
			fk.SrcPort = binary.BigEndian.Uint16(pkt[40:42])
			fk.DstPort = binary.BigEndian.Uint16(pkt[42:44])
		}
		return fk, true

	default:
		return FlowKey{}, false
	}
}
