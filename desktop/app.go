package main

import (
	"fmt"
	"time"

	"novactl/internal/nova"
	"novactl/internal/wall"
)

// App is what the frontend can call. Failed commands also appear in the log.
type App struct{ engine *wall.Engine }

func (a *App) State() wall.State { return a.engine.State() }

// History returns the cards' recent "temp" or "volt" readings.
func (a *App) History(kind string) wall.History {
	temp, volt := a.engine.Histories()
	if kind == "volt" {
		return volt
	}
	return temp
}

func (a *App) Rescan()        { a.engine.Rescan() }
func (a *App) Pick(id string) { a.engine.Pick(id) }

// SetBrightness changes the level, taking msPerPercent for each percent of
// change; 0 is at once.
func (a *App) SetBrightness(percent, msPerPercent int) error {
	return a.engine.SetBrightness(percent, time.Duration(msPerPercent)*time.Millisecond)
}

func (a *App) SetScreen(mode string) error { return a.engine.SetScreen(mode) }
func (a *App) Save() error                 { return a.engine.Save() }

// Configuration mode.

func (a *App) EnterConfig() error           { return a.engine.EnterConfig() }
func (a *App) LeaveConfig(how string) error { return a.engine.LeaveConfig(how) }
func (a *App) SetKelvin(k int) error        { return a.engine.SetKelvin(k) }
func (a *App) SetPattern(name string) error { return a.engine.SetPattern(name) }

// SetLayout takes rows of cabinets, each with its port and place in the
// port's cabling order, from 1.
func (a *App) SetLayout(grid [][]nova.Slot) error { return a.engine.SetLayout(grid) }

// SetColor takes 0-255 for each channel.
func (a *App) SetColor(r, g, b int) error {
	for _, v := range []int{r, g, b} {
		if v < 0 || v > 255 {
			return fmt.Errorf("colour %d / %d / %d is out of range", r, g, b)
		}
	}
	return a.engine.SetColor(nova.RGB{R: byte(r), G: byte(g), B: byte(b)})
}
