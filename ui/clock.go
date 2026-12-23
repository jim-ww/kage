package ui

import "time"

// now is the UI's clock: what it stamps messages it composes with and
// shows things relative to (date dividers, call durations, search result
// dates, the calendar's today), swapped for a fixed clock by tests that
// compare rendered frames.
var now = time.Now
