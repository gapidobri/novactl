package nova

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"novactl/internal/proto"
)

func newTestClient() (*Client, *FakeController) {
	fc := NewFakeVX4SN()
	c := NewClient(fc)
	c.Serial = func() byte { return 0 }
	return c, fc
}

func TestControllersHandshake(t *testing.T) {
	c, _ := newTestClient()
	cs, err := c.Controllers()
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 {
		t.Fatalf("want 1 controller, got %d", len(cs))
	}
	got := cs[0]
	if got.Model() != "VX4S_N" || got.Serial != "DEADBEEF00000001" || got.Name != "Stage" {
		t.Fatalf("bad handshake: %+v model=%s", got, got.Model())
	}
}

func TestHandshakeRequestSequence(t *testing.T) {
	c, fc := newTestClient()
	if _, err := c.Handshake(0); err != nil {
		t.Fatal(err)
	}
	// ControllerProcessor.ReadEquipmentType: model id, SN, name (ReadMaxPackageSize omitted).
	want := []struct {
		addr uint32
		n    uint16
	}{{0x2, 2}, {0x16, 8}, {0x14000000, 88}}
	if len(fc.Log) != len(want) {
		t.Fatalf("want %d requests, got %d", len(want), len(fc.Log))
	}
	for i, w := range want {
		f := fc.Log[i]
		if f.Op != proto.OpRead || f.DeviceType != proto.DevSender || f.Addr != w.addr || f.Length != w.n {
			t.Errorf("request %d = %v, want read 0x%X len %d", i, f, w.addr, w.n)
		}
	}
}

func TestParseCardCounts(t *testing.T) {
	// port1: 3 cards, port2: 2 cards, port3: none, port4: none, then end.
	data := []byte{2, 1, 3, 0, 1, 2, 0, 0, 0, 0, 0, 0, 0, 0xFF, 0, 0, 0, 0, 0}
	got := parseCardCounts(data)
	want := []PortCards{{1, 3}, {2, 2}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestCardCountsAndProbeAgree(t *testing.T) {
	c, _ := newTestClient()
	a, err := c.CardCounts(0, time.Millisecond, 3)
	if err != nil {
		t.Fatal(err)
	}
	b := c.ProbeCards(0, 4, 64)
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("CardCounts %v != ProbeCards %v", a, b)
	}
}

func TestFormatVersion(t *testing.T) {
	cases := map[uint32]string{0x00010604: "4.6.1.0", 0x00A01004: "4.10.A0.0"}
	for v, want := range cases {
		if got := FormatVersion(v); got != want {
			t.Errorf("FormatVersion(%08X) = %s want %s", v, got, want)
		}
	}
}

func TestVersionsAndStatus(t *testing.T) {
	c, _ := newTestClient()
	sv, err := c.SenderVersions(0)
	if err != nil || sv.MCU != "4.6.3.1" || sv.Remark != "VX4S-N main" {
		t.Fatalf("new-style sender versions %+v %v", sv, err)
	}
	c2, fc2 := newTestClient()
	fc2.Senders[0].Regs[regVersionWay] = []byte{0}
	sv, err = c2.SenderVersions(0)
	if err != nil || sv.MCU != "4.6.2.0" || sv.FPGA != "4.7.0.0" {
		t.Fatalf("old-style sender versions %+v %v", sv, err)
	}
	cv, err := c.CardVersions(Card(0, 1, 1))
	if err != nil || cv.FPGA != "4.6.1.0" {
		t.Fatalf("card versions %+v %v", cv, err)
	}
	st, err := c.CardStatus(Card(0, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if st.Temperature.Format("°C") != "41.0°C" || st.Humidity.Format("%") != "n/a" || st.Voltage.Format("V") != "5.0V" {
		t.Fatalf("status %+v", st)
	}
}

func TestParseCardStatusNegativeTemp(t *testing.T) {
	s := parseCardStatus([]byte{0x81, 10, 0x80 | 40, 0})
	if s.Temperature.Value != -5 || !s.Humidity.Valid || s.Humidity.Value != 40 || s.Voltage.Valid {
		t.Fatalf("%+v", s)
	}
}

func TestBrightnessBroadcast(t *testing.T) {
	c, fc := newTestClient()
	if err := c.SetBrightness(AllCards, 128); err != nil {
		t.Fatal(err)
	}
	for p := 0; p < 2; p++ {
		v, err := c.Brightness(Card(0, byte(p), 0))
		if err != nil || v != 128 {
			t.Fatalf("port %d brightness %d %v", p, v, err)
		}
	}
	w := fc.Log[0]
	if w.Dst != 0xFF || w.Port != 0xFF || w.Card != 0xFFFF || w.DeviceType != 1 || w.Addr != 0x02000001 {
		t.Fatalf("broadcast frame wrong: %v", w)
	}
}

type wr struct {
	addr uint32
	val  byte
}

func writes(log []*proto.Frame) []wr {
	var out []wr
	for _, f := range log {
		if f.Op == proto.OpWrite {
			out = append(out, wr{f.Addr, f.Data[0]})
		}
	}
	return out
}

// Sequences from UC_SceeenControlOperate (NovaLCT Screen Control page).
func TestTestModeSequences(t *testing.T) {
	c, fc := newTestClient()
	if err := c.SetTestMode(AllCards, TestWhite); err != nil {
		t.Fatal(err)
	}
	want := []wr{{regSelfTestMode, 5}, {regLockMode, 0}, {regKillMode, 0}}
	if got := writes(fc.Log); !reflect.DeepEqual(got, want) {
		t.Fatalf("pattern: got %v want %v", got, want)
	}
	m, err := c.TestMode(Card(0, 1, 0))
	if err != nil || m != TestWhite {
		t.Fatalf("mode %v %v", m, err)
	}

	fc.Log = nil
	if err := c.SetTestMode(AllCards, TestNormal); err != nil {
		t.Fatal(err)
	}
	want = []wr{{regLockMode, 0}, {regSelfTestMode, 1}, {regSelfTestMode, 0}, {regKillMode, 0}}
	if got := writes(fc.Log); !reflect.DeepEqual(got, want) {
		t.Fatalf("off: got %v want %v", got, want)
	}
	if m, _ := c.TestMode(Card(0, 0, 0)); m != TestNormal {
		t.Fatalf("after off mode = %v", m)
	}
}

func TestScreenBlackFreeze(t *testing.T) {
	c, fc := newTestClient()
	_ = c.SetScreenMode(AllCards, ScreenBlack)
	_ = c.SetScreenMode(AllCards, ScreenFreeze)
	want := []wr{{regKillMode, 0xFF}, {regLockMode, 0xFF}}
	if got := writes(fc.Log); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

const ctXML = `<?xml version="1.0" encoding="utf-8"?>
<ArrayOfColorTempRGBMapping xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">
	 <ColorTempRGBMapping><ColorTemp>6500</ColorTemp><MapType>deg_2</MapType><RedBright>255</RedBright><GreenBright>249</GreenBright><BlueBright>253</BlueBright></ColorTempRGBMapping>
  <ColorTempRGBMapping><ColorTemp>6500</ColorTemp><MapType>deg_10</MapType><RedBright>1</RedBright><GreenBright>1</GreenBright><BlueBright>1</BlueBright></ColorTempRGBMapping>
  <ColorTempRGBMapping><ColorTemp>3200</ColorTemp><MapType>deg_2</MapType><RedBright>255</RedBright><GreenBright>180</GreenBright><BlueBright>107</BlueBright></ColorTempRGBMapping>
</ArrayOfColorTempRGBMapping>`

func TestColorTemp(t *testing.T) {
	tbl, err := ParseColorTempTable(strings.NewReader(ctXML))
	if err != nil {
		t.Fatal(err)
	}
	rgb, err := tbl.Lookup(6500)
	if err != nil || rgb != (RGB{255, 249, 253}) {
		t.Fatalf("lookup %v %v (deg_10 entry must be ignored)", rgb, err)
	}
	if _, err := tbl.Lookup(5000); err == nil {
		t.Fatal("expected miss")
	}
	c, fc := newTestClient()
	if err := c.SetChannelBrightness(AllCards, rgb); err != nil {
		t.Fatal(err)
	}
	if len(fc.Log) != 3 || fc.Log[0].Addr != 0x02000002 || fc.Log[2].Addr != 0x02000004 {
		t.Fatalf("expected 3 separate R,G,B writes, got %v", fc.Log)
	}
	got, err := c.ChannelBrightness(Card(0, 0, 2))
	if err != nil || got != rgb {
		t.Fatalf("read back %v %v", got, err)
	}
	if k, ok := tbl.Reverse(got); !ok || k != 6500 {
		t.Fatalf("reverse %d %v", k, ok)
	}
}

// nackOnBroadcast answers every broadcast write with a non-zero ack.
type nackOnBroadcast struct{ *FakeController }

func (n nackOnBroadcast) Exchange(req []byte, l int) ([]byte, error) {
	f, _, _ := proto.DecodeRequest(req)
	resp, err := n.FakeController.Exchange(req, l)
	if err == nil && f.Op == proto.OpWrite && f.Card == proto.BroadcastCard {
		r, _ := proto.FindReply(resp)
		r.Ack = 1
		resp = r.EncodeReply()
	}
	return resp, err
}

func TestBroadcastWriteIgnoresAck(t *testing.T) {
	fc := NewFakeVX4SN()
	c := NewClient(nackOnBroadcast{fc})
	if err := c.SetBrightness(AllCards, 10); err != nil {
		t.Fatalf("broadcast write should ignore ack: %v", err)
	}
	if v, _ := c.Brightness(Card(0, 0, 0)); v != 10 {
		t.Fatalf("value not applied: %d", v)
	}
	c2 := NewClient(nackOnBroadcast{NewFakeVX4SN()})
	if err := c2.Write(Card(0, 0, 0), regBrightness, []byte{1}); err != nil {
		t.Fatalf("unicast write: %v", err)
	}
}

// flaky fails the first n exchanges with a transport error.
type flaky struct {
	*FakeController
	n int
}

func (f *flaky) Exchange(req []byte, l int) ([]byte, error) {
	if f.n > 0 {
		f.n--
		return nil, errNoDevice
	}
	return f.FakeController.Exchange(req, l)
}

func TestReadRetries(t *testing.T) {
	c := NewClient(&flaky{NewFakeVX4SN(), 1})
	if _, err := c.Read(Sender(0), regModelID, 2); err == nil {
		t.Fatal("no retries: expected failure")
	}
	c = NewClient(&flaky{NewFakeVX4SN(), 1})
	c.Retries = 1
	if _, err := c.Read(Sender(0), regModelID, 2); err != nil {
		t.Fatalf("one retry should succeed: %v", err)
	}
	// A device NACK is an answer, not a timeout: no retry.
	fc := NewFakeVX4SN()
	c = NewClient(fc)
	c.Retries = 3
	if _, err := c.Read(Sender(0), 0x7FFFFFFF, 1); err == nil || len(fc.Log) != 1 {
		t.Fatalf("NACK retried: err=%v requests=%d", err, len(fc.Log))
	}
}

func TestReadCardConfig(t *testing.T) {
	fc := NewFakeVX4SN()
	c := NewClient(fc)
	cc, err := c.ReadCardConfig(Card(0, 1, 1))
	if err != nil {
		t.Fatal(err)
	}
	if cc.Source != "sender 0 port 2 card 1" {
		t.Errorf("source %q", cc.Source)
	}
	var names []string
	for _, b := range cc.Blocks {
		names = append(names, b.Name)
	}
	if got := strings.Join(names, ","); got != "params,runline,gamma-red,gamma-green,gamma-blue" {
		t.Errorf("blocks %s", got)
	}
	if n := len(cc.Block(regModuleRunLine)); n != 2*fakeTotalPoints {
		t.Errorf("runline %d bytes", n)
	}
	for _, f := range fc.Log {
		if f.Op != proto.OpRead || f.DeviceType != proto.DevCard || f.Port != 1 || f.Card != 1 {
			t.Errorf("unexpected request %v", f)
		}
	}

	p, err := cc.Params()
	if err != nil {
		t.Fatal(err)
	}
	if p.Width != 128 || p.Height != 128 || p.ModuleWidth != 64 || p.ModulesX != 2 ||
		p.ChipName() != "ICN2038S" || p.ScanName() != "1/32 scan" || p.DecoderName() != "Decode138" ||
		p.GrayDepth != 14 || p.Gamma != 2.8 || p.RefreshMultiple != 8 {
		t.Errorf("params %+v", p)
	}

	// round trip through the file format
	js, err := json.Marshal(cc)
	if err != nil {
		t.Fatal(err)
	}
	var back CardConfig
	if err := json.Unmarshal(js, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(&back, cc) {
		t.Errorf("round trip mismatch")
	}
}

func TestReadCardConfigOptionalTables(t *testing.T) {
	fc := NewFakeVX4SN()
	delete(fc.Senders[0].Ports[0][0].Regs, regGreenGammaTbl)
	cc, err := NewClient(fc).ReadCardConfig(Card(0, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if cc.Block(regGreenGammaTbl) != nil || cc.Block(regBlueGammaTbl) == nil {
		t.Error("NACKed table should be skipped, the rest kept")
	}
	if _, err := NewClient(fc).ReadCardConfig(AllCards); err == nil {
		t.Error("broadcast read should fail")
	}
}

func TestParseCardParamsExtendedChip(t *testing.T) {
	b := fakeCardParams()
	b[12], b[503], b[504] = 0xFF, 1, 0 // 255 + 1
	p, _ := ParseCardParams(b)
	if p.Chip != 256 {
		t.Errorf("chip %d", p.Chip)
	}
	if _, err := ParseCardParams(b[:100]); err == nil {
		t.Error("short table should fail")
	}
}

func TestReadSplitsAtMaxPacket(t *testing.T) {
	fc := NewFakeVX4SN()
	b, err := NewClient(fc).Read(Card(0, 0, 0), regCardParams, cardParamsLen)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(b, fakeCardParams()) {
		t.Error("data mismatch")
	}
	if len(fc.Log) != 2 || fc.Log[0].Addr != 0x02000000 || fc.Log[0].Length != 256 ||
		fc.Log[1].Addr != 0x02000100 || fc.Log[1].Length != 256 {
		for _, f := range fc.Log {
			t.Log(f)
		}
		t.Error("want two 256-byte parts at 0x02000000 and 0x02000100")
	}
}

func TestPortLayout(t *testing.T) {
	pos, err := NewClient(NewFakeVX4SN()).PortLayout(0, 0, 3)
	if err != nil {
		t.Fatal(err)
	}
	want := []CardPos{{0, 0}, {128, 0}, {256, 0}}
	if !slices.Equal(pos, want) {
		t.Errorf("got %v, want %v", pos, want)
	}
}
