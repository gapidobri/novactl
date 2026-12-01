package usbx

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"novactl/internal/proto"
)

var errTimeout = errors.New("timeout")

// fakePipe simulates the device side of the bulk endpoints for one of the
// possible firmware behaviours.
type fakePipe struct {
	behaviour string // "direct", "direct+csw", "cbw", "com"
	writes    [][]byte
	queue     [][]byte
	pending   []byte // reply frame waiting for an 0xA3 read
	polls     int
}

var csw = append([]byte("USBS"), make([]byte, 9)...)

func (f *fakePipe) write(b []byte) error {
	f.writes = append(f.writes, append([]byte(nil), b...))
	if len(b) == cbwLen && bytes.HasPrefix(b, []byte("USBC")) {
		if b[15] == 0xA3 && f.pending != nil {
			f.queue = append(f.queue, f.pending, csw)
			f.pending = nil
		}
		return nil
	}
	if len(b) == 0 {
		return nil
	}
	req, _, err := proto.DecodeRequest(b)
	if err != nil {
		return err
	}
	rep := (&proto.Frame{Serial: req.Serial, Dst: proto.AddrComputer, Op: req.Op, Addr: req.Addr, Data: make([]byte, req.Length)}).EncodeReply()
	switch f.behaviour {
	case "direct", "com":
		f.queue = append(f.queue, rep)
	case "direct+csw":
		f.queue = append(f.queue, append(rep, csw...))
	case "cbw":
		f.queue = append(f.queue, csw)
		f.pending = rep
	case "csw+direct":
		f.queue = append(f.queue, csw, rep)
	}
	return nil
}

func (f *fakePipe) read(int) ([]byte, error) {
	if len(f.queue) == 0 {
		return nil, errTimeout
	}
	b := f.queue[0]
	f.queue = f.queue[1:]
	return b, nil
}

func (f *fakePipe) poll(n int) ([]byte, error) { f.polls++; return f.read(n) }

func readReq(serial byte) []byte {
	return (&proto.Frame{Serial: serial, Src: proto.AddrComputer, Op: proto.OpRead, Addr: 2, Length: 2}).EncodeRequest()
}

func TestReplyPaths(t *testing.T) {
	cases := []struct {
		behaviour string
		mode      Mode
		path      ReplyPath
	}{
		{"direct", UDiskMode, PathDirect},
		{"direct+csw", UDiskMode, PathDirect},
		{"cbw", UDiskMode, PathCBWRead},
		{"csw+direct", UDiskMode, PathDirect},
		{"com", ComMode, PathUnknown},
	}
	for _, c := range cases {
		t.Run(c.behaviour, func(t *testing.T) {
			p := &fakePipe{behaviour: c.behaviour}
			e := newExchanger(p, c.mode)
			for i := range 3 {
				raw, err := e.Exchange(readReq(byte(i)), proto.MinLen+2)
				if err != nil {
					t.Fatalf("exchange %d: %v", i, err)
				}
				f, err := proto.FindReply(raw)
				if err != nil || f.Serial != byte(i) {
					t.Fatalf("exchange %d: reply %v %v (raw % X)", i, f, err, raw)
				}
				if bytes.HasSuffix(raw, csw) {
					t.Fatalf("CSW not stripped: % X", raw)
				}
			}
			if e.pref != c.path {
				t.Fatalf("preferred path %v, want %v", e.pref, c.path)
			}
			if len(p.queue) != 0 {
				t.Fatalf("%d unread transfers left (would desync next exchange)", len(p.queue))
			}
			if e.stats.Failures != 0 || e.stats.Exchanges != 3 {
				t.Fatalf("stats %+v", e.stats)
			}
		})
	}
}

func TestCBWLayout(t *testing.T) {
	p := &fakePipe{behaviour: "cbw"}
	e := newExchanger(p, UDiskMode)
	e.tag = func() uint32 { return 0x11223344 }
	req := readReq(0)
	if _, err := e.Exchange(req, proto.MinLen+2); err != nil {
		t.Fatal(err)
	}
	// UsbCmdMaker.MakeWritePackCmd / MakeReadPackCmd
	w := p.writes[0]
	if string(w[:4]) != "USBC" || binary.LittleEndian.Uint32(w[4:]) != 0x11223344 ||
		binary.LittleEndian.Uint32(w[8:]) != uint32(len(req)) || w[12] != 0x00 || w[14] != 16 || w[15] != 0xA2 || w[22] != 1 {
		t.Fatalf("write CBW wrong: % X", w)
	}
	r := p.writes[2]
	if string(r[:4]) != "USBC" || binary.LittleEndian.Uint32(r[8:]) != proto.MinLen+2 || r[12] != 0x80 || r[15] != 0xA3 {
		t.Fatalf("read CBW wrong: % X", r)
	}
}

func TestZeroLengthPacketOnMultipleOf64(t *testing.T) {
	p := &fakePipe{behaviour: "direct"}
	e := newExchanger(p, UDiskMode)
	data := make([]byte, 64-proto.MinLen) // frame of exactly 64 bytes
	req := (&proto.Frame{Src: proto.AddrComputer, Op: proto.OpWrite, Addr: 0x02000001, Data: data}).EncodeRequest()
	if len(req) != 64 {
		t.Fatalf("setup: frame is %d bytes", len(req))
	}
	if _, err := e.Exchange(req, proto.MinLen); err != nil {
		t.Fatal(err)
	}
	if len(p.writes) < 3 || len(p.writes[2]) != 0 {
		t.Fatalf("expected ZLP after 64-byte frame, writes: %d", len(p.writes))
	}
}

func TestNoReplyFails(t *testing.T) {
	p := &fakePipe{behaviour: "silent"}
	e := newExchanger(p, UDiskMode)
	if _, err := e.Exchange(readReq(1), proto.MinLen+2); err == nil {
		t.Fatal("expected error with silent device")
	}
	if e.stats.Failures != 1 {
		t.Fatalf("stats %+v", e.stats)
	}
}

// The VX4S-N sends the reply with no status after it. Waiting for one costs a
// poll timeout per request, so the exchanger must stop after the first miss.
func TestDirectNoTrailingCSWPollsOnce(t *testing.T) {
	f := &fakePipe{behaviour: "direct"}
	e := newExchanger(f, UDiskMode)
	for i := 0; i < 5; i++ {
		req := (&proto.Frame{Serial: byte(i), Op: proto.OpRead, Addr: 2, Length: 2}).EncodeRequest()
		if _, err := e.Exchange(req, proto.MinLen+2); err != nil {
			t.Fatal(err)
		}
	}
	if f.polls != 1 {
		t.Errorf("%d polls for 5 exchanges, want 1", f.polls)
	}
}
