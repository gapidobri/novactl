package nova

import (
	"errors"
	"time"

	"novactl/internal/proto"
)

// Saving receiving-card parameters to the cards' SPI flash, from NovaLCT's
// Screen Configuration "Save" (Form_LEDScreenConfig.SaveToHWs): after saving
// controller and distributor parameters it broadcasts
// SetParameterStore2SpiFlash, a 1-byte write of 0 to 0x01000011 tagged with
// Reserved2 = SpecialPackID.SAVE_PARAMS_ID (6), with a 3 s timeout. When it
// is acknowledged it waits width*height*70/32/32 ms (SolidifyScanBordCardTimeBase
// = 70; 16384 px if the size is unknown) for the flash write to finish.
//
// ⚠ Not yet confirmed on hardware or against a NovaLCT capture: whether the
// Reserved2 tag reaches the frame, and whether the value is 0 (screen config)
// or 1 (FrmFlashHW "SolidConfig"). The CLI only dry-runs it for now.
const (
	regParamStore2Flash  uint32 = 0x01000011 // ParameterStore2SpiFlashAddr
	regParamReloadFlash  uint32 = 0x01000010 // ParameterReloadFromSpiFlashAddr
	savePackID           byte   = 6          // SpecialPackID.SAVE_PARAMS_ID
	solidifyTimeBaseMs          = 70
	defaultSolidifyPixel        = 16384
)

// SaveFrame is the request that saves the current configuration of t to flash.
func SaveFrame(t Target) *proto.Frame {
	return &proto.Frame{Dst: t.Sender, DeviceType: proto.DevCard, Port: t.Port, Card: t.Card,
		Op: proto.OpWrite, Reserved: savePackID, Addr: regParamStore2Flash, Data: []byte{0}}
}

// SaveWait is how long NovaLCT waits after the save is acknowledged, for a
// cabinet of w x h pixels.
func SaveWait(w, h int) time.Duration {
	px := w * h
	if px <= 0 {
		px = defaultSolidifyPixel
	}
	return time.Duration(px*solidifyTimeBaseMs/32/32) * time.Millisecond
}

// SaveCardConfig sends the save request. Broadcast acks are ignored, as in
// Write. The caller waits SaveWait afterwards.
func (c *Client) SaveCardConfig(t Target) error {
	_, err := c.exchange(SaveFrame(t), proto.MinLen)
	var ae AckError
	if t.IsBroadcast() && errors.As(err, &ae) {
		return nil
	}
	return err
}
