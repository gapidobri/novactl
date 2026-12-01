package capture

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
	"time"

	"novactl/internal/proto"
)

var (
	t0  = time.Unix(1_700_000_000, 0)
	req = (&proto.Frame{Serial: 3, Src: proto.AddrComputer, Op: proto.OpRead, Addr: 2, Length: 2}).EncodeRequest()
	rep = (&proto.Frame{Serial: 3, Dst: proto.AddrComputer, Op: proto.OpRead, Addr: 2, Data: []byte{0x2A, 0x61}}).EncodeReply()
)

// A USBPcap record assembled byte-by-byte from the documented header layout,
// independent of EncodeUSBPcap: bulk OUT submit on bus 1, device 7, EP 0x01.
func handUSBPcap(payload []byte) []byte {
	h := []byte{
		27, 0, // headerLen
		1, 0, 0, 0, 0, 0, 0, 0, // irpId
		0, 0, 0, 0, // status
		0x09, 0x00, // function
		0x00,       // info: submit
		0x01, 0x00, // bus
		0x07, 0x00, // device
		0x01, // endpoint OUT 1
		0x03, // bulk
		byte(len(payload)), 0, 0, 0,
	}
	return append(h, payload...)
}

func TestParseHandBuiltUSBPcap(t *testing.T) {
	tr, ok, err := ParseUSBPcap(Packet{LinkType: LinkTypeUSBPcap, Data: handUSBPcap(req)})
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if tr.Addr() != "1.7" || tr.In || !bytes.Equal(tr.Data, req) {
		t.Fatalf("bad transfer %+v", tr)
	}
	// The OUT completion record (info=1, no data) must be ignored.
	c := handUSBPcap(nil)
	c[16] = 1
	if _, ok, _ := ParseUSBPcap(Packet{LinkType: LinkTypeUSBPcap, Data: c}); ok {
		t.Fatal("OUT completion should carry no transfer")
	}
}

func writeCapture(t *testing.T, trs []Transfer) []byte {
	var buf bytes.Buffer
	w, err := NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	for _, tr := range trs {
		if err := w.WriteTransfer(tr); err != nil {
			t.Fatal(err)
		}
	}
	return buf.Bytes()
}

func TestPcapNGRoundTripWithUDiskWrappersAndSplitFrames(t *testing.T) {
	cbw := append([]byte("USBC"), make([]byte, 27)...)
	csw := append([]byte("USBS"), make([]byte, 9)...)
	out := func(b []byte, ms int) Transfer {
		return Transfer{Time: t0.Add(time.Duration(ms) * time.Millisecond), Bus: 1, Device: 5, Endpoint: 0x01, Data: b}
	}
	in := func(b []byte, ms int) Transfer {
		return Transfer{Time: t0.Add(time.Duration(ms) * time.Millisecond), Bus: 1, Device: 5, Endpoint: 0x81, In: true, Data: b}
	}
	raw := writeCapture(t, []Transfer{
		out(cbw, 0), out(req[:7], 1), out(req[7:], 2), // request split in two
		in(csw, 3), in(rep, 4), in(csw, 5),
	})
	pkts, err := ReadAll(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(pkts) != 6 || !pkts[1].Time.Equal(t0.Add(time.Millisecond)) {
		t.Fatalf("read %d packets, t1=%v", len(pkts), pkts[1].Time)
	}
	ev, warn := Decode(pkts)
	if len(warn) != 0 {
		t.Fatalf("warnings: %v", warn)
	}
	if len(ev) != 2 {
		t.Fatalf("want 2 events, got %d", len(ev))
	}
	if got := ev[0].Canonical(); got != "> read sender dst=0 port=0 card=0 addr=0x00000002 len=2" {
		t.Errorf("request: %s", got)
	}
	if got := ev[1].Canonical(); got != "< read sender src=0 port=0 card=0 addr=0x00000002 len=2 ack=0 data=2A 61" {
		t.Errorf("reply: %s", got)
	}
	if !strings.Contains(Summary(ev), "1 requests, 1 replies, devices 1.5") {
		t.Errorf("summary: %s", Summary(ev))
	}
}

func TestClassicPcap(t *testing.T) {
	var b bytes.Buffer
	hdr := make([]byte, 24)
	binary.LittleEndian.PutUint32(hdr, 0xA1B2C3D4)
	binary.LittleEndian.PutUint16(hdr[4:], 2)
	binary.LittleEndian.PutUint16(hdr[6:], 4)
	binary.LittleEndian.PutUint32(hdr[16:], 65535)
	binary.LittleEndian.PutUint32(hdr[20:], LinkTypeUSBPcap)
	b.Write(hdr)
	data := handUSBPcap(req)
	rec := make([]byte, 16)
	binary.LittleEndian.PutUint32(rec, 1_700_000_000)
	binary.LittleEndian.PutUint32(rec[4:], 250_000)
	binary.LittleEndian.PutUint32(rec[8:], uint32(len(data)))
	binary.LittleEndian.PutUint32(rec[12:], uint32(len(data)))
	b.Write(rec)
	b.Write(data)

	pkts, err := ReadAll(&b)
	if err != nil {
		t.Fatal(err)
	}
	if len(pkts) != 1 || !pkts[0].Time.Equal(t0.Add(250*time.Millisecond)) {
		t.Fatalf("%+v", pkts)
	}
	ev, _ := Decode(pkts)
	if len(ev) != 1 || !ev[0].Request || ev[0].Device != "1.7" {
		t.Fatalf("%+v", ev)
	}
}

func TestDecodeSkipsJunkAndBadChecksum(t *testing.T) {
	bad := append([]byte(nil), rep...)
	bad[len(bad)-1] ^= 1
	stream := append(append([]byte{0x01, 0x02}, bad...), rep...)
	raw := writeCapture(t, []Transfer{{Bus: 1, Device: 2, Endpoint: 0x81, In: true, Data: stream}})
	pkts, _ := ReadAll(bytes.NewReader(raw))
	ev, warn := Decode(pkts)
	if len(ev) != 1 || len(warn) == 0 {
		t.Fatalf("events %d warnings %v", len(ev), warn)
	}
}

func TestTsResolOption(t *testing.T) {
	opt := []byte{9, 0, 1, 0, 9, 0, 0, 0, 0, 0, 0, 0} // if_tsresol = 10^-9, end
	if d := ngTsUnit(opt, binary.LittleEndian); d != time.Nanosecond {
		t.Fatalf("got %v", d)
	}
	if d := ngTsUnit(nil, binary.LittleEndian); d != time.Microsecond {
		t.Fatalf("default %v", d)
	}
}
