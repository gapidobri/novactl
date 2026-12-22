package nova

import (
	"testing"

	"novactl/internal/proto"
)

// bigPackets answers card reads up to max bytes, like the VX1000.
type bigPackets struct {
	*FakeController
	max, reads int
}

func (b *bigPackets) Exchange(req []byte, n int) ([]byte, error) {
	f, _, err := proto.DecodeRequest(req)
	if err != nil {
		return nil, err
	}
	if f.Op == proto.OpRead && f.Length > DefaultMaxPacket && int(f.Length) <= b.max {
		b.reads++
		regs, _ := b.targets(f)
		d, _ := lookup(regs[0], f.Addr, int(f.Length))
		r := &proto.Frame{Serial: f.Serial, Src: f.Dst, Dst: proto.AddrComputer, DeviceType: f.DeviceType,
			Port: f.Port, Card: f.Card, Op: f.Op, Addr: f.Addr, Length: f.Length, Data: d}
		return r.EncodeReply(), nil
	}
	return b.FakeController.Exchange(req, n)
}

func TestLargeReads(t *testing.T) {
	fc := NewFakeVX4SN()
	b := &bigPackets{FakeController: fc, max: 1024}
	c := NewClient(b)
	if n := c.ReadMaxPacket(0); n != DefaultMaxPacket {
		t.Errorf("unknown limit: %d", n)
	}
	fc.Senders[0].Regs[regPacketSize] = []byte{0xA8, 0, 4}
	if c.MaxRead = c.ReadMaxPacket(0); c.MaxRead != 1024 {
		t.Errorf("limit %d", c.MaxRead)
	}
	if d, err := c.Read(Sender(0), regPortCoords, 4096); err != nil || len(d) != 4096 || b.reads != 4 {
		t.Errorf("%d bytes in %d reads, %v", len(d), b.reads, err)
	}
	if err := c.Write(Sender(0), regPortCoords, make([]byte, 1024)); err != nil { // stays at 256
		t.Error(err)
	}
	b.max = 0 // refused after all
	if d, err := c.Read(Sender(0), regPortCoords, 4096); err != nil || len(d) != 4096 || c.MaxRead != 0 {
		t.Errorf("%d bytes, limit %d, %v", len(d), c.MaxRead, err)
	}
}
