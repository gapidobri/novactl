package wall

import (
	"errors"
	"fmt"
	"time"

	"novactl/internal/nova"
)

// Configuration mode: colour and test patterns reach the wall at once, a
// layout when it is applied. The settings on entering are kept, so that leaving
// can put them back; the cards' own configuration isn't.

func colorName(v nova.RGB) string {
	if k, ok := nova.DefaultColorTemps.Reverse(v); ok {
		return fmt.Sprintf("%d K", k)
	}
	return fmt.Sprintf("%d / %d / %d", v.R, v.G, v.B)
}

func (e *Engine) gotColor(v nova.RGB) {
	e.rgb, e.rgbOK = v, true
	e.s.Red, e.s.Green, e.s.Blue = int(v.R), int(v.G), int(v.B)
	e.s.Kelvin, _ = nova.DefaultColorTemps.Reverse(v)
	e.s.ColorTemp = colorName(v)
	if e.s.Kelvin == 0 {
		e.s.ColorTemp = "Custom " + e.s.ColorTemp
	}
}

// current is what the wall is set to, or is fading to.
func (e *Engine) current() settings {
	s := settings{layoutUnsaved: e.layoutUnsaved, bri: e.bri, rgb: e.rgb, unsaved: e.s.Unsaved, saved: e.s.Saved}
	if e.fade != nil {
		s.bri = e.fade.to
	}
	return s
}

func (e *Engine) changes() []Change {
	out := []Change{}
	if e.entry == nil {
		return out
	}
	if e.layoutChanged() {
		out = append(out, e.layoutChange())
	}
	if e.sentFrom != "" {
		out = append(out, Change{"Card configuration", "", "from " + e.sentFrom})
	}
	if !e.briOK || !e.rgbOK {
		return out
	}
	was, is := *e.entry, e.current()
	if was.bri != is.bri {
		out = append(out, Change{"Brightness", fmt.Sprintf("%d %%", percent(was.bri)), fmt.Sprintf("%d %%", percent(is.bri))})
	}
	if was.rgb != is.rgb {
		out = append(out, Change{"Colour", colorName(was.rgb), colorName(is.rgb)})
	}
	return out
}

// EnterConfig starts Configuration mode.
func (e *Engine) EnterConfig() error {
	return e.command(func() error {
		if e.entry != nil {
			return nil
		}
		if e.probe() == nil {
			return errors.New("can't configure: no card replies")
		}
		if !e.briOK || !e.rgbOK {
			return errors.New("can't configure: the wall's settings haven't been read yet")
		}
		now := e.current()
		e.entry, e.oldLayout = &now, nil
		e.forgetSent()
		return nil
	})
}

// Ways to leave Configuration mode.
const (
	LeaveKeep   = "keep"   // the changes stay until the cards lose power
	LeaveSave   = "save"   // to the cards' flash
	LeaveRevert = "revert" // back to the settings on entering
)

// LeaveConfig ends Configuration mode and any test pattern. If something
// fails it stays in Configuration mode.
func (e *Engine) LeaveConfig(how string) error {
	return e.do(func() error {
		err := e.leave(how)
		if err != nil {
			e.logf("error", "%s", capitalize(err.Error()))
		}
		e.publish()
		return err
	})
}

func (e *Engine) leave(how string) error {
	if e.entry == nil {
		return nil
	}
	if e.c == nil {
		if how == LeaveKeep {
			e.entry, e.oldLayout = nil, nil
			e.forgetSent()
			return nil
		}
		return errNotConnected
	}
	if e.s.Job != "" {
		return errBusy
	}
	e.endIdentify()
	if e.s.Pattern != "off" {
		if err := e.c.ClearTestMode(nova.AllCards); err != nil {
			return fmt.Errorf("test pattern: %w", err)
		}
		if p := e.probe(); p != nil {
			if e.readScreen(p); e.s.Pattern != "off" {
				return fmt.Errorf("the test pattern didn't end on %s", p.id())
			}
		}
	}
	switch how {
	case LeaveKeep:
	case LeaveSave:
		if err := e.save(); err != nil {
			return err
		}
	case LeaveRevert:
		if err := e.revert(*e.entry); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown way to leave: %q", how)
	}
	e.entry, e.oldLayout = nil, nil
	e.forgetSent()
	return nil
}

func (e *Engine) revert(to settings) error {
	if len(e.changes()) == 0 {
		return nil
	}
	e.fade, e.s.Fading = nil, false
	if e.layoutChanged() {
		if err := e.revertLayout(); err != nil {
			return err
		}
	}
	if to.bri != e.bri {
		if err := e.finishBrightness(to.bri); err != nil {
			return err
		}
	}
	e.s.Brightness = percent(to.bri)
	if to.rgb != e.rgb {
		if err := e.writeColor(to.rgb); err != nil {
			return err
		}
	}
	e.s.Unsaved, e.s.Saved, e.layoutUnsaved = to.unsaved, to.saved, to.layoutUnsaved
	e.logf("", "Configuration changes reverted")
	if e.sentFrom != "" {
		e.s.Unsaved, e.s.Saved = true, false
		e.logf("warn", "The cabinets keep the card configuration from %s until they are power-cycled", e.sentFrom)
	}
	return nil
}

// SetColor sets the red, green and blue brightness of the whole wall.
func (e *Engine) SetColor(v nova.RGB) error {
	return e.command(func() error {
		if e.entry == nil {
			return errors.New("colour can only be changed in Configuration mode")
		}
		if e.rgbOK && v == e.rgb {
			return nil
		}
		from, known, last := e.rgb, e.rgbOK, e.rgbLog
		if err := e.writeColor(v); err != nil {
			return err
		}
		e.s.Unsaved, e.s.Saved = true, false
		if !known {
			return nil
		}
		// Dragging a slider makes many changes: keep them on one log line.
		if !last.IsZero() && e.now().Sub(last) < 3*time.Second {
			from = e.rgbFrom
			e.log = e.log[1:]
		}
		e.logf("", "Colour %s to %s", colorName(from), colorName(v))
		e.rgbLog, e.rgbFrom = e.now(), from
		return nil
	})
}

// SetKelvin sets a colour temperature from NovaLCT's table.
func (e *Engine) SetKelvin(k int) error {
	v, err := nova.DefaultColorTemps.Lookup(k)
	if err != nil {
		return err
	}
	return e.SetColor(v)
}

func (e *Engine) writeColor(v nova.RGB) error {
	if err := e.c.SetChannelBrightness(nova.AllCards, v); err != nil {
		return fmt.Errorf("colour: %w", err)
	}
	e.gotColor(v)
	p := e.probe()
	if p == nil {
		return nil
	}
	if got, err := e.c.ChannelBrightness(p.target()); err == nil && got != v {
		e.gotColor(got)
		return fmt.Errorf("colour didn't change: %s still reads %s", p.id(), colorName(got))
	}
	return nil
}

// SetPattern shows a test pattern (a nova.TestModeNames key), or "off".
func (e *Engine) SetPattern(name string) error {
	return e.command(func() error {
		m, ok := nova.TestModeNames[name]
		if !ok {
			return fmt.Errorf("unknown test pattern %q", name)
		}
		if e.entry == nil {
			return errors.New("test patterns are only available in Configuration mode")
		}
		if name == e.s.Pattern {
			return nil
		}
		// NovaLCT's pattern sequence also ends a blackout or freeze.
		if e.s.Screen == ScreenBlack || e.s.Screen == ScreenFreeze {
			return errors.New("return the screen to Normal before changing the test pattern")
		}
		if e.s.Job != "" {
			return errBusy
		}
		e.endIdentify()
		if err := e.c.SetTestMode(nova.AllCards, m); err != nil {
			return fmt.Errorf("test pattern: %w", err)
		}
		if p := e.probe(); p != nil {
			if e.readScreen(p); e.s.Pattern != name {
				return fmt.Errorf("the test pattern didn't change on %s", p.id())
			}
		}
		e.logf("", "Test pattern %s", name)
		return nil
	})
}
