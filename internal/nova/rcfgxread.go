package nova

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

// Building an .rcfgx from a receiving card.
//
// The block list, its order, the control writes and the delays are those of
// a NovaLCT-made file for the one card type they are known for. Other cards
// and driver chips use other blocks, so they are refused.
const (
	retrieveCardModel uint16 = 0x4509
	retrieveChip             = 51 // MBI5252
)

// The two tables whose last page primes the card's read buffer, see
// StaleBlock.
const (
	primeAddrA uint32 = 0x03005700
	primeAddrB uint32 = 0x0401FF00
)

type retrieveStep struct {
	addr  uint32
	n     int    // bytes to read; 0 for a control write
	ctl   byte   // control value when n is 0
	delay uint16 // ms after the write
}

func retrieveSteps(totalPoints int) []retrieveStep {
	return []retrieveStep{
		{addr: 0x010000FA, ctl: 0x5A, delay: 100},
		{addr: 0x02000400, n: 512},
		{addr: regCardParams, n: cardParamsLen},
		{addr: regModuleRunLine, n: totalPoints * 2},
		{addr: 0x03000780, n: 68},
		{addr: 0x03000800, n: 6144},
		{addr: 0x03002000, n: 4096},
		{addr: 0x03004000, n: 4096},
		{addr: 0x03005000, n: 2048},
		{addr: regScanTable, n: 131072},
		{addr: 0x05000000, n: 2048},
		{addr: 0x06000200, n: 512},
		{addr: 0x06000000, n: 512},
		{addr: 0x0E000300, n: 256},
		{addr: 0x0E000200, n: 256},
		{addr: 0x0E000100, n: 256},
		{addr: 0x0E000000, n: 256},
		{addr: 0x0F000300, n: 256},
		{addr: 0x0F000200, n: 256},
		{addr: 0x0F000100, n: 256},
		{addr: 0x0F000000, n: 256},
		{addr: 0x10000000, n: 256},
		{addr: 0x13000000, n: 1024},
		{addr: 0x11000000, n: 1024},
		{addr: 0x1A000000, n: 256},
		{addr: 0x1B000400, n: 1024},
		{addr: 0x1B000000, n: 1024},
		{addr: 0x1C000000, n: 1024},
		{addr: 0x28000000, n: 256},
		{addr: 0x26000000, n: 256},
		{addr: 0x010000C1, ctl: 0x03},
		{addr: 0x50000000, n: 256},
		{addr: 0x45000250, ctl: 0x50},
		{addr: 0x010000C1, ctl: 0x00, delay: 3000},
		{addr: 0x01000012, ctl: 0x00, delay: 2000},
	}
}

// RetrieveRcfgx reads the configuration card t is running and returns it as
// an .rcfgx. It only reads. Blocks the card can't return are left out and
// listed in omitted.
func (c *Client) RetrieveRcfgx(t Target) (r *Rcfgx, omitted []uint32, err error) {
	if t.IsBroadcast() {
		return nil, nil, errors.New("read a single card, not a broadcast")
	}
	model, err := c.CardModelID(t)
	if err != nil {
		return nil, nil, fmt.Errorf("card model: %w", err)
	}
	params, err := c.Read(t, regCardParams, cardParamsLen)
	if err != nil {
		return nil, nil, fmt.Errorf("parameter table: %w", err)
	}
	p, err := ParseCardParams(params)
	if err != nil {
		return nil, nil, err
	}
	if model != retrieveCardModel || p.Chip != retrieveChip {
		return nil, nil, fmt.Errorf("card model 0x%04X with chip %s: the .rcfgx layout is only known for model 0x%04X with chip code %d",
			model, p.ChipName(), retrieveCardModel, retrieveChip)
	}
	if n := p.TotalPoints * 2; n <= 0 || n > moduleRunLineMaxLen {
		return nil, nil, fmt.Errorf("implausible run-line table size (%d points)", p.TotalPoints)
	}
	// Blackout, test pattern and freeze live in the parameter table, so they
	// would be stored in the file. Test mode 1 also means normal video.
	if kill, test, lock := params[0x100], params[0x101], params[0x102]; kill != 0 || test > 1 || lock != 0 {
		return nil, nil, errors.New("the card is showing a test pattern, blackout or freeze, which would end up in the file; run \"novactl screen normal\" first")
	}

	return c.retrieve(t, p, nil, false)
}

// regScanTable is NovaLCT's ScanBoardRunLineTableAddr: 128 of a card's 160 KB.
const regScanTable uint32 = 0x04000000

// retrieve remembers in stale, unless it is nil, which blocks are stale: it is
// the same for all cards of a type, and takes four reads per block to find out.
// quick leaves out the scan table, which is most of the data.
func (c *Client) retrieve(t Target, p CardParams, stale map[uint32]bool, quick bool) (r *Rcfgx, omitted []uint32, err error) {
	var refused AckError
	r = &Rcfgx{}
	for _, s := range retrieveSteps(p.TotalPoints) {
		if quick && s.addr == regScanTable {
			omitted = append(omitted, s.addr)
			continue
		}
		b := RcfgxBlock{Addr: s.addr, Data: []byte{s.ctl}, Delay: time.Duration(s.delay) * time.Millisecond}
		if s.n > 0 {
			if s.addr>>24 > 0x06 {
				skip, known := stale[s.addr]
				if !known {
					skip, err = c.StaleBlock(t, s.addr)
					if errors.As(err, &refused) {
						skip, err = true, nil
					}
					if err != nil {
						return nil, nil, fmt.Errorf("0x%08X: %w", s.addr, err)
					}
					if stale != nil {
						stale[s.addr] = skip
					}
				}
				if skip {
					omitted = append(omitted, s.addr)
					continue
				}
			}
			b.Data, err = c.Read(t, s.addr, s.n)
			if errors.As(err, &refused) && s.addr != regCardParams {
				omitted = append(omitted, s.addr)
				continue
			}
			if err != nil {
				return nil, nil, fmt.Errorf("0x%08X: %w", s.addr, err)
			}
		}
		r.Blocks = append(r.Blocks, b)
	}
	r.Info = infoFromParams(p)
	return r, omitted, nil
}

// StaleBlock reports whether the card doesn't really return the block at
// addr. For some addresses it answers ack 0 with whatever its buffer holds,
// which is the last page read from the big 0x03/0x04 tables. So read the
// block after two different such pages: real data doesn't follow them.
func (c *Client) StaleBlock(t Target, addr uint32) (bool, error) {
	var prime, got [2][]byte
	for i, pa := range []uint32{primeAddrA, primeAddrB} {
		var err error
		if prime[i], err = c.Read(t, pa, 256); err != nil {
			return false, err
		}
		if got[i], err = c.Read(t, addr, 256); err != nil {
			return false, err
		}
	}
	echo := bytes.Equal(got[0], prime[0]) && bytes.Equal(got[1], prime[1])
	return echo || !bytes.Equal(got[0], got[1]), nil
}

func infoFromParams(p CardParams) RcfgxInfo {
	in := RcfgxInfo{Width: p.Width, Height: p.Height, ModuleCols: int(p.ModulesX), ModuleRows: int(p.ModulesY),
		GammaValue: int(p.Gamma*10 + 0.5), GrayDepth: int(p.GrayDepth)}
	in.Module.ModulePixelCols, in.Module.ModulePixelRows = p.ModuleWidth, p.ModuleHeight
	in.Module.ScanType = p.ScanName()
	in.Module.Chip = p.Chip
	return in
}

// EncodeBin is the inverse of ParseRcfgxBin.
func (r *Rcfgx) EncodeBin() []byte {
	out := make([]byte, rcfgxHeaderLen)
	copy(out, "RCCB")
	for _, b := range r.Blocks {
		h := make([]byte, rcfgxBlockHeaderLen)
		binary.LittleEndian.PutUint32(h[0:], uint32(rcfgxBlockHeaderLen+len(b.Data)))
		binary.LittleEndian.PutUint16(h[4:], rcfgxDevCard)
		binary.LittleEndian.PutUint32(h[6:], b.Addr)
		binary.LittleEndian.PutUint32(h[10:], uint32(len(b.Data)))
		binary.LittleEndian.PutUint16(h[14:], uint16(b.Delay/time.Millisecond))
		out = append(append(out, h...), b.Data...)
	}
	binary.LittleEndian.PutUint32(out[4:], uint32(len(out)))
	var sum uint16 = rcfgxCRCSeed
	for _, x := range out[rcfgxHeaderLen:] {
		sum += uint16(x)
	}
	binary.LittleEndian.PutUint16(out[8:], sum)
	return out
}

// Encode returns r as an .rcfgx file holding only <name>.bin. NovaLCT also
// wants its XML, which can't be rebuilt from a card, and rejects a file
// without it; that is better than it loading wrong defaults.
func (r *Rcfgx) Encode(name string) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(name + ".bin")
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(r.EncodeBin()); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
