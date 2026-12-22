package wall

import (
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"slices"
	"strings"
	"time"

	"novactl/internal/nova"
	"novactl/internal/proto"
)

var errBusy = errors.New("wait for the current change to finish")

// cabinets is the Engine's part for the cards' own configuration (module,
// driver chip, scan, gamma tables, ...).
type cabinets struct {
	check       bool // compare the cards in the background
	checkingNow bool
	quick       bool // leave out the scan tables; the same for all cards
	stale       nova.StaleTables
	file        *nova.Rcfgx
	fileSums    map[uint32]uint64

	sentFrom    string            // since entering Configuration mode or the last save; "" = nothing
	sentSums    map[uint32]uint64 // of the last configuration sent in this mode
	cardsBroken bool              // a change stopped half way
	verify      map[uint32]uint64 // sentSums, until the cards have been compared with it

	identifies int // counts Identify calls, so an old timer doesn't end a new one
}

func (c *card) forget() { c.tables, c.sums, c.checkErr, c.checkAt = nil, nil, "", time.Time{} }

func (c *card) setParams(p nova.CardParams) {
	c.W, c.H = p.Width, p.Height
	c.Module, c.Chip, c.Scan = describeModule(p)
}

func describeModule(p nova.CardParams) (module, chip, scan string) {
	return fmt.Sprintf("%d × %d", p.ModuleWidth, p.ModuleHeight), p.ChipName(), p.ScanName()
}

// config names the card's configuration; "" = not checked.
func (c *card) config() string {
	if c.tables == nil || c.Health == Missing {
		return ""
	}
	h := fnv.New64a()
	for _, a := range slices.Sorted(maps.Keys(c.sums)) {
		fmt.Fprintln(h, a, c.sums[a])
	}
	return fmt.Sprintf("%04X-%016X", c.tables.Model, h.Sum64())
}

// matches compares the tables that both a card and want have. Some can't be
// read back from a card.
func matches(got, want map[uint32]uint64) bool {
	n := 0
	for a, v := range want {
		if g, ok := got[a]; ok {
			if g != v {
				return false
			}
			n++
		}
	}
	return n > 0
}

func (e *Engine) matchesFile(c *card) bool {
	return e.file != nil && c.tables != nil && c.Health != Missing && matches(c.sums, e.fileSums)
}

// pump is the link for long reads: it lets commands and fades through between
// requests.
type pump struct{ e *Engine }

func (p pump) Exchange(req []byte, n int) ([]byte, error) {
	if err := p.e.service(p.e.ctx); err != nil {
		return nil, err
	}
	return p.e.link.Exchange(req, n)
}

func (e *Engine) patient() *nova.Client {
	c := nova.NewClient(pump{e})
	c.Retries, c.MaxRead = 1, e.c.MaxRead
	return c
}

// CheckCards starts comparing the cards' configurations, until Configuration
// mode ends. Without full it leaves out the scan tables, most of the data.
func (e *Engine) CheckCards(full bool) error {
	return e.command(func() error {
		if e.entry == nil {
			return errors.New("cabinets are only compared in Configuration mode")
		}
		if e.s.Job != "" {
			return errBusy
		}
		e.compareAgain(!full)
		return nil
	})
}

// compareAgain starts the comparison over, also with what was sent, if
// anything.
func (e *Engine) compareAgain(quick bool) {
	e.check, e.quick, e.verify = true, quick, e.sentSums
	for _, c := range e.cards {
		c.forget()
	}
}

// forgetSent is for when Configuration mode starts or ends.
func (e *Engine) forgetSent() {
	e.sentFrom, e.sentSums, e.verify, e.check = "", nil, nil, false
}

func (e *Engine) nextCheck() *card {
	if !e.check || e.link == nil {
		return nil
	}
	for _, c := range e.cards {
		if c.Health != Missing && c.tables == nil && !e.now().Before(c.checkAt) {
			return c
		}
	}
	return nil
}

func (e *Engine) checkCard(c *card) {
	e.checkingNow = true
	t, err := e.patient().ReadCardTables(c.target(), e.stale, e.quick)
	e.checkingNow = false
	if err != nil {
		c.checkAt = e.now().Add(e.t.RetryCard)
		if e.ctx.Err() == nil && e.pick == "" {
			if c.checkErr == "" { // it is tried again and again
				e.logf("warn", "The configuration of %s can't be read: %s", c.id(), err)
			}
			c.checkErr = err.Error()
		}
	} else {
		c.sums = t.Sums()
		t.Blocks = nil // 160 KB
		c.tables, c.checkErr = t, ""
	}
	if e.nextCheck() == nil {
		e.verified()
	}
	e.publish()
}

// verified reports how a configuration sent before arrived.
func (e *Engine) verified() {
	if e.verify == nil {
		return
	}
	var bad, unread []string
	n := 0
	for _, c := range e.cards {
		if c.Health == Missing {
			continue
		}
		n++
		if c.tables == nil {
			unread = append(unread, c.id())
		} else if !matches(c.sums, e.verify) {
			bad = append(bad, c.id())
		}
	}
	e.verify = nil
	if len(unread) > 0 {
		e.logf("warn", "The card configuration couldn't be checked on %s", strings.Join(unread, ", "))
	}
	if len(bad) > 0 {
		e.logf("error", "The card configuration didn't arrive at %s", strings.Join(bad, ", "))
	} else if len(unread) > 0 {
		return
	} else if e.quick {
		e.logf("", "Card settings verified on %d cabinets", n)
	} else {
		e.logf("", "Card configuration verified on %d cabinets", n)
	}
}

// OpenFile makes r the configuration file to compare with and send.
func (e *Engine) OpenFile(name string, r *nova.Rcfgx) error {
	p, err := r.Params()
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return e.do(func() error {
		e.file, e.fileSums = r, r.Sums()
		f := &ConfigFile{Name: name, W: p.Width, H: p.Height}
		f.Module, f.Chip, f.Scan = describeModule(p)
		e.s.File = f
		e.publish()
		return nil
	})
}

func (e *Engine) card(id string) *card {
	for _, c := range e.cards {
		if c.id() == id {
			return c
		}
	}
	return nil
}

func (e *Engine) replying() []*card {
	var out []*card
	for _, c := range e.cards {
		if c.Health != Missing {
			out = append(out, c)
		}
	}
	return out
}

func (e *Engine) canSend() error {
	if err := e.canArrange(); err != nil {
		return err
	}
	if e.s.Pattern != "off" || e.s.Screen != ScreenNormal { // stored in the same tables
		return errors.New("turn the test pattern off first")
	}
	if !e.briOK || !e.rgbOK {
		return errors.New("the wall's brightness and colour haven't been read yet")
	}
	return nil
}

// everyCard is NovaLCT's address for a whole screen.
var everyCard = nova.Target{Sender: 0, DeviceType: proto.DevCard, Port: proto.BroadcastPort, Card: proto.BroadcastCard}

// SendConfig sends a card's configuration to every card, or the opened file's
// if from is "". Brightness and colour stay as they are. The picture is
// disturbed for about 6 seconds. There is no way back but a power cycle, until
// it is saved.
func (e *Engine) SendConfig(from string) error {
	return e.command(func() error {
		if e.entry == nil {
			return errors.New("the card configuration can only be changed in Configuration mode")
		}
		e.endIdentify()
		if err := e.canSend(); err != nil {
			return err
		}
		cards := e.replying()
		defer func() { e.s.Job, e.s.Applying = "", false }()
		var r *nova.Rcfgx
		name := ""
		if from == "" {
			if e.file == nil {
				return errors.New("open a configuration file first")
			}
			r, name = e.file, e.s.File.Name
		} else {
			src := e.card(from)
			if src == nil || src.Health == Missing {
				return fmt.Errorf("%s doesn't reply", from)
			}
			if err := e.canCopy(src, cards); err != nil {
				return err
			}
			e.s.Job = "Reading " + from
			e.publish()
			var err error
			if r, _, err = e.patient().RetrieveRcfgx(src.target()); err != nil {
				return fmt.Errorf("nothing was sent, %s can't be read: %w", from, err)
			}
			name = from
		}

		e.s.Job = ""
		if err := e.canSend(); err != nil {
			return fmt.Errorf("nothing was sent: %w", err)
		}

		e.sentFrom, e.sentSums = name, r.Sums()
		if err := e.sendTables(everyCard, r, "Sending the configuration"); err != nil {
			return err
		}
		e.cardsBroken = false
		e.logf("", "Card configuration of %s sent to %d cabinets", name, len(cards))
		e.compareAgain(true)
		return e.cardsChanged()
	})
}

// canCopy protects a wall from the one card that is wrong or different.
func (e *Engine) canCopy(src *card, cards []*card) error {
	want, err := e.c.CardModelID(src.target())
	if err != nil {
		return fmt.Errorf("nothing was sent, %s can't be read: %w", src.id(), err)
	}
	same := 0
	for _, c := range cards {
		got, err := e.c.CardModelID(c.target())
		if err != nil {
			return fmt.Errorf("nothing was sent, %s can't be read: %w", c.id(), err)
		}
		if got != want {
			return fmt.Errorf("%s is another type of card than %s", c.id(), src.id())
		}
		if c.W == src.W && c.H == src.H {
			same++
		}
	}
	if 2*same < len(cards) {
		return fmt.Errorf("%s is set to %d × %d, unlike most of the wall", src.id(), src.W, src.H)
	}
	return nil
}

// sendTables holds up everything else until it is done. The cards count as
// broken until the caller knows better.
func (e *Engine) sendTables(t nova.Target, r *nova.Rcfgx, job string) error {
	e.cardsBroken = true
	e.s.Unsaved, e.s.Saved = true, false
	e.s.Applying, e.s.Job = true, job
	e.publish()
	pause := func(d time.Duration) {
		if e.t.Settle > 0 { // not in tests
			time.Sleep(d)
		}
	}
	if err := e.c.ApplyRcfgx(t, r.WithLevels(e.bri, e.rgb), pause, nil); err != nil {
		return fmt.Errorf("the card configuration was only partly sent: %w", err)
	}
	return nil
}

// cardsChanged reads again what depends on the cards' configuration.
func (e *Engine) cardsChanged() error {
	resized := false
	counts := map[int]int{}
	for _, c := range e.cards {
		counts[c.Port] = max(counts[c.Port], c.Num)
		c.forget()
		if c.Health == Missing {
			continue
		}
		w, h := c.W, c.H
		p, err := e.c.ReadCardParams(c.target())
		if err != nil {
			return fmt.Errorf("%s doesn't reply after the change: %w", c.id(), err)
		}
		c.setParams(p)
		resized = resized || c.W != w || c.H != h
		e.s.Gamma = p.Gamma
	}
	if !resized {
		return nil
	}
	regions := map[int]nova.PortRegion{}
	for port, n := range counts {
		if r, err := e.c.ReadPortRegion(0, port, n); err == nil {
			regions[port] = r
		}
	}
	e.s.Width, e.s.Height, e.s.LayoutKnown = place(e.cards, regions)
	return nil
}

// identifyTime is how long Identify lights a cabinet up.
const identifyTime = 2 * time.Second

// Identify lights up one cabinet for a moment.
func (e *Engine) Identify(id string) error {
	return e.command(func() error {
		if e.entry == nil {
			return errors.New("cabinets can only be identified in Configuration mode")
		}
		if e.s.Job != "" {
			return errBusy
		}
		c := e.card(id)
		if c == nil || c.Health == Missing {
			return fmt.Errorf("%s doesn't reply", id)
		}
		if e.s.Screen == ScreenBlack || e.s.Screen == ScreenFreeze {
			return errors.New("return the screen to Normal first")
		}
		e.endIdentify()
		m := nova.TestWhite
		if e.s.Pattern == "white" {
			m = nova.TestRed
		}
		e.s.Identify = id
		if err := e.c.SetTestMode(c.target(), m); err != nil {
			e.endIdentify()
			return fmt.Errorf("identify %s: %w", id, err)
		}
		e.identifies++
		n := e.identifies
		time.AfterFunc(identifyTime, func() {
			_ = e.do(func() error {
				if n == e.identifies {
					e.endIdentify()
					e.publish()
				}
				return nil
			})
		})
		return nil
	})
}

// endIdentify puts the card back to what the rest of the wall shows.
func (e *Engine) endIdentify() {
	if e.s.Identify == "" || e.c == nil {
		return
	}
	c := e.card(e.s.Identify)
	e.s.Identify = ""
	if c == nil {
		return
	}
	var err error
	if m, ok := nova.TestModeNames[e.s.Pattern]; ok && e.s.Pattern != "off" {
		err = e.c.SetTestMode(c.target(), m)
	} else {
		err = e.c.ClearTestMode(c.target())
	}
	if err != nil {
		e.logf("error", "%s may still be lit up: %s", c.id(), err)
	}
}
