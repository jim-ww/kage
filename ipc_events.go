package main

import (
	"log/slog"
	"reflect"

	"github.com/jim-ww/kage/ipc"
	"github.com/jim-ww/kage/ui"
)

// broadcast pushes ev to every attached TUI. ev must be one of events.
func broadcast(srv *ipc.Server, ev ui.Msg) {
	if srv == nil {
		return
	}
	if !isEvent[reflect.TypeOf(ev)] {
		slog.Error("broadcasting an unregistered event, dropped", "type", reflect.TypeOf(ev))
		return
	}
	srv.Broadcast(ev)
}
