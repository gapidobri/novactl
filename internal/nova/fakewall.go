package nova

import (
	"math"
	"time"

	"novactl/internal/proto"
)

// FakeWall is a simulated VX4S-N driving 8 x 4 cabinets on 2 ports, with
// changing temperatures, one warm card, one with another configuration and one
// that doesn't reply. The
// desktop app's NOVACTL_FAKE mode uses it.
type FakeWall struct {
	*FakeController
	start time.Time
	// Dead lists cards that don't reply, as port and card (0-based).
	Dead map[[2]int]bool
}

func NewFakeWall() *FakeWall {
	fc := NewFakeVX4SN()
	s := &fc.Senders[0]
	proto0 := s.Ports[0][0].Regs
	const perPort, cols, cab = 16, 8, 128
	s.Ports = make([][]FakeCard, 2)
	for p := range s.Ports {
		for n := range perPort {
			regs := make(map[uint32][]byte, len(proto0))
			for a, v := range proto0 {
				regs[a] = append([]byte(nil), v...)
			}
			regs[regBrightness] = []byte{163}
			regs[regKillMode] = []byte{0}
			regs[regLockMode] = []byte{0}
			regs[regCardModelID] = le16(int(retrieveCardModel))
			for i, st := range retrieveSteps(fakeTotalPoints) {
				if st.n == 0 {
					continue
				}
				d := make([]byte, st.n)
				for k := range d {
					d[k] = byte(k*7 + k>>8*13 + i)
				}
				if st.addr>>24 == 2 {
					copy(d, proto0[regCardParams])
					d[12] = retrieveChip
					copy(d[1:], []byte{163, 255, 255, 255})
					clear(d[0x100:0x103])
				}
				if p == 0 && n == 5 && st.addr == regRedGammaTbl {
					d[40]++
				}
				for a, v := range regs { // single registers inside the table
					if a >= st.addr && int(a-st.addr) < len(d) {
						copy(v, d[a-st.addr:])
					}
				}
				regs[st.addr] = d
			}
			s.Ports[p] = append(s.Ports[p], FakeCard{Regs: regs})
		}
	}
	coords := make([]byte, LayoutPorts*portCoordsSize)
	for i := range 2 * portCoordsSize / 4 {
		row, col := i%perPort/cols, i%cols
		if row == 1 { // cabling runs back along the second row
			col = cols - 1 - col
		}
		copy(coords[4*i:], le16(col*cab))
		copy(coords[4*i+2:], le16(row*cab))
	}
	s.Regs[regPortCoords] = coords
	var regions []byte
	for p := range 2 {
		regions = append(regions, 0)
		for _, v := range []int{cols * cab, 2 * cab, 0, p * 2 * cab} {
			regions = append(regions, le16(v)...)
		}
	}
	s.Regs[regPortEnable] = append(regions, make([]byte, 2*portRegStride)...) // ports 3 and 4 unused
	s.Regs[regDviWidth], s.Regs[regRealDviWidth], s.Regs[regDviHeight] = le16(cols*cab), le16(cols*cab), le16(4*cab)
	s.Regs[regVideoEnclose] = append(le16(cols*cab), le16(4*cab)...)
	counts := make([]byte, 4*portCountStride)
	copy(counts, le16(perPort))
	copy(counts[portCountStride:], le16(perPort))
	s.Regs[regPortCardCount] = counts
	delete(s.Regs, regCardCountRead) // the VX4S-N doesn't support it
	return &FakeWall{FakeController: fc, start: time.Now(), Dead: map[[2]int]bool{{1, 6}: true}}
}

// AsVX1000 makes the controller a VX1000, which has 10 ports.
func (w *FakeWall) AsVX1000() *FakeWall {
	regs := w.Senders[0].Regs
	regs[regModelID] = []byte{0x0C, 0x62}
	for port := 5; port <= 10; port++ {
		regs[portReg(port)] = make([]byte, portRegStride)
		regs[portCountReg(port)] = make([]byte, 2)
	}
	return w
}

func (w *FakeWall) Exchange(req []byte, n int) ([]byte, error) {
	f, _, err := proto.DecodeRequest(req)
	if err != nil {
		return nil, err
	}
	if f.DeviceType == proto.DevCard && f.Port != proto.BroadcastPort && f.Card != proto.BroadcastCard {
		if w.Dead[[2]int{int(f.Port), int(f.Card)}] {
			return nil, errNoDevice
		}
		if f.Addr == regCardStatus && int(f.Port) < 2 && int(f.Card) < 16 {
			i := int(f.Port)*16 + int(f.Card)
			t := time.Since(w.start).Seconds()
			temp := 37 + float64(i*7%11)*0.5 + 0.8*math.Sin(t/40+float64(i))
			if i == 10 {
				temp = 46.5 + math.Sin(t/60)
			}
			volt := 50 - i%3
			w.Senders[0].Ports[f.Port][f.Card].Regs[regCardStatus] = []byte{0x80, byte(temp * 2), 0, 0x80 | byte(volt)}
		}
	}
	w.Log = nil // runs for hours
	return w.FakeController.Exchange(req, n)
}
