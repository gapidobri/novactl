package wall

import (
	"bytes"
	"testing"

	"novactl/internal/nova"
	"novactl/internal/proto"
)

// columns is a grid with port 1 on the left half and port 2 on the right,
// each cabled in rows from the top left.
func columns(cols, rows int) [][]nova.Slot {
	g := make([][]nova.Slot, rows)
	for r := range g {
		for c := range cols {
			half := cols / 2
			g[r] = append(g[r], nova.Slot{Port: 1 + c/half, Card: r*half + c%half + 1})
		}
	}
	return g
}

const (
	portArea  = 0x02000050
	portTable = 0x03000000
	saveCtl   = 0x01000001
)

func controllerRegs(t *testing.T, r *rig) (out []byte) {
	t.Helper()
	r.with(func() {
		c := nova.NewClient(r.w)
		regs := [][2]int{{0x02000024, 2}, {0x02000026, 2}, {0x02000028, 2}, {0x0200002A, 2}, {0x0200002C, 2}, {0x020001EC, 4}, {portTable, 4096}, {portTable + 4096, 4096}}
		for p := range 2 {
			a := portArea + 9*p
			regs = append(regs, [2]int{a, 1}, [2]int{a + 1, 2}, [2]int{a + 3, 2}, [2]int{a + 5, 2}, [2]int{a + 7, 2}, [2]int{0x03100000 + 32*p, 2})
		}
		for _, x := range regs {
			b, err := c.Read(nova.Sender(0), uint32(x[0]), x[1])
			if err != nil {
				t.Errorf("%08X: %v", x[0], err)
			}
			out = append(out, b...)
		}
	})
	return
}

func count(r *rig, addr uint32) (n int) {
	r.with(func() {
		for _, f := range r.writes {
			if f.Addr == addr {
				n++
			}
		}
	})
	return
}

func TestLayoutApplyRevert(t *testing.T) {
	r, e := configuring(t)
	before := controllerRegs(t, r)
	old := e.State()
	must(t, e.SetLayout(columns(8, 4)))
	s := e.State()
	if c := find(s, 2, 5); c.X != 512 || c.Y != 128 || s.Width != 1024 || !s.Unsaved || s.Applying {
		t.Errorf("%+v %+v", c, s)
	}
	if len(s.Changes) != 1 || s.Changes[0].What != "Cabling" {
		t.Errorf("%+v", s.Changes)
	}
	must(t, e.SetLayout(columns(4, 8)))
	if s = e.State(); s.Width != 512 || s.Height != 1024 || s.Changes[0] != (Change{"Layout", "1024 × 512", "512 × 1024"}) {
		t.Errorf("%+v", s.Changes)
	}
	n := count(r, 0x01000012)
	must(t, e.SetLayout(columns(4, 8))) // nothing to send
	if count(r, 0x01000012) != n {
		t.Error("the same layout was sent again")
	}
	must(t, e.LeaveConfig(LeaveRevert))
	if !bytes.Equal(before, controllerRegs(t, r)) {
		t.Error("the controller's registers differ after Revert")
	}
	s = e.State()
	if s.Config || s.Unsaved || s.Width != 1024 || s.Height != 512 || len(s.Cards) != len(old.Cards) {
		t.Errorf("%+v", s)
	}
	for i := range s.Cards {
		if !samePlace(s.Cards[i], old.Cards[i]) {
			t.Errorf("%+v, was %+v", s.Cards[i], old.Cards[i])
		}
	}
	if count(r, saveCtl) != 0 {
		t.Error("saved")
	}
}

func TestLayoutSave(t *testing.T) {
	r, e := configuring(t)
	must(t, e.SetKelvin(3200))
	must(t, e.Save())
	if count(r, saveCtl) != 0 {
		t.Error("the controller was saved without a new layout")
	}
	must(t, e.SetLayout(columns(8, 4)))
	must(t, e.LeaveConfig(LeaveKeep)) // still to be saved
	must(t, e.Save())
	if s := e.State(); count(r, saveCtl) != 1 || s.Unsaved || !s.Saved {
		t.Errorf("%d %+v", count(r, saveCtl), s)
	}
	must(t, e.EnterConfig())
	if c := e.State().Changes; len(c) != 0 {
		t.Errorf("%+v", c)
	}
}

func TestLayoutGrowsAndShrinks(t *testing.T) {
	r, e := configuring(t)
	g := columns(8, 5) // 20 per port, 16 connected
	must(t, e.SetLayout(g))
	s := e.State()
	if len(s.Cards) != 40 || find(s, 1, 20).Health != Missing || find(s, 1, 16).Health == Missing {
		t.Errorf("%d cards", len(s.Cards))
	}
	must(t, e.SetLayout(columns(8, 4)))
	if s = e.State(); len(s.Cards) != 32 || len(s.Changes) != 1 {
		t.Errorf("%d cards %+v", len(s.Cards), s.Changes)
	}
	_ = r
}

// A VX1000 has 10 ports, with registers in three places.
func TestLayoutVX1000(t *testing.T) {
	r := &rig{w: nova.NewFakeWall().AsVX1000()}
	e := start(t, r)
	s := wait(t, e, "connected", connected)
	if s.Ports != 10 || len(s.Cards) != 32 {
		t.Fatalf("%d ports, %d cards", s.Ports, len(s.Cards))
	}
	must(t, e.EnterConfig())
	g := columns(8, 4)
	var five, ten []nova.Slot
	for i := range 8 {
		five, ten = append(five, nova.Slot{Port: 5, Card: i + 1}), append(ten, nova.Slot{Port: 10, Card: i + 1})
	}
	must(t, e.SetLayout(append(g, five, ten)))
	r.with(func() {
		c := nova.NewClient(r.w)
		for port, y := range map[int]int{5: 512, 10: 640} {
			p, err := c.ReadPortRegion(0, port, 8)
			n, err2 := c.ConfiguredCards(0, port)
			if err != nil || err2 != nil || p.Y != y || p.W != 1024 || n != 8 || p.Cards[7].X != 896 {
				t.Errorf("port %d: %+v, %d cards, %v %v", port, p, n, err, err2)
			}
		}
	})
	if s := e.State(); s.Height != 768 || find(s, 10, 8).Y != 640 {
		t.Errorf("%d high", s.Height)
	}
	g[0][0] = nova.Slot{Port: 11, Card: 1}
	if e.SetLayout(g) == nil {
		t.Error("port 11 accepted")
	}
	must(t, e.LeaveConfig(LeaveRevert))
	if s := e.State(); s.Width != 1024 || s.Height != 512 || len(s.Cards) != 32 {
		t.Errorf("after Revert: %d x %d, %d cards", s.Width, s.Height, len(s.Cards))
	}
}

func TestLayoutRefused(t *testing.T) {
	r, e := configuring(t)
	small := columns(8, 3)
	gap := columns(8, 4)
	gap[0][0].Card = 99
	dup := columns(8, 4)
	dup[0][0] = dup[0][1]
	far := columns(8, 4)
	far[0][0] = nova.Slot{Port: 5, Card: 1}
	for name, g := range map[string][][]nova.Slot{"connected cards left out": small, "gap": gap, "twice": dup, "port 5": far, "empty": nil} {
		if e.SetLayout(g) == nil {
			t.Error(name)
		}
	}
	must(t, e.SetScreen(ScreenBlack))
	if e.SetLayout(columns(8, 4)) == nil {
		t.Error("changed during a blackout")
	}
	must(t, e.SetScreen(ScreenNormal))
	// If the old layout can't be read there is no way back.
	r.with(func() {
		r.fail = func(f *proto.Frame) bool { return f.Op == proto.OpRead && f.Addr == 0x020001EC }
	})
	if e.SetLayout(columns(8, 4)) == nil {
		t.Error("changed without a backup")
	}
	if n := count(r, portArea) + count(r, portTable); n != 0 || len(e.State().Changes) != 0 {
		t.Errorf("%d writes, %+v", n, e.State().Changes)
	}
	must(t, e.LeaveConfig(LeaveKeep))
	if e.SetLayout(columns(8, 4)) == nil {
		t.Error("allowed outside Configuration mode")
	}
}

func TestLayoutPartlySent(t *testing.T) {
	r, e := configuring(t)
	before := controllerRegs(t, r)
	r.with(func() {
		r.fail = func(f *proto.Frame) bool { return f.Op == proto.OpWrite && f.Addr == portTable+4096 }
	})
	if e.SetLayout(columns(8, 4)) == nil {
		t.Fatal("no error")
	}
	if s := e.State(); len(s.Changes) != 1 || !s.Unsaved || s.Applying {
		t.Errorf("%+v", s)
	}
	if e.Save() == nil {
		t.Error("saved half a layout")
	}
	r.with(func() { r.fail = nil })
	must(t, e.LeaveConfig(LeaveRevert))
	if !bytes.Equal(before, controllerRegs(t, r)) {
		t.Error("the controller's registers differ after Revert")
	}
	must(t, e.Save())
}
