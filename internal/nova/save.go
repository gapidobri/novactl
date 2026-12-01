package nova

import (
	"errors"
	"fmt"
	"time"

	"novactl/internal/proto"
)

// Saving receiving-card parameters to the cards' SPI flash, as captured from
// NovaLCT on the VX4S-N wall (ledproc_capture.pcapng, brightness page "Save"):
//
//	> write card dst=0 port=FF card=FFFF res=0 addr=0x01000011 data=00   (acked at once)
//	> read  card dst=0 port=0  card=0    res=9 addr=0x02000200 len=256  → ack 1 (busy), ~0.5 s
//	  ... repeated every ~0.6 s for ~5.7 s ...
//	> read  card ... → ack 0: done
//
// The write is SetParameterStore2SpiFlash (ParameterStore2SpiFlashAddr). The
// poll is PollingScannerRegisterAccessor.ReadRegisterState: a 256-byte read of
// REGISTERSTATE_ADDR from the first card of the first linked port, with
// Reserved2 = 9 and a 3 s timeout, until it is acknowledged with 0. The card
// answers ack 1 while it is writing flash.
//
// Screen Configuration's SaveToHWs sends the same card write with Reserved2 =
// SpecialPackID.SAVE_PARAMS_ID (6) when "solidify" is set, after saving the
// controller (0x01000001, device type 0) and distributor (0x05000000,
// device type 3) and before the 3D save (0x01000011, device type 4). In the
// capture that path ran without the card write, so novactl uses the
// brightness-page form above, which was seen reaching the cards.
const (
	regParamStore2Flash uint32 = 0x01000011 // ParameterStore2SpiFlashAddr
	regParamReloadFlash uint32 = 0x01000010 // ParameterReloadFromSpiFlashAddr
	regRegisterState    uint32 = 0x02000200 // REGISTERSTATE_ADDR, reads ack 1 while saving
	registerStateLen           = 256
	registerStatePackID byte   = 9 // Reserved2 of NovaLCT's poll
)

// SaveFrame is the request that saves the current (RAM) configuration of t
// to flash.
func SaveFrame(t Target) *proto.Frame {
	return &proto.Frame{Dst: t.Sender, DeviceType: proto.DevCard, Port: t.Port, Card: t.Card,
		Op: proto.OpWrite, Addr: regParamStore2Flash, Data: []byte{0}}
}

// SaveCardConfig sends the save request. Broadcast acks are ignored, as in
// Write. Call WaitSaved afterwards.
func (c *Client) SaveCardConfig(t Target) error {
	_, err := c.exchange(SaveFrame(t), proto.MinLen)
	var ae AckError
	if t.IsBroadcast() && errors.As(err, &ae) {
		return nil
	}
	return err
}

// ErrSaveTimeout means the card still reported busy after the last poll.
var ErrSaveTimeout = errors.New("card still busy saving to flash")

// WaitSaved polls card t (a single card) the way NovaLCT does until it stops
// answering busy, waiting interval before each poll. It returns how many polls answered busy. A transport error
// (no reply at all) stops the wait.
func (c *Client) WaitSaved(t Target, interval time.Duration, maxPolls int, sleep func(time.Duration)) (int, error) {
	if t.IsBroadcast() {
		return 0, errors.New("poll a single card, not a broadcast")
	}
	if sleep == nil {
		sleep = time.Sleep
	}
	busy := 0
	for i := 0; i < maxPolls; i++ {
		sleep(interval) // NovaLCT's first poll came 64 ms after the save
		f := &proto.Frame{Dst: t.Sender, DeviceType: proto.DevCard, Port: t.Port, Card: t.Card,
			Op: proto.OpRead, Reserved: registerStatePackID, Addr: regRegisterState, Length: registerStateLen}
		_, err := c.exchange(f, proto.MinLen+registerStateLen)
		var ae AckError
		switch {
		case err == nil:
			return busy, nil
		case errors.As(err, &ae):
			busy++
		default:
			return busy, fmt.Errorf("polling save state: %w", err)
		}
	}
	return busy, ErrSaveTimeout
}
