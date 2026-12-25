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
// chat - the current account's settings, its encryption, and kage's own -
// in tabs, each a list of groups of rows showing what's set now. Picking a
// row opens what changes it on top of the screen, which shows again, up to
// date, once that closes. Reached by the account bar's gear button and the
// AccountMenu key.

// settingsModalID finds the open settings screen, to keep it up to date.
const settingsModalID = "settings"

// The settings screen's tabs, in order.
const (
	settingsTabAccount = iota
	settingsTabPrivacy
	settingsTabApp
)

var settingsTabTitles = []string{"Account", "Privacy", "App"}

// settingsRow is one row of a settings page: what it's about, what's set
// now ("" for nothing to show), and what picking it does. A row with no
// run is a note, passed over by the cursor.
type settingsRow struct {
	label, value string
	// danger marks a row whose action can't be undone.
	danger bool
	run    func(m *Model) Cmd
}

// settingsSection is a titled group of rows.
type settingsSection struct {
	title string
	rows  []settingsRow
}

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
	arrow := ""
	if row.run != nil {
		arrow = " ›"
	}
	const indent = "  "
	right := row.value + arrow
	if row.value != "" && arrow == "" {
		right = row.value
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
}

// openSettings opens the settings screen on tab, or brings it to tab if
// it's open already.
func (m *Model) openSettings(tab int) Cmd {
	if md := m.modals.Find(settingsModalID); md != nil {
		if body, ok := md.Body.(*settingsBody); ok && m.modals.Top() == md {
			return body.Select(tab)
		}
	}
	if _, ok := m.settingsAccount(); !ok {
		tab = settingsTabApp
	}
	body := &settingsBody{}
	tabs := make([]modal.Tab, len(settingsTabTitles))
	for i, title := range settingsTabTitles {
		page := newSettingsPage(m.styles)
		body.pages = append(body.pages, page)
		tabs[i] = modal.Tab{Title: title, Body: page}
	}
	body.Tabs = modal.NewTabs(tabs...)
	body.Tabs.Styles.Active = sty.NewStyle().Foreground(m.styles.colors.accentCyan).Bold(true).Underline(true)
	body.Tabs.Styles.Inactive = sty.NewStyle().Foreground(m.styles.colors.textMuted)
	body.Tabs.Styles.Hover = sty.NewStyle().Foreground(m.styles.colors.accentCyan)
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
	m.refreshChatSettings()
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
	if acct, ok := m.settingsAccount(); ok {
		md.Title = acct.NameWithJID() + " · Settings"
	}
	body.pages[settingsTabAccount].setSections(m.accountSettings())
	body.pages[settingsTabPrivacy].setSections(m.privacySettings())
	body.pages[settingsTabApp].setSections(m.appSettings())
}

// settingsAccount is the account the settings screen's account tabs are
// about: the current one.
func (m *Model) settingsAccount() (Account, bool) {
	if m.currentAccount < 0 || m.currentAccount >= len(m.accounts) || m.accounts[m.currentAccount].Removed {
		return Account{}, false
	}
	return m.accounts[m.currentAccount], true
}

// noAccountSettings is an account tab's content without an account.
func noAccountSettings() []settingsSection {
	return []settingsSection{{rows: []settingsRow{
		{label: "No account yet", run: (*Model).openAddAccount},
	}}}
}

// accountSettings is the Account tab: the current account, who it is to
// others, its contacts and groups, signing in, and removing it.
func (m *Model) accountSettings() []settingsSection {
	acct, ok := m.settingsAccount()
	if !ok {
		return noAccountSettings()
	}
	idx := m.currentAccount
	switcher := "switch"
	if len(m.activeAccounts()) < 2 {
		switcher = "add another"
	}
	return []settingsSection{
		{rows: []settingsRow{
			{label: "Account", value: acct.NameWithJID() + " · " + switcher, run: (*Model).openAccountPicker},
			{label: "Status", value: acct.StatusText(), run: func(m *Model) Cmd { return m.actionOpenAccountStatusMenu(idx) }},
		}},
		{title: "Profile", rows: []settingsRow{
			{label: "Avatar", run: (*Model).openAvatarMenu},
			{label: "Name, email and other details", run: func(m *Model) Cmd { return m.openProfile(idx) }},
		}},
		{title: "Contacts and groups", rows: []settingsRow{
			{label: "Contacts", run: (*Model).openContactManager},
			{label: "Join a group chat", run: func(m *Model) Cmd { return m.openJoinRoom("", "") }},
			{label: "Create a group chat", run: (*Model).openCreateRoom},
		}},
		{title: "Sign-in", rows: []settingsRow{
			{label: "Change password", run: func(m *Model) Cmd { return m.openAccountPassword(idx) }},
			{label: "Open this account at start", run: func(m *Model) Cmd { return m.actionMakeDefaultAccount(idx) }},
		}},
		{title: "Danger zone", rows: []settingsRow{
			{label: "Remove account from kage", value: "history kept", danger: true, run: func(m *Model) Cmd { return m.actionRemoveAccount(idx) }},
			{label: "Delete account from server", value: "can't be undone", danger: true, run: func(m *Model) Cmd { return m.actionDeleteAccount(idx) }},
		}},
	}
}

// privacySettings is the Privacy tab: the current account's OMEMO devices,
// and how kage keeps what it stores.
func (m *Model) privacySettings() []settingsSection {
	var sections []settingsSection
	if _, ok := m.settingsAccount(); ok {
		idx := m.currentAccount
		sections = append(sections, settingsSection{title: "End-to-end encryption", rows: []settingsRow{
			{label: "Devices this account publishes", run: (*Model).openDeviceList},
			{label: "Trust your other devices", run: func(m *Model) Cmd {
				return m.openDeviceTrust(idx, m.accounts[idx].Name, "Your devices")
			}},
			{label: "New chats encrypt with", value: m.encryptionModeOrDefault("") + " (config.toml)"},
		}})
	}
	return append(sections, settingsSection{title: "Local storage · every account", rows: []settingsRow{
		{label: "Storage password", run: (*Model).openChangePasswordPopup},
		{label: "Rotate storage key", run: (*Model).confirmRotateStorageKey},
	}})
}

// appSettings is the App tab: what's kage's, not an account's.
func (m *Model) appSettings() []settingsSection {
	calls := []settingsRow{{label: "Microphone and speaker", run: (*Model).requestAudioDevices}}
	if m.call != nil {
		calls = append(calls, settingsRow{label: "Video quality", value: videoQualityLabel(m.call.videoQuality), run: (*Model).openVideoQualityPicker})
	}
	return []settingsSection{
		{title: "Accounts", rows: []settingsRow{
			{label: "Add an account", run: (*Model).openAddAccount},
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

// openAccountPicker picks the current account from a menu, each with its
// status and unread messages, or adds one.
func (m *Model) openAccountPicker() Cmd {
	var items []contextMenuItem
	for _, i := range m.activeAccounts() {
		label := m.accounts[i].NameWithJID()
		if i == m.currentAccount {
			label = "✓ " + label
		} else {
			label = "  " + label
		}
		if n := m.accountUnread(i); n > 0 {
			label += " (" + strconv.Itoa(n) + ")"
		}
		items = append(items, contextMenuItem{label: label, run: func(m *Model) Cmd { return m.switchAccount(i) }})
	}
	items = append(items, contextMenuItem{label: "+ Add account", key: 'a', run: (*Model).openAddAccount})
	m.openContextMenu("Accounts", items)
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
