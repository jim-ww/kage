package ui

import "github.com/jim-ww/kage/ui/runtime"

// App is a Model as a runtime.App: the program keeps it, updates it
// message by message and draws its frames.
type App struct{ m Model }

// NewApp is m to run.
func NewApp(m Model) *App { return &App{m: m} }

// Init implements runtime.App.
func (a *App) Init() Cmd { return a.m.Init() }

// Update implements runtime.App.
func (a *App) Update(msg Msg) Cmd {
	next, cmd := a.m.Update(msg)
	a.m = next.(Model)
	return cmd
}

// Frame implements runtime.App.
func (a *App) Frame() runtime.Frame {
	return runtime.Frame{Grid: a.m.drawFrame(), Mouse: a.m.mouseEnabled && a.m.width > 0}
}

// Model is the model as it is now, e.g. after the program quit.
func (a *App) Model() Model { return a.m }
