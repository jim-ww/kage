package ui

import (
	"fmt"
	"io"
	"strings"

	"github.com/jim-ww/kage/ui/ansi"
	"github.com/jim-ww/kage/ui/draw"
	"github.com/jim-ww/kage/ui/rowlist"
	"github.com/jim-ww/kage/ui/sty"
	"github.com/jim-ww/kage/ui/textarea"
	"github.com/jim-ww/kage/ui/textinput"

	"github.com/jim-ww/kage/ui/cells"
	"github.com/jim-ww/kage/ui/datepicker"
	"github.com/jim-ww/kage/ui/emojipicker"
	"github.com/jim-ww/kage/ui/filepicker"
	"github.com/jim-ww/kage/ui/zone"
)

// itemStyles are a chat row's title and description styles: plain,
// under the cursor, dimmed while an empty filter is typed, and a filter's
// matched letters.
type itemStyles struct {
	NormalTitle, NormalDesc     sty.Style
	SelectedTitle, SelectedDesc sty.Style
	DimmedTitle, DimmedDesc     sty.Style
	FilterMatch                 sty.Style
}

func newItemStyles() (s itemStyles) {
	s.NormalTitle = sty.NewStyle().Foreground(sty.Color("#dddddd")).Padding(0, 0, 0, 2)
	s.NormalDesc = s.NormalTitle.Foreground(sty.Color("#777777"))
	s.SelectedTitle = sty.NewStyle().
		Border(sty.NormalBorder(), false, false, false, true).
		BorderForeground(sty.Color("#AD58B4")).
		Foreground(sty.Color("#EE6FF8")).
		Padding(0, 0, 0, 1)
	s.SelectedDesc = s.SelectedTitle.Foreground(sty.Color("#AD58B4"))
	s.DimmedTitle = sty.NewStyle().Foreground(sty.Color("#777777")).Padding(0, 0, 0, 2)
	s.DimmedDesc = s.DimmedTitle.Foreground(sty.Color("#4D4D4D"))
	s.FilterMatch = sty.NewStyle().Underline(true)
	return s
}

// chatDelegate draws a chat as two rows, its title over its description,
// each cut to the list's width.
type chatDelegate struct {
	Styles itemStyles
}

func (d *chatDelegate) Render(w io.Writer, m *rowlist.Model, index int, item rowlist.Item) {
	i, ok := item.(interface {
		Title() string
		Description() string
	})
	if !ok || m.Width() <= 0 {
		return
	}
	s := &d.Styles
	textwidth := m.Width() - s.NormalTitle.GetPaddingLeft() - s.NormalTitle.GetPaddingRight()
	title := ansi.Truncate(i.Title(), textwidth, "…")
	desc := ansi.Truncate(strings.Split(i.Description(), "\n")[0], textwidth, "…")
	var matched []int
	if m.Filtered(index) {
		matched = m.MatchesForItem(index)
	}
	emptyFilter := m.FilterState() == rowlist.Filtering && m.FilterValue() == ""
	isFiltered := m.FilterState() == rowlist.Filtering || m.FilterState() == rowlist.FilterApplied
	switch {
	case emptyFilter:
		title, desc = s.DimmedTitle.Render(title), s.DimmedDesc.Render(desc)
	case index == m.Index() && m.FilterState() != rowlist.Filtering:
		if isFiltered {
			unmatched := s.SelectedTitle.Inline(true)
			title = sty.StyleRunes(title, matched, unmatched.Inherit(s.FilterMatch), unmatched)
		}
		title, desc = s.SelectedTitle.Render(title), s.SelectedDesc.Render(desc)
	default:
		if isFiltered {
			unmatched := s.NormalTitle.Inline(true)
			title = sty.StyleRunes(title, matched, unmatched.Inherit(s.FilterMatch), unmatched)
		}
		title, desc = s.NormalTitle.Render(title), s.NormalDesc.Render(desc)
	}
	fmt.Fprintf(w, "%s\n%s", title, desc)
}

func newChatListDelegate(colors uiColors, zm *zone.Manager, mouseEnabled bool, hv *hoverState) rowlist.Delegate {
	delegate := chatDelegate{Styles: newItemStyles()}
	// Room for the rows' avatars, drawn over it (drawChatListAvatars).
	pad := rowAvatarSpace()
	delegate.Styles.NormalTitle = delegate.Styles.NormalTitle.
		Foreground(colors.themFg).
		PaddingLeft(1 + pad)
	delegate.Styles.NormalDesc = delegate.Styles.NormalDesc.
		Foreground(colors.textMuted).
		PaddingLeft(1 + pad)
	// PaddingLeft(0), not 1: the delegate truncates title/desc
	// text to m.width minus NormalTitle's padding alone, regardless of which
	// style ends up rendering the row — so SelectedTitle/Desc must consume
	// the same total 1 column of left decoration as NormalTitle's padding
	// does, or the selected row ends up 1 column wider than the list's
	// width and wraps instead of fitting (border(1) + padding(1) = 2).
	delegate.Styles.SelectedTitle = delegate.Styles.SelectedTitle.
		Border(sty.NormalBorder(), false, false, false, true).
		BorderForeground(colors.borderA).
		Foreground(colors.themFg).
		Bold(true).
		PaddingLeft(pad)
	delegate.Styles.SelectedDesc = delegate.Styles.SelectedDesc.
		Border(sty.NormalBorder(), false, false, false, true).
		BorderForeground(colors.borderA).
		Foreground(colors.textMuted).
		PaddingLeft(pad)
	delegate.Styles.DimmedTitle = delegate.Styles.DimmedTitle.Foreground(colors.time).PaddingLeft(2 + pad)
	delegate.Styles.DimmedDesc = delegate.Styles.DimmedDesc.Foreground(colors.time).PaddingLeft(2 + pad)
	delegate.Styles.FilterMatch = delegate.Styles.FilterMatch.Foreground(colors.filterMatch).Bold(true)
	if !mouseEnabled {
		return newPtrDelegate(&delegate)
	}

	// Selected+hover recolors the row's left border — a decoration drawn at
	// the fixed edge of the block, not layered on top of the row's own
	// rendered text, so it isn't at the mercy of resets embedded inside
	// that text (e.g. from the presence dot's own pre-rendered color).
	hoveredSelected := delegate
	hoveredSelected.Styles.SelectedTitle = hoveredSelected.Styles.SelectedTitle.BorderForeground(colors.accentCyan)
	hoveredSelected.Styles.SelectedDesc = hoveredSelected.Styles.SelectedDesc.BorderForeground(colors.accentCyan)

	return &zoneChatListDelegate{
		ptrDelegate:   newPtrDelegate(&delegate),
		hoverSelected: &hoveredSelected,
		colors:        colors,
		zone:          zm,
		hover:         hv,
	}
}

// ptrDelegate is a chatDelegate behind a pointer: two rows per chat, none
// between.
type ptrDelegate struct {
	*chatDelegate
}

func newPtrDelegate(d *chatDelegate) ptrDelegate { return ptrDelegate{d} }

func (d ptrDelegate) Height() int                    { return 2 }
func (d ptrDelegate) Spacing() int                   { return 0 }
func (d ptrDelegate) Update(Msg, *rowlist.Model) Cmd { return nil }

// zoneChatListDelegate wraps DefaultDelegate's rendering with a bubblezone
// mark per row so clicks/wheel events can be mapped back to the chat at
// that index (see zoneChatItem, handleMouseClick), and highlights the row
// currently under the pointer (see hoverState). Only used when mouse
// support is enabled — otherwise the plain DefaultDelegate is returned, so
// no zone markers are ever emitted into the rendered output.
type zoneChatListDelegate struct {
	ptrDelegate
	hoverSelected *chatDelegate // used when the hovered row is also the selected one
	colors        uiColors
	zone          *zone.Manager
	hover         *hoverState
}

func (d *zoneChatListDelegate) Render(w io.Writer, m *rowlist.Model, index int, item rowlist.Item) {
	hovered := d.hover.id == zoneChatItem(index)
	selected := index == m.Index()

	var sb strings.Builder
	switch {
	case hovered && selected:
		d.hoverSelected.Render(&sb, m, index, item)
	case hovered:
		if chat, ok := item.(Chat); ok {
			sb.WriteString(renderHoverChatRow(chat, d.colors, m.Width()))
		} else {
			d.chatDelegate.Render(&sb, m, index, item)
		}
	default:
		d.chatDelegate.Render(&sb, m, index, item)
	}
	fmt.Fprint(w, d.zone.Mark(zoneChatItem(index), padLinesToWidth(sb.String(), m.Width())))
}

// padLinesToWidth pads every line to width with trailing spaces (ANSI-aware,
// via sty.Width). zone.Mark's start/end markers land at the first and
// last character of the marked content; if the row's lines are different
// widths (title long, desc short/empty), the end marker lands at the short
// line's column and InBounds' single start→end rectangle shrinks to that —
// producing a tiny click/hover target instead of the full row. Padding every
// line to the same width keeps the end marker pinned to the right edge, so
// the whole row is inside the box.
func padLinesToWidth(content string, width int) string {
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		if pad := width - cells.BlockWidth(line); pad > 0 {
			padding := strings.Repeat(" ", pad)
			if strings.Contains(line, "\x1b[") {
				// ansi.Wrap can split a styled run mid-line (e.g. a
				// character-by-character underline+color span - sty
				// emits per-rune SGR codes for Underline) without closing it
				// before the line boundary, leaving that style's SGR state
				// still "open" for anything appended after. Without an
				// explicit reset first, this plain padding would visibly
				// inherit whatever style state a wrapped line left dangling
				// (e.g. an underlined URL bleeding onto the blank space
				// after it).
				padding = "\x1b[m" + padding
			}
			lines[i] = line + padding
		}
	}
	return strings.Join(lines, "\n")
}

// renderHoverChatRow builds the hovered-non-selected chat row's two lines,
// mirroring SelectedTitle/SelectedDesc's left-border decoration (see
// newChatListDelegate) but dimmer. It can't be done by tweaking a
// DefaultDelegate copy's NormalTitle/NormalDesc the way Selected is: the
// library always computes truncation width from NormalTitle's *padding*
// alone (never its border, see chatDelegate.Render), so a
// NormalTitle carrying a border instead of padding under-truncates by
// exactly the border's width and the row wraps. Selected sidesteps this
// because SelectedTitle is a distinct style from the one truncation is
// measured against; hover-only has no such second style to reuse, so this
// truncates manually to the same width-minus-1 budget every other row uses.
func renderHoverChatRow(c Chat, colors uiColors, width int) string {
	// 1 col for the left border, matching every other row's 1-col
	// pad/border budget, and the avatar's room (drawChatListAvatars).
	pad := rowAvatarSpace()
	textWidth := max(1, width-1-pad)
	border := sty.NewStyle().
		Border(sty.NormalBorder(), false, false, false, true).
		BorderForeground(colors.borderD).
		PaddingLeft(pad)

	title := border.Foreground(colors.themFg).Bold(true).
		Render(ansi.Truncate(c.Title(), textWidth, "…"))

	desc := ""
	if text := c.Description(); text != "" {
		desc = border.Foreground(colors.textMuted).
			Render(ansi.Truncate(text, textWidth, "…"))
	}

	return title + "\n" + desc
}

func applyChatListStyles(l *rowlist.Model, colors uiColors) {
	l.Styles.NoItems = draw.Style{Fg: draw.FromColor(colors.time)}
}

func applyTextInputStyles(ti *textinput.Model, colors uiColors) {
	c := draw.FromColor
	tiStyles := ti.Styles()
	tiStyles.Focused.Prompt = tiStyles.Focused.Prompt.Foreground(c(colors.accentCyan))
	tiStyles.Focused.Text = tiStyles.Focused.Text.Foreground(c(colors.themFg))
	tiStyles.Focused.Placeholder = tiStyles.Focused.Placeholder.Foreground(c(colors.time))
	tiStyles.Blurred.Prompt = tiStyles.Blurred.Prompt.Foreground(c(colors.borderD))
	tiStyles.Blurred.Text = tiStyles.Blurred.Text.Foreground(c(colors.textMuted))
	tiStyles.Blurred.Placeholder = tiStyles.Blurred.Placeholder.Foreground(c(colors.time))
	tiStyles.CursorColor = c(colors.accentCyan)
	ti.SetStyles(tiStyles)
}

func applyTextAreaStyles(ta *textarea.Model, colors uiColors) {
	c := draw.FromColor
	taStyles := ta.Styles()
	taStyles.Focused.Prompt = taStyles.Focused.Prompt.Foreground(c(colors.accentCyan))
	taStyles.Focused.Text = taStyles.Focused.Text.Foreground(c(colors.themFg))
	taStyles.Focused.Placeholder = taStyles.Focused.Placeholder.Foreground(c(colors.time))
	taStyles.Focused.CursorLine = draw.Style{Fg: c(colors.themFg)}
	taStyles.Blurred.Prompt = taStyles.Blurred.Prompt.Foreground(c(colors.borderD))
	taStyles.Blurred.Text = taStyles.Blurred.Text.Foreground(c(colors.textMuted))
	taStyles.Blurred.Placeholder = taStyles.Blurred.Placeholder.Foreground(c(colors.time))
	taStyles.Blurred.CursorLine = draw.Style{Fg: c(colors.textMuted)}
	taStyles.CursorColor = c(colors.accentCyan)
	ta.SetStyles(taStyles)
}

func applyEmojiPickerStyles(p *emojipicker.Model, colors uiColors) {
	p.Styles.Title = p.Styles.Title.Foreground(colors.borderA)
	// CellCursor (and PickedHover below) is deliberately left as plain
	// Reverse - no Foreground override - so hover/cursor highlighting reads
	// as "this cell", not as a themed accent color competing with the
	// picked-state coloring.
	p.Styles.CellPicked = p.Styles.CellPicked.Foreground(colors.accentCyan)
	p.Styles.PickedRow = p.Styles.PickedRow.Foreground(colors.accentCyan)
	p.Styles.Footer = p.Styles.Footer.Foreground(colors.time)
	p.Styles.Placeholder = p.Styles.Placeholder.Foreground(colors.time)
}

func applyFilePickerStyles(p *filepicker.Model, colors uiColors) {
	p.Styles.Cursor = p.Styles.Cursor.Foreground(colors.accentCyan)
	p.Styles.Selected = p.Styles.Selected.Foreground(colors.accentCyan).Bold(true)
	p.Styles.DisabledSelected = p.Styles.DisabledSelected.Foreground(colors.textMuted)
	p.Styles.DisabledCursor = p.Styles.DisabledCursor.Foreground(colors.textMuted)
	p.Styles.Directory = p.Styles.Directory.Foreground(colors.replyFg)
	p.Styles.Symlink = p.Styles.Symlink.Foreground(colors.filterMatch)
	p.Styles.File = p.Styles.File.Foreground(colors.themFg)
	p.Styles.DisabledFile = p.Styles.DisabledFile.Foreground(colors.textMuted)
	p.Styles.Permission = p.Styles.Permission.Foreground(colors.time)
	p.Styles.FileSize = p.Styles.FileSize.Foreground(colors.time)
	p.Styles.EmptyDirectory = p.Styles.EmptyDirectory.Foreground(colors.time)
}

func applyDatePickerStyles(p *datepicker.Model, colors uiColors) {
	p.Styles.Header = p.Styles.Header.Foreground(colors.borderA)
	p.Styles.Nav = p.Styles.Nav.Foreground(colors.time)
	p.Styles.NavHover = sty.NewStyle().Foreground(colors.accentCyan).Background(colors.rowHoverBg)
	p.Styles.Weekday = p.Styles.Weekday.Foreground(colors.time)
	p.Styles.Day = p.Styles.Day.Foreground(colors.themFg)
	p.Styles.Today = sty.NewStyle().Foreground(colors.accentCyan).Bold(true)
	p.Styles.Cursor = onAccent(colors.accentCyan).Bold(true)
	p.Styles.Hover = sty.NewStyle().Foreground(colors.themFg).Background(colors.rowHoverBg)
	p.Styles.Disabled = p.Styles.Disabled.Foreground(colors.textMuted)
	p.Styles.Empty = p.Styles.Empty.Foreground(colors.textMuted)
}
