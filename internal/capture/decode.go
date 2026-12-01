package capture

import (
	"bytes"
	"fmt"
	"strings"
	"time"

	"novactl/internal/proto"
)

// Event is one NovaStar frame recovered from a capture.
type Event struct {
	Time    time.Time
	Device  string // "bus.device"
	Request bool   // true = PC→controller
	Frame   *proto.Frame
}

// Canonical renders the frame without fields that legitimately differ
// between sessions (serial number), so two sessions can be diffed.
func (e Event) Canonical() string {
	f := e.Frame
	dir, op := "<", "read"
	if e.Request {
		dir = ">"
	}
	if f.Op == proto.OpWrite {
		op = "write"
	}
	dev := "sender"
	if f.DeviceType == proto.DevCard {
		dev = "card"
	}
	target := fmt.Sprintf("dst=%d", f.Dst)
	if !e.Request {
		target = fmt.Sprintf("src=%d", f.Src)
	}
	s := fmt.Sprintf("%s %s %s %s port=%d card=%d addr=0x%08X len=%d", dir, op, dev, target, f.Port, f.Card, f.Addr, f.Length)
	if !e.Request {
		s += fmt.Sprintf(" ack=%d", f.Ack)
	}
	if len(f.Data) > 0 {
		s += fmt.Sprintf(" data=% X", f.Data)
	}
	return s
}

// isWrapper reports whether a transfer is a mass-storage CBW/CSW wrapper
// that NovaLCT's UDiskMode puts around frames.
func isWrapper(b []byte) bool {
	return (len(b) == 31 && bytes.HasPrefix(b, []byte("USBC"))) ||
		(len(b) == 13 && bytes.HasPrefix(b, []byte("USBS")))
}

type stream struct {
	buf   []byte
	start time.Time
}

// Decode extracts TG frames from USBPcap packets. Frames may be split over
// several transfers; CBW/CSW wrappers are skipped. Packets of other link
// types are ignored. Returned warnings describe bytes that could not be
// parsed.
func Decode(pkts []Packet) (events []Event, warnings []string) {
	streams := map[string]*stream{}
	for _, p := range pkts {
		if p.LinkType != LinkTypeUSBPcap {
			continue
		}
		t, ok, err := ParseUSBPcap(p)
		if err != nil {
			warnings = append(warnings, err.Error())
			continue
		}
		if !ok || isWrapper(t.Data) {
			continue
		}
		key := fmt.Sprintf("%s/%v", t.Addr(), t.In)
		s := streams[key]
		if s == nil {
			s = &stream{}
			streams[key] = s
		}
		if len(s.buf) == 0 {
			s.start = t.Time
		}
		s.buf = append(s.buf, t.Data...)
		events = append(events, drain(s, t, &warnings)...)
	}
	for k, s := range streams {
		if len(s.buf) > 0 {
			warnings = append(warnings, fmt.Sprintf("%s: %d trailing bytes not a complete frame", k, len(s.buf)))
		}
	}
	return events, warnings
}

func drain(s *stream, t Transfer, warnings *[]string) []Event {
	var out []Event
	magic := []byte{0x55, 0xAA}
	if t.In {
		magic = []byte{0xAA, 0x55}
	}
	for len(s.buf) > 0 {
		i := bytes.Index(s.buf, magic)
		if i < 0 {
			if s.buf[len(s.buf)-1] == magic[0] { // keep a possible split magic
				s.buf = s.buf[len(s.buf)-1:]
			} else {
				*warnings = append(*warnings, fmt.Sprintf("%s: skipped % X", t.Addr(), s.buf))
				s.buf = nil
			}
			return out
		}
		if i > 0 {
			*warnings = append(*warnings, fmt.Sprintf("%s: skipped % X", t.Addr(), s.buf[:i]))
			s.buf = s.buf[i:]
		}
		n := proto.FrameLen(s.buf, t.In)
		if n == 0 {
			return out // need more bytes
		}
		var f *proto.Frame
		var err error
		if t.In {
			f, _, err = proto.DecodeReply(s.buf[:n])
		} else {
			f, _, err = proto.DecodeRequest(s.buf[:n])
		}
		if err != nil {
			*warnings = append(*warnings, fmt.Sprintf("%s: %v", t.Addr(), err))
			s.buf = s.buf[2:] // resync past this magic
			continue
		}
		out = append(out, Event{Time: s.start, Device: t.Addr(), Request: !t.In, Frame: f})
		s.buf = s.buf[n:]
		s.start = t.Time
	}
	return out
}

// Devices lists the bus.device addresses that carried NovaStar frames.
func Devices(events []Event) []string {
	seen := map[string]bool{}
	var out []string
	for _, e := range events {
		if !seen[e.Device] {
			seen[e.Device] = true
			out = append(out, e.Device)
		}
	}
	return out
}

// Summary returns a short human description of a capture.
func Summary(events []Event) string {
	req, rep := 0, 0
	for _, e := range events {
		if e.Request {
			req++
		} else {
			rep++
		}
	}
	return fmt.Sprintf("%d requests, %d replies, devices %s", req, rep, strings.Join(Devices(events), ", "))
}
