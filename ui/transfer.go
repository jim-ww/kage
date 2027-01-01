package ui

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/jim-ww/kage/ui/runtime"
)

// progressReader wraps an io.Reader, calling onProgress after every Read
// with cumulative bytes read so far and the (already-known) total. Mirrors
// xmpp.progressReader (upload side) - kept as a separate copy rather than a
// shared package since ui must never import xmpp (see CLAUDE.md), and this
// is a handful of lines.
type progressReader struct {
	io.Reader
	total      int64
	sent       int64
	onProgress func(sent, total int64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.Reader.Read(b)
	p.sent += int64(n)
	if p.onProgress != nil {
		p.onProgress(p.sent, p.total)
	}
	return n, err
}

// transferProgressChanMsg wraps a FileTransferProgressMsg together with the
// channel it came from, so the Update handler can re-issue
// listenForTransferChan to keep draining further messages from the same
// transfer. The transfer's own terminal message (openResultMsg/
// saveResultMsg) is sent on the same channel but isn't wrapped this way, so
// listening naturally stops once it arrives - see listenForTransferChan.
type transferProgressChanMsg struct {
	FileTransferProgressMsg
	ch chan Msg
}

// startTransfer runs work in the background: its progress, sent on ch, then
// its result are the messages of the Cmd (see listenForTransferChan).
func startTransfer(work func(ch chan Msg) Msg) Cmd {
	ch := make(chan Msg, 8)
	go func() {
		ch <- runtime.Guard(func() Msg { return work(ch) })
	}()
	return listenForTransferChan(ch)
}

// listenForTransferChan returns a Cmd that reads exactly one message off ch
// and returns it verbatim. Used by a download's Cmd to drain a
// background goroutine's progress + terminal messages one at a time into
// the UI update loop, since a Cmd can otherwise only ever return a
// single message.
func listenForTransferChan(ch chan Msg) Cmd {
	return func() Msg {
		return <-ch
	}
}

// throttledProgressSender returns an onProgress func (sent, total int64)
// that sends a transferProgressChanMsg on ch at most once per whole
// percentage point, so a large download doesn't flood the channel with a
// message per 32KB read. Drops (rather than blocks on) a full channel - the
// next percentage change will likely get through.
func throttledProgressSender(ch chan Msg, id, label string) func(sent, total int64) {
	lastPercent := -1
	var lastSent int64
	return func(sent, total int64) {
		if total > 0 {
			percent := int(sent * 100 / total)
			if percent == lastPercent {
				return
			}
			lastPercent = percent
		} else {
			// Total unknown (e.g. chunked transfer-encoding, no
			// Content-Length): percent-based throttling never fires, so
			// throttle by raw bytes instead - otherwise no progress is ever
			// reported and the transfer looks stalled until it completes.
			const step = 256 * 1024
			if sent-lastSent < step {
				return
			}
			lastSent = sent
		}
		select {
		case ch <- transferProgressChanMsg{FileTransferProgressMsg{ID: id, Label: label, Sent: sent, Total: total}, ch}:
		default:
		}
	}
}

// startOpen begins opening target unless a download of the same URL is
// already in flight - mashing the open key/button before the first press's
// download finishes would otherwise fire off a duplicate concurrent
// download of the same file for no benefit (the first one already
// satisfies both presses). A plain link/local path never downloads (see
// openWithXDGOpen), so those aren't tracked or deduped - only re-launching
// the browser on it, which is harmless.
func (m *Model) startOpen(target string, isAttachment bool) Cmd {
	if isXMPPLink(target) {
		return m.openXMPPLink(target)
	}
	chat, _ := m.currentChat()
	downloads := opensViaDownload(target, isAttachment)
	if m.webProxy() != "" {
		switch {
		case !downloads && !filepath.IsAbs(target):
			return copyLink(target)
		case opensAroundProxy(attachmentDisplayName(target)):
			return m.showNotification("not opened: its program could go online around the proxy; save it instead")
		}
	}
	if !downloads {
		return openWithXDGOpen(m.webRoute(), target, isAttachment, chat.Address)
	}
	if m.downloadsInFlight[target] {
		return nil
	}
	if m.downloadsInFlight == nil {
		m.downloadsInFlight = make(map[string]bool)
	}
	m.downloadsInFlight[target] = true
	delete(m.finishedTransfers, target)
	m.seedTransferProgress(target, "opening "+attachmentDisplayName(target))
	return openWithXDGOpen(m.webRoute(), target, isAttachment, chat.Address)
}

// startSave begins downloading target to the downloads directory unless a
// download of the same URL is already in flight - see startOpen.
func (m *Model) startSave(target string) Cmd {
	if m.downloadsInFlight[target] {
		return nil
	}
	if m.downloadsInFlight == nil {
		m.downloadsInFlight = make(map[string]bool)
	}
	m.downloadsInFlight[target] = true
	delete(m.finishedTransfers, target)
	m.seedTransferProgress(target, "downloading "+attachmentDisplayName(target))
	chat, _ := m.currentChat()
	return saveURLToDownloads(m.webRoute(), target, chat.Address)
}

// startSaveAs begins downloading target to the user-chosen dest path (from
// the "save as" prompt) unless a download of the same URL is already in
// flight - see startOpen.
func (m *Model) startSaveAs(target, dest string) Cmd {
	if m.downloadsInFlight[target] {
		return nil
	}
	if m.downloadsInFlight == nil {
		m.downloadsInFlight = make(map[string]bool)
	}
	m.downloadsInFlight[target] = true
	delete(m.finishedTransfers, target)
	m.seedTransferProgress(target, "downloading "+attachmentDisplayName(target))
	chat, _ := m.currentChat()
	return saveURLToPath(m.webRoute(), target, dest, chat.Address)
}

// seedTransferProgress adds a 0/0 progress entry for target the instant a
// download/open is kicked off, so renderTransferLines shows "<label>... 0 B"
// right away instead of staying blank through the connect/TLS-handshake/
// headers phase - the actual download goroutine doesn't get to report
// progress until http.Client.Do returns, which on a slow link can otherwise
// leave the user with zero feedback for a long time. clearTransfer/
// setTransferProgress's finishedTransfers guard makes this safe even if
// the real download outruns and finishes before this seed would matter.
func (m *Model) seedTransferProgress(target, label string) {
	m.setTransferProgress(FileTransferProgressMsg{ID: target, Label: label, Sent: 0, Total: 0})
}

// setTransferProgress upserts a transfer's progress, tracking insertion
// order (transferOrder) separately so renderTransferLines has a stable,
// start-order rendering instead of Go's randomized map iteration. A no-op if
// the transfer's terminal result message already arrived - progress and the
// terminal message travel over separate channels (IPC broadcast vs. direct
// RPC return) with no ordering guarantee, so a late progress event (e.g. the
// final 100%) can otherwise arrive after clearTransfer and resurrect an
// entry that will never be cleared again.
func (m *Model) setTransferProgress(msg FileTransferProgressMsg) {
	if m.finishedTransfers[msg.ID] {
		return
	}
	if m.transfers == nil {
		m.transfers = make(map[string]FileTransferProgressMsg)
	}
	if _, exists := m.transfers[msg.ID]; !exists {
		m.transferOrder = append(m.transferOrder, msg.ID)
	}
	m.transfers[msg.ID] = msg
	if m.transferRates == nil {
		m.transferRates = make(map[string]*transferRate)
	}
	r := m.transferRates[msg.ID]
	if r == nil {
		r = &transferRate{}
		m.transferRates[msg.ID] = r
	}
	r.add(time.Now(), msg.Sent)
}

// clearTransfer removes a finished transfer (its terminal result message
// arrived) so it stops being rendered, and marks its ID as finished so a
// late-arriving progress message can't resurrect it - see setTransferProgress.
func (m *Model) clearTransfer(id string) {
	if m.finishedTransfers == nil {
		m.finishedTransfers = make(map[string]bool)
	}
	m.finishedTransfers[id] = true
	delete(m.transferRates, id)
	if _, ok := m.transfers[id]; !ok {
		return
	}
	delete(m.transfers, id)
	for i, k := range m.transferOrder {
		if k == id {
			m.transferOrder = append(m.transferOrder[:i], m.transferOrder[i+1:]...)
			break
		}
	}
}

// mostRecentUploadTransfer returns the ID (local file path) of the
// most-recently-started still-in-flight upload transfer, if any — used by
// the Backspace-cancels-upload key handler in update_keys.go. Uploads and
// downloads share m.transfers with no direction field on the message itself
// (see FileTransferProgressMsg), so this identifies an upload the same way
// renderTransferLines' wording does: by its "uploading " Label prefix set at
// the call site (adapter.progressCallback).
func (m *Model) mostRecentUploadTransfer() (id string, ok bool) {
	for i := len(m.transferOrder) - 1; i >= 0; i-- {
		id := m.transferOrder[i]
		if strings.HasPrefix(m.transfers[id].Label, "uploading ") {
			return id, true
		}
	}
	return "", false
}

// TransferPart is a part of a transfer's progress line, hideable in
// config.
type TransferPart string

// TransferPart values.
const (
	TransferBar      TransferPart = "bar"
	TransferPercent  TransferPart = "percent"
	TransferSpeed    TransferPart = "speed"
	TransferTimeLeft TransferPart = "time_left"
)

// Valid reports whether p is one of the TransferPart values.
func (p TransferPart) Valid() bool {
	switch p {
	case TransferBar, TransferPercent, TransferSpeed, TransferTimeLeft:
		return true
	}
	return false
}

// transferBarWidth is the fixed width (in characters) of the "[####----]"
// portion of a rendered transfer line.
const transferBarWidth = 16

// renderTransferLines returns one progress line per active transfer, in the
// order each one started, or nil if none are active.
func (m Model) renderTransferLines() []string {
	if len(m.transferOrder) == 0 {
		return nil
	}
	lines := make([]string, 0, len(m.transferOrder))
	for _, id := range m.transferOrder {
		tp, ok := m.transfers[id]
		if !ok {
			continue
		}
		var rate float64
		if r := m.transferRates[id]; r != nil {
			rate = r.speed()
		}
		lines = append(lines, formatTransferLine(tp, rate, m.transferHidden))
	}
	return lines
}

// formatTransferLine renders one transfer as "<label> [####----] NN% ·
// <speed> · <time> left", or "<label>... <bytes> · <speed>" while the
// total size isn't known yet (e.g. a download before the response headers
// arrive). rate is bytes a second, 0 while unknown; the parts in hidden
// are left out.
func formatTransferLine(tp FileTransferProgressMsg, rate float64, hidden map[TransferPart]bool) string {
	line := tp.Label
	if tp.Total <= 0 {
		line += "... " + humanBytes(tp.Sent)
	} else {
		percent := min(int(tp.Sent*100/tp.Total), 100)
		if !hidden[TransferBar] {
			line += " " + renderProgressBar(percent, transferBarWidth)
		}
		if !hidden[TransferPercent] {
			line += fmt.Sprintf(" %3d%%", percent)
		}
	}
	if rate <= 0 {
		return line
	}
	if !hidden[TransferSpeed] {
		line += " · " + humanBytes(int64(rate)) + "/s"
	}
	if left := tp.Total - tp.Sent; tp.Total > 0 && left > 0 && !hidden[TransferTimeLeft] {
		line += " · " + formatTimeLeft(time.Duration(float64(left)/rate*float64(time.Second))) + " left"
	}
	return line
}

// formatTimeLeft is d as "m:ss", or "h:mm:ss" from an hour up.
func formatTimeLeft(d time.Duration) string {
	secs := int64(d.Round(time.Second) / time.Second)
	if secs >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", secs/3600, secs/60%60, secs%60)
	}
	return fmt.Sprintf("%d:%02d", secs/60, secs%60)
}

// rateWindow is how far back a transfer's speed is measured over.
const rateWindow = 5 * time.Second

// transferRate measures a transfer's speed from its progress reports.
type transferRate struct {
	samples []rateSample
}

type rateSample struct {
	at   time.Time
	sent int64
}

// add records sent bytes at, dropping reports older than rateWindow but
// the newest of those, which the window is measured from.
func (r *transferRate) add(at time.Time, sent int64) {
	r.samples = append(r.samples, rateSample{at, sent})
	for len(r.samples) > 2 && at.Sub(r.samples[1].at) >= rateWindow {
		r.samples = r.samples[1:]
	}
}

// speed is bytes a second over the window, 0 until it spans a second.
func (r *transferRate) speed() float64 {
	if len(r.samples) < 2 {
		return 0
	}
	first, last := r.samples[0], r.samples[len(r.samples)-1]
	dt := last.at.Sub(first.at)
	if dt < time.Second || last.sent < first.sent {
		return 0
	}
	return float64(last.sent-first.sent) / dt.Seconds()
}

// renderProgressBar draws a "[####----]" bar, ASCII-only so it renders
// correctly in every terminal (same reasoning as plainFileIcons).
func renderProgressBar(percent, width int) string {
	if width < 1 {
		width = 1
	}
	filled := width * percent / 100
	if filled > width {
		filled = width
	}
	if filled < 0 {
		filled = 0
	}
	return "[" + strings.Repeat("#", filled) + strings.Repeat("-", width-filled) + "]"
}

// humanBytes formats a byte count as e.g. "512 B", "3.1 KB", "22.4 MB".
func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// transferHiddenSet is parts, as a set.
func transferHiddenSet(parts []TransferPart) map[TransferPart]bool {
	set := make(map[TransferPart]bool, len(parts))
	for _, p := range parts {
		set[p] = true
	}
	return set
}
