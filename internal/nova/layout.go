package nova

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"novactl/internal/proto"
)

// Screen connection (NovaLCT "Screen Connection"), as sent by NovaLCT's
// Screen Configuration (ScreenCofigAccessor) and captured on the VX4S-N wall;
// see docs/PROTOCOL.md "Screen connection".
//
// For each output port the controller holds a table at
// EthernetPortScannerXAddr (0x03000000) + EthernetPortOccupancy (4096) * port
// listing, in connection order, where each receiving card's area starts:
// LE16 X, LE16 Y, relative to the port's region. NovaLCT writes all
// MAX_PORT_LOADED_COUNT (1024) entries, repeating the real cards
// (SetEthernetPortScannerXY), so only the first n entries for n connected
// cards mean anything.
const (
	regPortCoords  uint32 = 0x03000000 // EthernetPortScannerXAddr
	portCoordsSize        = 4096       // EthernetPortOccupancy

	regDviWidth      uint32 = 0x02000024 // DviWidthAddr: input area used
	regDviHeight     uint32 = 0x02000026
	regDviOffsetX    uint32 = 0x02000028 // where the screen starts on the input
	regDviOffsetY    uint32 = 0x0200002A
	regRealDviWidth  uint32 = 0x0200002C
	regPortEnable    uint32 = 0x02000050 // PortEnableAddr; then width, height, offset X, Y (LE16)
	portRegStride           = 9          // PortOccupancy
	LayoutPorts             = 16         // more ports use other addresses again
	regPortCardCount uint32 = 0x03100000 // NumberOfCardOrBoardInPortAddr
	portCountStride         = 32         // NumOfCardAndBoardInPortOccupancy
	regVideoEnclose  uint32 = 0x020001EC // SenderVideoEnclosingAddr: screen width, height
	regTopoEnd       uint32 = 0x020000AE // Sender_TopoEndCmdAddraAddr
	regRecalculate   uint32 = 0x01000012 // RecaculateParameterAddr
	recalcPackID     byte   = 8          // SpecialPackID.RECACULATE_PARAMS_ID
	regSaveSender    uint32 = 0x01000001 // SaveSendCardsParametersAddr
)

// portReg is the address of an output port's (1-based) area registers
// (TGProtocolParser.GetPortEnableAddr): 4 ports, then 4 and 8 more elsewhere.
func portReg(port int) uint32 {
	switch i := uint32(port - 1); {
	case i < 4:
		return regPortEnable + portRegStride*i
	case i < 8:
		return 0x020000B0 + portRegStride*(i-4) // PortEnableNextAddr
	default:
		return 0x02000130 + portRegStride*(i-8) // PortEnableNext16Addr
	}
}

// portCountReg is the address of a port's receiving card count
// (GetNumberOfCardOrScanBoardInPortAddr). The other 15 counts of each port
// are for function cards.
func portCountReg(port int) uint32 {
	if port <= 8 {
		return regPortCardCount + portCountStride*uint32(port-1)
	}
	return 0x03100200 + portCountStride*uint32(port-9) // NumberOfCardOrBoardInPort16Addr
}

// CardPos is a card's position in its port's region, in pixels.
type CardPos struct{ X, Y int }

func (p CardPos) String() string { return fmt.Sprintf("(%d, %d)", p.X, p.Y) }

// PortLayout reads the positions of the first n cards on port (0-based).
func (c *Client) PortLayout(sender, port byte, n int) ([]CardPos, error) {
	if n <= 0 || n*4 > portCoordsSize {
		return nil, fmt.Errorf("bad card count %d", n)
	}
	b, err := c.Read(Sender(sender), regPortCoords+uint32(port)*portCoordsSize, n*4)
	if err != nil {
		return nil, err
	}
	out := make([]CardPos, n)
	for i := range out {
		out[i] = CardPos{int(binary.LittleEndian.Uint16(b[4*i:])), int(binary.LittleEndian.Uint16(b[4*i+2:]))}
	}
	return out, nil
}

// Slot is one cabinet in a layout grid: port and card, both 1-based (card =
// position in the port's cabling order).
type Slot struct {
	Port int `json:"port"`
	Card int `json:"card"`
}

func (s Slot) String() string { return fmt.Sprintf("%d.%d", s.Port, s.Card) }

// PortRegion is one output port's part of the screen.
type PortRegion struct {
	Port       int // 1-based
	X, Y, W, H int // region on the input, relative to the screen offset
	Cards      []CardPos
}

// ScreenLayout is a whole screen: a grid of equal cabinets.
type ScreenLayout struct {
	OffsetX, OffsetY int // where the screen starts on the video input
	CabW, CabH       int
	Grid             [][]Slot // [row][col]
	Ports            []PortRegion
}

// Width and Height are the screen size in pixels.
func (l *ScreenLayout) Width() int  { return len(l.Grid[0]) * l.CabW }
func (l *ScreenLayout) Height() int { return len(l.Grid) * l.CabH }

// ParseLayoutGrid reads the text format written by FormatGrid:
//
//	# comment
//	offset 0 0      (optional: where the screen starts on the input)
//	1.1 1.2
//	1.4 1.3
func ParseLayoutGrid(text string) (grid [][]Slot, offX, offY int, err error) {
	sc := bufio.NewScanner(strings.NewReader(text))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		if line == "" {
			continue
		}
		f := strings.Fields(line)
		if f[0] == "offset" {
			if len(f) != 3 {
				return nil, 0, 0, fmt.Errorf("line %d: want \"offset X Y\"", n)
			}
			offX, err = strconv.Atoi(f[1])
			if err == nil {
				offY, err = strconv.Atoi(f[2])
			}
			if err != nil || offX < 0 || offY < 0 || offX > 0xFFFF || offY > 0xFFFF {
				return nil, 0, 0, fmt.Errorf("line %d: bad offset", n)
			}
			continue
		}
		var row []Slot
		for _, cell := range f {
			p, c, ok := strings.Cut(cell, ".")
			pi, err1 := strconv.Atoi(p)
			ci, err2 := strconv.Atoi(c)
			if !ok || err1 != nil || err2 != nil || pi < 1 || ci < 1 {
				return nil, 0, 0, fmt.Errorf("line %d: %q is not PORT.CARD (e.g. 1.3)", n, cell)
			}
			row = append(row, Slot{pi, ci})
		}
		if len(grid) > 0 && len(row) != len(grid[0]) {
			return nil, 0, 0, fmt.Errorf("line %d: %d cabinets, earlier rows have %d (no gaps allowed)", n, len(row), len(grid[0]))
		}
		grid = append(grid, row)
	}
	if len(grid) == 0 {
		return nil, 0, 0, errors.New("no cabinets in layout")
	}
	return grid, offX, offY, nil
}

// BuildLayout checks a grid and works out each port's region and card
// positions for cabinets of cabW x cabH pixels.
func BuildLayout(grid [][]Slot, cabW, cabH, offX, offY int) (*ScreenLayout, error) {
	if cabW <= 0 || cabH <= 0 {
		return nil, fmt.Errorf("bad cabinet size %d x %d", cabW, cabH)
	}
	l := &ScreenLayout{OffsetX: offX, OffsetY: offY, CabW: cabW, CabH: cabH, Grid: grid}
	if l.Width() > 0xFFFF || l.Height() > 0xFFFF {
		return nil, errors.New("screen too large")
	}
	type cell struct{ x, y int }
	byPort := map[int]map[int]cell{}
	for r, row := range grid {
		for c, s := range row {
			if s.Port > LayoutPorts {
				return nil, fmt.Errorf("%v: only ports 1-%d are supported", s, LayoutPorts)
			}
			if byPort[s.Port] == nil {
				byPort[s.Port] = map[int]cell{}
			}
			if _, dup := byPort[s.Port][s.Card]; dup {
				return nil, fmt.Errorf("%v appears twice", s)
			}
			byPort[s.Port][s.Card] = cell{c * cabW, r * cabH}
		}
	}
	ports := make([]int, 0, len(byPort))
	for p := range byPort {
		ports = append(ports, p)
	}
	sort.Ints(ports)
	for _, p := range ports {
		cards := byPort[p]
		if len(cards) > portCoordsSize/4 {
			return nil, fmt.Errorf("port %d: too many cards", p)
		}
		pr := PortRegion{Port: p, X: 1 << 30, Y: 1 << 30}
		x2, y2 := 0, 0
		for i := 1; i <= len(cards); i++ {
			cl, ok := cards[i]
			if !ok {
				return nil, fmt.Errorf("port %d has %d cabinets but no %d.%d (number each port's cards 1..n in cabling order)", p, len(cards), p, i)
			}
			pr.X, pr.Y = min(pr.X, cl.x), min(pr.Y, cl.y)
			x2, y2 = max(x2, cl.x+cabW), max(y2, cl.y+cabH)
		}
		pr.W, pr.H = x2-pr.X, y2-pr.Y
		for i := 1; i <= len(cards); i++ {
			pr.Cards = append(pr.Cards, CardPos{cards[i].x - pr.X, cards[i].y - pr.Y})
		}
		l.Ports = append(l.Ports, pr)
	}
	return l, nil
}

// FormatGrid writes the layout in the format ParseLayoutGrid reads.
func (l *ScreenLayout) FormatGrid() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "# novactl layout: cabinets as seen from the front, PORT.CARD (card = cabling order)\n")
	fmt.Fprintf(&sb, "# %d x %d cabinets of %d x %d px = %d x %d px\n", len(l.Grid[0]), len(l.Grid), l.CabW, l.CabH, l.Width(), l.Height())
	fmt.Fprintf(&sb, "offset %d %d\n", l.OffsetX, l.OffsetY)
	for _, row := range l.Grid {
		for i, s := range row {
			if i > 0 {
				sb.WriteByte(' ')
			}
			fmt.Fprintf(&sb, "%5s", s)
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

func le16(v int) []byte { return []byte{byte(v), byte(v >> 8)} }

// LayoutWrite is one request of a layout change.
type LayoutWrite struct {
	T        Target
	Addr     uint32
	Data     []byte
	Reserved byte
	After    time.Duration // wait after the write
	What     string
}

// Writes is the request sequence that applies l to controller sender, in
// NovaLCT's order (ScreenCofigAccessor, as captured). It leaves out what
// novactl doesn't need or doesn't know: the clock, redundancy settings,
// cabinet sizes (already in the cards), the modulation block and NovaLCT's
// own saved copy of the screen ("NSSD"). Nothing is saved.
func (l *ScreenLayout) Writes(sender byte) []LayoutWrite {
	s := Sender(sender)
	w := func(addr uint32, data []byte, what string) LayoutWrite {
		return LayoutWrite{T: s, Addr: addr, Data: data, What: what}
	}
	out := []LayoutWrite{
		w(regDviOffsetX, le16(l.OffsetX), "screen offset X on the input"),
		w(regDviOffsetY, le16(l.OffsetY), "screen offset Y on the input"),
		w(regDviWidth, le16(l.Width()), "screen width"),
		w(regDviHeight, le16(l.Height()), "screen height"),
		w(regRealDviWidth, le16(l.Width()), "real input width"),
	}
	for _, p := range l.Ports {
		base := portReg(p.Port)
		out = append(out,
			w(base+5, le16(p.X), fmt.Sprintf("port %d offset X", p.Port)),
			w(base+7, le16(p.Y), fmt.Sprintf("port %d offset Y", p.Port)),
			w(base+1, le16(p.W), fmt.Sprintf("port %d width", p.Port)),
			w(base+3, le16(p.H), fmt.Sprintf("port %d height", p.Port)),
			w(portCountReg(p.Port), le16(len(p.Cards)), fmt.Sprintf("port %d card count", p.Port)),
			w(base, []byte{0}, fmt.Sprintf("port %d enable (00, as NovaLCT)", p.Port)))
	}
	for _, p := range l.Ports {
		tbl := make([]byte, portCoordsSize)
		for i := 0; i < portCoordsSize/4; i++ {
			cp := p.Cards[i%len(p.Cards)]
			copy(tbl[4*i:], le16(cp.X))
			copy(tbl[4*i+2:], le16(cp.Y))
		}
		out = append(out, w(regPortCoords+uint32(p.Port-1)*portCoordsSize, tbl,
			fmt.Sprintf("port %d card positions", p.Port)))
	}
	return append(out, layoutEnd(s, append(le16(l.Width()), le16(l.Height())...))...)
}

// layoutEnd makes the cards and the controller take on the values written.
func layoutEnd(s Target, enclose []byte) []LayoutWrite {
	return []LayoutWrite{
		{T: Target{Sender: proto.BroadcastSender, DeviceType: proto.DevCard, Port: proto.BroadcastPort, Card: proto.BroadcastCard},
			Addr: regRecalculate, Data: []byte{0xAA}, Reserved: recalcPackID, After: 3 * time.Second,
			What: "cards: recalculate parameters"},
		{T: s, Addr: regVideoEnclose, Data: enclose, What: "video enclosing size"},
		{T: Sender(proto.BroadcastSender), Addr: regTopoEnd, Data: []byte{1}, What: "topology end"},
	}
}

// LayoutBackup is what the registers of a layout change held before it. It
// doesn't depend on the old layout being a grid.
type LayoutBackup struct{ regs []LayoutWrite }

// Add reads the registers that ws will overwrite and aren't in b yet. On
// error b is unchanged.
func (b *LayoutBackup) Add(c *Client, ws []LayoutWrite) error {
	regs := slices.Clone(b.regs)
	for _, w := range ws {
		if w.Addr == regRecalculate || w.Addr == regTopoEnd { // commands, not values
			continue
		}
		if slices.ContainsFunc(regs, func(o LayoutWrite) bool { return o.Addr == w.Addr }) {
			continue
		}
		old, err := c.Read(w.T, w.Addr, len(w.Data))
		if err != nil {
			return fmt.Errorf("%s (0x%08X): %w", w.What, w.Addr, err)
		}
		regs = append(regs, LayoutWrite{T: w.T, Addr: w.Addr, Data: old, What: w.What})
	}
	b.regs = regs
	return nil
}

// Writes is the request sequence that puts the old values back, in the same
// order as ScreenLayout.Writes.
func (b *LayoutBackup) Writes() []LayoutWrite {
	var areas, tables, end []LayoutWrite
	for _, r := range b.regs {
		switch {
		case r.Addr == regVideoEnclose:
			end = layoutEnd(r.T, r.Data)
		case len(r.Data) == portCoordsSize:
			tables = append(tables, r)
		default:
			areas = append(areas, r)
		}
	}
	return slices.Concat(areas, tables, end)
}

// WriteReserved writes like Write, with frame byte 11 set (NovaLCT's
// Reserved2 / special package ID).
func (c *Client) WriteReserved(t Target, addr uint32, data []byte, reserved byte) error {
	if reserved == 0 {
		return c.Write(t, addr, data)
	}
	f := &proto.Frame{Dst: t.Sender, DeviceType: t.DeviceType, Port: t.Port, Card: t.Card,
		Op: proto.OpWrite, Reserved: reserved, Addr: addr, Data: data}
	_, err := c.exchange(f, proto.MinLen)
	var ae AckError
	if t.IsBroadcast() && errors.As(err, &ae) {
		return nil
	}
	return err
}

// ApplyLayout sends ws in order. Nothing is saved.
func (c *Client) ApplyLayout(ws []LayoutWrite, sleep func(time.Duration), progress func(i int, w LayoutWrite)) error {
	if sleep == nil {
		sleep = time.Sleep
	}
	for i, w := range ws {
		if progress != nil {
			progress(i, w)
		}
		if err := c.WriteReserved(w.T, w.Addr, w.Data, w.Reserved); err != nil {
			return fmt.Errorf("%s (0x%08X): %w", w.What, w.Addr, err)
		}
		if w.After > 0 {
			sleep(w.After)
		}
	}
	return nil
}

// SaveControllerFrame is NovaLCT's SetSaveSendCardsParameters: it saves the
// controller's parameters (including the layout) to its flash. NovaLCT
// broadcasts it with Reserved2 = SAVE_PARAMS_ID; on the VX4S-N the ack came
// after 2.1 s.
func SaveControllerFrame() *proto.Frame {
	return &proto.Frame{Dst: proto.BroadcastSender, DeviceType: proto.DevSender,
		Op: proto.OpWrite, Reserved: savePackID, Addr: regSaveSender, Data: []byte{0}}
}

const savePackID byte = 6 // SpecialPackID.SAVE_PARAMS_ID

// SaveController sends SaveControllerFrame. Allow a few seconds for the reply.
func (c *Client) SaveController() error {
	_, err := c.exchange(SaveControllerFrame(), proto.MinLen)
	var ae AckError
	if errors.As(err, &ae) {
		return nil // broadcast: the ack carries no meaning, as for other broadcasts
	}
	return err
}

func (c *Client) readU16(t Target, addr uint32) (int, error) {
	b, err := c.Read(t, addr, 2)
	if err != nil {
		return 0, err
	}
	return int(binary.LittleEndian.Uint16(b)), nil
}

// ReadScreenOffset reads where the screen starts on the video input.
func (c *Client) ReadScreenOffset(sender byte) (x, y int, err error) {
	if x, err = c.readU16(Sender(sender), regDviOffsetX); err != nil {
		return 0, 0, fmt.Errorf("screen offset: %w", err)
	}
	if y, err = c.readU16(Sender(sender), regDviOffsetY); err != nil {
		return 0, 0, fmt.Errorf("screen offset: %w", err)
	}
	return x, y, nil
}

// ReadPortRegion reads output port's (1-based) region and the positions of
// its first n cards.
func (c *Client) ReadPortRegion(sender byte, port, n int) (PortRegion, error) {
	pr := PortRegion{Port: port}
	if port < 1 || port > LayoutPorts {
		return pr, fmt.Errorf("port %d: the layout is only known for ports 1-%d", port, LayoutPorts)
	}
	s := Sender(sender)
	base := portReg(port)
	var err error
	for _, v := range []struct {
		dst  *int
		addr uint32
	}{{&pr.W, base + 1}, {&pr.H, base + 3}, {&pr.X, base + 5}, {&pr.Y, base + 7}} {
		if *v.dst, err = c.readU16(s, v.addr); err != nil {
			return pr, fmt.Errorf("port %d region: %w", port, err)
		}
	}
	if pr.Cards, err = c.PortLayout(sender, byte(port-1), n); err != nil {
		return pr, fmt.Errorf("port %d card positions: %w", port, err)
	}
	return pr, nil
}

// ConfiguredCards reads how many cards the controller's layout has on output
// port (1-based). The value can be left over from an earlier wall: NovaLCT
// only writes the ports it uses.
func (c *Client) ConfiguredCards(sender byte, port int) (int, error) {
	if port < 1 || port > LayoutPorts {
		return 0, fmt.Errorf("port %d: the layout is only known for ports 1-%d", port, LayoutPorts)
	}
	return c.readU16(Sender(sender), portCountReg(port))
}

// ReadScreenLayout reads the current layout of the ports in counts (1-based
// port → number of cards found), with cabinets of cabW x cabH.
func (c *Client) ReadScreenLayout(sender byte, counts map[int]int, cabW, cabH int) (*ScreenLayout, error) {
	l := &ScreenLayout{CabW: cabW, CabH: cabH}
	var err error
	if l.OffsetX, l.OffsetY, err = c.ReadScreenOffset(sender); err != nil {
		return nil, err
	}
	type key struct{ x, y int }
	cells := map[key]Slot{}
	maxX, maxY := 0, 0
	ports := make([]int, 0, len(counts))
	for p := range counts {
		ports = append(ports, p)
	}
	sort.Ints(ports)
	for _, p := range ports {
		if p > LayoutPorts {
			continue
		}
		pr, err := c.ReadPortRegion(sender, p, counts[p])
		if err != nil {
			return nil, err
		}
		for i, cp := range pr.Cards {
			x, y := pr.X+cp.X, pr.Y+cp.Y
			if x%cabW != 0 || y%cabH != 0 {
				return l, fmt.Errorf("port %d card %d at (%d, %d) is not on a %d x %d grid", p, i+1, x, y, cabW, cabH)
			}
			k := key{x / cabW, y / cabH}
			if old, dup := cells[k]; dup {
				return l, fmt.Errorf("cards %v and %d.%d are at the same place", old, p, i+1)
			}
			cells[k] = Slot{p, i + 1}
			maxX, maxY = max(maxX, k.x), max(maxY, k.y)
		}
		l.Ports = append(l.Ports, pr)
	}
	l.Grid = make([][]Slot, maxY+1)
	for y := range l.Grid {
		l.Grid[y] = make([]Slot, maxX+1)
		for x := range l.Grid[y] {
			sl, ok := cells[key{x, y}]
			if !ok {
				return l, fmt.Errorf("no cabinet at column %d row %d (layouts with gaps are not supported)", x+1, y+1)
			}
			l.Grid[y][x] = sl
		}
	}
	return l, nil
}
