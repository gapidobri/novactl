package wall

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"novactl/internal/nova"
	"novactl/internal/proto"
)

const testFade = time.Millisecond // per percent

var fast = Timing{Poll: 5 * time.Millisecond, Rescan: 5 * time.Millisecond, RetryCard: 10 * time.Millisecond,
	FadeStep: 4 * time.Millisecond, SavePoll: time.Millisecond, SavePolls: 20}

// rig is a FakeWall that can be unplugged and records writes.
type rig struct {
	mu     sync.Mutex
	w      *nova.FakeWall
	gone   bool
	extra  []Device
	fail   func(*proto.Frame) bool // requests that get no reply
	writes []*proto.Frame
}

func (r *rig) Find() ([]Device, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.gone {
		return r.extra, nil
	}
	return append([]Device{{ID: "a", Via: "USB"}}, r.extra...), nil
}

func (r *rig) Open(id string) (Link, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.gone {
		return nil, errors.New("no device")
	}
	return rigLink{r}, nil
}

type rigLink struct{ r *rig }

func (l rigLink) Close() error { return nil }
func (l rigLink) Exchange(req []byte, n int) ([]byte, error) {
	l.r.mu.Lock()
	defer l.r.mu.Unlock()
	if l.r.gone {
		return nil, errors.New("timeout")
	}
	f, _, err := proto.DecodeRequest(req)
	if err == nil && l.r.fail != nil && l.r.fail(f) {
		return nil, errors.New("timeout")
	}
	if err == nil && f.Op == proto.OpWrite {
		l.r.writes = append(l.r.writes, f)
	}
	return l.r.w.Exchange(req, n)
}

func (r *rig) with(f func()) { r.mu.Lock(); defer r.mu.Unlock(); f() }

func start(t *testing.T, r *rig) *Engine {
	t.Helper()
	e := New(r, fast, nil)
	ctx, cancel := context.WithCancel(context.Background())
	go e.Run(ctx)
	t.Cleanup(func() { cancel(); <-e.done })
	return e
}

func wait(t *testing.T, e *Engine, what string, ok func(State) bool) State {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if s := e.State(); ok(s) {
			return s
		}
	}
	t.Fatalf("never happened: %s\nstate: %+v", what, e.State())
	return State{}
}

func connected(s State) bool { return s.Phase == Connected }

func find(s State, port, num int) Card {
	for _, c := range s.Cards {
		if c.Port == port && c.Num == num {
			return c
		}
	}
	return Card{}
}

func logged(s State, text string) bool {
	for _, l := range s.Log {
		if strings.Contains(l.Text, text) {
			return true
		}
	}
	return false
}

func TestConnectReadsWall(t *testing.T) {
	r := &rig{w: nova.NewFakeWall()}
	s := wait(t, start(t, r), "connected", connected)
	if len(s.Cards) != 32 || s.Width != 1024 || s.Height != 512 || !s.LayoutKnown {
		t.Fatalf("%d cards, %d x %d, known %v", len(s.Cards), s.Width, s.Height, s.LayoutKnown)
	}
	if s.Device.Model != "VX4S-N" || s.Brightness != 64 || s.Screen != ScreenNormal || s.Gamma != 2.8 {
		t.Errorf("%+v", s)
	}
	if c := find(s, 1, 9); c.X != 896 || c.Y != 128 { // cabling runs back on row 2
		t.Errorf("1.09 at %d, %d", c.X, c.Y)
	}
	if c := find(s, 2, 7); c.Health != Missing || c.X != 768 || c.Y != 256 { // still has its place
		t.Errorf("%+v", c)
	}
	if c := find(s, 1, 11); c.Health != Warm {
		t.Errorf("1.11: %+v", c)
	}
	if s.Unsaved || s.Saved {
		t.Error("save state is unknown on connecting")
	}
	r.with(func() {
		if len(r.writes) != 0 {
			t.Errorf("connecting wrote to the wall: %v", r.writes)
		}
	})
}

func TestBrightnessFadeAndSave(t *testing.T) {
	r := &rig{w: nova.NewFakeWall()}
	e := start(t, r)
	wait(t, e, "connected", connected)
	if err := e.SetBrightness(20, testFade); err != nil {
		t.Fatal(err)
	}
	if s := e.State(); s.Brightness != 20 || !s.Unsaved || !s.Fading {
		t.Errorf("%+v", s)
	}
	if err := e.Save(); err == nil {
		t.Error("saved in the middle of a fade")
	}
	wait(t, e, "fade done", func(s State) bool { return !s.Fading })
	if err := e.Save(); err != nil {
		t.Fatal(err)
	}
	s := e.State()
	if s.Unsaved || !s.Saved || s.Brightness != 20 {
		t.Errorf("%+v", s)
	}
	r.with(func() {
		var last *proto.Frame
		for _, f := range r.writes {
			switch f.Addr {
			case 0x02000001:
				last = f
			case 0x01000011:
				if f.Dst != 0 || f.Port != 0xFF || f.Card != 0xFFFF {
					t.Errorf("save frame isn't NovaLCT's: %v", f)
				}
				if last == nil || last.Data[0] != 51 {
					t.Errorf("saved before the fade ended: %v", last)
				}
			default:
				t.Errorf("unexpected write %v", f)
			}
		}
	})

	r.with(func() { r.writes = nil })
	if err := e.SetBrightness(80, testFade); err != nil {
		t.Fatal(err)
	}
	wait(t, e, "fade done", func(s State) bool { return !s.Fading })
	r.with(func() {
		if len(r.writes) < 3 {
			t.Errorf("fade took %d steps", len(r.writes))
		}
		prev := byte(51)
		for _, f := range r.writes {
			if f.Data[0] < prev {
				t.Errorf("fade went back: %d after %d", f.Data[0], prev)
			}
			prev = f.Data[0]
		}
		if prev != 204 {
			t.Errorf("fade ended at %d", prev)
		}
	})
	if logged(e.State(), "outside") {
		t.Error("own change logged as an outside one")
	}
}

func TestScreenModes(t *testing.T) {
	r := &rig{w: nova.NewFakeWall()}
	e := start(t, r)
	wait(t, e, "connected", connected)
	if err := e.SetScreen(ScreenBlack); err != nil {
		t.Fatal(err)
	}
	if err := e.SetScreen(ScreenFreeze); err == nil {
		t.Error("froze a black screen")
	}
	if err := e.Save(); err == nil {
		t.Error("saved a black screen")
	}
	if s := e.State(); s.Screen != ScreenBlack {
		t.Errorf("screen %q", s.Screen)
	}
	if err := e.SetScreen(ScreenNormal); err != nil {
		t.Fatal(err)
	}
	if err := e.SetScreen(ScreenFreeze); err != nil {
		t.Fatal(err)
	}
	if s := e.State(); s.Screen != ScreenFreeze {
		t.Errorf("screen %q", s.Screen)
	}
}

func TestOutsideChangesAreShown(t *testing.T) {
	r := &rig{w: nova.NewFakeWall()}
	e := start(t, r)
	wait(t, e, "connected", connected)
	r.with(func() {
		c := nova.NewClient(r.w)
		_ = c.SetBrightness(nova.AllCards, 255)
		_ = c.SetScreenMode(nova.AllCards, nova.ScreenBlack)
	})
	wait(t, e, "outside change", func(s State) bool {
		return s.Brightness == 100 && s.Screen == ScreenBlack && logged(s, "outside")
	})
}

func TestCardFailsAndReturns(t *testing.T) {
	r := &rig{w: nova.NewFakeWall()}
	e := start(t, r)
	wait(t, e, "connected", connected)
	r.with(func() { // from 1.05 on: the data cable came off
		for i := 4; i < 16; i++ {
			r.w.Dead[[2]int{0, i}] = true
		}
	})
	s := wait(t, e, "cards missing", func(s State) bool { return find(s, 1, 16).Health == Missing })
	if find(s, 1, 4).Health == Missing || len(s.Cards) != 32 {
		t.Error("wrong cards missing")
	}
	r.with(func() { clear(r.w.Dead) })
	wait(t, e, "all back", func(s State) bool {
		for _, c := range s.Cards {
			if c.Health == Missing || c.Health == Unknown {
				return false
			}
		}
		return true
	})
}

func TestReconnectKeepsWall(t *testing.T) {
	r := &rig{w: nova.NewFakeWall()}
	e := start(t, r)
	wait(t, e, "connected", connected)
	if err := e.SetScreen(ScreenBlack); err != nil {
		t.Fatal(err)
	}
	r.with(func() { r.gone, r.writes = true, nil })
	s := wait(t, e, "lost", func(s State) bool { return s.Phase == Connecting })
	if len(s.Cards) != 32 {
		t.Error("wall disappeared with the connection")
	}
	if err := e.SetScreen(ScreenNormal); err == nil {
		t.Error("command accepted while disconnected")
	}
	r.with(func() { r.gone = false })
	if s = wait(t, e, "back", connected); s.Screen != ScreenBlack {
		t.Errorf("screen %q", s.Screen)
	}
	r.with(func() {
		if len(r.writes) != 0 {
			t.Error("reconnecting wrote to the wall")
		}
	})
}

func TestSameControllerTwiceIsOne(t *testing.T) {
	r := &rig{w: nova.NewFakeWall(), extra: []Device{{ID: "b", Via: "10.0.0.5"}}}
	s := wait(t, start(t, r), "connected", connected) // same serial by USB and network
	if s.Device.ID != "a" || len(s.Devices) != 1 {
		t.Errorf("%+v", s.Devices)
	}
}

func TestSeveralControllersAsk(t *testing.T) {
	e := New(nil, fast, nil)
	e.scanDone(scanResult{devices: []Device{{ID: "a", Serial: "1"}, {ID: "b", Serial: "2"}}})
	if e.s.Phase != Choosing || e.choose() != "" {
		t.Errorf("phase %s, chose %q", e.s.Phase, e.choose())
	}
	e.want = "2"
	if e.choose() != "b" {
		t.Error("didn't go back to the controller it had")
	}
}

func TestJudge(t *testing.T) {
	nan := math.NaN()
	for _, c := range []struct {
		was               Health
		temp, volt, media float64
		want              Health
	}{
		{Unknown, 33, 4.4, 4.5, OK}, // the real wall
		{OK, 44.5, 5, 5, OK}, {OK, 45, 5, 5, Warm}, {Warm, 44.5, 5, 5, Warm}, {Warm, 43.5, 5, 5, OK},
		{Warm, 60, 5, 5, Hot}, {Hot, 59.5, 5, 5, Hot}, {Hot, 58, 5, 5, Warm},
		{OK, 30, 4.7, 5.0, LowVolt}, {OK, 30, 4.8, 5.0, OK}, {LowVolt, 30, 4.8, 5.0, LowVolt}, {LowVolt, 30, 4.9, 5.0, OK},
		{OK, nan, nan, nan, OK},
	} {
		if got := judge(c.was, c.temp, c.volt, c.media); got != c.want {
			t.Errorf("%+v: got %s", c, got)
		}
	}
}

func TestPlaceFallsBack(t *testing.T) {
	mk := func() []*card {
		return []*card{{Card: Card{Port: 1, Num: 1, W: 128, H: 128}}, {Card: Card{Port: 1, Num: 2, W: 128, H: 128}}, {Card: Card{Port: 2, Num: 1, W: 128, H: 128}}}
	}
	zero := nova.CardPos{}
	cards := mk() // all positions 0: an unconfigured controller
	w, h, known := place(cards, map[int]nova.PortRegion{1: {Cards: []nova.CardPos{zero, zero}}, 2: {Cards: []nova.CardPos{zero}}})
	if known || w != 256 || h != 256 || cards[2].Y != 128 {
		t.Errorf("%d x %d known %v, %+v", w, h, known, cards[2].Card)
	}
	cards = mk() // a gap is fine
	w, h, known = place(cards, map[int]nova.PortRegion{1: {Cards: []nova.CardPos{zero, {X: 256}}}, 2: {Y: 128, Cards: []nova.CardPos{zero}}})
	if !known || w != 384 || h != 256 {
		t.Errorf("%d x %d known %v", w, h, known)
	}
}

func TestHistory(t *testing.T) {
	now := time.Now()
	c := &card{samples: []sample{{at: now.Add(-9 * time.Minute), temp: 30}, {at: now.Add(-time.Second), temp: 40}, {at: now, temp: 42}}}
	h := buildHistory([]*card{c, {}}, now, func(s sample) float64 { return s.temp }, 20)
	if len(h.Series) != 2 || len(h.Series[0]) != 2 || h.Series[0][1] != 41 || h.Hi-h.Lo != 20 {
		t.Errorf("%+v", h)
	}
}

func TestLongFade(t *testing.T) {
	r := &rig{w: nova.NewFakeWall()}
	e := start(t, r)
	wait(t, e, "connected", connected)
	if err := e.SetBrightness(0, 200*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	// Polling goes on: a card failing now is noticed long before the end.
	r.with(func() { r.w.Dead[[2]int{0, 15}] = true })
	s := wait(t, e, "card missing", func(s State) bool { return find(s, 1, 16).Health == Missing })
	if !s.Fading || s.Brightness != 0 || logged(s, "outside") {
		t.Errorf("fading %v, brightness %d", s.Fading, s.Brightness)
	}
	// Commands work, and a new level replaces the fade.
	if err := e.SetScreen(ScreenBlack); err != nil {
		t.Error(err)
	}
	if err := e.SetBrightness(100, 0); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * fast.FadeStep)
	if s := e.State(); s.Fading || s.Brightness != 100 {
		t.Errorf("fading %v, brightness %d", s.Fading, s.Brightness)
	}
	if e.SetBrightness(50, MaxFade+1) == nil || e.SetBrightness(50, -1) == nil {
		t.Error("accepted a fade out of range")
	}
}

func TestFadeReportsLevels(t *testing.T) {
	r := &rig{w: nova.NewFakeWall()}
	e := New(r, fast, nil)
	var mu sync.Mutex
	var got []float64
	e.OnLevel = func(p float64) { mu.Lock(); got = append(got, p); mu.Unlock() }
	ctx, cancel := context.WithCancel(context.Background())
	go e.Run(ctx)
	defer func() { cancel(); <-e.done }()
	wait(t, e, "connected", connected)
	if err := e.SetBrightness(20, testFade); err != nil {
		t.Fatal(err)
	}
	wait(t, e, "fade done", func(s State) bool { return !s.Fading })
	mu.Lock()
	defer mu.Unlock()
	if len(got) < 3 || math.Round(got[0]) != 64 {
		t.Fatalf("%v", got)
	}
	for i := 1; i < len(got); i++ {
		if got[i] >= got[i-1] || got[i] < 20 {
			t.Errorf("not falling to 20: %v", got)
		}
	}
}

func TestFadeSpeedIsConstant(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		from, to byte
		pct      int
		want     time.Duration
	}{{0, 255, 100, 2 * time.Second}, {255, 0, 0, 2 * time.Second}, {51, 102, 40, 400 * time.Millisecond}, {128, 128, 50, 0}} {
		e := New(nil, fast, nil)
		e.c, e.bri, e.briOK, e.now = nova.NewClient(nova.NewFakeWall()), c.from, true, func() time.Time { return now }
		e.s.Brightness = -1
		go func() { (<-e.cmds)() }()
		if c.from == c.to {
			e.fade = &fade{} // retargeted to the level it is passing
		}
		if err := e.SetBrightness(c.pct, 20*time.Millisecond); err != nil {
			t.Fatal(err)
		}
		var got time.Duration
		if e.fade != nil {
			got = e.fade.length
		}
		if got.Round(time.Millisecond) != c.want {
			t.Errorf("%d to %d takes %v, want %v", c.from, c.to, got, c.want)
		}
	}
}
