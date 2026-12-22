package nova

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"

	"novactl/internal/proto"
)

// echoCard makes the fake answer some addresses like the real card: with the
// last page read from the 0x03/0x04 tables.
type echoCard struct {
	*FakeController
	last []byte
}

func isEchoAddr(a uint32) bool {
	switch a >> 24 {
	case 0x11, 0x13, 0x26, 0x28, 0x50:
		return true
	}
	return a >= 0x1B000000 && a < 0x1B000400
}

func (e *echoCard) Exchange(req []byte, n int) ([]byte, error) {
	f, _, err := proto.DecodeRequest(req)
	if err != nil {
		return nil, err
	}
	if f.Op == proto.OpRead && isEchoAddr(f.Addr) {
		e.Log = append(e.Log, f)
		r := &proto.Frame{Serial: f.Serial, Src: f.Dst, Dst: proto.AddrComputer, DeviceType: f.DeviceType,
			Port: f.Port, Card: f.Card, Op: f.Op, Addr: f.Addr, Length: f.Length, Data: e.last[:f.Length]}
		return r.EncodeReply(), nil
	}
	out, err := e.FakeController.Exchange(req, n)
	if f.Op == proto.OpRead && f.Length == 256 && (f.Addr>>24 == 3 || f.Addr>>24 == 4) {
		regs, _ := e.targets(f)
		e.last, _ = lookup(regs[0], f.Addr, 256)
	}
	return out, err
}

// retrievableFake loads card 0 with a distinct pattern in every table.
func retrievableFake() (*echoCard, map[uint32][]byte) {
	fc := NewFakeVX4SN()
	params := fakeCardParams()
	params[12] = retrieveChip
	params[0x100], params[0x101], params[0x102] = 0, 1, 0
	regs := map[uint32][]byte{regCardModelID: {0x09, 0x45}}
	for i, s := range retrieveSteps(fakeTotalPoints) {
		if s.n == 0 {
			continue
		}
		d := make([]byte, s.n)
		for k := range d {
			d[k] = byte(k*7 + k>>8*13 + i)
		}
		if s.addr>>24 == 2 {
			copy(d, params)
		}
		regs[s.addr] = d
	}
	fc.Senders[0].Ports[0][0].Regs = regs
	return &echoCard{FakeController: fc}, regs
}

func TestRetrieveRcfgx(t *testing.T) {
	e, regs := retrievableFake()
	r, omitted, err := NewClient(e).RetrieveRcfgx(Card(0, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if want := []uint32{0x13000000, 0x11000000, 0x1B000000, 0x28000000, 0x26000000, 0x50000000}; !slices.Equal(omitted, want) {
		t.Errorf("omitted %08X, want %08X", omitted, want)
	}
	for _, f := range e.Log {
		if f.Op != proto.OpRead {
			t.Fatalf("retrieve sent a non-read %v", f)
		}
	}
	file, err := r.Encode("card")
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseRcfgx(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Blocks) != 35-len(omitted) || got.Info.Name != "card" || got.Info.Width != 128 || got.Info.Module.Chip != retrieveChip {
		t.Errorf("%d blocks, info %+v", len(got.Blocks), got.Info)
	}
	for i, b := range got.Blocks {
		if b.Delay != r.Blocks[i].Delay || b.Addr != r.Blocks[i].Addr {
			t.Errorf("block %d changed by the round trip", i)
		}
		if !b.IsControl() && !bytes.Equal(b.Data, regs[b.Addr]) {
			t.Errorf("0x%08X differs from the card", b.Addr)
		}
	}
}

func TestRetrieveRcfgxRefuses(t *testing.T) {
	e, regs := retrievableFake()
	regs[regCardParams][0x101] = 5
	if _, _, err := NewClient(e).RetrieveRcfgx(Card(0, 0, 0)); err == nil || !strings.Contains(err.Error(), "test pattern") {
		t.Errorf("test pattern: %v", err)
	}
	if _, _, err := NewClient(NewFakeVX4SN()).RetrieveRcfgx(Card(0, 0, 0)); err == nil || !strings.Contains(err.Error(), "only known for") {
		t.Errorf("unknown card: %v", err)
	}
}

// A card holding the user's real file must give that file back, apart from
// the blocks the card can't return.
func TestRetrieveRealRcfgx(t *testing.T) {
	data, err := os.ReadFile("../../legend_mini.rcfgx")
	if err != nil {
		t.Skip("legend_mini.rcfgx not present")
	}
	want, err := ParseRcfgx(data)
	if err != nil {
		t.Fatal(err)
	}
	fc := NewFakeVX4SN()
	regs := map[uint32][]byte{regCardModelID: {0x09, 0x45}}
	for _, b := range want.Blocks {
		regs[b.Addr] = b.Data
	}
	fc.Senders[0].Ports[0][0].Regs = regs
	got, omitted, err := NewClient(&echoCard{FakeController: fc}).RetrieveRcfgx(Card(0, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(omitted) != 6 {
		t.Errorf("omitted %08X", omitted)
	}
	i := 0
	for _, w := range want.Blocks {
		if slices.Contains(omitted, w.Addr) {
			continue
		}
		if g := got.Blocks[i]; g.Addr != w.Addr || g.Delay != w.Delay || !bytes.Equal(g.Data, w.Data) {
			t.Errorf("block %d: 0x%08X, file has 0x%08X, or data/delay differ", i, g.Addr, w.Addr)
		}
		i++
	}
}
