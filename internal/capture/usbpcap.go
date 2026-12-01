package capture

import (
	"encoding/binary"
	"fmt"
	"io"
	"time"
)

// USBPcap packet header (USBPCAP_BUFFER_PACKET_HEADER), little-endian:
//
//	0  u16 headerLen
//	2  u64 irpId
//	10 u32 status
//	14 u16 function
//	16 u8  info      bit0: 1 = completion (device→host direction of the IRP)
//	17 u16 bus
//	19 u16 device
//	21 u8  endpoint  bit7: IN
//	22 u8  transfer  0 iso, 1 interrupt, 2 control, 3 bulk
//	23 u32 dataLength
//	27 ... (control transfers add a stage byte) payload at headerLen
const usbpcapBaseLen = 27

const transferBulk = 3

// Transfer is one USB data transfer carrying payload.
type Transfer struct {
	Time     time.Time
	Bus      uint16
	Device   uint16
	Endpoint byte
	In       bool
	Data     []byte
}

func (t Transfer) Addr() string { return fmt.Sprintf("%d.%d", t.Bus, t.Device) }

// ParseUSBPcap decodes one USBPcap record. ok is false for records that
// carry no bulk payload in the data direction (e.g. an OUT completion).
func ParseUSBPcap(p Packet) (t Transfer, ok bool, err error) {
	b := p.Data
	if len(b) < usbpcapBaseLen {
		return t, false, fmt.Errorf("usbpcap: short header (%d bytes)", len(b))
	}
	hl := int(binary.LittleEndian.Uint16(b))
	if hl < usbpcapBaseLen || hl > len(b) {
		return t, false, fmt.Errorf("usbpcap: bad header length %d", hl)
	}
	if b[22] != transferBulk {
		return t, false, nil
	}
	completion := b[16]&1 == 1
	ep := b[21]
	in := ep&0x80 != 0
	// OUT data is in the submit record; IN data in the completion record.
	if completion != in {
		return t, false, nil
	}
	n := int(binary.LittleEndian.Uint32(b[23:]))
	if hl+n > len(b) {
		n = len(b) - hl
	}
	if n == 0 {
		return t, false, nil
	}
	return Transfer{
		Time: p.Time, Bus: binary.LittleEndian.Uint16(b[17:]), Device: binary.LittleEndian.Uint16(b[19:]),
		Endpoint: ep, In: in, Data: append([]byte(nil), b[hl:hl+n]...),
	}, true, nil
}

// EncodeUSBPcap builds the data-carrying USBPcap record for a bulk transfer.
func EncodeUSBPcap(t Transfer, irp uint64) []byte {
	b := make([]byte, usbpcapBaseLen+len(t.Data))
	binary.LittleEndian.PutUint16(b, usbpcapBaseLen)
	binary.LittleEndian.PutUint64(b[2:], irp)
	binary.LittleEndian.PutUint16(b[14:], 0x09) // URB_FUNCTION_BULK_OR_INTERRUPT_TRANSFER
	if t.In {
		b[16] = 1
	}
	binary.LittleEndian.PutUint16(b[17:], t.Bus)
	binary.LittleEndian.PutUint16(b[19:], t.Device)
	b[21] = t.Endpoint
	b[22] = transferBulk
	binary.LittleEndian.PutUint32(b[23:], uint32(len(t.Data)))
	copy(b[usbpcapBaseLen:], t.Data)
	return b
}

// Writer writes a pcapng file with one USBPcap interface.
type Writer struct {
	w   io.Writer
	irp uint64
	err error
}

func NewWriter(w io.Writer) (*Writer, error) {
	cw := &Writer{w: w}
	// Section header block.
	shb := make([]byte, 28)
	binary.LittleEndian.PutUint32(shb, 0x0A0D0D0A)
	binary.LittleEndian.PutUint32(shb[4:], 28)
	binary.LittleEndian.PutUint32(shb[8:], 0x1A2B3C4D)
	binary.LittleEndian.PutUint16(shb[12:], 1)
	binary.LittleEndian.PutUint64(shb[16:], ^uint64(0))
	binary.LittleEndian.PutUint32(shb[24:], 28)
	// Interface description block (microsecond timestamps by default).
	idb := make([]byte, 20)
	binary.LittleEndian.PutUint32(idb, 1)
	binary.LittleEndian.PutUint32(idb[4:], 20)
	binary.LittleEndian.PutUint16(idb[8:], LinkTypeUSBPcap)
	binary.LittleEndian.PutUint32(idb[12:], 65535)
	binary.LittleEndian.PutUint32(idb[16:], 20)
	if _, err := w.Write(append(shb, idb...)); err != nil {
		return nil, err
	}
	return cw, nil
}

// WriteTransfer appends one bulk transfer.
func (cw *Writer) WriteTransfer(t Transfer) error {
	if cw.err != nil {
		return cw.err
	}
	cw.irp++
	data := EncodeUSBPcap(t, cw.irp)
	pad := (4 - len(data)%4) % 4
	total := 28 + len(data) + pad + 4
	b := make([]byte, total)
	binary.LittleEndian.PutUint32(b, 6)
	binary.LittleEndian.PutUint32(b[4:], uint32(total))
	us := uint64(t.Time.UnixMicro())
	binary.LittleEndian.PutUint32(b[12:], uint32(us>>32))
	binary.LittleEndian.PutUint32(b[16:], uint32(us))
	binary.LittleEndian.PutUint32(b[20:], uint32(len(data)))
	binary.LittleEndian.PutUint32(b[24:], uint32(len(data)))
	copy(b[28:], data)
	binary.LittleEndian.PutUint32(b[total-4:], uint32(total))
	_, cw.err = cw.w.Write(b)
	return cw.err
}
