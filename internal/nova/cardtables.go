package nova

import (
	"bytes"
	"errors"
	"fmt"
	"hash/fnv"
)

// CardTables is everything that can be read of a card's configuration.
type CardTables struct {
	*Rcfgx
	Model uint16
	// Whole means that all the tables of this type of card are known. For
	// other cards only the common ones are read.
	Whole bool
	Quick bool // without the large scan table
}

// StaleTables remembers, per card model, which tables don't really come back.
type StaleTables map[uint16]map[uint32]bool

// ReadCardTables reads card t's configuration, whatever the screen shows. With
// known, reading more cards of the same model is faster. quick leaves out the
// large scan table, which takes most of the time.
func (c *Client) ReadCardTables(t Target, known StaleTables, quick bool) (*CardTables, error) {
	model, err := c.CardModelID(t)
	if err != nil {
		return nil, fmt.Errorf("card model: %w", err)
	}
	p, err := c.ReadCardParams(t)
	if err != nil {
		return nil, err
	}
	if n := p.TotalPoints * 2; model == retrieveCardModel && p.Chip == retrieveChip && n > 0 && n <= moduleRunLineMaxLen {
		var stale map[uint32]bool
		if known != nil {
			if stale = known[model]; stale == nil {
				stale = map[uint32]bool{}
				known[model] = stale
			}
		}
		r, _, err := c.retrieve(t, p, stale, quick)
		if err != nil {
			return nil, err
		}
		return &CardTables{r, model, true, quick}, nil
	}
	cc, err := c.ReadCardConfig(t)
	if err != nil {
		return nil, err
	}
	r := &Rcfgx{Info: infoFromParams(p)}
	for _, b := range cc.Blocks {
		r.Blocks = append(r.Blocks, RcfgxBlock{Addr: b.Addr, Data: b.Data})
	}
	return &CardTables{r, model, false, false}, nil
}

// isParams reports whether b is one of the two copies of the parameter table.
func (b RcfgxBlock) isParams() bool {
	return (b.Addr == regCardParams || b.Addr == regCardParams+0x400) && len(b.Data) == cardParamsLen
}

// WithoutState returns b's data with what isn't configuration zeroed:
// brightness, colour, and the blackout, test pattern and freeze switches.
func (b RcfgxBlock) WithoutState() []byte {
	if !b.isParams() {
		return b.Data
	}
	d := bytes.Clone(b.Data)
	clear(d[1:5])
	clear(d[regKillMode-regCardParams : regLockMode-regCardParams+1])
	return d
}

// Sums returns a hash of each table of r, leaving out what WithoutState does.
func (r *Rcfgx) Sums() map[uint32]uint64 {
	out := map[uint32]uint64{}
	for _, b := range r.Blocks {
		if !b.IsControl() {
			h := fnv.New64a()
			h.Write(b.WithoutState())
			out[b.Addr] = h.Sum64()
		}
	}
	return out
}

// WithLevels returns a copy of r that sets this brightness and colour.
func (r *Rcfgx) WithLevels(bri byte, rgb RGB) *Rcfgx {
	out := &Rcfgx{Info: r.Info}
	for _, b := range r.Blocks {
		if b.isParams() {
			b.Data = bytes.Clone(b.Data)
			copy(b.Data[1:], []byte{bri, rgb.R, rgb.G, rgb.B})
		}
		out.Blocks = append(out.Blocks, b)
	}
	return out
}

// Params decodes the file's parameter table.
func (r *Rcfgx) Params() (CardParams, error) {
	for _, b := range r.Blocks {
		if b.Addr == regCardParams {
			return ParseCardParams(b.Data)
		}
	}
	return CardParams{}, errors.New("no parameter table")
}
