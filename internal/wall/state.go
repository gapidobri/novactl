// Package wall keeps a live connection to one LED wall: it finds and connects
// to a controller, polls the receiving cards and runs commands. The desktop
// app is a view of its State.
package wall

import (
	"fmt"
	"math"
	"slices"
	"time"

	"novactl/internal/nova"
)

// Warning limits. Voltage is compared with the wall's median, because walls
// differ (4.4 V is normal on some).
const (
	warmTemp = 45.0
	hotTemp  = 60.0
	lowVolt  = 0.3
	// A warning clears only this far below its limit, so that a value on the
	// edge doesn't flicker.
	tempSlack = 1.0
	voltSlack = 0.1
)

// Phase is where the connection is.
type Phase string

const (
	Searching  Phase = "searching"  // looking for controllers
	Choosing   Phase = "choosing"   // several found, none picked
	Reading    Phase = "reading"    // connected, reading the wall
	Connected  Phase = "connected"  // polling
	Connecting Phase = "connecting" // lost or not yet opened
)

// Health of one card.
type Health string

const (
	Unknown Health = "unknown"
	OK      Health = "ok"
	Warm    Health = "warm"
	Hot     Health = "hot"
	LowVolt Health = "low"
	Missing Health = "missing"
)

// Screen modes.
const (
	ScreenUnknown = ""
	ScreenNormal  = "normal"
	ScreenFreeze  = "freeze"
	ScreenBlack   = "black"
	ScreenTest    = "test" // a test pattern set elsewhere
)

// Device is a controller that can be connected to.
type Device struct {
	ID     string `json:"id"`     // how to open it
	Via    string `json:"via"`    // "USB", or the network address
	Model  string `json:"model"`  // "" until asked
	Serial string `json:"serial"` // "" until asked
	Name   string `json:"name"`
}

// Card is one receiving card and its cabinet. Port and Num are 1-based.
type Card struct {
	Port        int      `json:"port"`
	Num         int      `json:"card"`
	X           int      `json:"x"`
	Y           int      `json:"y"`
	W           int      `json:"w"`
	H           int      `json:"h"`
	Health      Health   `json:"health"`
	Temperature *float64 `json:"temperature"`
	Voltage     *float64 `json:"voltage"`
	Module      string   `json:"module"` // size in pixels; "" = not read
	Chip        string   `json:"chip"`
	Scan        string   `json:"scan"`
	// Config is the same for cards with the same configuration; "" = not
	// checked.
	Config      string `json:"config"`
	ConfigError string `json:"configError"` // why it couldn't be checked
	FileMatch   bool   `json:"fileMatch"`   // the same as State.File
}

func (c *Card) id() string { return fmt.Sprintf("%d.%02d", c.Port, c.Num) }

// LogEntry is one line of the log.
type LogEntry struct {
	Time  string `json:"time"`
	Text  string `json:"text"`
	Level string `json:"level"` // "", "warn" or "error"
}

// Change is one setting changed in Configuration mode.
type Change struct {
	What string `json:"what"`
	From string `json:"from"` // may be ""
	To   string `json:"to"`
}

// ConfigFile is an opened .rcfgx.
type ConfigFile struct {
	Name   string `json:"name"`
	Module string `json:"module"`
	Chip   string `json:"chip"`
	Scan   string `json:"scan"`
	W      int    `json:"w"`
	H      int    `json:"h"`
}

// State is everything the UI shows.
type State struct {
	Phase    Phase    `json:"phase"`
	Problem  string   `json:"problem"` // why it isn't connected, if known
	Device   *Device  `json:"device"`
	Devices  []Device `json:"devices"`
	Scanning bool     `json:"scanning"`
	Firmware string   `json:"firmware"`

	Width       int    `json:"width"`
	Height      int    `json:"height"`
	LayoutKnown bool   `json:"layoutKnown"` // false: cards are drawn in cabling order
	Cards       []Card `json:"cards"`

	Screen     string      `json:"screen"`
	Brightness int         `json:"brightness"` // percent; -1 = not read yet; the target during a fade
	Fading     bool        `json:"fading"`
	ColorTemp  string      `json:"colorTemp"`
	Kelvin     int         `json:"kelvin"` // 0 = custom, or not read yet
	Red        int         `json:"red"`    // 0-255; -1 = not read yet
	Green      int         `json:"green"`
	Blue       int         `json:"blue"`
	Pattern    string      `json:"pattern"`  // test pattern, a nova.TestModeNames key; "off" = none
	Gamma      float64     `json:"gamma"`    // 0 = not read yet
	Ports      int         `json:"ports"`    // outputs a layout can use
	Applying   bool        `json:"applying"` // a layout or card configuration; nothing else gets through
	Job        string      `json:"job"`      // what a long command is doing; "" = none
	Checking   bool        `json:"checking"` // comparing the cards' configurations
	Check      string      `json:"check"`    // "quick" leaves out the large scan tables, "full"; "" = not compared
	File       *ConfigFile `json:"file"`
	Identify   string      `json:"identify"` // the card being pointed out, e.g. "1.05"
	Unsaved    bool        `json:"unsaved"`
	Saved      bool        `json:"saved"` // saved in this session, nothing changed since
	Saving     bool        `json:"saving"`

	Config  bool     `json:"config"`  // Configuration mode
	Changes []Change `json:"changes"` // since entering it, or since the last save

	Log []LogEntry `json:"log"` // newest first
}

// History is each card's recent readings, oldest first, in the order of
// State.Cards. Lo and Hi are the common scale.
type History struct {
	Lo     float64     `json:"lo"`
	Hi     float64     `json:"hi"`
	Series [][]float64 `json:"series"`
}

const (
	historyTime   = 10 * time.Minute
	historyPoints = 30
)

type sample struct {
	at         time.Time
	temp, volt float64 // NaN = no reading
}

// buildHistory averages each card's samples into historyPoints steps of the
// last historyTime, leaving out steps without a reading.
func buildHistory(cards []*card, now time.Time, pick func(sample) float64, minSpan float64) History {
	h := History{Lo: math.Inf(1), Hi: math.Inf(-1), Series: make([][]float64, len(cards))}
	step := historyTime / historyPoints
	for i, c := range cards {
		var sum [historyPoints]float64
		var n [historyPoints]int
		for _, s := range c.samples {
			v := pick(s)
			b := historyPoints - 1 - int(now.Sub(s.at)/step)
			if math.IsNaN(v) || b < 0 || b >= historyPoints {
				continue
			}
			sum[b] += v
			n[b]++
		}
		h.Series[i] = []float64{}
		for b := range sum {
			if n[b] == 0 {
				continue
			}
			v := sum[b] / float64(n[b])
			h.Series[i] = append(h.Series[i], v)
			h.Lo, h.Hi = min(h.Lo, v), max(h.Hi, v)
		}
	}
	if h.Lo > h.Hi {
		return History{Series: h.Series}
	}
	if pad := minSpan - (h.Hi - h.Lo); pad > 0 {
		h.Lo, h.Hi = h.Lo-pad/2, h.Hi+pad/2
	}
	return h
}

// judge returns c's health from its last reading, given its health before.
func judge(was Health, temp, volt, median float64) Health {
	limit := func(at float64, held bool, slack float64) float64 {
		if held {
			return at - slack
		}
		return at
	}
	const eps = 1e-6 // voltages are multiples of 0.1
	switch {
	case temp >= limit(hotTemp, was == Hot, tempSlack):
		return Hot
	case temp >= limit(warmTemp, was == Warm || was == Hot, tempSlack):
		return Warm
	case median-volt >= limit(lowVolt, was == LowVolt, voltSlack)-eps:
		return LowVolt
	}
	return OK
}

func medianVolt(cards []*card) float64 {
	var v []float64
	for _, c := range cards {
		if c.Health != Missing && !math.IsNaN(c.last.volt) {
			v = append(v, c.last.volt)
		}
	}
	if len(v) == 0 {
		return math.NaN()
	}
	slices.Sort(v)
	return v[len(v)/2]
}

// place gives the cards their cabinets' positions. If the controller's layout
// is missing or makes no sense, it falls back to one row per port, in cabling
// order, and returns false.
func place(cards []*card, regions map[int]nova.PortRegion) (w, h int, known bool) {
	known = len(cards) > 0
	for _, c := range cards {
		r, ok := regions[c.Port]
		if !ok || c.Num > len(r.Cards) {
			known = false
			break
		}
		c.X, c.Y = r.X+r.Cards[c.Num-1].X, r.Y+r.Cards[c.Num-1].Y
	}
	for i, a := range cards {
		if !known {
			break
		}
		for _, b := range cards[:i] {
			if a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H {
				known = false
				break
			}
		}
	}
	if !known {
		port, x, y, rowH := 0, 0, 0, 0
		for _, c := range cards {
			if c.Port != port {
				port, x, y, rowH = c.Port, 0, y+rowH, 0
			}
			c.X, c.Y = x, y
			x += c.W
			rowH = max(rowH, c.H)
		}
	}
	minX, minY := math.MaxInt, math.MaxInt
	for _, c := range cards {
		minX, minY = min(minX, c.X), min(minY, c.Y)
	}
	for _, c := range cards {
		c.X, c.Y = c.X-minX, c.Y-minY
		w, h = max(w, c.X+c.W), max(h, c.Y+c.H)
	}
	return w, h, known
}
