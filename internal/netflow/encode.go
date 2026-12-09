// SPDX-License-Identifier: AGPL-3.0-or-later

package netflow

import (
	"encoding/binary"
	"time"
)

// The IPFIX encoder is used by the simulator and the tests. It writes one
// IPv4 and one IPv6 template with the fields UniFi gateways export.
var encFields = []field{
	{id: ieStartMillis, length: 8}, {id: ieEndMillis, length: 8},
	{id: ieOctetDelta, length: 8}, {id: iePacketDelta, length: 8},
	{id: ieSrcPort, length: 2}, {id: ieDstPort, length: 2},
	{id: ieProto, length: 1}, {id: ieTCPFlags, length: 1},
	{id: ieInIf, length: 4}, {id: ieOutIf, length: 4},
	{id: ieSrcMAC, length: 6}, {id: ieDstMAC, length: 6},
}

const (
	encTmpl4 = 256
	encTmpl6 = 257
)

// EncodeIPFIX builds IPFIX messages (templates included in every message)
// for flows, at most about 1400 bytes each.
func EncodeIPFIX(flows []Flow, domain uint32, export time.Time, seq uint32) [][]byte {
	var out [][]byte
	var msg []byte
	var set []byte
	setID := uint16(0)
	newMsg := func() {
		msg = make([]byte, 16, 1500)
		binary.BigEndian.PutUint16(msg, 10)
		binary.BigEndian.PutUint32(msg[4:], uint32(export.Unix()))
		binary.BigEndian.PutUint32(msg[8:], seq)
		binary.BigEndian.PutUint32(msg[12:], domain)
		msg = append(msg, templateSet()...)
	}
	closeSet := func() {
		if len(set) == 0 {
			return
		}
		h := make([]byte, 4)
		binary.BigEndian.PutUint16(h, setID)
		binary.BigEndian.PutUint16(h[2:], uint16(len(set)+4))
		msg = append(msg, h...)
		msg = append(msg, set...)
		set = nil
	}
	finish := func() {
		closeSet()
		binary.BigEndian.PutUint16(msg[2:], uint16(len(msg)))
		out = append(out, msg)
		msg = nil
	}
	for _, f := range flows {
		if msg == nil {
			newMsg()
		}
		id := uint16(encTmpl4)
		if f.SrcIP.Is6() {
			id = encTmpl6
		}
		if id != setID {
			closeSet()
			setID = id
		}
		set = append(set, encodeRecord(f)...)
		if len(msg)+len(set) > 1350 {
			finish()
			seq++
			setID = 0
		}
	}
	if msg != nil {
		finish()
	}
	return out
}

func templateSet() []byte {
	var b []byte
	for _, v6 := range []bool{false, true} {
		id := uint16(encTmpl4)
		src, dst := uint16(ieSrcIPv4), uint16(ieDstIPv4)
		l := uint16(4)
		if v6 {
			id, src, dst, l = encTmpl6, ieSrcIPv6, ieDstIPv6, 16
		}
		fs := append([]field{{id: src, length: l}, {id: dst, length: l}}, encFields...)
		b = binary.BigEndian.AppendUint16(b, id)
		b = binary.BigEndian.AppendUint16(b, uint16(len(fs)))
		for _, f := range fs {
			b = binary.BigEndian.AppendUint16(b, f.id)
			b = binary.BigEndian.AppendUint16(b, f.length)
		}
	}
	h := binary.BigEndian.AppendUint16(nil, 2)
	h = binary.BigEndian.AppendUint16(h, uint16(len(b)+4))
	return append(h, b...)
}

func encodeRecord(f Flow) []byte {
	var b []byte
	b = append(b, f.SrcIP.AsSlice()...)
	b = append(b, f.DstIP.AsSlice()...)
	b = binary.BigEndian.AppendUint64(b, uint64(f.Start.UnixMilli()))
	b = binary.BigEndian.AppendUint64(b, uint64(f.End.UnixMilli()))
	b = binary.BigEndian.AppendUint64(b, f.Bytes)
	b = binary.BigEndian.AppendUint64(b, f.Packets)
	b = binary.BigEndian.AppendUint16(b, f.SrcPort)
	b = binary.BigEndian.AppendUint16(b, f.DstPort)
	b = append(b, f.Proto, f.TCPFlags)
	b = binary.BigEndian.AppendUint32(b, f.InIf)
	b = binary.BigEndian.AppendUint32(b, f.OutIf)
	b = append(b, f.SrcMAC[:]...)
	b = append(b, f.DstMAC[:]...)
	return b
}
