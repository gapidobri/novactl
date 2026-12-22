package main

import (
	"time"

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
