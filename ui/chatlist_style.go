package ui

import (
	"fmt"
	"io"
	"strings"

	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/textarea"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/jim-ww/kage/ui/draw"
	"github.com/jim-ww/kage/ui/textinput"

	"github.com/jim-ww/kage/ui/cells"
	"github.com/jim-ww/kage/ui/datepicker"
	"github.com/jim-ww/kage/ui/emojipicker"
	"github.com/jim-ww/kage/ui/filepicker"
	"github.com/jim-ww/kage/ui/zone"
)

func newChatListDelegate(colors uiColors, zm *zone.Manager, mouseEnabled bool, hv *hoverState) list.ItemDelegate {
	delegate := list.NewDefaultDelegate()
	delegate.SetSpacing(0)
	delegate.SetHeight(2)
	delegate.Styles.NormalTitle = delegate.Styles.NormalTitle.
		Foreground(colors.themFg).
		PaddingLeft(1)
	delegate.Styles.NormalDesc = delegate.Styles.NormalDesc.
		Foreground(colors.textMuted).
		PaddingLeft(1)
	// PaddingLeft(0), not 1: the list.DefaultDelegate truncates title/desc
	// text to m.width minus NormalTitle's padding alone, regardless of which
	// style ends up rendering the row — so SelectedTitle/Desc must consume
	// the same total 1 column of left decoration as NormalTitle's padding
	// does, or the selected row ends up 1 column wider than the list's
	// width and wraps instead of fitting (border(1) + padding(1) = 2).
	delegate.Styles.SelectedTitle = delegate.Styles.SelectedTitle.
		Border(lipgloss.NormalBorder(), false, false, false, true).
		BorderForeground(colors.borderA).
		Foreground(colors.themFg).
		Bold(true).
		PaddingLeft(0)
	delegate.Styles.SelectedDesc = delegate.Styles.SelectedDesc.
		Border(lipgloss.NormalBorder(), false, false, false, true).
		BorderForeground(colors.borderA).
		Foreground(colors.textMuted).
		PaddingLeft(0)
	delegate.Styles.DimmedTitle = delegate.Styles.DimmedTitle.Foreground(colors.time)
	delegate.Styles.DimmedDesc = delegate.Styles.DimmedDesc.Foreground(colors.time)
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

// ptrDelegate is a list.DefaultDelegate behind a pointer, answering Height,
// Spacing and Update itself: DefaultDelegate's methods have value receivers,
// and the list calls Height/Spacing several times per row per frame, each
// call copying the whole ~4.7KB delegate (styles included).
type ptrDelegate struct {
	*list.DefaultDelegate
	height, spacing int
}

func newPtrDelegate(d *list.DefaultDelegate) ptrDelegate {
	return ptrDelegate{DefaultDelegate: d, height: d.Height(), spacing: d.Spacing()}
}

func (d ptrDelegate) Height() int  { return d.height }
func (d ptrDelegate) Spacing() int { return d.spacing }

func (d ptrDelegate) Update(msg Msg, m *list.Model) Cmd {
	if d.UpdateFunc == nil {
		return nil
	}
	return d.UpdateFunc(msg, m)
}

// zoneChatListDelegate wraps DefaultDelegate's rendering with a bubblezone
// mark per row so clicks/wheel events can be mapped back to the chat at
// that index (see zoneChatItem, handleMouseClick), and highlights the row
// currently under the pointer (see hoverState). Only used when mouse
// support is enabled — otherwise the plain DefaultDelegate is returned, so
// no zone markers are ever emitted into the rendered output.
type zoneChatListDelegate struct {
	ptrDelegate
	hoverSelected *list.DefaultDelegate // used when the hovered row is also the selected one
	colors        uiColors
	zone          *zone.Manager
	hover         *hoverState
}

func (d *zoneChatListDelegate) Render(w io.Writer, m list.Model, index int, item list.Item) {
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
			d.DefaultDelegate.Render(&sb, m, index, item)
		}
	default:
		d.DefaultDelegate.Render(&sb, m, index, item)
	}
	fmt.Fprint(w, d.zone.Mark(zoneChatItem(index), padLinesToWidth(sb.String(), m.Width())))
}

// padLinesToWidth pads every line to width with trailing spaces (ANSI-aware,
// via lipgloss.Width). zone.Mark's start/end markers land at the first and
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
				// character-by-character underline+color span - lipgloss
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
// alone (never its border, see bubbles' list.DefaultDelegate.Render), so a
// NormalTitle carrying a border instead of padding under-truncates by
// exactly the border's width and the row wraps. Selected sidesteps this
// because SelectedTitle is a distinct style from the one truncation is
// measured against; hover-only has no such second style to reuse, so this
// truncates manually to the same width-minus-1 budget every other row uses.
func renderHoverChatRow(c Chat, colors uiColors, width int) string {
	textWidth := max(1, width-1) // 1 col for the left border, matching every other row's 1-col pad/border budget
	border := lipgloss.NewStyle().
		Border(lipgloss.NormalBorder(), false, false, false, true).
		BorderForeground(colors.borderD)

	title := border.Foreground(colors.themFg).Bold(true).
		Render(ansi.Truncate(c.Title(), textWidth, "…"))

	desc := ""
	if text := c.Description(); text != "" {
		desc = border.Foreground(colors.textMuted).
			Render(ansi.Truncate(text, textWidth, "…"))
	}

	return title + "\n" + desc
}

func applyChatListStyles(l *list.Model, colors uiColors) {
	l.Styles.HelpStyle = l.Styles.HelpStyle.Foreground(colors.time)
	l.Styles.NoItems = l.Styles.NoItems.Foreground(colors.time)
	l.Styles.PaginationStyle = l.Styles.PaginationStyle.Foreground(colors.time)
	l.Styles.DefaultFilterCharacterMatch = l.Styles.DefaultFilterCharacterMatch.Foreground(colors.filterMatch).Bold(true)

	filterStyles := l.Styles.Filter
	filterStyles.Focused.Prompt = filterStyles.Focused.Prompt.Foreground(colors.accentCyan)
	filterStyles.Focused.Text = filterStyles.Focused.Text.Foreground(colors.themFg)
	filterStyles.Focused.Placeholder = filterStyles.Focused.Placeholder.Foreground(colors.time)
	filterStyles.Blurred.Prompt = filterStyles.Blurred.Prompt.Foreground(colors.accentCyan)
	filterStyles.Blurred.Text = filterStyles.Blurred.Text.Foreground(colors.themFg)
	filterStyles.Blurred.Placeholder = filterStyles.Blurred.Placeholder.Foreground(colors.time)
	filterStyles.Cursor.Color = colors.accentCyan
	l.Styles.Filter = filterStyles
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
	taStyles := ta.Styles()
	taStyles.Focused.Prompt = taStyles.Focused.Prompt.Foreground(colors.accentCyan)
	taStyles.Focused.Text = taStyles.Focused.Text.Foreground(colors.themFg)
	taStyles.Focused.Placeholder = taStyles.Focused.Placeholder.Foreground(colors.time)
	taStyles.Focused.CursorLine = taStyles.Focused.CursorLine.UnsetBackground().Foreground(colors.themFg)
	taStyles.Blurred.Prompt = taStyles.Blurred.Prompt.Foreground(colors.borderD)
	taStyles.Blurred.Text = taStyles.Blurred.Text.Foreground(colors.textMuted)
	taStyles.Blurred.Placeholder = taStyles.Blurred.Placeholder.Foreground(colors.time)
	taStyles.Blurred.CursorLine = taStyles.Blurred.CursorLine.UnsetBackground().Foreground(colors.textMuted)
	taStyles.Cursor.Color = colors.accentCyan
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
	p.Styles.NavHover = lipgloss.NewStyle().Foreground(colors.accentCyan).Background(colors.rowHoverBg)
	p.Styles.Weekday = p.Styles.Weekday.Foreground(colors.time)
	p.Styles.Day = p.Styles.Day.Foreground(colors.themFg)
	p.Styles.Today = lipgloss.NewStyle().Foreground(colors.accentCyan).Bold(true)
	p.Styles.Cursor = onAccent(colors.accentCyan).Bold(true)
	p.Styles.Hover = lipgloss.NewStyle().Foreground(colors.themFg).Background(colors.rowHoverBg)
	p.Styles.Disabled = p.Styles.Disabled.Foreground(colors.textMuted)
	p.Styles.Empty = p.Styles.Empty.Foreground(colors.textMuted)
}
