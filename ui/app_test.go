package ui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jim-ww/kage/ui/runtime"
)

// TestTypedTextSavedHoweverItEnds: text typed just before the program ends
// is saved as a draft, also when it ends in a panic; what can't be is told.
func TestTypedTextSavedHoweverItEnds(t *testing.T) {
	broken := errors.New("the terminal is gone")
	typed := func(t *testing.T) (*App, *failingDrafts) {
		d, f := startDrafts(t)
		f.err = nil
		d.typ("last words")
		return NewApp(d.m), f
	}
	for name, end := range map[string]error{"quit": nil, "failed": broken} {
		t.Run(name, func(t *testing.T) {
			app, f := typed(t)
			if err := app.Run(func() error { return end }); !errors.Is(err, end) {
				t.Errorf("err = %v, want %v", err, end)
			}
			if f.saved["ben@x.test"] != "last words" {
				t.Errorf("saved %q", f.saved)
			}
		})
	}
	t.Run("panicked", func(t *testing.T) {
		app, f := typed(t)
		func() {
			defer func() {
				if r := recover(); r != "bug" {
					t.Errorf("recovered %v, want the panic to go on", r)
				}
			}()
			_ = app.Run(func() error { panic("bug") })
		}()
		if f.saved["ben@x.test"] != "last words" {
			t.Errorf("saved %q", f.saved)
		}
	})
	t.Run("not saved", func(t *testing.T) {
		app, f := typed(t)
		f.err = errors.New("disk full")
		if err := app.Run(func() error { return nil }); err == nil || !strings.Contains(err.Error(), "disk full") {
			t.Errorf("err = %v, want why it wasn't saved", err)
		}
	})
}

// TestTransferPanicHandedOn: a panic in a download is a message, the one
// runtime.Guard has the program panic with, instead of killing the process.
func TestTransferPanicHandedOn(t *testing.T) {
	crash := func() Msg { panic("bad picture") }
	msg := startTransfer(func(chan Msg) Msg { return crash() })()
	if want := runtime.Guard(crash); fmt.Sprintf("%T", msg) != fmt.Sprintf("%T", want) || !strings.Contains(fmt.Sprint(msg), "bad picture") {
		t.Errorf("handed on %T %v, want a %T", msg, msg, want)
	}
}
