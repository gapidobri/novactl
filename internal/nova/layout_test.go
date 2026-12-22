package nova

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"novactl/internal/proto"
)

// The wall's layout as NovaLCT sent it (ledproc_capture.pcapng, 21:47:05).
func TestLayoutWritesMatchNovaLCT(t *testing.T) {
	grid, ox, oy, err := ParseLayoutGrid("# wall\n1.1 1.2\n1.4 1.3\n")
	if err != nil {
		t.Fatal(err)
	}
	l, err := BuildLayout(grid, 128, 128, ox, oy)
	if err != nil {
		t.Fatal(err)
	}
	want := map[uint32]string{
		0x02000028: "0000", 0x0200002A: "0000", 0x02000024: "0001", 0x02000026: "0001", 0x0200002C: "0001",
		0x02000055: "0000", 0x02000057: "0000", 0x02000051: "0001", 0x02000053: "0001",
		0x03100000: "0400", 0x02000050: "00", 0x020001EC: "00010001", 0x020000AE: "01", 0x01000012: "aa",
	}
	got := map[uint32]LayoutWrite{}
	for _, w := range l.Writes(0) {
		got[w.Addr] = w
	}
	for addr, h := range want {
		if g := hex.EncodeToString(got[addr].Data); g != h {
			t.Errorf("0x%08X = %s, want %s (%s)", addr, g, h, got[addr].What)
		}
	}
	tbl := got[0x03000000].Data
	pattern, _ := hex.DecodeString("00000000800000008000800000008000")
	if len(tbl) != 4096 || !bytes.Equal(tbl[:16], pattern) || !bytes.Equal(tbl[4080:], pattern) {
		t.Errorf("position table % X ...", tbl[:20])
	}
	rc := got[0x01000012]
	if rc.Reserved != 8 || rc.T.DeviceType != proto.DevCard || rc.T.Port != proto.BroadcastPort || rc.After != 3*time.Second {
		t.Errorf("recalculate %+v", rc)
	}
	if te := got[0x020000AE]; te.T.Sender != proto.BroadcastSender || te.T.DeviceType != proto.DevSender {
		t.Errorf("topology end target %+v", te.T)
	}
}

// The addresses NovaLCT's code computes.
func TestPortRegisters(t *testing.T) {
	for port, want := range map[int][2]uint32{
		1: {0x02000050, 0x03100000}, 2: {0x02000059, 0x03100020}, 4: {0x0200006B, 0x03100060},
		5: {0x020000B0, 0x03100080}, 8: {0x020000CB, 0x031000E0},
		9: {0x02000130, 0x03100200}, 10: {0x02000139, 0x03100220}, 16: {0x0200016F, 0x031002E0},
	} {
		if got := [2]uint32{portReg(port), portCountReg(port)}; got != want {
			t.Errorf("port %d: %08X, want %08X", port, got, want)
		}
	}
}

func TestParseLayoutGridRejects(t *testing.T) {
	for _, bad := range []string{"", "1.1 1.2\n1.3", "1.1 x", "1.1 1.1", "1.1 1.3", "17.1", "offset 1"} {
		grid, ox, oy, err := ParseLayoutGrid(bad)
		if err == nil {
			_, err = BuildLayout(grid, 128, 128, ox, oy)
		}
		if err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestLayoutRoundTrip(t *testing.T) {
	fc := NewFakeVX4SN()
	c := NewClient(fc)
	counts := map[int]int{1: 3, 2: 2}
	l, err := c.ReadScreenLayout(0, counts, 128, 128)
	if err != nil {
		t.Fatal(err)
	}
	if g := l.FormatGrid(); !strings.Contains(g, "1.1   1.2   1.3   2.1   2.2") {
		t.Fatalf("read layout:\n%s", g)
	}
	// swap the ports: port 2 on the left, reversed cabling on port 1
	grid, ox, oy, err := ParseLayoutGrid("offset 16 8\n2.1 2.2 1.3 1.2 1.1\n")
	if err != nil {
		t.Fatal(err)
	}
	nl, err := BuildLayout(grid, 128, 128, ox, oy)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.ApplyLayout(nl.Writes(0), func(time.Duration) {}, nil); err != nil {
		t.Fatal(err)
	}
	back, err := c.ReadScreenLayout(0, counts, 128, 128)
	if err != nil {
		t.Fatal(err)
	}
	if back.FormatGrid() != nl.FormatGrid() {
		t.Errorf("read back\n%s\nwant\n%s", back.FormatGrid(), nl.FormatGrid())
	}
}

func TestSaveControllerFrame(t *testing.T) {
	b := SaveControllerFrame().EncodeRequest()
	// captured: write sender dst=255 port=0 card=0 res=6 devtype=0 addr=0x01000001 data=00
	if b[5] != 0xFF || b[6] != 0 || b[7] != 0 || b[8] != 0 || b[9] != 0 || b[10] != 1 || b[11] != 6 ||
		b[12] != 0x01 || b[13] != 0 || b[14] != 0 || b[15] != 1 || b[18] != 0 {
		t.Errorf("% X", b)
	}
}
