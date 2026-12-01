package proto

import (
	"bytes"
	"testing"
)

// NovaLCT's own built-in probe packet, copied verbatim from
// UsbCmdMaker.MakeTestPackCmd() in Nova.IO.Communication.UsbController.
var novaTestPacket = []byte{
	0x55, 0xAA, 0x00, 0xE5, 0xFE, 0x00, 0x00, 0x00, 0x00, 0x00,
	0x01, 0x00, 0x0E, 0x00, 0x00, 0x01, 0x03, 0x00, 0x01, 0x00,
	0x00, 0x4C, 0x57,
}

func TestEncodeMatchesNovaLCTTestPacket(t *testing.T) {
	f := Frame{Serial: 0xE5, Src: AddrComputer, Op: OpWrite, Addr: 0x0100000E, Data: []byte{1, 0, 0}}
	if got := f.EncodeRequest(); !bytes.Equal(got, novaTestPacket) {
		t.Fatalf("encode mismatch\n got % X\nwant % X", got, novaTestPacket)
	}
}

func TestDecodeNovaLCTTestPacket(t *testing.T) {
	f, n, err := DecodeRequest(novaTestPacket)
	if err != nil {
		t.Fatal(err)
	}
	if n != len(novaTestPacket) || f.Addr != 0x0100000E || f.Op != OpWrite || !bytes.Equal(f.Data, []byte{1, 0, 0}) {
		t.Fatalf("bad decode: n=%d %v", n, f)
	}
}

// Hand-computed from CommPackageRequestThirdGeneration.MakePackage for
// TGProtocolParser.SetGlobalBrightness(broadcast, 0x80) with serial 0.
func TestEncodeBroadcastBrightness(t *testing.T) {
	f := Frame{Src: AddrComputer, Dst: BroadcastSender, DeviceType: DevCard, Port: BroadcastPort,
		Card: BroadcastCard, Op: OpWrite, Addr: 0x02000001, Data: []byte{0x80}}
	want := []byte{0x55, 0xAA, 0x00, 0x00, 0xFE, 0xFF, 0x01, 0xFF, 0xFF, 0xFF, 0x01, 0x00,
		0x01, 0x00, 0x00, 0x02, 0x01, 0x00, 0x80, 0xD5, 0x5A}
	if got := f.EncodeRequest(); !bytes.Equal(got, want) {
		t.Fatalf("\n got % X\nwant % X", got, want)
	}
}

// ControllerProcessor.ReadEquipmentType: read 2 bytes at 0x00000002 from sender 0.
func TestEncodeHandshake(t *testing.T) {
	f := Frame{Serial: 7, Src: AddrComputer, Op: OpRead, Addr: 2, Length: 2}
	got := f.EncodeRequest()
	if len(got) != MinLen {
		t.Fatalf("read request must be %d bytes, got %d", MinLen, len(got))
	}
	want := []byte{0x55, 0xAA, 0, 7, 0xFE, 0, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0, 2, 0}
	if !bytes.Equal(got[:HeaderLen], want) {
		t.Fatalf("\n got % X\nwant % X", got[:HeaderLen], want)
	}
}

func TestReplyRoundTripAndResync(t *testing.T) {
	r := Frame{Serial: 9, Src: 0, Dst: AddrComputer, Op: OpRead, Addr: 2, Data: []byte{0x2A, 0x61}}
	enc := r.EncodeReply()
	stream := append([]byte{0x00, 0x55, 0xAA, 0x13}, enc...) // leading junk
	f, err := FindReply(stream)
	if err != nil {
		t.Fatal(err)
	}
	if f.Serial != 9 || !bytes.Equal(f.Data, []byte{0x2A, 0x61}) {
		t.Fatalf("bad reply %v", f)
	}
}

func TestChecksumRejected(t *testing.T) {
	bad := append([]byte(nil), novaTestPacket...)
	bad[len(bad)-1] ^= 0xFF
	if _, _, err := DecodeRequest(bad); err == nil {
		t.Fatal("expected checksum error")
	}
}

func TestWriteReplyHasNoPayload(t *testing.T) {
	r := Frame{Op: OpWrite, Addr: 0x02000001, Length: 1}
	if enc := r.EncodeReply(); len(enc) != MinLen {
		t.Fatalf("write reply should be %d bytes, got %d", MinLen, len(enc))
	}
}

// Example packets published in legofsalmon/novasun docs/protocol-register-bus.md
// (sourced there from NovaStar's M3 / COEX protocol documents). An independent
// check of the layout and checksum.
func TestNovasunPublishedPackets(t *testing.T) {
	hex := func(s string) []byte {
		var b []byte
		for i := 0; i < len(s); i += 3 {
			var v byte
			for _, c := range s[i : i+2] {
				v <<= 4
				switch {
				case c >= '0' && c <= '9':
					v |= byte(c - '0')
				case c >= 'a' && c <= 'f':
					v |= byte(c-'a') + 10
				case c >= 'A' && c <= 'F':
					v |= byte(c-'A') + 10
				}
			}
			b = append(b, v)
		}
		return b
	}
	reqs := []struct {
		name string
		f    Frame
		want string
	}{
		{"brightness 0 broadcast", Frame{Src: AddrComputer, Dst: 0xFF, DeviceType: DevCard, Port: 0xFF, Card: 0xFFFF, Op: OpWrite, Addr: 0x02000001, Data: []byte{0}},
			"55 aa 00 00 fe ff 01 ff ff ff 01 00 01 00 00 02 01 00 00 55 5a"},
		{"blue test pattern port0 card0", Frame{Serial: 0x80, Src: AddrComputer, DeviceType: DevCard, Op: OpWrite, Addr: 0x02000101, Data: []byte{4}},
			"55 AA 00 80 FE 00 01 00 00 00 01 00 01 01 00 02 01 00 04 DE 56"},
		{"read model id", Frame{Src: AddrComputer, Op: OpRead, Addr: 2, Length: 2},
			"55 AA 00 00 FE 00 00 00 00 00 00 00 02 00 00 00 02 00 57 56"},
		{"COEX preset 1", Frame{Src: AddrComputer, Dst: 0xFF, DeviceType: DevCard, Port: 0xFF, Card: 0xFFFF, Op: OpWrite, Addr: 0x0A000002, Data: []byte{1}},
			"55 aa 00 00 fe ff 01 ff ff ff 01 00 02 00 00 0a 01 00 01 5f 5a"},
	}
	for _, r := range reqs {
		if got, want := r.f.EncodeRequest(), hex(r.want); !bytes.Equal(got, want) {
			t.Errorf("%s:\n got % X\nwant % X", r.name, got, want)
		}
	}
	replies := []struct {
		name string
		raw  string
		data []byte
	}{
		{"model id 0x1107", "AA 55 00 00 00 FE 00 00 00 00 00 00 02 00 00 00 02 00 07 11 6F 56", []byte{0x07, 0x11}},
	}
	// Published write-ack for the blue pattern has checksum D7 58, but both
	// this codec and NovaLCT's CommPackageReplyThirdGeneration.ReviseOk
	// compute D9 56 (0x5555 + byte sum). Treated as a source erratum.
	if _, _, err := DecodeReply(hex("AA 55 00 80 00 FE 01 00 00 00 01 00 01 01 00 02 00 00 D7 58")); err == nil {
		t.Error("published write-ack erratum unexpectedly validates; revisit checksum")
	}
	for _, r := range replies {
		f, _, err := DecodeReply(hex(r.raw))
		if err != nil {
			t.Errorf("%s: %v", r.name, err)
			continue
		}
		if !bytes.Equal(f.Data, r.data) {
			t.Errorf("%s: data % X want % X", r.name, f.Data, r.data)
		}
	}
}

// Replies captured from a real VX4S-N over USB (probe-vx4sn.txt, first.pcapng).
func TestVX4SNCapturedReplies(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
		ack  byte
		data []byte
	}{
		{"model id", []byte{0xAA, 0x55, 0x00, 0xF4, 0x00, 0xFE, 0, 0, 0, 0, 0, 0, 0x02, 0, 0, 0, 0x02, 0, 0x2A, 0x61, 0xD6, 0x57},
			0, []byte{0x2A, 0x61}},
		{"serial", []byte{0xAA, 0x55, 0x00, 0xE4, 0x00, 0xFE, 0, 0, 0, 0, 0, 0, 0x16, 0, 0, 0, 0x08, 0, 0x16, 0x04, 0x0C, 0x00, 0xFE, 0x02, 0x00, 0x00, 0x7B, 0x58},
			0, []byte{0x16, 0x04, 0x0C, 0x00, 0xFE, 0x02, 0x00, 0x00}},
		{"cascade sender 1 unknown", []byte{0xAA, 0x55, 0x04, 0x7B, 0x01, 0xFE, 0, 0, 0, 0, 0, 0, 0x02, 0, 0, 0, 0x02, 0, 0x00, 0x00, 0xD7, 0x56},
			4, []byte{0, 0}},
	}
	for _, c := range cases {
		f, n, err := DecodeReply(c.raw)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if n != len(c.raw) || f.Ack != c.ack || !bytes.Equal(f.Data, c.data) {
			t.Errorf("%s: n=%d %v", c.name, n, f)
		}
	}
}
