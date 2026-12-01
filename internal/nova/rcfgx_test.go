package nova

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"os"
	"strings"
	"testing"
	"time"

	"novactl/internal/proto"
)

type testBlock struct {
	addr  uint32
	data  []byte
	delay uint16
}

func makeBin(blocks []testBlock) []byte {
	var body []byte
	for _, b := range blocks {
		h := make([]byte, rcfgxBlockHeaderLen)
		binary.LittleEndian.PutUint32(h[0:], uint32(rcfgxBlockHeaderLen+len(b.data)))
		binary.LittleEndian.PutUint16(h[4:], rcfgxDevCard)
		binary.LittleEndian.PutUint32(h[6:], b.addr)
		binary.LittleEndian.PutUint32(h[10:], uint32(len(b.data)))
		binary.LittleEndian.PutUint16(h[14:], b.delay)
		body = append(append(body, h...), b.data...)
	}
	hdr := make([]byte, rcfgxHeaderLen)
	copy(hdr, "RCCB")
	binary.LittleEndian.PutUint32(hdr[4:], uint32(len(hdr)+len(body)))
	var sum uint16 = rcfgxCRCSeed
	for _, x := range body {
		sum += uint16(x)
	}
	binary.LittleEndian.PutUint16(hdr[8:], sum)
	return append(hdr, body...)
}

func makeRcfgx(t *testing.T, bin []byte) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("cab.xml")
	w.Write([]byte(`<?xml version="1.0"?><ScanBoardProperty><GammaValue>24</GammaValue><StandardLedModuleProp><Name>m</Name><ModulePixelCols>16</ModulePixelCols><ModulePixelRows>128</ModulePixelRows><ScanType>Scan_16</ScanType><DriverChipType><ChipCode>51</ChipCode></DriverChipType></StandardLedModuleProp><Width>128</Width><Height>128</Height><ModuleCols>8</ModuleCols><ModuleRows>1</ModuleRows></ScanBoardProperty>`))
	w, _ = zw.Create("cab.bin")
	w.Write(bin)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

var sampleBlocks = []testBlock{
	{0x010000FA, []byte{0x5A}, 100},
	{regCardParams, fakeCardParams(), 0},
	{0x010000C1, []byte{0x00}, 3000},
}

func TestParseRcfgx(t *testing.T) {
	r, err := ParseRcfgx(makeRcfgx(t, makeBin(sampleBlocks)))
	if err != nil {
		t.Fatal(err)
	}
	if r.Info.Name != "cab" || r.Info.Width != 128 || r.Info.Module.ModulePixelRows != 128 ||
		r.Info.Module.Chip != 51 || r.Info.Module.ScanType != "Scan_16" || r.Info.ModuleCols != 8 {
		t.Errorf("info %+v", r.Info)
	}
	if len(r.Blocks) != 3 || r.Blocks[0].Delay != 100*time.Millisecond || r.Blocks[2].Delay != 3*time.Second ||
		len(r.Blocks[1].Data) != 512 || !r.Blocks[0].IsControl() || r.Blocks[1].IsControl() {
		t.Errorf("blocks %+v", r.Blocks)
	}
}

func TestParseRcfgxBinRejects(t *testing.T) {
	good := makeBin(sampleBlocks)
	for name, mutate := range map[string]func([]byte) []byte{
		"checksum":  func(b []byte) []byte { b[len(b)-1]++; return b },
		"size":      func(b []byte) []byte { return b[:len(b)-1] },
		"device":    func(b []byte) []byte { b[64+4] = 0; return b },
		"blocklen":  func(b []byte) []byte { b[64] = 40; return b },
		"no blocks": func(b []byte) []byte { return makeBin(nil) },
	} {
		b := mutate(append([]byte(nil), good...))
		if _, err := ParseRcfgxBin(b); err == nil {
			t.Errorf("%s: accepted a bad file", name)
		}
	}
}

func TestApplyRcfgx(t *testing.T) {
	r, _ := ParseRcfgx(makeRcfgx(t, makeBin(sampleBlocks)))
	fc := NewFakeVX4SN()
	fc.Senders[0].Ports[0][2].Regs[regCardParams] = make([]byte, cardParamsLen)
	c := NewClient(fc)
	var slept []time.Duration
	if err := c.ApplyRcfgx(Card(0, 0, 2), r, func(d time.Duration) { slept = append(slept, d) }, nil); err != nil {
		t.Fatal(err)
	}
	// 1 + 2 (512 bytes in two 256-byte parts) + 1 writes, all to port 0 card 2
	want := []struct {
		addr uint32
		n    int
	}{{0x010000FA, 1}, {0x02000000, 256}, {0x02000100, 256}, {0x010000C1, 1}}
	if len(fc.Log) != len(want) {
		t.Fatalf("%d frames, want %d", len(fc.Log), len(want))
	}
	for i, w := range want {
		f := fc.Log[i]
		if f.Op != proto.OpWrite || f.Addr != w.addr || len(f.Data) != w.n || f.Port != 0 || f.Card != 2 {
			t.Errorf("frame %d: %v", i, f)
		}
	}
	if len(slept) != 2 || slept[0] != 100*time.Millisecond || slept[1] != 3*time.Second {
		t.Errorf("delays %v", slept)
	}

	// verify reads the table back (both parts) and skips control writes
	fc.Log = nil
	checks, err := c.VerifyRcfgx(Card(0, 0, 2), r)
	if err != nil {
		t.Fatal(err)
	}
	if !checks[0].Skipped || checks[1].Diffs != 0 || checks[1].Err != nil || !checks[2].Skipped {
		t.Errorf("checks %+v", checks)
	}
	for _, f := range fc.Log {
		if f.Op != proto.OpRead {
			t.Errorf("verify sent a non-read %v", f)
		}
	}
}

func TestVerifyRcfgxDiff(t *testing.T) {
	r, _ := ParseRcfgx(makeRcfgx(t, makeBin(sampleBlocks)))
	fc := NewFakeVX4SN()
	fc.Senders[0].Ports[0][0].Regs[regCardParams][300] ^= 1
	checks, err := NewClient(fc).VerifyRcfgx(Card(0, 0, 0), r)
	if err != nil {
		t.Fatal(err)
	}
	if checks[1].Diffs != 1 || checks[1].FirstOff != 300 {
		t.Errorf("%+v", checks[1])
	}
}

// The user's real file, when present in the repo root (not committed).
func TestParseRealRcfgx(t *testing.T) {
	data, err := os.ReadFile("../../legend_mini.rcfgx")
	if err != nil {
		t.Skip("legend_mini.rcfgx not present")
	}
	r, err := ParseRcfgx(data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.Info.Name, "legend_mini") || r.Info.Module.Chip != 51 || len(r.Blocks) != 35 {
		t.Errorf("name %q chip %d blocks %d", r.Info.Name, r.Info.Module.Chip, len(r.Blocks))
	}
}

func TestNoReadbackAndBrightness(t *testing.T) {
	filler := bytes.Repeat([]byte{0xFF, 0xFF, 0xFF, 0x50}, 64)
	r, _ := ParseRcfgx(makeRcfgx(t, makeBin(append(sampleBlocks,
		testBlock{0x13000000, bytes.Repeat([]byte{1}, 256), 0},
		testBlock{0x26000000, bytes.Repeat([]byte{2}, 256), 0}))))
	fc := NewFakeVX4SN()
	regs := fc.Senders[0].Ports[0][0].Regs
	regs[0x13000000], regs[0x26000000] = filler, filler
	checks, err := NewClient(fc).VerifyRcfgx(Card(0, 0, 0), r)
	if err != nil {
		t.Fatal(err)
	}
	if !checks[3].NoReadback || !checks[4].NoReadback || checks[1].NoReadback {
		t.Errorf("%+v", checks)
	}

	b, _ := r.Brightness()
	r2 := r.WithBrightness(b + 1)
	if v, _ := r2.Brightness(); v != b+1 {
		t.Errorf("brightness %d", v)
	}
	if v, _ := r.Brightness(); v != b {
		t.Error("WithBrightness modified the original")
	}
}

func TestSaveFrame(t *testing.T) {
	b := SaveFrame(Target{Sender: 0, Port: proto.BroadcastPort, Card: proto.BroadcastCard}).EncodeRequest()
	// as captured from NovaLCT: devtype 1, port FF, card FFFF, write, reserved 0, addr 0x01000011, len 1, data 00
	if b[6] != 1 || b[7] != 0xFF || b[8] != 0xFF || b[9] != 0xFF || b[10] != 1 || b[11] != 0 ||
		b[12] != 0x11 || b[13] != 0 || b[14] != 0 || b[15] != 1 || b[16] != 1 || b[18] != 0 {
		t.Errorf("% X", b)
	}
}

func TestSaveAndWait(t *testing.T) {
	fc := NewFakeVX4SN()
	c := NewClient(fc)
	if err := c.SaveCardConfig(Target{DeviceType: proto.DevCard, Port: 0, Card: proto.BroadcastCard}); err != nil {
		t.Fatal(err)
	}
	if fc.Saves != 1 {
		t.Fatalf("saves %d", fc.Saves)
	}
	var slept time.Duration
	first := Target{DeviceType: proto.DevCard, Port: 0, Card: 0}
	busy, err := c.WaitSaved(first, 100*time.Millisecond, 10, func(d time.Duration) { slept += d })
	if err != nil || busy != 3 || slept != 300*time.Millisecond {
		t.Fatalf("busy %d slept %v err %v", busy, slept, err)
	}
	poll := fc.Log[len(fc.Log)-1]
	if poll.Reserved != 9 || poll.Addr != 0x02000200 || poll.Length != 256 || poll.DeviceType != proto.DevCard {
		t.Errorf("poll %v reserved %d", poll, poll.Reserved)
	}
	fc.SaveBusyPolls = 100
	_ = c.SaveCardConfig(first)
	if _, err := c.WaitSaved(first, 0, 5, func(time.Duration) {}); err != ErrSaveTimeout {
		t.Errorf("want timeout, got %v", err)
	}
}
