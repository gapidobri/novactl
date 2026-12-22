// NovaCTL is the desktop app: a live view and control of one LED wall.
//
//	make build    build/bin/NovaCTL.app
//	make fake     run against a simulated wall (NOVACTL_FAKE=1);
//	                 MODEL=vx1000 for one with 10 ports
package main

import (
	"context"
	"embed"
	"fmt"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"novactl/internal/wall"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	app := &App{}
	var f wall.Finder = hardware{}
	if os.Getenv("NOVACTL_FAKE") != "" {
		f = &simulated{}
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	err := wails.Run(&options.App{
		Title:            "NovaCTL",
		Width:            1440,
		Height:           880,
		MinWidth:         980,
		MinHeight:        640,
		AssetServer:      &assetserver.Options{Assets: assets},
		BackgroundColour: &options.RGBA{R: 0x1C, G: 0x1C, B: 0x1E, A: 255},
		Mac:              &mac.Options{Appearance: mac.NSAppearanceNameDarkAqua},
		OnStartup: func(uiCtx context.Context) {
			app.ctx = uiCtx
			app.engine = wall.New(f, wall.DefaultTiming, func() { runtime.EventsEmit(uiCtx, "changed") })
			app.engine.OnLevel = func(p float64) { runtime.EventsEmit(uiCtx, "level", p) }
			go func() { defer close(done); app.engine.Run(ctx) }()
		},
		// Quitting never changes the wall: a blackout stays black.
		OnShutdown: func(context.Context) { stop(); <-done },
		Bind:       []any{app},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "NovaCTL:", err)
		os.Exit(1)
	}
}
