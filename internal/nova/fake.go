package nova

import (
	"fmt"

	"novactl/internal/proto"
)

// FakeController simulates a controller chain at the frame level. It is used
// by tests and by `novactl --fake`, and records every request it receives so
// command sequences can be compared against NovaLCT captures.
type FakeController struct {
	Senders []FakeSender
	Log     []*proto.Frame
	// SaveBusyPolls is how many save-state polls answer busy (ack 1) after a
	// save to flash, like a real card writing its SPI flash.
	SaveBusyPolls int
	saveBusy      int
	Saves         int // save-to-flash requests received
}

type FakeSender struct {
	Regs  map[uint32][]byte
	Ports [][]FakeCard // Ports[port][card]
}

type FakeCard struct{ Regs map[uint32][]byte }

// NewFakeVX4SN returns a VX4S-N-like controller with 2 ports of cards.
func NewFakeVX4SN() *FakeController {
	card := func() FakeCard {
		return FakeCard{Regs: map[uint32][]byte{
			regCardModelID:   {0x01, 0x45},
			regCardFPGAVer:   {0x04, 0x06, 0x01, 0x00},
			regCardMCUVer:    {0x01, 0x00, 0x00, 0x00},
			regCardStatus:    {0x80, 0x52, 0x00, 0x80 | 50}, // 41.0°C, humidity n/a, 5.0V
			regBrightness:    {0xFF},
			regRedBright:     {0xFF, 0xFF, 0xFF},
			regSelfTestMode:  {0x00},
			regCardParams:    fakeCardParams(),
			regModuleRunLine: make([]byte, 2*fakeTotalPoints),
			regRedGammaTbl:   make([]byte, gammaTableLen),
			regGreenGammaTbl: make([]byte, gammaTableLen),
			regBlueGammaTbl:  make([]byte, gammaTableLen),
			regRegisterState: append([]byte{0x09, 0x45, 0x04, 0x05, 0x00, 0x01}, make([]byte, registerStateLen-6)...),
		}}
	}
	name := make([]byte, senderNameLen)
	name[0], name[17] = 0xA8, 5
	copy(name[18:], "Stage")
	return &FakeController{SaveBusyPolls: 3, Senders: []FakeSender{{
		Regs: map[uint32][]byte{
			regModelID:       {0x2A, 0x61}, // 24874 VX4S_N
			regSerialNumber:  {0xDE, 0xAD, 0xBE, 0xEF, 0x00, 0x00, 0x00, 0x01},
			regSenderName:    name,
			regSenderMCUVer:  {0x04, 0x06, 0x02, 0x00},
			regSenderFPGAVer: {0x04, 0x07, 0x00, 0x00},
			regVersionWay:    {0x55},
			// one 5 x 1 row of 128 px cabinets: port 1 = 3 cards, then port 2 = 2 cards
			regPortCoords: func() []byte {
				b := make([]byte, 2*portCoordsSize)
				for i := 0; i < portCoordsSize/4; i++ {
					copy(b[4*i:], le16(i%3*128))
					copy(b[portCoordsSize+4*i:], le16(i%2*128))
				}
				return b
			}(),
			regDviOffsetX: {0, 0},
			regDviOffsetY: {0, 0},
			regDviWidth:   le16(640), regDviHeight: le16(128), regRealDviWidth: le16(640),
			regVideoEnclose: append(le16(640), le16(128)...),
			regPortEnable: append(append([]byte{0}, append(append(le16(384), le16(128)...), append(le16(0), le16(0)...)...)...),
				append([]byte{0}, append(append(le16(256), le16(128)...), append(le16(384), le16(0)...)...)...)...),
			regSenderVersionInfo: func() []byte {
				b := make([]byte, senderVersionInfoLen)
				copy(b[4:], []byte{4, 6, 3, 1})
				copy(b[8:], "VX4S-N main")
				return b
			}(),
			regCardCountRead: {2, 1, 3, 0, 1, 2, 0, 0, 0, 0, 0, 0, 0, 0xFF, 0, 0, 0, 0, 0},
		},
		Ports: [][]FakeCard{{card(), card(), card()}, {card(), card()}},
	}}}
}

func (fc *FakeController) Exchange(req []byte, _ int) ([]byte, error) {
	f, _, err := proto.DecodeRequest(req)
	if err != nil {
		return nil, err
	}
	fc.Log = append(fc.Log, f)
	reply := &proto.Frame{Serial: f.Serial, Src: f.Dst, Dst: proto.AddrComputer, DeviceType: f.DeviceType,
		Port: f.Port, Card: f.Card, Op: f.Op, Addr: f.Addr, Length: f.Length}

	regsets, err := fc.targets(f)
	if err != nil {
		return nil, err
	}
	switch f.Op {
	case proto.OpRead:
		if f.DeviceType == proto.DevCard && f.Addr == regRegisterState && fc.saveBusy > 0 {
			fc.saveBusy--
			reply.Ack = 1
			return reply.EncodeReply(), nil
		}
		if f.Length > DefaultMaxPacket { // VX4S-N: ack 4 for 257+ bytes
			reply.Ack = 4
			return reply.EncodeReply(), nil
		}
		v, ok := lookup(regsets[0], f.Addr, int(f.Length))
		if !ok {
			reply.Ack = 1
			return reply.EncodeReply(), nil
		}
		reply.Data = v
	case proto.OpWrite:
		if len(f.Data) > DefaultMaxPacket {
			reply.Ack = 4
			return reply.EncodeReply(), nil
		}
		for _, regs := range regsets {
			store(regs, f.Addr, f.Data)
			// a write to channel registers updates the 3-byte block too
			if f.Addr >= regRedBright && f.Addr <= regBlueBright {
				blk := regs[regRedBright]
				if len(blk) < 3 {
					blk = make([]byte, 3)
				}
				blk[f.Addr-regRedBright] = f.Data[0]
				regs[regRedBright] = blk
			}
		}
		if f.DeviceType == proto.DevCard && f.Addr == regParamStore2Flash {
			fc.Saves++
			fc.saveBusy = fc.SaveBusyPolls
		}
		if f.Addr == regCardCountStart {
			delete(regsets[0], f.Addr)
		}
	}
	return reply.EncodeReply(), nil
}

// lookup returns n bytes at addr, which may fall inside a longer register
// block (multi-part reads continue at base+256, base+512...).
// store writes data to every range that overlaps it, or adds a new one.
func store(regs map[uint32][]byte, addr uint32, data []byte) {
	covered := false
	for base, v := range regs {
		lo, hi := max(addr, base), min(int64(addr)+int64(len(data)), int64(base)+int64(len(v)))
		if int64(lo) >= hi {
			continue
		}
		copy(v[lo-base:], data[lo-addr:hi-int64(addr)])
		covered = covered || lo == addr && hi == int64(addr)+int64(len(data))
	}
	if !covered {
		regs[addr] = append([]byte(nil), data...)
	}
}

func lookup(regs map[uint32][]byte, addr uint32, n int) ([]byte, bool) {
	if v, ok := regs[addr]; ok && len(v) >= n {
		return v[:n], true
	}
	for base, v := range regs {
		if addr > base && int(addr-base)+n <= len(v) {
			return v[addr-base : int(addr-base)+n], true
		}
	}
	return nil, false
}

// errNoDevice makes the client see a timeout, like real hardware.
var errNoDevice = fmt.Errorf("fake: timeout (no device)")

func (fc *FakeController) targets(f *proto.Frame) ([]map[uint32][]byte, error) {
	var senders []*FakeSender
	if f.Dst == proto.BroadcastSender {
		for i := range fc.Senders {
			senders = append(senders, &fc.Senders[i])
		}
	} else if int(f.Dst) < len(fc.Senders) {
		senders = append(senders, &fc.Senders[f.Dst])
	} else {
		return nil, errNoDevice
	}
	var out []map[uint32][]byte
	for _, s := range senders {
		if f.DeviceType == proto.DevSender {
			out = append(out, s.Regs)
			continue
		}
		for p, cards := range s.Ports {
			if f.Port != proto.BroadcastPort && int(f.Port) != p {
				continue
			}
			for c := range cards {
				if f.Card == proto.BroadcastCard || int(f.Card) == c {
					out = append(out, cards[c].Regs)
				}
			}
		}
	}
	if len(out) == 0 {
		return nil, errNoDevice
	}
	return out, nil
}

const fakeTotalPoints = 64

// fakeCardParams is a parameter table for a 128x128 cabinet of 2x2 64x64
// modules, ICN2038S driver, 1/32 scan.
func fakeCardParams() []byte {
	b := make([]byte, cardParamsLen)
	for i := range b {
		b[i] = 0xFF // ScanBoardProperty.ToArray fills unused bytes with 0xFF
	}
	b[0], b[1], b[2], b[3], b[4], b[5] = 28, 255, 255, 255, 255, 255
	b[7], b[8], b[9] = 0, 50, 0
	b[10], b[11], b[12], b[13], b[14], b[15], b[16] = 64, 64, 88, 32, 0, 1, 2
	b[21], b[22] = 2, 2
	b[23], b[24], b[25], b[26] = 128, 0, 128, 0
	b[27] = 2
	b[29], b[30] = fakeTotalPoints, 0
	b[37], b[39], b[40], b[41] = 14, 8, 0, 0
	b[103] = 0
	b[473] = 0
	return b
}
