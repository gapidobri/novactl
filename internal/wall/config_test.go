package wall

import (
	"testing"

	"novactl/internal/nova"
)

func configuring(t *testing.T) (*rig, *Engine) {
	t.Helper()
	r := &rig{w: nova.NewFakeWall()}
	e := start(t, r)
	wait(t, e, "connected", connected)
	if err := e.EnterConfig(); err != nil {
		t.Fatal(err)
	}
	if s := e.State(); !s.Config || len(s.Changes) != 0 {
		t.Fatalf("%+v", s)
	}
	return r, e
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// onCard reads the wall itself, past the engine.
func onCard(r *rig) (bri byte, rgb nova.RGB, st nova.ScreenState) {
	r.with(func() {
		c, card := nova.NewClient(r.w), nova.Card(0, 1, 15)
		bri, _ = c.Brightness(card)
		rgb, _ = c.ChannelBrightness(card)
		st, _ = c.ReadScreenState(card)
	})
	return
}

func TestConfigRevert(t *testing.T) {
	r, e := configuring(t)
	must(t, e.SetKelvin(3200))
	must(t, e.SetColor(nova.RGB{R: 1, G: 2, B: 3}))
	must(t, e.SetPattern("red"))
	must(t, e.SetBrightness(20, testFade))
	s := e.State()
	if len(s.Changes) != 2 || s.Changes[0] != (Change{"Brightness", "64 %", "20 %"}) || s.Changes[1] != (Change{"Colour", "6500 K", "1 / 2 / 3"}) {
		t.Errorf("%+v", s.Changes)
	}
	if s.Kelvin != 0 || s.ColorTemp != "Custom 1 / 2 / 3" || !s.Unsaved || s.Pattern != "red" || s.Screen != ScreenTest {
		t.Errorf("%+v", s)
	}
	n := 0
	for _, l := range s.Log {
		if l.Text == "Colour 6500 K to 1 / 2 / 3" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("colour changes should share a line: %+v", s.Log)
	}
	must(t, e.LeaveConfig(LeaveRevert)) // with the fade still running
	bri, rgb, st := onCard(r)
	if bri != 163 || rgb != (nova.RGB{R: 255, G: 255, B: 255}) || st != (nova.ScreenState{}) {
		t.Errorf("wall: %d %v %+v", bri, rgb, st)
	}
	if s := e.State(); s.Config || s.Unsaved || s.Fading || s.Brightness != 64 || s.Kelvin != 6500 {
		t.Errorf("%+v", s)
	}
}

func TestConfigSaveAndKeep(t *testing.T) {
	r, e := configuring(t)
	must(t, e.SetKelvin(3200))
	must(t, e.SetPattern("white"))
	must(t, e.LeaveConfig(LeaveSave))
	if s := e.State(); s.Config || !s.Saved || s.Unsaved || s.Pattern != "off" || r.w.Saves != 1 {
		t.Errorf("saves %d, %+v", r.w.Saves, s)
	}
	must(t, e.EnterConfig())
	must(t, e.SetKelvin(5000))
	must(t, e.LeaveConfig(LeaveKeep))
	want, _ := nova.DefaultColorTemps.Lookup(5000)
	if _, rgb, _ := onCard(r); rgb != want {
		t.Errorf("%v", rgb)
	}
	if s := e.State(); s.Config || !s.Unsaved || r.w.Saves != 1 {
		t.Errorf("%+v", s)
	}
}

func TestSaveMovesTheRevertPoint(t *testing.T) {
	r, e := configuring(t)
	must(t, e.SetKelvin(3200))
	must(t, e.Save())
	if c := e.State().Changes; len(c) != 0 {
		t.Errorf("%+v", c)
	}
	must(t, e.SetKelvin(5000))
	must(t, e.LeaveConfig(LeaveRevert))
	want, _ := nova.DefaultColorTemps.Lookup(3200)
	if _, rgb, _ := onCard(r); rgb != want {
		t.Errorf("%v", rgb)
	}
	if s := e.State(); s.Unsaved || !s.Saved {
		t.Errorf("%+v", s)
	}
}

func TestPatternNeverEndsBlackout(t *testing.T) {
	r, e := configuring(t)
	must(t, e.SetPattern("white"))
	must(t, e.SetScreen(ScreenBlack))
	if e.SetPattern("red") == nil || e.SetPattern("off") == nil {
		t.Error("pattern changed during a blackout")
	}
	if e.LeaveConfig(LeaveSave) == nil || !e.State().Config {
		t.Error("saved a black screen")
	}
	must(t, e.LeaveConfig(LeaveKeep))
	if _, _, st := onCard(r); !st.Black || st.Test != nova.TestNormal {
		t.Errorf("%+v", st)
	}
	if s := e.State(); s.Config || s.Screen != ScreenBlack {
		t.Errorf("%+v", s)
	}
}

func TestConfigOnlyCommands(t *testing.T) {
	r := &rig{w: nova.NewFakeWall()}
	e := start(t, r)
	wait(t, e, "connected", connected)
	if e.SetKelvin(3200) == nil || e.SetPattern("red") == nil {
		t.Error("allowed outside Configuration mode")
	}
	r.with(func() {
		if len(r.writes) != 0 {
			t.Errorf("%v", r.writes)
		}
	})
}

func TestConfigSurvivesReconnect(t *testing.T) {
	r, e := configuring(t)
	must(t, e.SetKelvin(3200))
	r.with(func() { r.gone = true })
	wait(t, e, "lost", func(s State) bool { return s.Phase == Connecting })
	if e.LeaveConfig(LeaveRevert) == nil {
		t.Error("reverted without a connection")
	}
	r.with(func() { r.gone = false })
	s := wait(t, e, "back", connected)
	if !s.Config || len(s.Changes) != 1 {
		t.Errorf("%v %+v", s.Config, s.Changes)
	}
	must(t, e.LeaveConfig(LeaveRevert))
	if _, rgb, _ := onCard(r); rgb != (nova.RGB{R: 255, G: 255, B: 255}) {
		t.Errorf("%v", rgb)
	}
}
