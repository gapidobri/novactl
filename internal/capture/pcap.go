// Package capture reads and writes USB packet captures (pcap / pcapng with
// USBPcap link type) and extracts NovaStar TG frames from them, so NovaLCT
// sessions recorded on Windows can be compared with novactl sessions.
package capture

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"
)

// LinkTypeUSBPcap is LINKTYPE_USBPCAP, produced by USBPcap/Wireshark on Windows.
const LinkTypeUSBPcap = 249

// Packet is one captured record.
type Packet struct {
	Time     time.Time
	LinkType int
	Data     []byte
}

// ReadAll reads every packet from a classic pcap or a pcapng stream.
func ReadAll(r io.Reader) ([]Packet, error) {
	br := bufio.NewReader(r)
	magic, err := br.Peek(4)
	if err != nil {
		return nil, fmt.Errorf("capture: %w", err)
	}
	switch {
	case binary.LittleEndian.Uint32(magic) == 0x0A0D0D0A:
		return readPcapNG(br)
	default:
		return readPcap(br)
	}
}

func readPcap(r io.Reader) ([]Packet, error) {
	hdr := make([]byte, 24)
	if _, err := io.ReadFull(r, hdr); err != nil {
		return nil, fmt.Errorf("pcap header: %w", err)
	}
	var bo binary.ByteOrder
	nano := false
	switch binary.LittleEndian.Uint32(hdr) {
	case 0xA1B2C3D4:
		bo = binary.LittleEndian
	case 0xA1B23C4D:
		bo, nano = binary.LittleEndian, true
	case 0xD4C3B2A1:
		bo = binary.BigEndian
	case 0x4D3CB2A1:
		bo, nano = binary.BigEndian, true
	default:
		return nil, errors.New("capture: not a pcap or pcapng file")
	}
	link := int(bo.Uint32(hdr[20:]))
	var out []Packet
	rec := make([]byte, 16)
	for {
		if _, err := io.ReadFull(r, rec); err == io.EOF {
			return out, nil
		} else if err != nil {
			return out, fmt.Errorf("pcap record: %w", err)
		}
		sec, frac, n := bo.Uint32(rec), bo.Uint32(rec[4:]), bo.Uint32(rec[8:])
		data := make([]byte, n)
		if _, err := io.ReadFull(r, data); err != nil {
			return out, fmt.Errorf("pcap record data: %w", err)
		}
		ns := int64(frac) * 1000
		if nano {
			ns = int64(frac)
		}
		out = append(out, Packet{Time: time.Unix(int64(sec), ns), LinkType: link, Data: data})
	}
}

type ngIface struct {
	link   int
	tsUnit time.Duration // duration of one timestamp tick
}

func readPcapNG(r io.Reader) ([]Packet, error) {
	var bo binary.ByteOrder = binary.LittleEndian
	var ifaces []ngIface
	var out []Packet
	head := make([]byte, 8)
	for {
		if _, err := io.ReadFull(r, head); err == io.EOF {
			return out, nil
		} else if err != nil {
			return out, fmt.Errorf("pcapng block: %w", err)
		}
		typ := binary.LittleEndian.Uint32(head)
		if typ == 0x0A0D0D0A { // section header: re-detect byte order
			bom := make([]byte, 4)
			if _, err := io.ReadFull(r, bom); err != nil {
				return out, err
			}
			if binary.LittleEndian.Uint32(bom) == 0x1A2B3C4D {
				bo = binary.LittleEndian
			} else {
				bo = binary.BigEndian
			}
			total := bo.Uint32(head[4:])
			if _, err := io.CopyN(io.Discard, r, int64(total)-12); err != nil {
				return out, err
			}
			ifaces = nil
			continue
		}
		typ = bo.Uint32(head)
		total := bo.Uint32(head[4:])
		if total < 12 {
			return out, fmt.Errorf("pcapng: bad block length %d", total)
		}
		body := make([]byte, total-8)
		if _, err := io.ReadFull(r, body); err != nil {
			return out, fmt.Errorf("pcapng block body: %w", err)
		}
		body = body[:len(body)-4] // trailing length
		switch typ {
		case 1: // interface description
			if len(body) < 8 {
				continue
			}
			ifaces = append(ifaces, ngIface{link: int(bo.Uint16(body)), tsUnit: ngTsUnit(body[8:], bo)})
		case 6: // enhanced packet
			if len(body) < 20 {
				continue
			}
			id := bo.Uint32(body)
			ts := uint64(bo.Uint32(body[4:]))<<32 | uint64(bo.Uint32(body[8:]))
			n := bo.Uint32(body[12:])
			if int(id) >= len(ifaces) || 20+int(n) > len(body) {
				continue
			}
			ifc := ifaces[id]
			out = append(out, Packet{
				Time:     time.Unix(0, 0).Add(time.Duration(ts) * ifc.tsUnit),
				LinkType: ifc.link,
				Data:     append([]byte(nil), body[20:20+n]...),
			})
		case 3: // simple packet
			if len(ifaces) == 0 || len(body) < 4 {
				continue
			}
			n := bo.Uint32(body)
			if 4+int(n) > len(body) {
				n = uint32(len(body) - 4)
			}
			out = append(out, Packet{LinkType: ifaces[0].link, Data: append([]byte(nil), body[4:4+n]...)})
		}
	}
}

// ngTsUnit parses the if_tsresol option (code 9); default is microseconds.
func ngTsUnit(opts []byte, bo binary.ByteOrder) time.Duration {
	for len(opts) >= 4 {
		code, l := bo.Uint16(opts), int(bo.Uint16(opts[2:]))
		if code == 0 || 4+l > len(opts) {
			break
		}
		if code == 9 && l >= 1 {
			v := opts[4]
			if v&0x80 == 0 {
				d := time.Second
				for range v {
					d /= 10
				}
				if d < 1 {
					d = 1
				}
				return d
			}
		}
		opts = opts[4+(l+3)&^3:]
	}
	return time.Microsecond
}
