package modal

import (
	"strconv"
	"strings"

	"github.com/jim-ww/kage/ui/event"
	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/runtime"

	"charm.land/lipgloss/v2"
	"github.com/jim-ww/kage/ui/textinput"

	"github.com/jim-ww/kage/ui/zone"
)

// Form is fields under a note: tab (or ↓) and shift+tab (or ↑) move
// between them, a click focuses one (and flips a toggle), and enter acts
// with every field's value ([]string, hidden ones included) - Act, not Submit, since what it
// starts usually takes a while: the embedder shows it with SetBusy, then
// closes the modal or shows SetError once the answer is in. While busy, the
// form takes no input and esc doesn't close it (see Busy).
type Form struct {
	Note   string
	Fields []Field
	// SubmitLabel names what enter does in the hint row ("ok" if empty).
	SubmitLabel string
	// Descs say what each field is for, shown under the focused one; ""
	// or missing for none.
	Descs  []string
	Styles FormStyles

	hidden []bool
	focus  int
	err    string
	status string
	width  int
	zone   *zone.Manager
	id     string
}

// FormStyles style a Form's note, its fields' descriptions and its error
// and status lines.
type FormStyles struct {
	Note   lipgloss.Style
	Desc   lipgloss.Style
	Error  lipgloss.Style
	Status lipgloss.Style
}

// NewForm is a form of fields under note.
func NewForm(note string, fields ...Field) *Form {
	return &Form{
		Note:   note,
		Fields: fields,
		Styles: FormStyles{
			Note:   lipgloss.NewStyle().Faint(true),
			Desc:   lipgloss.NewStyle().Faint(true),
			Error:  lipgloss.NewStyle().Bold(true),
			Status: lipgloss.NewStyle().Italic(true),
		},
		hidden: make([]bool, len(fields)),
	}
}

// Values is every field's value, in order, hidden ones included.
func (f *Form) Values() []string {
	out := make([]string, len(f.Fields))
	for i, in := range f.Fields {
		out[i] = in.Value()
	}
	return out
}

// Focused is the index of the field with focus.
func (f *Form) Focused() int { return f.focus }

// Err is the error shown under the fields, if any.
func (f *Form) Err() string { return f.err }

// SetError shows err under the fields ("" clears it).
func (f *Form) SetError(err string) { f.err = err }

// SetBusy shows status under the fields and takes no input until it's
// cleared with "".
func (f *Form) SetBusy(status string) {
	f.status = status
	if status != "" {
		f.err = ""
	}
}

// Busy reports whether the form is waiting on what it started: the stack
// doesn't close it then.
func (f *Form) Busy() bool { return f.status != "" }

// SetHidden hides or shows field i, moving focus off it if it's hidden.
func (f *Form) SetHidden(i int, hidden bool) runtime.Cmd {
	f.hidden[i] = hidden
	if hidden && f.focus == i {
		return f.move(1)
	}
	return nil
}

// move focuses the next (dir 1) or previous (dir -1) shown field.
func (f *Form) move(dir int) runtime.Cmd {
	for n, i := 0, f.focus; n < len(f.Fields); n++ {
		i = (i + dir + len(f.Fields)) % len(f.Fields)
		if !f.hidden[i] {
			return f.focusOn(i)
		}
	}
	return nil
}

func (f *Form) focusOn(i int) runtime.Cmd {
	f.Fields[f.focus].Blur()
	f.focus = i
	return f.Fields[i].Focus()
}

func (f *Form) fieldID(i int) string { return f.id + "-field-" + strconv.Itoa(i) }

func (f *Form) Update(msg runtime.Msg) (runtime.Cmd, Outcome) {
	if f.Busy() {
		return nil, Continue
	}
	switch msg := msg.(type) {
	case keyname.Key:
		switch msg.String() {
		case "tab", "down":
			return f.move(1), Continue
		case "shift+tab", "up":
			return f.move(-1), Continue
		case "enter":
			return nil, Act(f.Values())
		}
	case event.MouseClick:
		if f.zone != nil {
			for i := range f.Fields {
				if !f.hidden[i] && f.zone.Get(f.fieldID(i)).InBounds(msg) {
					cmd := f.focusOn(i)
					if c, ok := f.Fields[i].(Clicker); ok {
						c.Click()
					}
					return cmd, Continue
				}
			}
		}
		return nil, Continue
	case event.MouseMsg:
		return nil, Continue
	}
	return f.Fields[f.focus].UpdateField(msg), Continue
}

// CursorLine is the line of View the focused field is on, for the modal
// to keep it in view.
func (f *Form) CursorLine() int {
	line := 0
	if f.Note != "" {
		note := f.Note
		if f.width > 0 {
			note = lipgloss.NewStyle().Width(f.width).Render(note)
		}
		line = strings.Count(note, "\n") + 2
	}
	for i := 0; i < f.focus; i++ {
		if !f.hidden[i] {
			line += strings.Count(f.Fields[i].View(), "\n") + 1
		}
	}
	return line
}

func (f *Form) View() string {
	var lines []string
	if f.Note != "" {
		note := f.Note
		if f.width > 0 {
			note = lipgloss.NewStyle().Width(f.width).Render(note)
		}
		lines = append(lines, f.Styles.Note.Render(note), "")
	}
	for i, in := range f.Fields {
		if f.hidden[i] {
			continue
		}
		field := in.View()
		if f.zone != nil {
			field = f.zone.Mark(f.fieldID(i), field)
		}
		lines = append(lines, field)
		if i == f.focus {
			if desc := f.desc(i); desc != "" {
				lines = append(lines, f.Styles.Desc.Render(desc))
			}
		}
	}
	switch {
	case f.status != "":
		lines = append(lines, "", f.Styles.Status.Render(f.status))
	case f.err != "":
		lines = append(lines, "", f.Styles.Error.Render(f.err))
	}
	return strings.Join(lines, "\n")
}

// desc is field i's description, wrapped to the form's width.
func (f *Form) desc(i int) string {
	if i >= len(f.Descs) || f.Descs[i] == "" {
		return ""
	}
	if f.width > 0 {
		return lipgloss.NewStyle().Width(f.width).Render(f.Descs[i])
	}
	return f.Descs[i]
}

func (f *Form) SetSize(width, height int) {
	f.width = width
	for _, in := range f.Fields {
		in.SetSize(width, 1)
	}
}

func (f *Form) PreferredWidth() int { return 60 }

func (f *Form) Bind(z *zone.Manager, id string) { f.zone, f.id = z, id }

func (f *Form) Focus() runtime.Cmd {
	if f.hidden[f.focus] {
		return f.move(1)
	}
	return f.Fields[f.focus].Focus()
}

func (f *Form) Blur() { f.Fields[f.focus].Blur() }

func (f *Form) Hints() []Hint {
	if f.Busy() {
		return nil
	}
	label := f.SubmitLabel
	if label == "" {
		label = "ok"
	}
	hints := []Hint{KeyHint(enterKey, label)}
	if h, ok := f.Fields[f.focus].(FieldHinter); ok {
		hints = append(hints, h.FieldHints()...)
	}
	return append(hints, KeyHint(tabKey, "next field"))
}

// NewPassword is an Input that doesn't show what's typed.
func NewPassword(placeholder string) *Input {
	in := NewInput("", placeholder)
	in.Model.EchoMode = textinput.EchoPassword
	return in
}
