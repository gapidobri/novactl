package usbx

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand/v2"
)

// pipe is the bulk endpoint pair; implemented by the real device and by
// test fakes.
type pipe interface {
	write(b []byte) error
	read(n int) ([]byte, error)
	// poll is a read with a short timeout, for optional status packets.
	poll(n int) ([]byte, error)
}

// ReplyPath records how a reply arrived in UDisk mode.
type ReplyPath int

const (
	PathUnknown ReplyPath = iota
	// PathDirect: the reply frame arrives right after the write (newer firmware).
	PathDirect
	// PathCBWRead: the write is answered by a CSW; the reply must be fetched
	// with an 0xA3 read CBW (UsbController.OldUsbLogicMethod).
	PathCBWRead
)

func (p ReplyPath) String() string {
	return [...]string{"unknown", "direct", "cbw-read"}[p]
}

// Stats summarises transport behaviour, for diagnostics.
type Stats struct {
	Exchanges, Direct, CBWRead, Failures int
	Preferred                            ReplyPath
}

type exchanger struct {
	p     pipe
	mode  Mode
	pref  ReplyPath
	stats Stats
	tag   func() uint32
	// noTrailingCSW: a direct reply was not followed by a status packet, so
	// stop waiting for one (the VX4S-N never sends it; each wait cost a full
	// 50 ms poll timeout per request). A stray late CSW is still handled by
	// the stale-status check at the start of the next exchange.
	noTrailingCSW bool
}

func newExchanger(p pipe, mode Mode) *exchanger {
	return &exchanger{p: p, mode: mode, tag: rand.Uint32}
}

func (e *exchanger) cbw(opcode byte, dataLen int, dirIn bool) []byte {
	b := make([]byte, cbwLen)
	copy(b, "USBC")
	binary.LittleEndian.PutUint32(b[4:], e.tag())
	binary.LittleEndian.PutUint32(b[8:], uint32(dataLen))
	if dirIn {
		b[12] = 0x80
	}
	b[14] = 16 // command block length
	b[15] = opcode
	b[22] = 1
	return b
}

func hasFrame(b []byte) bool { return bytes.Contains(b, []byte{0xAA, 0x55}) }

func isCSW(b []byte) bool { return len(b) >= 4 && bytes.Equal(b[:4], []byte("USBS")) }

func endsWithCSW(b []byte) bool { return len(b) >= cswLen && isCSW(b[len(b)-cswLen:]) }

// stripCSW removes a trailing 13-byte status that may share a transfer
// with the reply.
func stripCSW(b []byte) []byte {
	if endsWithCSW(b) {
		return b[:len(b)-cswLen]
	}
	return b
}

func (e *exchanger) sendFrame(req []byte) error {
	if e.mode == UDiskMode {
		if err := e.p.write(e.cbw(0xA2, len(req), false)); err != nil {
			return fmt.Errorf("usb: write CBW: %w", err)
		}
	}
	if err := e.p.write(req); err != nil {
		return fmt.Errorf("usb: write frame: %w", err)
	}
	if len(req)%64 == 0 {
		_ = e.p.write(nil) // zero-length packet, as NovaLCT does
	}
	return nil
}

// Exchange sends one TG request frame and returns the reply bytes.
func (e *exchanger) Exchange(req []byte, replyLen int) ([]byte, error) {
	e.stats.Exchanges++
	out, err := e.exchange(req, replyLen)
	if err != nil {
		e.stats.Failures++
	}
	e.stats.Preferred = e.pref
	return out, err
}

func (e *exchanger) exchange(req []byte, replyLen int) ([]byte, error) {
	if err := e.sendFrame(req); err != nil {
		return nil, err
	}
	if e.mode == ComMode {
		b, err := e.p.read(replyLen)
		if err != nil {
			return nil, fmt.Errorf("usb: read reply: %w", err)
		}
		if !hasFrame(b) {
			return nil, fmt.Errorf("usb: no reply frame in % X", b)
		}
		return b, nil
	}

	// UDisk mode. Unless we already know the device wants an explicit read,
	// look for an immediate reply first.
	if e.pref != PathCBWRead {
		first, err := e.p.read(replyLen + cswLen)
		if err == nil && isCSW(first) && len(first) == cswLen && e.pref == PathDirect {
			first, err = e.p.read(replyLen + cswLen) // stale status; read again
		}
		switch {
		case err == nil && hasFrame(first):
			e.pref = PathDirect
			e.stats.Direct++
			if !endsWithCSW(first) && !e.noTrailingCSW {
				// consume a trailing status if one follows
				if b, perr := e.p.poll(cswLen); perr != nil || !isCSW(b) {
					e.noTrailingCSW = true
				}
			}
			return stripCSW(first), nil
		case err == nil && isCSW(first):
			// Status for the write. Some firmware sends the reply right
			// after it without needing an explicit read.
			if more, perr := e.p.poll(replyLen + cswLen); perr == nil && hasFrame(more) {
				e.pref = PathDirect
				e.stats.Direct++
				if !endsWithCSW(more) {
					_, _ = e.p.poll(cswLen)
				}
				return stripCSW(more), nil
			}
			// otherwise fall through to the explicit read
		case err != nil && e.pref == PathDirect:
			return nil, fmt.Errorf("usb: read reply: %w", err)
		}
	} else {
		_, _ = e.p.read(cswLen) // status for the write
	}

	if err := e.p.write(e.cbw(0xA3, replyLen, true)); err != nil {
		return nil, fmt.Errorf("usb: write read-CBW: %w", err)
	}
	data, err := e.p.read(replyLen)
	if err != nil {
		return nil, fmt.Errorf("usb: read reply: %w", err)
	}
	if !endsWithCSW(data) {
		_, _ = e.p.poll(cswLen) // trailing status
	}
	data = stripCSW(data)
	if !hasFrame(data) {
		return nil, errors.New("usb: explicit read returned no reply frame")
	}
	e.pref = PathCBWRead
	e.stats.CBWRead++
	return data, nil
}
