package wall

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"novactl/internal/nova"
)

// oldLayout is what Revert puts back.
type oldLayout struct {
	regs          nova.LayoutBackup
	cards         []Card // for their places
	width, height int
	known         bool
}

func samePlace(a, b Card) bool {
	return a.Port == b.Port && a.Num == b.Num && a.X == b.X && a.Y == b.Y
}

func (e *Engine) places() []Card {
	out := make([]Card, len(e.cards))
	for i, c := range e.cards {
		out[i] = c.Card
	}
	return out
}

func (e *Engine) layoutChanged() bool {
	o := e.oldLayout
	return o != nil && (e.layoutBroken || o.known != e.s.LayoutKnown || !slices.EqualFunc(o.cards, e.places(), samePlace))
}

func (e *Engine) layoutChange() Change {
	o := e.oldLayout
	from, to := fmt.Sprintf("%d × %d", o.width, o.height), fmt.Sprintf("%d × %d", e.s.Width, e.s.Height)
	switch {
	case e.layoutBroken:
		to = "partly sent"
	case !o.known:
		from = "none"
	case from == to:
		return Change{"Cabling", "", "changed"}
	}
	return Change{"Layout", from, to}
}

// SetLayout sends the controller a new screen: a full grid of cabinets as seen
// from the front. The picture is disturbed for a few seconds.
func (e *Engine) SetLayout(grid [][]nova.Slot) error {
	return e.command(func() error {
		if e.entry == nil {
			return errors.New("the layout can only be changed in Configuration mode")
		}
		if err := e.canArrange(); err != nil {
			return err
		}
		if len(grid) == 0 || len(grid[0]) == 0 {
			return errors.New("the layout is empty")
		}
		w, h := 0, 0
		for _, c := range e.cards {
			if c.Health == Missing { // its size is a guess
				continue
			}
			if w == 0 {
				w, h = c.W, c.H
			} else if c.W != w || c.H != h {
				return fmt.Errorf("%s is %d × %d and others are %d × %d; mixed cabinet sizes aren't supported", c.id(), c.W, c.H, w, h)
			}
		}
		if w == 0 {
			return errors.New("can't change the layout: no card replies")
		}
		offX, offY, err := e.c.ReadScreenOffset(0)
		if err != nil {
			return err
		}
		l, err := nova.BuildLayout(grid, w, h, offX, offY)
		if err != nil {
			return err
		}
		var want []Card
		for _, p := range l.Ports {
			if p.Port > e.s.Ports {
				return fmt.Errorf("the controller has no port %d", p.Port)
			}
			for i, at := range p.Cards {
				want = append(want, Card{Port: p.Port, Num: i + 1, X: p.X + at.X, Y: p.Y + at.Y, W: w, H: h})
			}
		}
		for _, c := range e.cards {
			if c.Health != Missing && !slices.ContainsFunc(want, func(x Card) bool { return x.Port == c.Port && x.Num == c.Num }) {
				return fmt.Errorf("%s is connected but isn't in the layout", c.id())
			}
		}
		if e.s.LayoutKnown && !e.layoutBroken && slices.EqualFunc(want, e.places(), samePlace) {
			return nil
		}

		ws := l.Writes(0)
		old := e.oldLayout
		if old == nil {
			old = &oldLayout{cards: e.places(), width: e.s.Width, height: e.s.Height, known: e.s.LayoutKnown}
		}
		if err := old.regs.Add(e.c, ws); err != nil {
			return fmt.Errorf("the layout wasn't changed, because the old one can't be read: %w", err)
		}
		e.oldLayout = old
		if err := e.sendLayout(ws); err != nil {
			return err
		}
		for _, p := range l.Ports {
			got, err := e.c.ReadPortRegion(0, p.Port, len(p.Cards))
			if err != nil {
				return fmt.Errorf("the layout was sent but can't be read back: %w", err)
			}
			if got.X != p.X || got.Y != p.Y || got.W != p.W || got.H != p.H || !slices.Equal(got.Cards, p.Cards) {
				return fmt.Errorf("the layout didn't change: port %d reads back differently", p.Port)
			}
		}
		e.layoutBroken = false
		e.arrange(want)
		e.s.Width, e.s.Height, e.s.LayoutKnown = l.Width(), l.Height(), true
		e.logf("", "Layout set, %d × %d", e.s.Width, e.s.Height)
		return nil
	})
}

// canArrange refuses while something else is going on. Whether the cards keep
// a blackout or freeze through a layout change isn't known.
func (e *Engine) canArrange() error {
	switch {
	case e.s.Job != "":
		return errBusy
	case e.s.Phase != Connected:
		return errors.New("wait until the wall has been read")
	case e.fade != nil:
		return errors.New("wait for the fade to end first")
	case e.s.Screen == ScreenBlack || e.s.Screen == ScreenFreeze:
		return errors.New("return the screen to Normal first")
	}
	return nil
}

// sendLayout holds up everything else until it is done, as NovaLCT does. The
// layout counts as broken until the caller knows better.
func (e *Engine) sendLayout(ws []nova.LayoutWrite) error {
	e.layoutBroken = true
	e.s.Unsaved, e.s.Saved, e.layoutUnsaved = true, false, true
	e.s.Applying, e.s.Job = true, "Applying the layout"
	e.publish()
	defer func() { e.s.Applying, e.s.Job = false, "" }()
	if err := e.c.ApplyLayout(ws, func(time.Duration) { time.Sleep(e.t.Settle) }, nil); err != nil {
		return fmt.Errorf("the layout was only partly sent: %w", err)
	}
	return nil
}

func (e *Engine) revertLayout() error {
	if err := e.canArrange(); err != nil {
		return err
	}
	o := e.oldLayout
	ws := o.regs.Writes()
	if err := e.sendLayout(ws); err != nil {
		return err
	}
	for _, w := range ws {
		if w.T.IsBroadcast() {
			continue
		}
		if got, err := e.c.Read(w.T, w.Addr, len(w.Data)); err != nil || !slices.Equal(got, w.Data) {
			return fmt.Errorf("the old layout didn't come back: %s reads differently", w.What)
		}
	}
	e.layoutBroken = false
	e.arrange(o.cards)
	e.s.Width, e.s.Height, e.s.LayoutKnown = o.width, o.height, o.known
	return nil
}

// arrange moves the cards to their places in want. Cards that weren't there
// are asked for a reply; ones that aren't in want are dropped.
func (e *Engine) arrange(want []Card) {
	old := map[string]*card{}
	for _, c := range e.cards {
		old[c.id()] = c
	}
	misses := map[int]int{}
	cards := make([]*card, len(want))
	for i, w := range want {
		c := old[w.id()]
		if c == nil {
			c = &card{Card: Card{Port: w.Port, Num: w.Num, Health: Unknown}, last: sample{temp: math.NaN(), volt: math.NaN()}}
			if misses[w.Port] < maxMisses && e.ask(c) {
				misses[w.Port] = 0
			} else {
				misses[w.Port]++
				e.miss(c)
			}
		}
		c.X, c.Y, c.W, c.H = w.X, w.Y, w.W, w.H
		cards[i] = c
	}
	e.cards = cards
}

// saveLayout stores the controller's settings in its flash.
func (e *Engine) saveLayout() error {
	// The VX4S-N acknowledges this after 2 s, longer than a normal reply.
	if l, ok := e.link.(interface{ SetTimeout(time.Duration) }); ok {
		l.SetTimeout(5 * time.Second)
		defer l.SetTimeout(time.Second)
	}
	if err := e.c.SaveController(); err != nil {
		return fmt.Errorf("the cards were saved but the layout wasn't: %w", err)
	}
	e.layoutUnsaved = false
	return nil
}
