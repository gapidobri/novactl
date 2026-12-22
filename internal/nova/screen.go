package nova

import "fmt"

// ScreenState is what a card is showing.
type ScreenState struct {
	Black  bool     // KillMode
	Frozen bool     // LockMode
	Test   TestMode // TestNormal when showing video
}

// ReadScreenState reads the registers behind the Screen Control buttons from
// one card.
func (c *Client) ReadScreenState(t Target) (ScreenState, error) {
	var s ScreenState
	k, err := c.Read(t, regKillMode, 1)
	if err != nil {
		return s, fmt.Errorf("blackout state: %w", err)
	}
	l, err := c.Read(t, regLockMode, 1)
	if err != nil {
		return s, fmt.Errorf("freeze state: %w", err)
	}
	m, err := c.TestMode(t)
	if err != nil {
		return s, fmt.Errorf("test pattern state: %w", err)
	}
	if m == TestReserved2 { // also normal video
		m = TestNormal
	}
	return ScreenState{Black: k[0] != 0, Frozen: l[0] != 0, Test: m}, nil
}

// ClearTestMode ends a test pattern without touching blackout or freeze,
// which SetTestMode(TestNormal) would end too.
func (c *Client) ClearTestMode(t Target) error { return c.writeSelfTest(t, TestNormal) }

// ReadCardParams reads and decodes one card's parameter table.
func (c *Client) ReadCardParams(t Target) (CardParams, error) {
	b, err := c.Read(t, regCardParams, cardParamsLen)
	if err != nil {
		return CardParams{}, fmt.Errorf("parameter table: %w", err)
	}
	return ParseCardParams(b)
}

// OutputPorts is how many outputs a controller model has
// (CustomTransform.GetPortNumber); 16 for models not listed.
func OutputPorts(modelID uint16) int {
	switch ModelName(modelID) {
	case "VX4S", "VX4S_N":
		return 4
	case "VX1000":
		return 10
	}
	return 16
}
