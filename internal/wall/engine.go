package wall

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"novactl/internal/nova"
	"novactl/internal/proto"
)

// Link is an open connection to a controller.
type Link interface {
	nova.Transport
	io.Closer
}

// Finder lists and opens controllers.
type Finder interface {
	Find() ([]Device, error)
	Open(id string) (Link, error)
}

// Timing can be shortened in tests.
type Timing struct {
	Poll       time.Duration // between polls of the whole wall
	Rescan     time.Duration // between searches while not connected
	RetryCard  time.Duration // before asking a missing card again
	FadeStep   time.Duration
	SavePoll   time.Duration
	SavePolls  int
	Settle     time.Duration // after changing the layout
	maxLogSize int
}

var DefaultTiming = Timing{
	Poll: 2 * time.Second, Rescan: 3 * time.Second, RetryCard: 10 * time.Second,
	FadeStep: 25 * time.Millisecond,
	SavePoll: 100 * time.Millisecond, SavePolls: 60, Settle: 3 * time.Second, maxLogSize: 500,
}

var (
	errNotConnected = errors.New("not connected to a controller")
	errLost         = errors.New("connection lost")
	errSwitch       = errors.New("another controller was picked")
)

type card struct {
	Card
	last    sample
	samples []sample
	retryAt time.Time

	tables   *nova.CardTables // without the data; nil = not checked
	sums     map[uint32]uint64
	checkErr string
	checkAt  time.Time // when to try again after a failed check
}

func (c *card) target() nova.Target { return nova.Card(0, byte(c.Port-1), uint16(c.Num-1)) }

type fade struct {
	from, to byte
	start    time.Time
	length   time.Duration
	next     time.Time // when the next step is due
}

// settings is what Configuration mode can change.
type settings struct {
	bri            byte
	rgb            nova.RGB
	unsaved, saved bool
	layoutUnsaved  bool
}

// Engine owns the connection. Everything below mu is touched only by the Run
// goroutine; commands reach it through cmds.
type Engine struct {
	find   Finder
	t      Timing
	notify func()
	cmds   chan func()
	done   chan struct{}
	// OnLevel, if set before Run, gets the wall's brightness in percent at
	// each step of a fade.
	OnLevel func(percent float64)

	mu         sync.Mutex
	state      State
	temp, volt History

	link  Link
	c     *nova.Client
	s     State // Cards and Log are filled in by publish
	cards []*card
	log   []LogEntry
	bri   byte
	briOK bool
	fade  *fade
	rgb   nova.RGB
	rgbOK bool
	entry *settings // what Revert goes back to; nil outside Configuration mode
	// oldLayout is the layout on entering Configuration mode; nil until a new
	// one is applied.
	oldLayout     *oldLayout
	layoutUnsaved bool // in the controller's flash; the rest is in the cards'
	layoutBroken  bool // a change stopped half way
	cabinets
	ctx     context.Context
	rgbLog  time.Time // when the newest log line became a colour change; zero = it isn't one
	rgbFrom nova.RGB  // where that line starts
	want    string    // serial of the controller to come back to
	pick    string    // device ID the user picked
	scan    chan scanResult
	scanned bool
	now     func() time.Time
}

type scanResult struct {
	devices []Device
	err     error
}

// New makes an engine; notify is called after each State change.
func New(f Finder, t Timing, notify func()) *Engine {
	if t.maxLogSize == 0 {
		t.maxLogSize = DefaultTiming.maxLogSize
	}
	e := &Engine{find: f, t: t, notify: notify, cmds: make(chan func(), 32), done: make(chan struct{}),
		scan: make(chan scanResult, 1), now: time.Now}
	e.s = State{Phase: Searching, Brightness: -1, Red: -1, Green: -1, Blue: -1, Pattern: "off", Devices: []Device{}}
	e.publish()
	return e
}

// State returns the current state.
func (e *Engine) State() State {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state
}

// Histories returns the cards' recent temperatures and voltages.
func (e *Engine) Histories() (temp, volt History) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.temp, e.volt
}

func (e *Engine) publish() {
	s := e.s
	s.Cards = make([]Card, len(e.cards))
	for i, c := range e.cards {
		s.Cards[i] = c.Card
	}
	s.Log = append([]LogEntry{}, e.log...)
	s.Devices = append([]Device{}, e.s.Devices...)
	for i, c := range e.cards {
		s.Cards[i].Config, s.Cards[i].FileMatch, s.Cards[i].ConfigError = c.config(), e.matchesFile(c), c.checkErr
	}
	s.Checking = e.checkingNow || e.nextCheck() != nil
	switch {
	case !e.check:
		s.Check = ""
	case e.quick:
		s.Check = "quick"
	default:
		s.Check = "full"
	}
	s.Config, s.Changes = e.entry != nil, e.changes()
	now := e.now()
	temp := buildHistory(e.cards, now, func(s sample) float64 { return s.temp }, 20)
	volt := buildHistory(e.cards, now, func(s sample) float64 { return s.volt }, 0.6)
	e.mu.Lock()
	e.state, e.temp, e.volt = s, temp, volt
	e.mu.Unlock()
	if e.notify != nil {
		e.notify()
	}
}

func (e *Engine) logf(level, format string, args ...any) {
	e.rgbLog = time.Time{}
	l := LogEntry{Time: e.now().Format("15:04:05"), Text: fmt.Sprintf(format, args...), Level: level}
	e.log = slices.Insert(e.log, 0, l)
	if len(e.log) > e.t.maxLogSize {
		e.log = e.log[:e.t.maxLogSize]
	}
}

// Run connects and polls until ctx ends. It never writes to the wall by
// itself, and leaves it as it is on return.
func (e *Engine) Run(ctx context.Context) {
	e.ctx = ctx
	defer close(e.done)
	defer e.closeLink()
	defer e.endIdentify()
	for ctx.Err() == nil {
		if e.link == nil {
			e.seek(ctx)
			continue
		}
		err := e.watch(ctx)
		if ctx.Err() != nil {
			return
		}
		e.closeLink()
		if !errors.Is(err, errSwitch) {
			e.logf("error", "Connection lost")
			e.s.Phase, e.s.Problem = Connecting, "Connection lost"
		}
		e.publish()
	}
}

func (e *Engine) closeLink() {
	if e.link != nil {
		e.link.Close()
		e.link, e.c, e.fade, e.s.Fading = nil, nil, nil, false
	}
}

// ---------------------------------------------------------------- connecting

func (e *Engine) startScan() {
	if e.s.Scanning {
		return
	}
	e.s.Scanning = true
	var current *Device
	if e.link != nil && e.s.Device != nil {
		d := *e.s.Device
		current = &d
	}
	go func() {
		found, err := e.find.Find()
		e.scan <- scanResult{e.identify(found, current), err}
	}()
}

// identify asks each controller who it is when there is a choice to make, and
// drops a second route (network) to one already listed.
func (e *Engine) identify(found []Device, current *Device) []Device {
	if len(found) < 2 && current == nil {
		return found
	}
	var out []Device
	seen := map[string]bool{}
	if current != nil {
		out = append(out, *current)
		seen[current.Serial] = current.Serial != ""
	}
	for _, d := range found {
		if current != nil && d.ID == current.ID {
			continue
		}
		if l, err := e.find.Open(d.ID); err == nil {
			c := nova.NewClient(l)
			c.Retries = 1
			if ci, err := c.Handshake(0); err == nil {
				d = describe(d, ci)
			}
			l.Close()
		}
		if d.Serial != "" && seen[d.Serial] {
			continue
		}
		seen[d.Serial] = true
		out = append(out, d)
	}
	return out
}

func describe(d Device, ci nova.ControllerInfo) Device {
	d.Model, d.Serial, d.Name = strings.ReplaceAll(ci.Model(), "_", "-"), ci.Serial, ci.Name
	return d
}

// seek searches until there is one controller to connect to.
func (e *Engine) seek(ctx context.Context) {
	if e.pick != "" {
		id := e.pick
		e.pick = ""
		e.open(id)
		if e.link != nil {
			return
		}
	}
	if !e.s.Scanning && !e.scanned {
		e.startScan()
		e.publish()
	}
	var again <-chan time.Time
	if !e.s.Scanning {
		again = time.After(e.t.Rescan)
	}
	select {
	case <-ctx.Done():
	case f := <-e.cmds:
		f()
	case <-again:
		e.scanned = false
	case r := <-e.scan:
		e.scanDone(r)
		e.scanned = true
		if id := e.choose(); id != "" {
			e.open(id)
		} else {
			e.publish()
		}
	}
}

func (e *Engine) scanDone(r scanResult) {
	e.s.Scanning = false
	e.s.Devices = r.devices
	if e.link != nil {
		return
	}
	switch {
	case len(r.devices) > 1:
		if e.want == "" {
			e.s.Phase = Choosing
		}
	case len(r.devices) == 0 && e.want == "":
		e.s.Phase, e.s.Problem = Searching, ""
		if r.err != nil {
			e.s.Problem = r.err.Error()
		}
	}
}

// choose picks the only controller, or the one that was connected before.
func (e *Engine) choose() string {
	if len(e.s.Devices) == 1 {
		return e.s.Devices[0].ID
	}
	for _, d := range e.s.Devices {
		if e.want != "" && d.Serial == e.want {
			return d.ID
		}
	}
	return ""
}

func (e *Engine) open(id string) {
	d := Device{ID: id}
	for _, x := range e.s.Devices {
		if x.ID == id {
			d = x
		}
	}
	if e.s.Phase != Connecting {
		e.s.Phase = Connecting
		e.publish()
	}
	fail := func(err error) {
		if p := err.Error(); p != e.s.Problem {
			e.s.Problem = p
			e.logf("error", "Can't connect: %s", p)
		}
		e.publish()
	}
	l, err := e.find.Open(id)
	if err != nil {
		fail(err)
		return
	}
	c := nova.NewClient(l)
	c.Retries = 1
	ci, err := c.Handshake(0)
	if err != nil {
		l.Close()
		fail(fmt.Errorf("the controller doesn't answer: %w", err))
		return
	}
	d = describe(d, ci)
	same := e.want != "" && e.want == d.Serial
	e.link, e.c = l, c
	c.MaxRead = c.ReadMaxPacket(0)
	e.stale = nova.StaleTables{}
	e.want = d.Serial
	if !same { // a different wall
		e.cards = nil
		e.s.Width, e.s.Height, e.s.Unsaved = 0, 0, false
		e.entry, e.oldLayout, e.layoutUnsaved, e.layoutBroken = nil, nil, false, false
		e.cardsBroken = false
		e.forgetSent()
	}
	e.briOK, e.s.Brightness, e.s.Saved = false, -1, false
	e.s.Screen, e.s.Pattern, e.s.Gamma, e.s.Firmware = ScreenUnknown, "off", 0, ""
	e.rgbOK, e.s.ColorTemp, e.s.Kelvin, e.s.Red, e.s.Green, e.s.Blue = false, "", 0, -1, -1, -1
	e.s.Device, e.s.Phase, e.s.Problem = &d, Reading, ""
	if !slices.ContainsFunc(e.s.Devices, func(x Device) bool { return x.ID == d.ID }) {
		e.s.Devices = append(e.s.Devices, d)
	}
	for i := range e.s.Devices {
		if e.s.Devices[i].ID == d.ID {
			e.s.Devices[i] = d
		}
	}
	e.logf("", "%s connected", d.Model)
	e.publish()
	if v, err := c.SenderVersions(0); err == nil {
		e.s.Firmware = v.MCU
	}
	if _, err := c.Handshake(1); err == nil {
		e.logf("warn", "More controllers are chained to this one; only the first one's cards are shown")
	}
}

// ------------------------------------------------------------------- polling

// service runs waiting commands and the next step of a fade, if due. It is
// called between reads, so a command waits for one read at most, not for a
// whole poll, and a long fade doesn't stop the polling.
func (e *Engine) service(ctx context.Context) error {
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if e.pick != "" {
			return errSwitch
		}
		if e.fade != nil && !e.now().Before(e.fade.next) {
			if err := e.fadeStep(); err != nil {
				e.fade, e.s.Fading = nil, false
				e.s.Brightness = percent(e.bri)
				e.logf("error", "%s", capitalize(err.Error()))
				e.publish()
			}
		}
		select {
		case f := <-e.cmds:
			f()
		case r := <-e.scan:
			e.scanDone(r)
			e.publish()
		default:
			return nil
		}
	}
}

func (e *Engine) watch(ctx context.Context) error {
	if err := e.readWall(ctx); err != nil {
		return err
	}
	e.endIdentify() // if the connection was lost meanwhile
	for {
		next := time.After(e.t.Poll)
		if err := e.poll(ctx); err != nil {
			return err
		}
		e.s.Phase = Connected
		e.publish()
		for waiting := true; waiting; {
			if err := e.service(ctx); err != nil {
				return err
			}
			if c := e.nextCheck(); c != nil {
				e.checkCard(c)
				select {
				case <-next:
					waiting = false
				default:
				}
				continue
			}
			var step <-chan time.Time
			if e.fade != nil {
				step = time.After(e.fade.next.Sub(e.now()))
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-step:
			case f := <-e.cmds:
				f()
			case r := <-e.scan:
				e.scanDone(r)
				e.publish()
			case <-next:
				waiting = false
			}
		}
	}
}

// alive tells a silent card from a lost controller.
func (e *Engine) alive() error {
	if _, err := e.c.Read(nova.Sender(0), 0x00000002, 2); err != nil {
		var ae nova.AckError
		if !errors.As(err, &ae) {
			return errLost
		}
	}
	return nil
}

// maxMisses is how many silent cards in a row are asked before the rest of
// the port is taken as missing too: each can cost a full timeout.
const maxMisses = 3

// readWall finds the cards and their layout.
func (e *Engine) readWall(ctx context.Context) error {
	// A card that doesn't answer is expected here, so don't ask twice.
	retries := e.c.Retries
	e.c.Retries = 0
	defer func() { e.c.Retries = retries }()

	h, err := e.c.Handshake(0)
	if err != nil {
		return errLost
	}
	old := map[string]*card{}
	for _, c := range e.cards {
		old[c.id()] = c
	}
	e.s.Ports = min(nova.OutputPorts(h.ModelID), nova.LayoutPorts)
	var cards []*card
	regions := map[int]nova.PortRegion{}
	for port := 1; port <= nova.OutputPorts(h.ModelID); port++ {
		configured, err := e.c.ConfiguredCards(0, port)
		if err != nil || configured > 1024 {
			configured = 0
		}
		var online []bool
		misses, anyOnline := 0, false
		for i := 0; i < 1024; i++ {
			if err := e.service(ctx); err != nil {
				return err
			}
			t := nova.Card(0, byte(port-1), uint16(i))
			_, err := e.c.CardModelID(t)
			if err != nil && i == 0 { // the first read after connecting sometimes gets no reply
				_, err = e.c.CardModelID(t)
			}
			online = append(online, err == nil)
			if err == nil {
				misses, anyOnline = 0, true
				continue
			}
			if misses == 0 {
				if err := e.alive(); err != nil {
					return err
				}
			}
			misses++
			if i+1 >= configured || misses >= maxMisses {
				break
			}
		}
		n := len(online) - misses // up to the last card that answered
		if anyOnline {
			n = max(n, configured)
		} else {
			// Keep a port that was there before the connection dropped.
			for _, c := range old {
				if c.Port == port {
					n = max(n, c.Num)
				}
			}
			if n == 0 && configured > 0 {
				e.logf("warn", "Port %d is set up for %d cards but none reply; not shown", port, configured)
			}
		}
		for i := range n {
			c := old[fmt.Sprintf("%d.%02d", port, i+1)]
			if c == nil {
				c = &card{Card: Card{Port: port, Num: i + 1, Health: Unknown}, last: sample{temp: math.NaN(), volt: math.NaN()}}
			}
			c.retryAt = time.Time{}
			c.forget()
			if i >= len(online) || !online[i] {
				e.miss(c)
			} else if c.Health == Missing {
				c.Health = Unknown
				e.logf("", "%s is replying again", c.id())
			}
			cards = append(cards, c)
		}
		if n > 0 {
			if r, err := e.c.ReadPortRegion(0, port, n); err == nil {
				regions[port] = r
			}
		}
	}

	// Cabinet sizes come from the cards; a missing one is taken to be like the
	// first card that has one.
	var std nova.CardParams
	for _, c := range cards {
		if c.Health == Missing {
			continue
		}
		if err := e.service(ctx); err != nil {
			return err
		}
		p, err := e.c.ReadCardParams(c.target())
		if err != nil || p.Width <= 0 || p.Height <= 0 || p.Width == 0xFFFF || p.Height == 0xFFFF {
			continue
		}
		c.setParams(p)
		if std.Width == 0 {
			std = p
		}
	}
	if std.Width == 0 {
		std.Width, std.Height = 128, 128
	}
	for _, c := range cards {
		if c.W == 0 {
			c.W, c.H = std.Width, std.Height
		}
	}
	e.cards = cards
	e.s.Gamma = std.Gamma
	e.s.Width, e.s.Height, e.s.LayoutKnown = place(cards, regions)
	if len(cards) == 0 {
		e.logf("warn", "No receiving cards reply")
	} else if !e.s.LayoutKnown {
		e.logf("warn", "The controller has no usable layout; cabinets are shown in cabling order")
	}
	e.publish()
	return nil
}

func (e *Engine) miss(c *card) {
	if c.Health != Missing {
		if c.Health == Unknown {
			e.logf("error", "%s doesn't reply", c.id())
		} else {
			e.logf("error", "%s stopped replying", c.id())
		}
	}
	c.Health, c.Temperature, c.Voltage = Missing, nil, nil
	c.last.temp, c.last.volt = math.NaN(), math.NaN()
	c.retryAt = e.now().Add(e.t.RetryCard)
}

// ask reads one card's status, and reports whether it answered.
func (e *Engine) ask(c *card) bool {
	st, err := e.c.CardStatus(c.target())
	if err != nil {
		return false
	}
	if c.Health == Missing {
		e.logf("", "%s is replying again", c.id())
		c.Health = Unknown
		c.forget()                  // it may be another card
		for _, o := range e.cards { // the ones behind it may be back too
			if o.Port == c.Port {
				o.retryAt = time.Time{}
			}
		}
	}
	c.last = sample{at: e.now(), temp: math.NaN(), volt: math.NaN()}
	c.Temperature, c.Voltage = nil, nil
	if r := st.Temperature; r.Valid {
		c.last.temp, c.Temperature = r.Value, &r.Value
	}
	if r := st.Voltage; r.Valid {
		c.last.volt, c.Voltage = r.Value, &r.Value
	}
	c.samples = append(c.samples, c.last)
	for len(c.samples) > 0 && e.now().Sub(c.samples[0].at) > historyTime {
		c.samples = c.samples[1:]
	}
	return true
}

func (e *Engine) poll(ctx context.Context) error {
	misses, missPort := 0, 0
	retried := false
	for _, c := range e.cards {
		if err := e.service(ctx); err != nil {
			return err
		}
		if c.Health == Missing {
			// One silent card per poll, and none during a fade: each can cost a
			// full timeout.
			if retried || e.fade != nil || e.now().Before(c.retryAt) {
				continue
			}
			if !e.ask(c) {
				retried = true
				c.retryAt = e.now().Add(e.t.RetryCard)
			}
			continue
		}
		if c.Port != missPort {
			misses = 0
		}
		if misses >= maxMisses {
			e.miss(c)
			continue
		}
		if e.ask(c) {
			misses = 0
			continue
		}
		if misses == 0 {
			if err := e.alive(); err != nil {
				return err
			}
		}
		misses, missPort = misses+1, c.Port
		e.miss(c)
	}
	median := medianVolt(e.cards)
	for _, c := range e.cards {
		if c.Health == Missing {
			continue
		}
		was := c.Health
		c.Health = judge(was, c.last.temp, c.last.volt, median)
		if c.Health == was {
			continue
		}
		switch {
		case c.Health == Hot:
			e.logf("error", "%s at %.1f°", c.id(), c.last.temp)
		case c.Health == Warm && was != Hot:
			e.logf("warn", "%s at %.1f°", c.id(), c.last.temp)
		case c.Health == LowVolt:
			e.logf("warn", "%s at %.1f V, the wall is at %.1f V", c.id(), c.last.volt, median)
		}
	}
	if err := e.service(ctx); err != nil {
		return err
	}
	e.readLevels()
	return nil
}

// probe is the card that stands for the whole wall when reading settings.
func (e *Engine) probe() *card {
	for _, c := range e.cards {
		if c.Health != Missing {
			return c
		}
	}
	return nil
}

func percent(v byte) int { return int(math.Round(float64(v) * 100 / 255)) }

// readLevels picks up brightness, colour and screen mode, which can also be
// changed on the front panel or by another program.
func (e *Engine) readLevels() {
	p := e.probe()
	if p == nil {
		return
	}
	if e.fade != nil {
		// on its way to the level already shown
	} else if v, err := e.c.Brightness(p.target()); err == nil {
		if e.briOK && v != e.bri {
			e.logf("", "Brightness changed outside NovaCTL, %d %% to %d %%", percent(e.bri), percent(v))
		}
		e.bri, e.briOK, e.s.Brightness = v, true, percent(v)
	}
	if v, err := e.c.ChannelBrightness(p.target()); err == nil {
		if e.rgbOK && v != e.rgb {
			e.logf("", "Colour changed outside NovaCTL, %s to %s", colorName(e.rgb), colorName(v))
		}
		e.gotColor(v)
	}
	e.readScreen(p)
}

func (e *Engine) readScreen(p *card) {
	if e.s.Identify == p.id() {
		return
	}
	st, err := e.c.ReadScreenState(p.target())
	if err != nil {
		return
	}
	e.s.Pattern = st.Test.String()
	switch {
	case st.Black:
		e.s.Screen = ScreenBlack
	case st.Frozen:
		e.s.Screen = ScreenFreeze
	case st.Test != nova.TestNormal:
		e.s.Screen = ScreenTest
	default:
		e.s.Screen = ScreenNormal
	}
}

// ------------------------------------------------------------------ commands

// do runs f on the Run goroutine and waits for it.
func (e *Engine) do(f func() error) error {
	res := make(chan error, 1)
	select {
	case e.cmds <- func() { res <- f() }:
	case <-e.done:
		return errNotConnected
	}
	select {
	case err := <-res:
		return err
	case <-e.done:
		return errNotConnected
	}
}

func (e *Engine) command(f func() error) error {
	return e.do(func() error {
		if e.c == nil {
			return errNotConnected
		}
		err := f()
		if err != nil {
			e.logf("error", "%s", capitalize(err.Error()))
		}
		e.publish()
		return err
	})
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// Rescan searches for controllers without dropping the connection.
func (e *Engine) Rescan() {
	_ = e.do(func() error {
		e.startScan()
		e.publish()
		return nil
	})
}

// Pick connects to the device with this ID.
func (e *Engine) Pick(id string) {
	_ = e.do(func() error {
		if e.link == nil || e.s.Device == nil || e.s.Device.ID != id {
			e.pick, e.want = id, ""
		}
		return nil
	})
}

// MaxFade is the slowest brightness fade, in time per percent.
const MaxFade = time.Second

// SetBrightness sets the whole wall's brightness (0-100 %), taking
// perPercent for each percent of change, so every fade has the same speed; 0
// is at once. It returns when the change has started.
func (e *Engine) SetBrightness(pct int, perPercent time.Duration) error {
	if pct < 0 || pct > 100 {
		return fmt.Errorf("brightness %d %% is out of range", pct)
	}
	if perPercent < 0 || perPercent > MaxFade {
		return fmt.Errorf("a fade of %v per %% is out of range", perPercent)
	}
	return e.command(func() error {
		to := byte(math.Round(float64(pct) * 255 / 100))
		if e.briOK && e.fade == nil && percent(e.bri) == pct {
			return nil
		}
		if e.s.Brightness >= 0 {
			e.logf("", "Brightness %d %% to %d %%", e.s.Brightness, pct)
		} else {
			e.logf("", "Brightness set to %d %%", pct)
		}
		e.s.Brightness, e.s.Unsaved, e.s.Saved = pct, true, false
		if perPercent > 0 && e.briOK && to != e.bri {
			now := e.now()
			over := time.Duration(math.Abs(float64(to)-float64(e.bri)) * 100 / 255 * float64(perPercent))
			e.fade, e.s.Fading = &fade{from: e.bri, to: to, start: now, length: over, next: now}, true
			e.reportLevel()
			return nil
		}
		e.fade, e.s.Fading = nil, false
		return e.finishBrightness(to)
	})
}

func (e *Engine) fadeStep() error {
	f := e.fade
	f.next = e.now().Add(e.t.FadeStep)
	t := float64(e.now().Sub(f.start)) / float64(f.length)
	if t >= 1 {
		e.fade, e.s.Fading = nil, false
		err := e.finishBrightness(f.to)
		e.publish()
		return err
	}
	v := byte(math.Round(float64(f.from) + t*(float64(f.to)-float64(f.from))))
	if v == e.bri {
		return nil
	}
	if err := e.c.SetBrightness(nova.AllCards, v); err != nil {
		return fmt.Errorf("brightness: %w", err)
	}
	e.bri = v
	e.reportLevel()
	return nil
}

func (e *Engine) reportLevel() {
	if e.OnLevel != nil {
		e.OnLevel(float64(e.bri) * 100 / 255)
	}
}

// finishBrightness writes v and reads it back: writes to all cards aren't
// acknowledged.
func (e *Engine) finishBrightness(v byte) error {
	if err := e.c.SetBrightness(nova.AllCards, v); err != nil {
		return fmt.Errorf("brightness: %w", err)
	}
	e.bri, e.briOK = v, true
	p := e.probe()
	if p == nil {
		return nil
	}
	if got, err := e.c.Brightness(p.target()); err == nil && got != v {
		e.bri, e.s.Brightness = got, percent(got)
		return fmt.Errorf("brightness didn't change: %s still reads %d %%", p.id(), percent(got))
	}
	return nil
}

// SetScreen switches to ScreenNormal, ScreenFreeze or ScreenBlack.
func (e *Engine) SetScreen(mode string) error {
	return e.command(func() error {
		var m nova.ScreenMode
		var text string
		switch mode {
		case ScreenNormal:
			m, text = nova.ScreenNormal, "Screen normal"
		case ScreenFreeze:
			if e.s.Screen == ScreenBlack { // it would stay black
				return errors.New("return to Normal before freezing")
			}
			m, text = nova.ScreenFreeze, "Freeze"
		case ScreenBlack:
			m, text = nova.ScreenBlack, "Blackout"
		default:
			return fmt.Errorf("unknown screen mode %q", mode)
		}
		e.endIdentify()
		if err := e.c.SetScreenMode(nova.AllCards, m); err != nil {
			return fmt.Errorf("%s: %w", strings.ToLower(text), err)
		}
		e.s.Screen = mode
		if p := e.probe(); p != nil {
			if e.readScreen(p); e.s.Screen != mode {
				return fmt.Errorf("%s didn't take effect on %s", strings.ToLower(text), p.id())
			}
		}
		e.logf("", "%s", text)
		return nil
	})
}

// Save stores the cards' current settings in their flash, and a new layout in
// the controller's.
func (e *Engine) Save() error {
	return e.command(func() error {
		return e.save()
	})
}

func (e *Engine) save() error {
	if e.s.Job != "" {
		return errBusy
	}
	if e.cardsBroken {
		return errors.New("the card configuration was only partly sent: send it again before saving")
	}
	e.endIdentify()
	p := e.probe()
	if p == nil {
		return errors.New("can't save: no card replies")
	}
	if e.s.Screen != ScreenNormal { // it might come back black after a power cycle
		return errors.New("return the screen to Normal before saving")
	}
	if e.fade != nil { // it would store a level on the way
		return errors.New("wait for the fade to end before saving")
	}
	if e.layoutBroken {
		return errors.New("the layout was only partly sent: apply it again or revert before saving")
	}
	e.s.Saving = true
	e.publish()
	defer func() { e.s.Saving = false }()
	// Exactly NovaLCT's frame: controller 0, every port, every card. Other
	// forms were ignored by the wall.
	all := nova.Target{Sender: 0, DeviceType: proto.DevCard, Port: proto.BroadcastPort, Card: proto.BroadcastCard}
	if err := e.c.SaveCardConfig(all); err != nil {
		return fmt.Errorf("save: %w", err)
	}
	if _, err := e.c.WaitSaved(p.target(), e.t.SavePoll, e.t.SavePolls, nil); err != nil {
		return fmt.Errorf("save: %w", err)
	}
	if e.layoutUnsaved {
		if err := e.saveLayout(); err != nil {
			return err
		}
	}
	e.s.Unsaved, e.s.Saved, e.oldLayout = false, true, nil
	e.sentFrom = ""
	if e.entry != nil { // the saved state is what Revert goes back to now
		now := e.current()
		e.entry = &now
	}
	e.logf("", "Saved to flash")
	return nil
}
