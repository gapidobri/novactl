// Package proto encodes and decodes NovaStar "third generation" (TG) frames,
// as implemented by NovaLCT's CommPackageRequestThirdGeneration /
// CommPackageReplyThirdGeneration (Nova.Equipment.Protocol.TGProtocolFramework).
//
// Frame layout (all multi-byte fields little-endian):
//
//	off len field
//	  0   2 magic        55 AA (request) / AA 55 (reply)
//	  2   1 ack          0 = success (replies), 0 in requests
//	  3   1 serial       request id, echoed in reply
//	  4   1 src          0xFE = computer
//	  5   1 dst          controller (sender) index in the cascade, 0xFF = all
//	  6   1 deviceType   0 = controller/sender, 1 = receiving card (scanner)
//	  7   1 port         sender output port, 0xFF = all
//	  8   2 card         receiving card index on that port, 0xFFFF = all
//	 10   1 op           0 = read, 1 = write
//	 11   1 reserved
//	 12   2 addrLow      register address, low 16 bits
//	 14   2 addrHigh     register address, high 16 bits
//	 16   2 length       read: bytes requested; write: len(data)
//	 18   n data         write requests and read replies only
//	end-2 2 checksum     0x5555 + sum(bytes[2:end-2]), truncated to 16 bits
package proto

import (
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	OpRead  byte = 0
	OpWrite byte = 1

	DevSender byte = 0
	DevCard   byte = 1

	AddrComputer byte = 0xFE

	BroadcastSender byte   = 0xFF
	BroadcastPort   byte   = 0xFF
	BroadcastCard   uint16 = 0xFFFF

	HeaderLen = 18
	MinLen    = HeaderLen + 2
)

var (
	magicRequest = [2]byte{0x55, 0xAA}
	magicReply   = [2]byte{0xAA, 0x55}
)

// Frame is one TG protocol packet (request or reply).
type Frame struct {
	Ack        byte
	Serial     byte
	Src        byte
	Dst        byte
	DeviceType byte
	Port       byte
	Card       uint16
	Op         byte
	Reserved   byte
	Addr       uint32
	// Length is the number of bytes to read (read requests). For write
	// requests and read replies it is derived from len(Data) on encode.
	Length uint16
	Data   []byte
}

// Checksum computes NovaLCT's "revise" value over b (the bytes between the
// magic and the checksum field).
func Checksum(b []byte) uint16 {
	sum := 0x5555
	for _, v := range b {
		sum += int(v)
	}
	return uint16(sum)
}

// carriesData reports whether a frame with this op/direction has a payload.
// Write requests carry data; read replies carry data.
func carriesData(op byte, reply bool) bool {
	return (op == OpWrite) != reply
}

func (f *Frame) encode(magic [2]byte, reply bool) []byte {
	var data []byte
	length := f.Length
	if carriesData(f.Op, reply) {
		data = f.Data
		length = uint16(len(data))
	}
	buf := make([]byte, HeaderLen+len(data)+2)
	buf[0], buf[1] = magic[0], magic[1]
	buf[2] = f.Ack
	buf[3] = f.Serial
	buf[4] = f.Src
	buf[5] = f.Dst
	buf[6] = f.DeviceType
	buf[7] = f.Port
	binary.LittleEndian.PutUint16(buf[8:], f.Card)
	buf[10] = f.Op
	buf[11] = f.Reserved
	binary.LittleEndian.PutUint16(buf[12:], uint16(f.Addr))
	binary.LittleEndian.PutUint16(buf[14:], uint16(f.Addr>>16))
	binary.LittleEndian.PutUint16(buf[16:], length)
	copy(buf[HeaderLen:], data)
	binary.LittleEndian.PutUint16(buf[len(buf)-2:], Checksum(buf[2:len(buf)-2]))
	return buf
}

// EncodeRequest serialises f as a computer→device request (55 AA).
func (f *Frame) EncodeRequest() []byte { return f.encode(magicRequest, false) }

// EncodeReply serialises f as a device→computer reply (AA 55). Used by fakes.
func (f *Frame) EncodeReply() []byte { return f.encode(magicReply, true) }

var (
	ErrShort    = errors.New("proto: frame too short")
	ErrMagic    = errors.New("proto: bad magic")
	ErrChecksum = errors.New("proto: checksum mismatch")
)

// FrameLen returns the total length of the frame at the start of b, or 0 if
// more bytes are needed. reply selects which direction's payload rule applies.
func FrameLen(b []byte, reply bool) int {
	if len(b) < MinLen {
		return 0
	}
	n := MinLen
	if carriesData(b[10], reply) {
		n += int(binary.LittleEndian.Uint16(b[16:]))
	}
	if len(b) < n {
		return 0
	}
	return n
}

func decode(b []byte, magic [2]byte, reply bool) (*Frame, int, error) {
	if len(b) < MinLen {
		return nil, 0, ErrShort
	}
	if b[0] != magic[0] || b[1] != magic[1] {
		return nil, 0, fmt.Errorf("%w: % X", ErrMagic, b[:2])
	}
	n := FrameLen(b, reply)
	if n == 0 {
		return nil, 0, ErrShort
	}
	want := binary.LittleEndian.Uint16(b[n-2:])
	if got := Checksum(b[2 : n-2]); got != want {
		return nil, 0, fmt.Errorf("%w: got %04X want %04X", ErrChecksum, got, want)
	}
	f := &Frame{
		Ack:        b[2],
		Serial:     b[3],
		Src:        b[4],
		Dst:        b[5],
		DeviceType: b[6],
		Port:       b[7],
		Card:       binary.LittleEndian.Uint16(b[8:]),
		Op:         b[10],
		Reserved:   b[11],
		Addr:       uint32(binary.LittleEndian.Uint16(b[12:])) | uint32(binary.LittleEndian.Uint16(b[14:]))<<16,
		Length:     binary.LittleEndian.Uint16(b[16:]),
	}
	if carriesData(f.Op, reply) {
		f.Data = append([]byte(nil), b[HeaderLen:n-2]...)
	}
	return f, n, nil
}

// DecodeReply parses a device reply (AA 55) from the start of b and returns
// the frame and the number of bytes consumed.
func DecodeReply(b []byte) (*Frame, int, error) { return decode(b, magicReply, true) }

// DecodeRequest parses a computer request (55 AA). Used by fakes and capture
// tooling.
func DecodeRequest(b []byte) (*Frame, int, error) { return decode(b, magicRequest, false) }

// FindReply scans b for the first valid reply frame, skipping garbage, the
// way NovaLCT's unpacker resynchronises on the AA 55 header.
func FindReply(b []byte) (*Frame, error) {
	for i := 0; i+1 < len(b); i++ {
		if b[i] != magicReply[0] || b[i+1] != magicReply[1] {
			continue
		}
		if f, _, err := DecodeReply(b[i:]); err == nil {
			return f, nil
		}
	}
	return nil, fmt.Errorf("proto: no valid reply in %d bytes", len(b))
}

func (f *Frame) String() string {
	op := "read"
	if f.Op == OpWrite {
		op = "write"
	}
	dev := "sender"
	if f.DeviceType == DevCard {
		dev = "card"
	}
	return fmt.Sprintf("%s %s dst=%d port=%d card=%d addr=0x%08X len=%d ack=%d serial=%d data=% X",
		op, dev, f.Dst, f.Port, f.Card, f.Addr, f.Length, f.Ack, f.Serial, f.Data)
}
