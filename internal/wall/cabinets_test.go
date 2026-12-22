package wall

import (
	"bytes"
	"maps"
	"testing"
	"time"

	"novactl/internal/nova"
	"novactl/internal/proto"
)

const (
	gammaTable = 0x05000000
	kill       = 0x010000FA // the first write of every send
)

func comparing(t *testing.T) (*rig, *Engine) {
	t.Helper()
	r, e := configuring(t)
	must(t, e.CheckCards(true))
	wait(t, e, "compared", compared)
	return r, e
}

func compared(s State) bool {
	for _, c := range s.Cards {
		if c.Health != Missing && c.Config == "" {
			return false
		}
	}
	return !s.Checking
}

// tables reads a card's whole configuration, past the engine.
func tables(t *testing.T, r *rig, port, num int) (out []byte) {
	t.Helper()
	r.with(func() {
		x, err := nova.NewClient(r.w).ReadCardTables(nova.Card(0, byte(port-1), uint16(num-1)), nil, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range x.Blocks {
			out = append(out, b.WithoutState()...)
		}
	})
	return
}

func TestCompareCards(t *testing.T) {
	r, e := comparing(t)
	s := e.State()
	for _, c := range s.Cards {
		if same, want := c.Config == find(s, 1, 1).Config, !(c.Port == 1 && c.Num == 6 || c.Port == 2 && c.Num == 7); same != want {
			t.Errorf("%d.%d matches: %v", c.Port, c.Num, same)
		}
	}
	if c := find(s, 1, 1); c.Module == "" || c.Chip == "" || c.Scan == "" {
		t.Errorf("%+v", c)
	}
	r.with(func() {
		if len(r.writes) != 0 {
			t.Errorf("comparing wrote %v", r.writes)
		}
	})
	// Brightness, colour and patterns aren't configuration.
	must(t, e.SetKelvin(3200))
	must(t, e.SetBrightness(30, 0))
	must(t, e.SetPattern("red"))
	was := find(s, 1, 1).Config
	must(t, e.LeaveConfig(LeaveKeep))
	must(t, e.EnterConfig())
	must(t, e.CheckCards(true))
	if s := wait(t, e, "compared again", compared); find(s, 1, 1).Config != was {
		t.Error("changed with the brightness")
	}
}

func TestSendConfig(t *testing.T) {
	r, e := comparing(t)
	good, odd := tables(t, r, 1, 1), tables(t, r, 1, 6)
	if bytes.Equal(good, odd) {
		t.Fatal("1.06 should differ")
	}
	must(t, e.SetKelvin(3200))
	must(t, e.SetBrightness(20, 0))
	must(t, e.SendConfig("1.01"))
	s := wait(t, e, "verified", func(s State) bool { return logged(s, "settings verified on 31") })
	if find(s, 1, 6).Config != find(s, 1, 1).Config || !s.Unsaved || s.Job != "" || s.Applying {
		t.Errorf("%+v", s)
	}
	if !bytes.Equal(tables(t, r, 1, 6), good) {
		t.Error("1.06 wasn't changed")
	}
	want, _ := nova.DefaultColorTemps.Lookup(3200)
	if bri, rgb, _ := onCard(r); bri != 51 || rgb != want {
		t.Errorf("the levels changed: %d %v", bri, rgb)
	}
	if len(s.Changes) != 3 || s.Changes[0] != (Change{"Card configuration", "", "from 1.01"}) {
		t.Errorf("%+v", s.Changes)
	}
	// Revert puts the levels back, but not the configuration.
	must(t, e.LeaveConfig(LeaveRevert))
	if !bytes.Equal(tables(t, r, 1, 6), good) {
		t.Error("the configuration changed")
	}
	if bri, rgb, _ := onCard(r); bri != 163 || rgb != (nova.RGB{R: 255, G: 255, B: 255}) {
		t.Errorf("levels after Revert: %d %v", bri, rgb)
	}
	if s := e.State(); s.Config || !s.Unsaved || !logged(s, "keep the card configuration from 1.01") {
		t.Errorf("%+v", s)
	}
	if n := count(r, kill); n != 1 {
		t.Errorf("%d sends", n)
	}
	must(t, e.EnterConfig())
	if s := e.State(); len(s.Changes) != 0 || s.Check != "" {
		t.Errorf("%+v", s)
	}
}

const scanTable = 0x04000000

// scanReads counts the reads of scan tables, by card, from now on.
func scanReads(r *rig) func() map[uint16]int {
	n := map[uint16]int{}
	r.with(func() {
		r.fail = func(f *proto.Frame) bool {
			if f.Op == proto.OpRead && f.DeviceType == proto.DevCard && f.Addr == scanTable {
				n[uint16(f.Port)<<8|f.Card]++
			}
			return false
		}
	})
	return func() (out map[uint16]int) { r.with(func() { out = maps.Clone(n) }); return }
}

// After a send only the quick check runs. A cabinet whose scan table is wrong
// passes it, and is found by the full one.
func TestQuickThenFullCheck(t *testing.T) {
	r, e := comparing(t)
	if e.State().Check != "full" {
		t.Error("the first comparison must be full")
	}
	must(t, e.SendConfig("1.01"))
	reads := scanReads(r)
	s := wait(t, e, "quick", func(s State) bool { return logged(s, "Card settings verified on 31") })
	if n := reads(); len(n) != 0 || s.Check != "quick" {
		t.Errorf("quick check read scan tables: %v", n)
	}
	r.with(func() {
		if err := nova.NewClient(r.w).Write(nova.Card(0, 0, 3), scanTable+0x1000, []byte{0xAB, 0xCD}); err != nil {
			t.Fatal(err)
		}
	})
	must(t, e.CheckCards(true))
	s = wait(t, e, "full", func(s State) bool { return logged(s, "didn't arrive at 1.04") })
	if s.Check != "full" || !compared(s) || find(s, 1, 4).Config == find(s, 1, 1).Config || find(s, 1, 5).Config != find(s, 1, 1).Config {
		t.Errorf("%+v", find(s, 1, 4))
	}
	if n := reads(); len(n) != 31 {
		t.Errorf("%d scan tables read", len(n))
	}
	must(t, e.SendConfig("1.01"))
	wait(t, e, "quick again", compared)
	must(t, e.CheckCards(true))
	wait(t, e, "verified", func(s State) bool { return logged(s, "Card configuration verified on 31") })
}

// Sending needs no comparison, and reads only the source in full.
func TestSendWithoutComparing(t *testing.T) {
	r, e := configuring(t)
	good := tables(t, r, 1, 1)
	reads := scanReads(r)
	must(t, e.SendConfig("1.01"))
	if n := reads(); len(n) != 1 {
		t.Errorf("read %d cards", len(n))
	}
	if !bytes.Equal(tables(t, r, 1, 6), good) {
		t.Error("not sent")
	}
}

func fileOf(t *testing.T, r *rig, port, num int) (f *nova.Rcfgx) {
	t.Helper()
	r.with(func() {
		var err error
		if f, _, err = nova.NewClient(r.w).RetrieveRcfgx(nova.Card(0, byte(port-1), uint16(num-1))); err != nil {
			t.Fatal(err)
		}
	})
	return
}

func TestConfigFile(t *testing.T) {
	r, e := comparing(t)
	if e.SendConfig("") == nil {
		t.Error("sent without a file")
	}
	must(t, e.OpenFile("odd", fileOf(t, r, 1, 6)))
	s := e.State()
	if s.File == nil || s.File.Name != "odd" || s.File.W != 128 || !find(s, 1, 6).FileMatch || find(s, 1, 1).FileMatch {
		t.Errorf("%+v", s.File)
	}
	must(t, e.SendConfig(""))
	s = wait(t, e, "compared", compared)
	if !find(s, 1, 1).FileMatch || s.Changes[0].To != "from odd" {
		t.Errorf("%+v", s.Changes)
	}
	must(t, e.LeaveConfig(LeaveSave))
	if s := e.State(); s.Unsaved || r.w.Saves != 1 {
		t.Errorf("%+v", s)
	}
}

func TestSendConfigRefused(t *testing.T) {
	r, e := configuring(t)
	for _, id := range []string{"2.07", "9.99"} {
		if e.SendConfig(id) == nil {
			t.Error(id)
		}
	}
	must(t, e.SetPattern("red"))
	if e.SendConfig("1.01") == nil {
		t.Error("sent with a test pattern")
	}
	must(t, e.SetPattern("off"))
	must(t, e.SetScreen(ScreenBlack))
	if e.SendConfig("1.01") == nil {
		t.Error("sent during a blackout")
	}
	must(t, e.SetScreen(ScreenNormal))
	r.with(func() {
		r.fail = func(f *proto.Frame) bool {
			return f.Op == proto.OpRead && f.Addr == gammaTable && f.Card == 0 && f.Port == 0
		}
	})
	if e.SendConfig("1.01") == nil {
		t.Error("sent without reading the source")
	}
	r.with(func() {
		r.fail = nil
		r.w.Senders[0].Ports[0][4].Regs[0] = []byte{0x01, 0x45}
	})
	if e.SendConfig("1.01") == nil {
		t.Error("sent to another type of card")
	}
	if n := count(r, kill); n != 0 || len(e.State().Changes) != 0 || e.State().Job != "" {
		t.Errorf("%d sends, %+v", n, e.State())
	}
}

func TestSendConfigPartly(t *testing.T) {
	r, e := comparing(t)
	odd := tables(t, r, 1, 6)
	r.with(func() {
		r.fail = func(f *proto.Frame) bool { return f.Op == proto.OpWrite && f.Addr == gammaTable+256 }
	})
	if e.SendConfig("1.06") == nil {
		t.Fatal("no error")
	}
	if e.Save() == nil {
		t.Error("saved half a configuration")
	}
	r.with(func() { r.fail = nil })
	must(t, e.LeaveConfig(LeaveRevert))
	if e.Save() == nil {
		t.Error("saved half a configuration after Revert")
	}
	must(t, e.EnterConfig())
	must(t, e.SendConfig("1.06"))
	if !bytes.Equal(tables(t, r, 2, 1), odd) {
		t.Error("not sent")
	}
	must(t, e.Save())
}

// A blackout must not wait for the reading before a send, and ends it.
func TestBlackoutBeforeSend(t *testing.T) {
	r, e := comparing(t)
	r.with(func() {
		r.fail = func(f *proto.Frame) bool { // slow down
			if f.DeviceType == proto.DevCard && f.Addr>>24 == 4 {
				time.Sleep(time.Millisecond)
			}
			return false
		}
	})
	sent := make(chan error, 1)
	go func() { sent <- e.SendConfig("1.06") }()
	wait(t, e, "reading", func(s State) bool { return s.Job != "" })
	must(t, e.SetScreen(ScreenBlack))
	if e.LeaveConfig(LeaveKeep) == nil || e.SetPattern("red") == nil {
		t.Error("allowed while reading")
	}
	if err := <-sent; err == nil || count(r, kill) != 0 {
		t.Errorf("sent over a blackout: %v", err)
	}
	if _, _, st := onCard(r); !st.Black {
		t.Error("not black")
	}
}

// A table that a card refuses is left out; one that gets no reply is reported
// and tried again.
func TestUnreadableTables(t *testing.T) {
	r, e := configuring(t)
	r.with(func() {
		r.fail = func(f *proto.Frame) bool {
			return f.Op == proto.OpRead && f.Addr == gammaTable && f.Card == 2 && f.Port == 0
		}
		delete(r.w.Senders[0].Ports[0][1].Regs, 0x06000200)
	})
	must(t, e.CheckCards(true))
	s := wait(t, e, "error", func(s State) bool { return find(s, 1, 3).ConfigError != "" && find(s, 2, 16).Config != "" })
	if find(s, 1, 2).Config == "" {
		t.Error("1.02 wasn't compared")
	}
	r.with(func() { r.fail = nil })
	s = wait(t, e, "compared", compared)
	if find(s, 1, 3).ConfigError != "" {
		t.Error("the error stayed")
	}
}

func TestIdentify(t *testing.T) {
	r, e := configuring(t)
	mode := func(num uint16) (m nova.TestMode) {
		r.with(func() { m, _ = nova.NewClient(r.w).TestMode(nova.Card(0, 0, num)) })
		return
	}
	must(t, e.Identify("1.01")) // also the card that stands for the wall
	if mode(0) != nova.TestWhite || mode(1) != nova.TestNormal {
		t.Errorf("%v %v", mode(0), mode(1))
	}
	time.Sleep(30 * time.Millisecond)
	if s := e.State(); s.Identify != "1.01" || s.Screen != ScreenNormal || s.Pattern != "off" {
		t.Errorf("%+v", s)
	}
	must(t, e.Identify("1.02"))
	if mode(0) != nova.TestNormal || mode(1) != nova.TestWhite {
		t.Errorf("%v %v", mode(0), mode(1))
	}
	s := wait(t, e, "ended", func(s State) bool { return s.Identify == "" })
	if mode(1) != nova.TestNormal || s.Screen != ScreenNormal {
		t.Errorf("%v %+v", mode(1), s)
	}
	must(t, e.Identify("1.03"))
	must(t, e.LeaveConfig(LeaveKeep))
	if mode(2) != nova.TestNormal {
		t.Error("still lit after leaving")
	}
}
