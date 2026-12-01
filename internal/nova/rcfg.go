package nova

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Receiving card configuration ("Receiving Card" tab in NovaLCT's Screen
// Configuration). NovaLCT reads it in ScannerPropertyReader: first the
// 512-byte parameter table, then the module run-line table (sized from the
// parameter table) and the three 512-byte gamma tables, then chip-specific
// extras. novactl reads the common blocks and keeps the raw bytes, so a saved
// file can be written back unchanged later.
const (
	regCardParams       uint32 = 0x02000000 // PARAMS_ADDR, MaxValueInfo.MAX_PARAMETER_TABLE_LEN
	regModuleRunLine    uint32 = 0x03000000 // ModuleRunLineTableAddr, TotalPointInTable*2 bytes
	regRedGammaTbl      uint32 = 0x05000000 // RedGammaTableAddr
	regGreenGammaTbl    uint32 = 0x05000200 // GreenGammaTableAddr
	regBlueGammaTbl     uint32 = 0x05000400 // BlueGammaTableAddr
	cardParamsLen              = 512
	gammaTableLen              = 512  // RedGammaTableOccupancy
	moduleRunLineMaxLen        = 1664 // ModuleRunLineTableOccupancy
	CardConfigFormat           = "novactl-rcfg/1"
)

// ConfigBlock is one register range read from a receiving card.
type ConfigBlock struct {
	Name string
	Addr uint32
	Data []byte
}

// CardConfig is a receiving card's configuration as raw register blocks.
type CardConfig struct {
	Source string // where it was read from, e.g. "sender 0 port 1 card 0"
	Blocks []ConfigBlock
}

// Block returns the block at addr, or nil.
func (cc *CardConfig) Block(addr uint32) []byte {
	for _, b := range cc.Blocks {
		if b.Addr == addr {
			return b.Data
		}
	}
	return nil
}

// Params decodes the parameter table.
func (cc *CardConfig) Params() (CardParams, error) {
	return ParseCardParams(cc.Block(regCardParams))
}

// ReadCardConfig reads the configuration of one receiving card. The
// parameter table is required; like NovaLCT, a card that NACKs one of the
// optional tables is not an error, the table is just left out.
func (c *Client) ReadCardConfig(t Target) (*CardConfig, error) {
	if t.IsBroadcast() {
		return nil, errors.New("read a single card, not a broadcast")
	}
	params, err := c.Read(t, regCardParams, cardParamsLen)
	if err != nil {
		return nil, fmt.Errorf("parameter table: %w", err)
	}
	p, err := ParseCardParams(params)
	if err != nil {
		return nil, err
	}
	cc := &CardConfig{
		Source: fmt.Sprintf("sender %d port %d card %d", t.Sender, int(t.Port)+1, t.Card),
		Blocks: []ConfigBlock{{"params", regCardParams, params}},
	}
	optional := func(name string, addr uint32, n int) error {
		b, err := c.Read(t, addr, n)
		var ae AckError
		if errors.As(err, &ae) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		cc.Blocks = append(cc.Blocks, ConfigBlock{name, addr, b})
		return nil
	}
	if n := p.TotalPoints * 2; n > 0 && n <= moduleRunLineMaxLen {
		if err := optional("runline", regModuleRunLine, n); err != nil {
			return nil, err
		}
	}
	for _, g := range []struct {
		name string
		addr uint32
	}{{"gamma-red", regRedGammaTbl}, {"gamma-green", regGreenGammaTbl}, {"gamma-blue", regBlueGammaTbl}} {
		if err := optional(g.name, g.addr, gammaTableLen); err != nil {
			return nil, err
		}
	}
	return cc, nil
}

// CardParams holds the commonly used fields of the 512-byte parameter table,
// decoded as in ScanBoardProperty.FromArray. Multi-byte values are
// little-endian.
type CardParams struct {
	Gamma                     float64 // byte 0, tenths
	Brightness                byte    // 1
	Red, Green, Blue, VRed    byte    // 2..5
	DriveType                 byte    // 7: 0 concurrent, 5 serial
	DataDirection             byte    // 9: 0 horizontal, 1 vertical
	ModuleWidth, ModuleHeight int     // 10, 11: module size in pixels
	Chip                      int     // 12, or 255 + LE16 at 503 when 12 = 0xFF
	ChipSubtype               byte    // low nibble of 103 (DriverTypePro)
	Scan                      byte    // 13: 1 = static, N = 1/N scan
	OEPolarity                byte    // 14
	Decoder                   byte    // 15
	DecoderSubtype            byte    // high nibble of 103 (DecodeTypePro)
	DataGroups                byte    // 16
	ModulesX, ModulesY        byte    // 21, 22: modules per cabinet
	Width, Height             int     // 23, 25: cabinet size in pixels
	PhysicalDataGroups        byte    // 27
	TotalPoints               int     // 29: points in the module run-line table
	GrayDepth                 byte    // 37, or 473 & 0x7F when 10..16
	RefreshMultiple           int     // 39, 40 per FromArray; NOT the UI RefNumPerVs on MBI5252 (card 77, .rcfgx XML 64), so not shown
	DclkHighRatio, LineBias   byte    // 8 & 0x7F, 41
}

// ParseCardParams decodes a parameter table.
func ParseCardParams(b []byte) (CardParams, error) {
	if len(b) != cardParamsLen {
		return CardParams{}, fmt.Errorf("parameter table is %d bytes, want %d", len(b), cardParamsLen)
	}
	u16 := func(i int) int { return int(b[i]) | int(b[i+1])<<8 }
	p := CardParams{
		Gamma:      float64(b[0]) / 10,
		Brightness: b[1], Red: b[2], Green: b[3], Blue: b[4], VRed: b[5],
		DriveType: b[7], DclkHighRatio: b[8] & 0x7F, DataDirection: b[9],
		ModuleWidth: int(b[10]), ModuleHeight: int(b[11]),
		Chip: int(b[12]), ChipSubtype: b[103] & 0x0F,
		Scan: b[13], OEPolarity: b[14],
		Decoder: b[15], DecoderSubtype: b[103] >> 4,
		DataGroups: b[16], ModulesX: b[21], ModulesY: b[22],
		Width: u16(23), Height: u16(25), PhysicalDataGroups: b[27],
		TotalPoints: u16(29), GrayDepth: b[37],
		RefreshMultiple: int(b[40]>>1)<<8 | int(b[39]),
		LineBias:        b[41],
	}
	if b[12] == 0xFF {
		p.Chip = u16(503) + 255
	}
	if g := b[473] & 0x7F; g >= 10 && g <= 16 {
		p.GrayDepth = g
	}
	return p, nil
}

// ChipName is NovaLCT's name for the driver chip code.
func (p CardParams) ChipName() string { return enumName(chipNames, p.Chip) }

// DecoderName is NovaLCT's name for the decoder code.
func (p CardParams) DecoderName() string { return enumName(decodeNames, int(p.Decoder)) }

// ScanName formats the scan type like NovaLCT ("1/16 scan", "static").
func (p CardParams) ScanName() string {
	switch p.Scan {
	case 1:
		return "static"
	case 0, 255:
		return fmt.Sprintf("unknown (%d)", p.Scan)
	}
	return fmt.Sprintf("1/%d scan", p.Scan)
}

func enumName(m map[int]string, v int) string {
	if n, ok := m[v]; ok {
		return n
	}
	return fmt.Sprintf("unknown (%d)", v)
}

// Summary is a short human-readable description of the configuration.
func (p CardParams) Summary() string {
	var sb strings.Builder
	f := func(k, format string, a ...any) {
		fmt.Fprintf(&sb, "  %-18s "+format+"\n", append([]any{k + ":"}, a...)...)
	}
	f("cabinet", "%d x %d px (%d x %d modules)", p.Width, p.Height, p.ModulesX, p.ModulesY)
	f("module", "%d x %d px", p.ModuleWidth, p.ModuleHeight)
	chip := p.ChipName()
	if p.ChipSubtype != 0 {
		chip += fmt.Sprintf(" (subtype %d)", p.ChipSubtype)
	}
	f("driver chip", "%s", chip)
	dec := p.DecoderName()
	if p.DecoderSubtype != 0 {
		dec += fmt.Sprintf(" (subtype %d)", p.DecoderSubtype)
	}
	f("decoder", "%s", dec)
	f("scan", "%s", p.ScanName())
	f("data groups", "%d (physical %d)", p.DataGroups, p.PhysicalDataGroups)
	dir := map[byte]string{0: "horizontal", 1: "vertical"}[p.DataDirection]
	if dir == "" {
		dir = fmt.Sprintf("unknown (%d)", p.DataDirection)
	}
	f("data direction", "%s", dir)
	f("gray depth", "%d bit", p.GrayDepth)
	f("gamma", "%.1f", p.Gamma)
	f("brightness", "%d (R %d G %d B %d)", p.Brightness, p.Red, p.Green, p.Blue)
	return sb.String()
}

// File format: JSON with hex-encoded blocks. Not NovaLCT's .rcfgx.

type cardConfigJSON struct {
	Format string      `json:"format"`
	Source string      `json:"source,omitempty"`
	Blocks []blockJSON `json:"blocks"`
}

type blockJSON struct {
	Name string `json:"name"`
	Addr string `json:"addr"`
	Data string `json:"data"`
}

func (cc *CardConfig) MarshalJSON() ([]byte, error) {
	out := cardConfigJSON{Format: CardConfigFormat, Source: cc.Source}
	for _, b := range cc.Blocks {
		out.Blocks = append(out.Blocks, blockJSON{b.Name, fmt.Sprintf("0x%08X", b.Addr), hex.EncodeToString(b.Data)})
	}
	return json.MarshalIndent(out, "", "  ")
}

func (cc *CardConfig) UnmarshalJSON(data []byte) error {
	var in cardConfigJSON
	if err := json.Unmarshal(data, &in); err != nil {
		return err
	}
	if in.Format != CardConfigFormat {
		return fmt.Errorf("not a novactl card config (format %q, want %q)", in.Format, CardConfigFormat)
	}
	cc.Source, cc.Blocks = in.Source, nil
	for _, b := range in.Blocks {
		addr, err := strconv.ParseUint(strings.TrimPrefix(b.Addr, "0x"), 16, 32)
		if err != nil {
			return fmt.Errorf("block %q: bad addr %q", b.Name, b.Addr)
		}
		d, err := hex.DecodeString(b.Data)
		if err != nil {
			return fmt.Errorf("block %q: %w", b.Name, err)
		}
		cc.Blocks = append(cc.Blocks, ConfigBlock{b.Name, uint32(addr), d})
	}
	if cc.Block(regCardParams) == nil {
		return errors.New("card config has no parameter table")
	}
	return nil
}
