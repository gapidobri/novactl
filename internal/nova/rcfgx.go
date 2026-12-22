package nova

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// NovaLCT .rcfgx receiving-card configuration files (RcfgxFileHelper).
//
// A .rcfgx is a zip with <name>.xml (the serialized ScanBoardProperty, for
// display) and <name>.bin: the exact card writes that apply the
// configuration, in order. The bin has a 64-byte header ("RCCB", LE32 file
// size at 4, LE16 checksum at 8 = byte sum of everything after the header +
// 0x5555, CustomTransform.CaculateCRC) followed by blocks:
//
//	 0  4  total block length (32 + data length)
//	 4  2  device type (1 = receiving card)
//	 6  4  register address
//	10  4  data length
//	14  2  delay in ms after this write
//	16 16  zero
//	32  n  data
const (
	rcfgxHeaderLen      = 64
	rcfgxBlockHeaderLen = 32
	rcfgxCRCSeed        = 0x5555
	rcfgxDevCard        = 1
)

// RcfgxBlock is one write in an .rcfgx file.
type RcfgxBlock struct {
	Addr  uint32
	Data  []byte
	Delay time.Duration // wait after the write
}

// Name describes well-known addresses (AddressMapping names).
func (b RcfgxBlock) Name() string {
	switch b.Addr {
	case 0x010000FA:
		return "RcfgxKillMode (black screen while configuring)"
	case 0x010000C1:
		return "RecaculateFreParameter"
	case 0x01000012:
		return "RecaculateParameter"
	case 0x45000250:
		return "Scanner_CloseThermalCompensationSwitch"
	}
	switch {
	case b.Addr>>24 == 0x02:
		return "parameter table"
	case b.Addr == regModuleRunLine:
		return "module run-line table"
	case b.Addr>>24 == 0x03:
		return "module tables"
	case b.Addr>>24 == 0x04:
		return "scanner alignment / run-line table"
	case b.Addr>>24 == 0x05:
		return "gamma tables"
	case b.Addr>>24 == 0x06:
		return "OE table"
	case b.Addr>>24 >= 0x0E && b.Addr>>24 <= 0x10, b.Addr>>24 == 0x1A:
		return "chip RAM"
	case b.Addr>>24 == 0x1B:
		return "chip registers"
	case b.Addr>>24 == 0x1C:
		return "group swap"
	}
	return ""
}

// IsControl reports whether the block is a one-byte command rather than a
// table, so reading it back says nothing about the configuration.
func (b RcfgxBlock) IsControl() bool { return b.Addr>>24 == 0x01 || len(b.Data) <= 1 }

// RcfgxInfo is the part of the XML shown to the user.
type RcfgxInfo struct {
	Name        string `xml:"-"`
	Width       int    `xml:"Width"`
	Height      int    `xml:"Height"`
	ModuleCols  int    `xml:"ModuleCols"`
	ModuleRows  int    `xml:"ModuleRows"`
	GammaValue  int    `xml:"GammaValue"`
	RefNumPerVs int    `xml:"RefNumPerVs"`
	GrayDepth   int    `xml:"GrayDepth"`
	Module      struct {
		Name            string `xml:"Name"`
		ModulePixelCols int    `xml:"ModulePixelCols"`
		ModulePixelRows int    `xml:"ModulePixelRows"`
		ScanType        string `xml:"ScanType"`
		Chip            int    `xml:"DriverChipType>ChipCode"`
	} `xml:"StandardLedModuleProp"`
}

// Rcfgx is a parsed .rcfgx file.
type Rcfgx struct {
	Info   RcfgxInfo
	Blocks []RcfgxBlock
}

// TotalBytes is the amount of data the file writes.
func (r *Rcfgx) TotalBytes() int {
	n := 0
	for _, b := range r.Blocks {
		n += len(b.Data)
	}
	return n
}

// ParseRcfgx parses an .rcfgx (zip) file.
func ParseRcfgx(data []byte) (*Rcfgx, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("not an .rcfgx (zip): %w", err)
	}
	var bin, xmlData []byte
	var binName string
	for _, f := range zr.File {
		lower := strings.ToLower(f.Name)
		if !strings.HasSuffix(lower, ".bin") && !strings.HasSuffix(lower, ".xml") {
			continue
		}
		if f.UncompressedSize64 > 64<<20 {
			return nil, fmt.Errorf("%s: too large", f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(io.LimitReader(rc, 64<<20))
		rc.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name, err)
		}
		if strings.HasSuffix(lower, ".bin") && bin == nil {
			bin, binName = b, f.Name
		} else if strings.HasSuffix(lower, ".xml") && xmlData == nil {
			xmlData = b
		}
	}
	if bin == nil {
		return nil, errors.New("no .bin in .rcfgx")
	}
	blocks, err := ParseRcfgxBin(bin)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", binName, err)
	}
	r := &Rcfgx{Blocks: blocks}
	if xmlData != nil {
		_ = xml.Unmarshal(bytes.TrimPrefix(xmlData, []byte("\xEF\xBB\xBF")), &r.Info)
	}
	if xmlData == nil { // written by RetrieveRcfgx
		for _, b := range blocks {
			if b.Addr == regCardParams {
				if p, err := ParseCardParams(b.Data); err == nil {
					r.Info = infoFromParams(p)
				}
			}
		}
	}
	r.Info.Name = strings.TrimSuffix(binName, ".bin")
	return r, nil
}

// ParseRcfgxBin parses and checks the .bin part of an .rcfgx.
func ParseRcfgxBin(b []byte) ([]RcfgxBlock, error) {
	if len(b) < rcfgxHeaderLen {
		return nil, fmt.Errorf("%d bytes, shorter than the header", len(b))
	}
	if size := binary.LittleEndian.Uint32(b[4:]); int(size) != len(b) {
		return nil, fmt.Errorf("header says %d bytes, file has %d", size, len(b))
	}
	var sum uint16 = rcfgxCRCSeed
	for _, x := range b[rcfgxHeaderLen:] {
		sum += uint16(x)
	}
	if want := binary.LittleEndian.Uint16(b[8:]); sum != want {
		return nil, fmt.Errorf("checksum mismatch: computed %04X, header %04X (corrupt file?)", sum, want)
	}
	var out []RcfgxBlock
	for i := rcfgxHeaderLen; i < len(b); {
		if len(b)-i < rcfgxBlockHeaderLen {
			return nil, fmt.Errorf("truncated block header at %d", i)
		}
		h := b[i : i+rcfgxBlockHeaderLen]
		total := int(binary.LittleEndian.Uint32(h[0:]))
		dev := binary.LittleEndian.Uint16(h[4:])
		addr := binary.LittleEndian.Uint32(h[6:])
		n := int(binary.LittleEndian.Uint32(h[10:]))
		delay := binary.LittleEndian.Uint16(h[14:])
		if total != rcfgxBlockHeaderLen+n || n <= 0 || i+total > len(b) {
			return nil, fmt.Errorf("bad block at %d (addr 0x%08X, total %d, data %d)", i, addr, total, n)
		}
		if dev != rcfgxDevCard {
			return nil, fmt.Errorf("block at %d targets device type %d, not a receiving card", i, dev)
		}
		out = append(out, RcfgxBlock{Addr: addr, Data: b[i+rcfgxBlockHeaderLen : i+total],
			Delay: time.Duration(delay) * time.Millisecond})
		i += total
	}
	if len(out) == 0 {
		return nil, errors.New("no blocks")
	}
	return out, nil
}

// ApplyRcfgx writes every block of r to t in file order, split into
// MaxPacket-sized writes, waiting each block's delay afterwards (as
// NovaLCT's SendRequestWritePack does). progress, if set, is called before
// each block. The configuration is volatile: nothing is saved to flash.
func (c *Client) ApplyRcfgx(t Target, r *Rcfgx, sleep func(time.Duration), progress func(i int, b RcfgxBlock)) error {
	if sleep == nil {
		sleep = time.Sleep
	}
	for i, b := range r.Blocks {
		if progress != nil {
			progress(i, b)
		}
		if err := c.Write(t, b.Addr, b.Data); err != nil {
			return fmt.Errorf("block %d (0x%08X, %d bytes): %w", i, b.Addr, len(b.Data), err)
		}
		if b.Delay > 0 {
			sleep(b.Delay)
		}
	}
	return nil
}

// BlockCheck is the result of comparing one block with a card.
type BlockCheck struct {
	Block    RcfgxBlock
	Skipped  bool   // control write, not read back
	Err      error  // read failed (e.g. ack 4: not readable)
	Diffs    int    // bytes that differ
	FirstOff int    // first differing offset, if Diffs > 0
	Got      []byte // what the card returned
	// NoReadback: the card returned the same data for this block as for
	// another unrelated differing block. On the VX4S-N wall, areas such as
	// 0x11000000 / 0x13000000 / 0x26000000 all read back one filler
	// pattern, so they can't be checked by reading.
	NoReadback bool
}

// VerifyRcfgx reads every table in r back from card t and compares it. It
// only reads.
func (c *Client) VerifyRcfgx(t Target, r *Rcfgx) ([]BlockCheck, error) {
	if t.IsBroadcast() {
		return nil, errors.New("verify a single card, not a broadcast")
	}
	var out []BlockCheck
	for _, b := range r.Blocks {
		bc := BlockCheck{Block: b}
		if b.IsControl() {
			bc.Skipped = true
			out = append(out, bc)
			continue
		}
		got, err := c.Read(t, b.Addr, len(b.Data))
		var ae AckError
		if err != nil && !errors.As(err, &ae) {
			return out, fmt.Errorf("0x%08X: %w", b.Addr, err) // transport failure: stop
		}
		bc.Err, bc.Got = err, got
		if err == nil {
			for k := range got {
				if got[k] != b.Data[k] {
					if bc.Diffs == 0 {
						bc.FirstOff = k
					}
					bc.Diffs++
				}
			}
		}
		out = append(out, bc)
	}
	markNoReadback(out)
	return out, nil
}

func markNoReadback(cs []BlockCheck) {
	for i := range cs {
		for j := range cs {
			a, b := &cs[i], &cs[j]
			if i == j || a.Diffs == 0 || b.Diffs == 0 || a.Block.Addr>>24 == b.Block.Addr>>24 {
				continue
			}
			n := min(len(a.Got), len(b.Got), 64)
			if n >= 16 && bytes.Equal(a.Got[:n], b.Got[:n]) {
				a.NoReadback, b.NoReadback = true, true
			}
		}
	}
}

// WithBrightness returns a copy of r whose parameter-table blocks carry
// brightness v (byte 1) instead of the file's value.
func (r *Rcfgx) WithBrightness(v byte) *Rcfgx {
	out := &Rcfgx{Info: r.Info}
	for _, b := range r.Blocks {
		if b.Addr == regCardParams || b.Addr == regCardParams+0x400 {
			d := append([]byte(nil), b.Data...)
			d[1] = v
			b.Data = d
		}
		out.Blocks = append(out.Blocks, b)
	}
	return out
}

// Brightness returns the brightness the file sets, if it has a parameter table.
func (r *Rcfgx) Brightness() (byte, bool) {
	for _, b := range r.Blocks {
		if b.Addr == regCardParams && len(b.Data) > 1 {
			return b.Data[1], true
		}
	}
	return 0, false
}
