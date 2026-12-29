package ui

import (
	"errors"

	"github.com/jim-ww/kage/ui/runtime"
)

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
	grid := a.m.Frame()
	var images []runtime.Image
	if f := a.m.lastFrame; f != nil {
		images = f.images
	}
	return runtime.Frame{Grid: grid, Mouse: a.m.mouseEnabled && a.m.width > 0, Images: images}
}

// Run is run, the program running a, and then saves the text not yet saved
// as a draft, also when run panics: draftSaveDebounce may not be over.
func (a *App) Run(run func() error) (err error) {
	defer func() { err = errors.Join(err, a.m.FlushDraft()) }()
	return run()
}
