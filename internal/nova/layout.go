package nova

import (
	"encoding/binary"
	"fmt"
)

// Screen connection (NovaLCT "Screen Connection"): for each output port the
// controller holds a table at EthernetPortScannerXAddr (0x03000000) +
// EthernetPortOccupancy (4096) * port, listing, in connection order, where
// each receiving card's area starts: LE16 X, LE16 Y, relative to the port's
// region. NovaLCT writes all MAX_PORT_LOADED_COUNT (1024) entries, repeating
// the real cards (ScreenCofigAccessor, SetEthernetPortScannerXY), so only the
// first n entries for n connected cards mean anything.
const (
	regPortCoords  uint32 = 0x03000000 // EthernetPortScannerXAddr
	portCoordsSize        = 4096       // EthernetPortOccupancy
)

// CardPos is a card's position in its port's region, in pixels.
type CardPos struct{ X, Y int }

func (p CardPos) String() string { return fmt.Sprintf("(%d, %d)", p.X, p.Y) }

// PortLayout reads the positions of the first n cards on port (0-based).
func (c *Client) PortLayout(sender, port byte, n int) ([]CardPos, error) {
	if n <= 0 || n*4 > portCoordsSize {
		return nil, fmt.Errorf("bad card count %d", n)
	}
	b, err := c.Read(Sender(sender), regPortCoords+uint32(port)*portCoordsSize, n*4)
	if err != nil {
		return nil, err
	}
	out := make([]CardPos, n)
	for i := range out {
		out[i] = CardPos{int(binary.LittleEndian.Uint16(b[4*i:])), int(binary.LittleEndian.Uint16(b[4*i+2:]))}
	}
	return out, nil
}
