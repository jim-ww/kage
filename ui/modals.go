package ui

import (
	"github.com/jim-ww/kage/ui/sty"
	"github.com/jim-ww/kage/ui/textinput"

	"github.com/jim-ww/kage/ui/modal"
	"github.com/jim-ww/kage/ui/zone"
)

// newModalStack is the Model's stack of open modals (see ui/modal), drawn
// with the theme's colors.
func newModalStack(zm *zone.Manager, colors uiColors) modal.Stack[*Model] {
	st := modal.Styles{
		Border:    sty.NewStyle().Foreground(colors.borderA),
		Title:     sty.NewStyle().Foreground(colors.borderA).Bold(true),
		HintKey:   sty.NewStyle().Foreground(colors.accentCyan).Bold(true),
		HintLabel: sty.NewStyle().Foreground(colors.time),
		HintHover: onAccent(colors.accentCyan),
	}
	return modal.Stack[*Model]{Zone: zm, ID: "modal", Styles: &st}
}

// openModal shows md over the chat area, on top of any modal already open.
// Sized once it's open: in narrow mode the chat area only shows while a
// modal does.
func (m *Model) openModal(md *modal.Modal[*Model]) Cmd {
	cmd := m.modals.Push(md)
	_, h := m.modalArea()
	m.modals.SetSize(m.chatAreaWidth(), h)
	return cmd
}

// confirm asks a yes/no question, title with detail under it; yes runs
// onYes.
func (m *Model) confirm(title, detail string, onYes func(*Model) Cmd) Cmd {
	c := modal.NewConfirm(detail)
	c.Yes, c.No, c.Match = m.keys.ConfirmYes, m.keys.ConfirmNo, matchesKey
	return m.openModal(&modal.Modal[*Model]{
		Title:    title,
		Body:     c,
		OnSubmit: func(m *Model, _ any) Cmd { return onYes(m) },
	})
}

// ask is confirm for a question where no is an answer too: onNo runs on
// it, nothing on esc.
func (m *Model) ask(title, detail string, onYes, onNo func(*Model) Cmd) Cmd {
	c := modal.NewConfirm(detail)
	c.Yes, c.No, c.Match = m.keys.ConfirmYes, m.keys.ConfirmNo, matchesKey
	c.NoAnswers = true
	return m.openModal(&modal.Modal[*Model]{
		Title: title,
		Body:  c,
		OnSubmit: func(m *Model, v any) Cmd {
			if yes, _ := v.(bool); yes {
				return onYes(m)
			}
			return onNo(m)
		},
	})
}

// newPasswordInput is a masked field, styled and bound like newInput's.
func (m *Model) newPasswordInput(prompt string) *modal.Input {
	in := m.newInput("", "", prompt, "")
	in.Model.EchoMode = textinput.EchoPassword
	return in
}

// newForm is a modal.Form of fields under note, enter labeled submitLabel,
// in the theme's colors.
func (m *Model) newForm(note, submitLabel string, fields ...modal.Field) *modal.Form {
	f := modal.NewForm(note, fields...)
	f.SubmitLabel = submitLabel
	f.Styles.Note = sty.NewStyle().Foreground(m.styles.colors.textMuted)
	f.Styles.Error = m.styles.popupDanger
	f.Styles.Status = sty.NewStyle().Foreground(m.styles.colors.accentCyan).Italic(true)
	return f
}

// fieldStyles are a toggle's or choice's, in the theme's colors.
func (m *Model) fieldStyles() modal.FieldStyles {
	return modal.FieldStyles{
		Blurred: sty.NewStyle().Foreground(m.styles.colors.themFg),
		Focused: sty.NewStyle().Foreground(m.styles.colors.accentCyan),
	}
}

// newToggle is an on/off form field in the theme's colors.
func (m *Model) newToggle(label string, on bool) *modal.Toggle {
	t := modal.NewToggle(label, on)
	t.Styles = m.fieldStyles()
	return t
}

// newChoice is a pick-one form field in the theme's colors.
func (m *Model) newChoice(label, value string, options ...modal.ChoiceOption) *modal.Choice {
	c := modal.NewChoice(label, value, options...)
	c.Styles = m.fieldStyles()
	return c
}

// newInput is a one-line text field styled and bound like kage's others.
func (m *Model) newInput(value, placeholder, prompt, submitLabel string) *modal.Input {
	in := modal.NewInput(value, placeholder)
	in.Model.Prompt = prompt
	in.Model.KeyMap = m.keys.TextInputKeys
	in.SubmitLabel = submitLabel
	applyTextInputStyles(&in.Model, m.styles.colors)
	return in
}
