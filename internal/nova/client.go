// Package nova implements NovaLCT-equivalent operations on NovaStar
// controllers (tested against VX4S-N and VX1000 designs) on top of the TG
// frame protocol.
package nova

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	"novactl/internal/proto"
)

// Transport sends one request frame and returns the raw reply bytes.
type Transport interface {
	Exchange(req []byte, replyLen int) ([]byte, error)
}

// Target addresses a controller or receiving card(s).
type Target struct {
	Sender     byte
	DeviceType byte
	Port       byte
	Card       uint16
}

// Sender addresses controller index i in the cascade (0 = the one on USB).
func Sender(i byte) Target { return Target{Sender: i, DeviceType: proto.DevSender} }

// Card addresses one receiving card. port and card are 0-based.
func Card(sender, port byte, card uint16) Target {
	return Target{Sender: sender, DeviceType: proto.DevCard, Port: port, Card: card}
}

// AllCards addresses every receiving card behind every controller, as
// NovaLCT's multi-batch brightness and screen-config test mode do.
var AllCards = Target{Sender: proto.BroadcastSender, DeviceType: proto.DevCard, Port: proto.BroadcastPort, Card: proto.BroadcastCard}

// AckError is returned when the device answers with a non-zero ack code.
type AckError struct{ Code byte }

var ackNames = map[byte]string{
	1: "timeout reaching target", 2: "checksum error in request", 3: "checksum error in response",
	4: "unknown command", 255: "invalid",
}

func (e AckError) Error() string {
	if n, ok := ackNames[e.Code]; ok {
		return fmt.Sprintf("device returned ack %d (%s)", e.Code, n)
	}
	return fmt.Sprintf("device returned ack code %d", e.Code)
}

// IsBroadcast reports whether t addresses more than one device.
func (t Target) IsBroadcast() bool {
	return t.Sender == proto.BroadcastSender || (t.DeviceType == proto.DevCard && (t.Port == proto.BroadcastPort || t.Card == proto.BroadcastCard))
}

// Client talks to one USB-connected controller chain.
type Client struct {
	T Transport
	// Serial returns the request serial number; random like NovaLCT by default.
	Serial func() byte
	// Retries is how many extra attempts a read gets after a transport error
	// (NovaLCT retries its handshake read the same way). Device NACKs are
	// not retried.
	Retries int
	// MaxPacket is the largest data length per request; 0 = DefaultMaxPacket.
	MaxPacket int
	// MaxRead is the same for reads only, if larger; see ReadMaxPacket.
	MaxRead int
}

func NewClient(t Transport) *Client {
	return &Client{T: t, Serial: func() byte { return byte(rand.IntN(255)) }}
}

func (c *Client) exchange(f *proto.Frame, replyLen int) (*proto.Frame, error) {
	f.Src = proto.AddrComputer
	f.Serial = c.Serial()
	raw, err := c.T.Exchange(f.EncodeRequest(), replyLen)
	if err != nil {
		return nil, err
	}
	r, err := proto.FindReply(raw)
	if err != nil {
		return nil, err
	}
	if r.Ack != 0 {
		return r, AckError{r.Ack}
	}
	return r, nil
}

// DefaultMaxPacket is NovaLCT's default MaxCommuPackageSize: the largest data
// length one request may carry. Longer reads and writes are split into parts
// at consecutive addresses (PackageBase.GetPartInfo). On the VX4S-N a card
// read of 257+ bytes gets ack 4, and 512 stalls the USB endpoint.
const DefaultMaxPacket = 256

func (c *Client) maxPacket() int {
	if c.MaxPacket > 0 {
		return c.MaxPacket
	}
	return DefaultMaxPacket
}

// ReadMaxPacket asks a controller for the largest packet it takes
// (ControllerProcessor.ReadMaxPackageSize): 1024 on the VX1000. It returns
// DefaultMaxPacket if the controller doesn't say.
func (c *Client) ReadMaxPacket(sender byte) int {
	b, err := c.Read(Sender(sender), regPacketSize, 3)
	if err != nil || b[0] != 0xA8 {
		return DefaultMaxPacket
	}
	return max(DefaultMaxPacket, min(1024, int(binary.LittleEndian.Uint16(b[1:]))))
}

const regPacketSize uint32 = 0x00000006

// Read reads n bytes from register addr on t, in parts of at most
// MaxPacket bytes.
func (c *Client) Read(t Target, addr uint32, n int) ([]byte, error) {
	out := make([]byte, 0, n)
	for off := 0; off < n || n == 0; {
		part := min(n-off, max(c.maxPacket(), c.MaxRead))
		b, err := c.readPart(t, addr+uint32(off), part)
		if ae := (AckError{}); part > c.maxPacket() && errors.As(err, &ae) {
			// This device doesn't take the larger packets after all.
			part = min(n-off, c.maxPacket())
			if b, err = c.readPart(t, addr+uint32(off), part); err == nil {
				c.MaxRead = 0
			}
		}
		if err != nil {
			return nil, err
		}
		out = append(out, b...)
		off += part
		if n == 0 {
			break
		}
	}
	return out, nil
}

func (c *Client) readPart(t Target, addr uint32, n int) ([]byte, error) {
	f := &proto.Frame{Dst: t.Sender, DeviceType: t.DeviceType, Port: t.Port, Card: t.Card,
		Op: proto.OpRead, Addr: addr, Length: uint16(n)}
	var r *proto.Frame
	var err error
	for attempt := 0; attempt <= c.Retries; attempt++ {
		r, err = c.exchange(f, proto.MinLen+n)
		var ae AckError
		if err == nil || errors.As(err, &ae) {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	if len(r.Data) != n { // NovaLCT IsPackageIntegrated
		return nil, fmt.Errorf("read 0x%08X: got %d bytes, want %d", addr, len(r.Data), n)
	}
	return r.Data, nil
}

// Write writes data to register addr on t, in parts of at most MaxPacket
// bytes. Broadcast writes don't get a meaningful acknowledgement (per
// NovaStar's docs, and NovaLCT ignores it), so a non-zero ack is not treated
// as an error for them; read a single card back to confirm.
func (c *Client) Write(t Target, addr uint32, data []byte) error {
	for off := 0; off < len(data) || len(data) == 0; {
		part := data[off:min(len(data), off+c.maxPacket())]
		if err := c.writePart(t, addr+uint32(off), part); err != nil {
			return err
		}
		off += len(part)
		if len(data) == 0 {
			break
		}
	}
	return nil
}

func (c *Client) writePart(t Target, addr uint32, data []byte) error {
	f := &proto.Frame{Dst: t.Sender, DeviceType: t.DeviceType, Port: t.Port, Card: t.Card,
		Op: proto.OpWrite, Addr: addr, Data: data}
	_, err := c.exchange(f, proto.MinLen)
	var ae AckError
	if t.IsBroadcast() && errors.As(err, &ae) {
		return nil
	}
	return err
}

func le(b []byte) uint32 {
	var v uint32
	for i, x := range b {
		v |= uint32(x) << (8 * i)
	}
	return v
}

// ---------------------------------------------------------------- detection

// ControllerInfo is what NovaLCT's handshake learns about each controller.
type ControllerInfo struct {
	Index   byte
	ModelID uint16
	Serial  string
	Name    string
}

func (ci ControllerInfo) Model() string { return ModelName(ci.ModelID) }

// ModelName returns NovaLCT's name for a model ID.
func ModelName(id uint16) string {
	if n, ok := modelNames[id]; ok {
		return n
	}
	return fmt.Sprintf("unknown(0x%04X)", id)
}

// Handshake reads one controller's identity, mirroring
// ControllerProcessor.ReadEquipmentType.
func (c *Client) Handshake(index byte) (ControllerInfo, error) {
	ci := ControllerInfo{Index: index}
	id, err := c.Read(Sender(index), regModelID, 2)
	if err != nil {
		return ci, err
	}
	ci.ModelID = binary.LittleEndian.Uint16(id)
	if sn, err := c.Read(Sender(index), regSerialNumber, 8); err == nil {
		ci.Serial = fmt.Sprintf("%X", sn)
	}
	if ci.ModelID != 33025 { // NovaLCT skips the name read for this model
		if nb, err := c.Read(Sender(index), regSenderName, senderNameLen); err == nil && nb[0] == 0xA8 {
			// NovaLCT computes the length as (b[16]>>8)|b[17], i.e. just b[17].
			n := int(nb[17])
			if 18+n > len(nb) {
				n = len(nb) - 18
			}
			ci.Name = strings.TrimRight(string(nb[18:18+n]), "\x00")
		}
	}
	return ci, nil
}

// Controllers handshakes index 0, 1, 2… until one fails, like NovaLCT does
// for cascaded controllers.
func (c *Client) Controllers() ([]ControllerInfo, error) {
	var out []ControllerInfo
	for i := 0; i < 255; i++ {
		ci, err := c.Handshake(byte(i))
		if err != nil {
			if i == 0 {
				return nil, err
			}
			break
		}
		out = append(out, ci)
	}
	return out, nil
}

// PortCards is the number of receiving cards found on one output port.
type PortCards struct {
	Port  int // 1-based, as NovaLCT displays it
	Count int
}

// ErrCountNotReady means the controller never finished counting.
var ErrCountNotReady = errors.New("controller did not finish counting receiving cards")

// CardCounts triggers and reads the controller's own receiving-card count,
// mirroring FormMain.WriteSenderCardToGetScanerCount/ReadScanerCountOfSenderCard.
// Not every firmware supports it; see ProbeCards for the fallback.
func (c *Client) CardCounts(sender byte, poll time.Duration, tries int) ([]PortCards, error) {
	// NovaLCT passes portAddr 0, scanBoardAddr 255 here.
	trigger := Target{Sender: sender, DeviceType: 0, Port: 0, Card: 255}
	if err := c.Write(trigger, regCardCountStart, []byte{1}); err != nil {
		return nil, err
	}
	for i := 0; i < tries; i++ {
		time.Sleep(poll)
		data, err := c.Read(Sender(sender), regCardCountRead, cardCountLen)
		if err != nil {
			return nil, err
		}
		if data[0] == 2 {
			return parseCardCounts(data), nil
		}
	}
	return nil, ErrCountNotReady
}

// parseCardCounts is a literal port of FormMain.RequestComplete2.
func parseCardCounts(data []byte) []PortCards {
	var out []PortCards
	num, port := 1, 1
	for num < len(data) && data[num] != 0xFF {
		if data[num] == 0 {
			num += 3
			port++
			continue
		}
		if num+2 >= len(data) {
			break
		}
		out = append(out, PortCards{Port: port, Count: int(int16(binary.LittleEndian.Uint16(data[num+1:])))})
		num += 3
		port++
	}
	return out
}

// ProbeCards counts cards per port by reading each card's model ID in turn
// until one doesn't answer. Slower, but works without CardCounts support.
func (c *Client) ProbeCards(sender byte, ports, maxPerPort int) []PortCards {
	var out []PortCards
	for p := 0; p < ports; p++ {
		n := 0
		for ; n < maxPerPort; n++ {
			_, err := c.Read(Card(sender, byte(p), uint16(n)), regCardModelID, 2)
			if err != nil && n == 0 {
				// the first read in a process occasionally gets no reply on the
				// VX4S-N; retry once so a port isn't reported empty
				_, err = c.Read(Card(sender, byte(p), uint16(n)), regCardModelID, 2)
			}
			if err != nil {
				break
			}
		}
		if n > 0 {
			out = append(out, PortCards{Port: p + 1, Count: n})
		}
	}
	return out
}

// ----------------------------------------------------------------- versions

// FormatVersion renders a 4-byte version the way ReadVisionInfo.GetVerInfo
// does: each byte (LSB first) in hex, single digit if <=15, joined by dots.
func FormatVersion(v uint32) string {
	parts := make([]string, 4)
	for i := range parts {
		b := byte(v >> (8 * i))
		if b > 15 {
			parts[i] = fmt.Sprintf("%02X", b)
		} else {
			parts[i] = fmt.Sprintf("%X", b)
		}
	}
	return strings.Join(parts, ".")
}

type Versions struct{ MCU, FPGA, Remark string }

func (c *Client) readVersion(t Target, addr uint32) (string, error) {
	b, err := c.Read(t, addr, 4)
	if err != nil {
		return "", err
	}
	return FormatVersion(le(b)), nil
}

// SenderVersions follows ReadVisionInfo: it first reads the "refresh way"
// byte; 0x55 means the controller supports the newer 256-byte version block
// (decimal version in bytes 4-7, UTF-8 remark after), otherwise the old
// MCU/FPGA registers are used.
func (c *Client) SenderVersions(sender byte) (Versions, error) {
	var v Versions
	var err error
	if way, werr := c.Read(Sender(sender), regVersionWay, 1); werr == nil && way[0] == 0x55 {
		if b, err := c.Read(Sender(sender), regSenderVersionInfo, senderVersionInfoLen); err == nil && len(b) > 8 {
			v.MCU = fmt.Sprintf("%d.%d.%d.%d", b[4], b[5], b[6], b[7])
			v.Remark = strings.TrimRight(strings.Trim(string(b[8:]), "�"), "\x00\xff")
			return v, nil
		}
	}
	if v.MCU, err = c.readVersion(Sender(sender), regSenderMCUVer); err != nil {
		return v, err
	}
	v.FPGA, err = c.readVersion(Sender(sender), regSenderFPGAVer)
	return v, err
}

func (c *Client) CardVersions(t Target) (Versions, error) {
	var v Versions
	var err error
	if v.FPGA, err = c.readVersion(t, regCardFPGAVer); err != nil {
		return v, err
	}
	v.MCU, err = c.readVersion(t, regCardMCUVer)
	return v, err
}

func (c *Client) CardModelID(t Target) (uint16, error) {
	b, err := c.Read(t, regCardModelID, 2)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint16(b), nil
}

// ------------------------------------------------------------------- status

// Reading is a monitored value with NovaLCT's "valid" flag.
type Reading struct {
	Valid bool
	Value float64
}

func (r Reading) Format(unit string) string {
	if !r.Valid {
		return "n/a"
	}
	return fmt.Sprintf("%.1f%s", r.Value, unit)
}

type CardStatus struct {
	Temperature Reading // °C
	Humidity    Reading // %
	Voltage     Reading // V
}

// parseCardStatus ports TGProtocolParser.ParseScanCardAllStatus.
func parseCardStatus(b []byte) CardStatus {
	var s CardStatus
	s.Temperature = Reading{Valid: b[0]&0x80 == 0x80, Value: float64(b[1]) * 0.5}
	if b[0]&1 == 1 {
		s.Temperature.Value = -s.Temperature.Value
	}
	s.Humidity = Reading{Valid: b[2]&0x80 == 0x80, Value: float64(b[2] & 0x7F)}
	s.Voltage = Reading{Valid: b[3]&0x80 == 0x80, Value: float64(b[3]&0x7F) * 0.1}
	return s
}

func (c *Client) CardStatus(t Target) (CardStatus, error) {
	b, err := c.Read(t, regCardStatus, 4)
	if err != nil {
		return CardStatus{}, err
	}
	return parseCardStatus(b), nil
}

// --------------------------------------------------------------- brightness

func (c *Client) Brightness(t Target) (byte, error) {
	b, err := c.Read(t, regBrightness, 1)
	if err != nil {
		return 0, err
	}
	return b[0], nil
}

// SetBrightness sets global brightness (0-255; NovaLCT shows value/255 as %).
// This changes the live value only; it is not saved to the cards.
func (c *Client) SetBrightness(t Target, v byte) error {
	return c.Write(t, regBrightness, []byte{v})
}

// RGB is a per-channel brightness triple (0-255 each).
type RGB struct{ R, G, B byte }

func (c *Client) ChannelBrightness(t Target) (RGB, error) {
	b, err := c.Read(t, regRedBright, 3)
	if err != nil {
		return RGB{}, err
	}
	return RGB{b[0], b[1], b[2]}, nil
}

// SetChannelBrightness writes red, green and blue brightness as three
// separate writes, as UC_MannualAdjust does when applying a colour temperature.
func (c *Client) SetChannelBrightness(t Target, v RGB) error {
	for _, w := range []struct {
		addr uint32
		val  byte
	}{{regRedBright, v.R}, {regGreenBright, v.G}, {regBlueBright, v.B}} {
		if err := c.Write(t, w.addr, []byte{w.val}); err != nil {
			return err
		}
	}
	return nil
}

// ------------------------------------------------------------ test patterns

// TestMode values, from NovaLCT's TestMode enum.
type TestMode byte

const (
	TestNormal     TestMode = 0 // Reserved1_Mode: normal video
	TestReserved2  TestMode = 1
	TestRed        TestMode = 2
	TestGreen      TestMode = 3
	TestBlue       TestMode = 4
	TestWhite      TestMode = 5
	TestHorizontal TestMode = 6
	TestVertical   TestMode = 7
	TestDiagonal   TestMode = 8
	TestGrayRamp   TestMode = 9
	TestAging      TestMode = 10
)

var TestModeNames = map[string]TestMode{
	"off": TestNormal, "red": TestRed, "green": TestGreen, "blue": TestBlue, "white": TestWhite,
	"hlines": TestHorizontal, "vlines": TestVertical, "diagonal": TestDiagonal,
	"gray": TestGrayRamp, "aging": TestAging,
}

func (m TestMode) String() string {
	for k, v := range TestModeNames {
		if v == m {
			return k
		}
	}
	return fmt.Sprintf("mode(%d)", byte(m))
}

func (c *Client) TestMode(t Target) (TestMode, error) {
	b, err := c.Read(t, regSelfTestMode, 1)
	if err != nil {
		return 0, err
	}
	return TestMode(b[0]), nil
}

// SetTestMode mirrors NovaLCT's Screen Control page
// (UC_SceeenControlOperate): a pattern is followed by lock and kill being
// reset to normal; "off" resets lock, writes test mode 1 then 0, then
// resets kill.
func (c *Client) SetTestMode(t Target, m TestMode) error {
	if m == TestNormal || m == TestReserved2 {
		return c.SetScreenMode(t, ScreenNormal)
	}
	if err := c.Write(t, regSelfTestMode, []byte{byte(m)}); err != nil {
		return err
	}
	time.Sleep(30 * time.Millisecond)
	if err := c.Write(t, regLockMode, []byte{0}); err != nil {
		return err
	}
	return c.Write(t, regKillMode, []byte{0})
}

// writeSelfTest writes a test mode the way SendSelfTestModeData does: the
// two "reserved" (normal) values are always sent as a 1→0 or 0→1 pair.
func (c *Client) writeSelfTest(t Target, m TestMode) error {
	if m == TestNormal || m == TestReserved2 {
		other := TestNormal
		if m == TestNormal {
			other = TestReserved2
		}
		if err := c.Write(t, regSelfTestMode, []byte{byte(other)}); err != nil {
			return err
		}
	}
	return c.Write(t, regSelfTestMode, []byte{byte(m)})
}

// ScreenMode is NovaLCT's Screen Control state.
type ScreenMode int

const (
	ScreenNormal ScreenMode = iota // live video
	ScreenBlack                    // KillMode 0xFF: blackout
	ScreenFreeze                   // LockMode 0xFF: hold the current frame
)

// SetScreenMode mirrors the Normal / Black / Lock buttons on NovaLCT's
// Screen Control page.
func (c *Client) SetScreenMode(t Target, m ScreenMode) error {
	switch m {
	case ScreenNormal: // crystalButton_Normal_Click
		if err := c.Write(t, regLockMode, []byte{0}); err != nil {
			return err
		}
		if err := c.writeSelfTest(t, TestNormal); err != nil {
			return err
		}
		return c.Write(t, regKillMode, []byte{0})
	case ScreenBlack:
		return c.Write(t, regKillMode, []byte{0xFF})
	case ScreenFreeze:
		return c.Write(t, regLockMode, []byte{0xFF})
	}
	return fmt.Errorf("unknown screen mode %d", m)
}
