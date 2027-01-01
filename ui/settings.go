package ui

import (
	"strconv"
	"strings"

	"github.com/jim-ww/kage/ui/ansi"
	"github.com/jim-ww/kage/ui/event"
	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/modal"
	"github.com/jim-ww/kage/ui/sty"
	"github.com/jim-ww/kage/ui/zone"
)

// The settings screen: everything that is set up rather than done in a
// chat, in two tabs by whose it is - the current account's, and kage's own
// - each a list of groups of rows showing what's set now. Picking a row
// opens what changes it on top of the screen, which shows again, up to
// date, once that closes; a row that only flips a setting flips it. Reached
// by the account bar's gear button and the AccountMenu key.

// settingsModalID finds the open settings screen, to keep it up to date.
const settingsModalID = "settings"

// The settings screen's tabs, in order.
const (
	settingsTabAccount = iota
	settingsTabApp
)

var settingsTabTitles = []string{"Account", "App"}

// settingsRow is one row of a settings page: what it's about, what's set
// now ("" for nothing to show), and what picking it does. A row that opens
// something (a menu, a screen, a prompt) ends in "›"; one that takes
// effect at once, or asks first, doesn't. A row with no run is a note,
// passed over by the cursor.
type settingsRow struct {
	label, value string
	// now marks a row that takes effect when picked: a setting flipped, or
	// a yes/no question asked first.
	now bool
	// danger marks a row whose action can't be undone; it asks first.
	danger bool
	run    func(m *Model) Cmd
}

// opens reports whether picking the row opens something, which "›" says.
func (r settingsRow) opens() bool { return r.run != nil && !r.now && !r.danger }

// settingsSection is a titled group of rows.
type settingsSection struct {
	title string
	rows  []settingsRow
}

// settingsMaxWidth is the widest a settings page's rows get.
const settingsMaxWidth = 64

// settingsPick is what a settings page acts with when a row is picked.
type settingsPick struct{ run func(m *Model) Cmd }

// settingsPage is one tab of the settings screen: its sections, a row of
// which is under the cursor.
type settingsPage struct {
	sections []settingsSection
	styles   *uiStyles

	cursor int // index into rows()
	hover  int // index into rows() under the pointer, or -1
	width  int
	zone   *zone.Manager
	id     string
}

func newSettingsPage(styles *uiStyles) *settingsPage {
	return &settingsPage{styles: styles, hover: -1}
}

// settingsLine is one line of a page: a section's title, a row, or blank.
type settingsLine struct {
	title string
	row   *settingsRow
	pick  int // the row's index into rows(), -1 for a note or no row
}

// lines lays the page out: sections apart by a blank line, each under its
// title.
func (p *settingsPage) lines() []settingsLine {
	var out []settingsLine
	pick := 0
	for i := range p.sections {
		s := &p.sections[i]
		if i > 0 {
			out = append(out, settingsLine{pick: -1})
		}
		if s.title != "" {
			out = append(out, settingsLine{title: s.title, pick: -1})
		}
		for j := range s.rows {
			l := settingsLine{row: &s.rows[j], pick: -1}
			if s.rows[j].run != nil {
				l.pick = pick
				pick++
			}
			out = append(out, l)
		}
	}
	return out
}

// rows is the rows that can be picked, in order.
func (p *settingsPage) rows() []*settingsRow {
	var out []*settingsRow
	for i := range p.sections {
		for j := range p.sections[i].rows {
			if p.sections[i].rows[j].run != nil {
				out = append(out, &p.sections[i].rows[j])
			}
		}
	}
	return out
}

// setSections replaces what the page shows, the cursor staying on the row
// it was on where that row is still there.
func (p *settingsPage) setSections(sections []settingsSection) {
	var at string
	if rows := p.rows(); p.cursor < len(rows) {
		at = rows[p.cursor].label
	}
	p.sections = sections
	rows := p.rows()
	for i, r := range rows {
		if r.label == at {
			p.cursor = i
			return
		}
	}
	p.cursor = max(0, min(p.cursor, len(rows)-1))
}

func (p *settingsPage) rowID(i int) string { return p.id + "-row-" + strconv.Itoa(i) }

func (p *settingsPage) rowAt(msg event.MouseMsg) int {
	if p.zone == nil {
		return -1
	}
	for i := range p.rows() {
		if p.zone.Get(p.rowID(i)).InBounds(msg) {
			return i
		}
	}
	return -1
}

func (p *settingsPage) Update(msg Msg) (Cmd, modal.Outcome) {
	rows := p.rows()
	if len(rows) == 0 {
		return nil, modal.Continue
	}
	switch msg := msg.(type) {
	case keyname.Key:
		// Letters by physical key, as menus match them.
		switch s := keyname.Of(msg); {
		case s == "up" || s == "ctrl+k" || matchesLetter(msg, 'k'):
			p.cursor = max(0, p.cursor-1)
		case s == "down" || s == "ctrl+j" || matchesLetter(msg, 'j'):
			p.cursor = min(len(rows)-1, p.cursor+1)
		case s == "home" || matchesLetter(msg, 'g'):
			p.cursor = 0
		case s == "end" || matchesLetter(msg, 'G'):
			p.cursor = len(rows) - 1
		case s == "enter" || s == "right" || matchesLetter(msg, 'l'):
			return nil, modal.Act(settingsPick{rows[p.cursor].run})
		}
	case event.MouseMotion:
		p.hover = p.rowAt(msg)
	case event.MouseClick:
		if i := p.rowAt(msg); i >= 0 && msg.Button == event.MouseLeft {
			p.cursor = i
			return nil, modal.Act(settingsPick{rows[i].run})
		}
	}
	return nil, modal.Continue
}

func (p *settingsPage) View() string {
	colors := p.styles.colors
	width := p.width
	if width <= 0 {
		width = p.PreferredWidth()
	}
	// Values stay within reach of their labels on a wide screen.
	width = min(width, settingsMaxWidth)
	titleStyle := sty.NewStyle().Foreground(colors.accentCyan).Bold(true)
	labelStyle := sty.NewStyle().Foreground(colors.themFg)
	valueStyle := sty.NewStyle().Foreground(colors.textMuted)
	noteStyle := sty.NewStyle().Foreground(colors.textMuted)
	cursorStyle := onAccent(colors.accentCyan)
	hoverStyle := sty.NewStyle().Foreground(colors.accentCyan)

	lines := p.lines()
	out := make([]string, len(lines))
	for i, l := range lines {
		switch {
		case l.title != "":
			out[i] = titleStyle.Render(truncateText(l.title, width))
		case l.row != nil:
			out[i] = p.renderRow(l, width, labelStyle, valueStyle, noteStyle, cursorStyle, hoverStyle)
		}
	}
	return strings.Join(out, "\n")
}

// renderRow is one row, its label left and its value right: the whole
// width, so the cursor's bar and the row's click target span it.
func (p *settingsPage) renderRow(l settingsLine, width int, label, value, note, cursor, hover sty.Style) string {
	row := l.row
	const indent = "  "
	right := row.value
	switch {
	case row.opens() && right != "":
		right += " ›"
	case row.opens():
		right = "›"
	}
	room := max(1, width-len(indent)-sty.Width(right)-2)
	text := truncateText(row.label, room)
	gap := max(1, width-len(indent)-sty.Width(text)-sty.Width(right))
	if w := len(indent) + sty.Width(text) + gap + sty.Width(right); w > width {
		right = truncateText(right, max(0, sty.Width(right)-(w-width)))
	}

	switch {
	case l.pick >= 0 && l.pick == p.cursor:
		line := cursor.Render(indent + text + strings.Repeat(" ", gap) + right)
		if p.zone != nil {
			line = p.zone.Mark(p.rowID(l.pick), line)
		}
		return line
	case row.run == nil:
		return indent + note.Render(text) + strings.Repeat(" ", gap) + note.Render(right)
	}
	labelStyle := label
	if row.danger {
		labelStyle = p.styles.popupDanger
	}
	if l.pick == p.hover {
		labelStyle = hover
	}
	line := indent + labelStyle.Render(text) + strings.Repeat(" ", gap) + value.Render(right)
	if p.zone != nil {
		line = p.zone.Mark(p.rowID(l.pick), line)
	}
	return line
}

// truncateText cuts s to width columns with an ellipsis.
func truncateText(s string, width int) string {
	if sty.Width(s) <= width {
		return s
	}
	if width <= 0 {
		return ""
	}
	return ansi.Truncate(s, width, "…")
}

func (p *settingsPage) SetSize(width, _ int) { p.width = width }

func (p *settingsPage) PreferredWidth() int {
	w := 40
	for _, s := range p.sections {
		w = max(w, sty.Width(s.title))
		for _, r := range s.rows {
			w = max(w, 2+sty.Width(r.label)+4+sty.Width(r.value)+2)
		}
	}
	return w
}

func (p *settingsPage) Bind(z *zone.Manager, id string) { p.zone, p.id = z, id }

// CursorLine is the cursor's row's line, kept in view as the screen
// scrolls.
func (p *settingsPage) CursorLine() int {
	for i, l := range p.lines() {
		if l.pick == p.cursor {
			return i
		}
	}
	return 0
}

func (p *settingsPage) Hints() []modal.Hint {
	if len(p.rows()) == 0 {
		return nil
	}
	return []modal.Hint{modal.KeyHint(keyname.Key{Code: keyname.KeyEnter}, "open")}
}

// settingsBody is the settings screen's body: its tabs, one page each.
type settingsBody struct {
	*modal.Tabs
	pages []*settingsPage
	// accountIdx is the account the Account tab is about: the one in use
	// when the screen opened, until another is picked there - which
	// leaves the chats alone.
	accountIdx int
}

// openSettings opens the settings screen on tab, about the account in
// use, or brings it to tab if it's open already.
func (m *Model) openSettings(tab int) Cmd { return m.openSettingsFor(m.currentAccount, tab) }

// openSettingsFor opens the settings screen on tab, its Account tab about
// account idx.
func (m *Model) openSettingsFor(idx, tab int) Cmd {
	if md := m.modals.Find(settingsModalID); md != nil {
		if body, ok := md.Body.(*settingsBody); ok && m.modals.Top() == md {
			body.accountIdx = idx
			m.fillSettings(md, body)
			return body.Select(tab)
		}
	}
	if _, ok := m.accountAt(idx); !ok {
		tab = settingsTabApp
	}
	body := &settingsBody{accountIdx: idx}
	tabs := make([]modal.Tab, len(settingsTabTitles))
	for i, title := range settingsTabTitles {
		page := newSettingsPage(m.styles)
		body.pages = append(body.pages, page)
		tabs[i] = modal.Tab{Title: title, Body: page}
	}
	body.Tabs = modal.NewTabs(tabs...)
	body.Tabs.Styles = tabStyles(m.styles.colors)
	md := &modal.Modal[*Model]{
		ID:   settingsModalID,
		Fill: true,
		Body: body,
		OnAct: func(m *Model, v any) Cmd {
			if pick, ok := v.(settingsPick); ok && pick.run != nil {
				return pick.run(m)
			}
			return nil
		},
	}
	m.fillSettings(md, body)
	cmd := m.openModal(md)
	return Batch(cmd, body.Select(tab))
}

// refreshSettings brings the settings screen, if open, up to date with
// what it shows - an account's status changed, another account picked.
func (m *Model) refreshSettings() {
	m.refreshChatPage()
	md := m.modals.Find(settingsModalID)
	if md == nil {
		return
	}
	if body, ok := md.Body.(*settingsBody); ok {
		m.fillSettings(md, body)
	}
}

func (m *Model) fillSettings(md *modal.Modal[*Model], body *settingsBody) {
	md.Title = "Settings"
	if _, ok := m.accountAt(body.accountIdx); !ok {
		// Removed: the account in use, else any left.
		body.accountIdx = m.currentAccount
		if _, ok := m.accountAt(body.accountIdx); !ok {
			if active := m.activeAccounts(); len(active) > 0 {
				body.accountIdx = active[0]
			}
		}
	}
	body.pages[settingsTabAccount].setSections(m.accountSettings(body.accountIdx))
	body.pages[settingsTabApp].setSections(m.appSettings())
}

// settingsAccount is the account in use, false for none.
func (m *Model) settingsAccount() (Account, bool) { return m.accountAt(m.currentAccount) }

// accountAt is account idx, false for none or one removed.
func (m Model) accountAt(idx int) (Account, bool) {
	if idx < 0 || idx >= len(m.accounts) || m.accounts[idx].Removed {
		return Account{}, false
	}
	return m.accounts[idx], true
}

// noAccountSettings is the Account tab's content without an account.
func noAccountSettings() []settingsSection {
	return []settingsSection{{rows: []settingsRow{
		{label: "Add an account", run: (*Model).openAddAccount},
	}}}
}

// The rows for trusting our own devices and keys, as a message from one
// names them too (see untrustedSender).
const (
	verifyOwnDevices     = "Verify your other devices"
	copyKeyLinkLabel     = "Copy your address with your keys"
	verifyOwnOpenPGPKeys = "Verify your other OpenPGP keys"
)

// accountSettings is the Account tab for account idx, headed by which
// account it is - with several, a row picking another: the account, its
// encryption, signing in, and removing it.
func (m *Model) accountSettings(idx int) []settingsSection {
	acct, ok := m.accountAt(idx)
	if !ok {
		return noAccountSettings()
	}
	first := "no"
	if idx == m.defaultAccount {
		first = "yes"
	}
	head := settingsSection{title: acct.NameWithJID()}
	if len(m.activeAccounts()) > 1 {
		head = settingsSection{rows: []settingsRow{{label: "Account", value: acct.NameWithJID() + " ▾", now: true, run: (*Model).openSettingsAccountPicker}}}
	}
	encryption := []settingsRow{
		{label: "This account's devices", run: func(m *Model) Cmd { return m.openDeviceListFor(idx) }},
		{label: verifyOwnDevices, run: func(m *Model) Cmd {
			return m.openDeviceTrust(idx, m.accounts[idx].Name, "Your devices")
		}},
		{label: copyKeyLinkLabel, now: true, run: func(m *Model) Cmd { return m.copyKeyLink(idx) }},
	}
	if m.useGPG {
		encryption = append(encryption, settingsRow{label: verifyOwnOpenPGPKeys, run: func(m *Model) Cmd {
			return m.openOpenPGPKeys(idx, m.accounts[idx].Name, "Your other keys")
		}})
	}
	return []settingsSection{
		head,
		{rows: []settingsRow{
			{label: "Status", value: acct.StatusText(), run: func(m *Model) Cmd { return m.actionOpenAccountStatusMenu(idx) }},
			{label: "Avatar", run: func(m *Model) Cmd { return m.openAvatarMenuFor(idx) }},
			{label: "Profile", run: func(m *Model) Cmd { return m.openProfile(idx) }},
			{label: "Contacts", run: func(m *Model) Cmd { return m.openContactManagerFor(idx) }},
			{label: "Open first at start", value: first, now: true, run: func(m *Model) Cmd { return m.actionToggleDefaultAccount(idx) }},
		}},
		{title: "Encryption", rows: encryption},
		{title: "Sign-in", rows: []settingsRow{
			{label: "Change password", run: func(m *Model) Cmd { return m.openAccountPassword(idx) }},
		}},
		{title: "Danger zone", rows: []settingsRow{
			{label: "Remove from kage, keeping history", danger: true, run: func(m *Model) Cmd { return m.actionRemoveAccount(idx) }},
			{label: "Delete account from server", danger: true, run: func(m *Model) Cmd { return m.actionDeleteAccount(idx) }},
		}},
	}
}

// appSettings is the App tab: what's kage's, for every account.
func (m *Model) appSettings() []settingsSection {
	calls := []settingsRow{{label: "Microphone and speaker", run: (*Model).requestAudioDevices}}
	if m.call != nil {
		calls = append(calls, settingsRow{label: "Video quality", value: videoQualityLabel(m.call.videoQuality), run: (*Model).openVideoQualityPicker})
	}
	return []settingsSection{
		{title: "Accounts", rows: []settingsRow{
			{label: "Add an account", run: (*Model).openAddAccount},
		}},
		{title: "Local storage", rows: []settingsRow{
			{label: "Storage password", run: (*Model).openChangePasswordPopup},
			{label: "Lock kage", now: true, run: (*Model).lockNow},
			{label: "Wipe password", run: (*Model).openWipePassword},
			{label: "Rotate storage key", now: true, run: (*Model).confirmRotateStorageKey},
		}},
		{title: "Calls", rows: calls},
		{title: "Help", rows: []settingsRow{
			{label: "Key bindings", run: (*Model).openHelp},
		}},
	}
}

// activeAccounts is the indices of the accounts not removed.
func (m Model) activeAccounts() []int {
	var out []int
	for i, a := range m.accounts {
		if !a.Removed {
			out = append(out, i)
		}
	}
	return out
}

// openSettingsAccountPicker picks which account the settings screen's
// Account tab is about, each with its status and unread messages, or adds
// one. The chats stay on the account in use.
func (m *Model) openSettingsAccountPicker() Cmd {
	md := m.modals.Find(settingsModalID)
	if md == nil {
		return nil
	}
	body := md.Body.(*settingsBody)
	var items []contextMenuItem
	for _, i := range m.activeAccounts() {
		label := "  " + m.accounts[i].NameWithJID()
		if i == body.accountIdx {
			label = "✓ " + m.accounts[i].NameWithJID()
		}
		label += " · " + m.accounts[i].StatusText()
		if n := m.accountUnread(i); n > 0 {
			label += " (" + strconv.Itoa(n) + ")"
		}
		items = append(items, contextMenuItem{label: label, run: func(m *Model) Cmd {
			body.accountIdx = i
			m.fillSettings(md, body)
			return nil
		}})
	}
	items = append(items, contextMenuItem{label: "+ Add account", key: 'a', run: (*Model).openAddAccount})
	m.openContextMenu("Account", items)
	return nil
}

// accountUnread is how many messages arrived in account idx's chats that
// nobody has read yet, muted chats aside.
func (m Model) accountUnread(idx int) int {
	if idx < 0 || idx >= len(m.accounts) {
		return 0
	}
	n := 0
	for _, c := range m.accounts[idx].Chats {
		if !c.Muted && c.Unread > 0 {
			n += c.Unread
		}
	}
	return n
}

// otherAccountsUnread is accountUnread summed over every account but the
// current one.
func (m Model) otherAccountsUnread() int {
	n := 0
	for _, i := range m.activeAccounts() {
		if i != m.currentAccount {
			n += m.accountUnread(i)
		}
	}
	return n
}

// tabStyles are tabs in the theme's colours: the showing one a solid
// accent block, the others on a button's.
func tabStyles(colors uiColors) modal.TabStyles {
	if !colors.tinted {
		// No background to blend a button's from: the border's colour,
		// reversed, is a block too.
		return modal.TabStyles{
			Active:   onAccent(colors.accentCyan).Bold(true),
			Inactive: sty.NewStyle().Foreground(colors.borderD).Reverse(true),
			Hover:    onAccent(colors.accentCyan),
		}
	}
	return modal.TabStyles{
		Active:   onAccent(colors.accentCyan).Bold(true),
		Inactive: sty.NewStyle().Foreground(colors.themFg).Background(colors.buttonBg),
		Hover:    sty.NewStyle().Foreground(colors.accentCyan).Background(colors.buttonBg),
	}
}
