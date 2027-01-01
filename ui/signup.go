package ui

import (
	"bytes"
	"image"
	"image/draw"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/modal"
	"github.com/jim-ww/kage/ui/sty"
)

// signupModalID finds the open form of what a server asks for to register,
// over the add-account form it came from.
const signupModalID = "signup"

// signupPictureMark is the CAPTCHA's key among image marks.
const signupPictureMark = "signup-captcha"

const (
	// signupPictureMinRows and signupPictureMaxRows are how tall a CAPTCHA
	// is drawn: below, nobody could read it.
	signupPictureMinRows, signupPictureMaxRows = 4, 14
	// signupPictureMaxPixels is the largest one drawn; a larger one can
	// still be opened.
	signupPictureMaxPixels = 4 << 20
	// signupLabelWidth is the longest question asked on the line it's
	// answered on.
	signupLabelWidth = 30
)

var ctrlO = keyname.Key{Code: 'o', Mod: keyname.ModCtrl}

// signupBody is a server's form, with its instructions and its CAPTCHA
// above the fields. ctrl+o opens the picture outside the terminal, where
// it's easier to read.
type signupBody struct {
	*modal.Form
	note    string
	picture image.Image
	// ext is the picture's file extension, "" if there's none to open.
	ext string
	src SignupForm
	// file is the picture's copy opened, removed with the form.
	file string

	width, height int
	blocks        string // the picture drawn cols wide
	cols, rows    int
}

func (m *Model) newSignupBody(form SignupForm) *signupBody {
	var notes []string
	if form.Instructions != "" {
		notes = append(notes, form.Instructions)
	}
	var fields []modal.Field
	var shown []RoomSetting
	var descs []string
	for _, s := range form.Settings {
		label := s.Label
		if label == "" {
			label = s.Var
		}
		if label = strings.TrimRight(label, ": "); utf8.RuneCountInString(label) > signupLabelWidth {
			notes = append(notes, label)
			label = "Answer"
		}
		field := m.settingField(s, label)
		if field == nil {
			continue
		}
		fields, shown, descs = append(fields, field), append(shown, s), append(descs, s.Desc)
	}
	form.Settings = shown
	b := &signupBody{Form: m.newForm("", "register", fields...), src: form}
	b.Descs = descs
	b.SetError(form.Refusal)
	b.decodePicture()
	switch {
	case len(form.Picture) > 0 && b.ext == "":
		notes = append(notes, "The server's picture can't be shown.")
	case len(form.Picture) > 0 && b.picture == nil:
		notes = append(notes, "The server's picture is too large to show here: open it with ctrl+o.")
	case b.picture != nil && !sixelOn.Load():
		notes = append(notes, "If you can't read the picture here, open it with ctrl+o.")
	case len(form.Picture) == 0 && form.PictureURL != "":
		open := "open it"
		if form.Proxied {
			open = "copy its address"
		}
		notes = append(notes, "The server's picture is on the web, "+open+" with ctrl+o: "+form.PictureURL)
	}
	b.note = strings.Join(notes, "\n")
	return b
}

func (b *signupBody) decodePicture() {
	if len(b.src.Picture) == 0 {
		return
	}
	cfg, format, err := imageHeader(bytes.NewReader(b.src.Picture))
	if err != nil {
		return
	}
	// Named by what it is, not by what the server says.
	b.ext = "." + format
	if cfg.Width*cfg.Height > signupPictureMaxPixels {
		return
	}
	if img, _, err := decodeImage(bytes.NewReader(b.src.Picture)); err == nil {
		// On white: text on a transparent ground is drawn to be read on a
		// page, and would be lost on a dark terminal.
		page := image.NewRGBA(img.Bounds())
		draw.Draw(page, page.Bounds(), image.White, image.Point{}, draw.Src)
		draw.Draw(page, page.Bounds(), img, img.Bounds().Min, draw.Over)
		b.picture = page
	}
}

// canOpen is whether there's a picture to open.
func (b *signupBody) canOpen() bool { return b.ext != "" || b.src.PictureURL != "" }

func (b *signupBody) Update(msg Msg) (Cmd, modal.Outcome) {
	if k, ok := msg.(keyname.Key); ok && k.String() == ctrlO.String() {
		if !b.canOpen() {
			return nil, modal.Continue
		}
		return b.openPicture(), modal.Continue
	}
	return b.Form.Update(msg)
}

// openPicture opens the picture with the desktop's viewer, or its web
// address with the browser.
func (b *signupBody) openPicture() Cmd {
	if b.ext == "" {
		target := b.src.PictureURL
		if b.src.Proxied {
			return copyLink(target)
		}
		return func() Msg { return openResultMsg{target: target, err: xdgOpen(target)} }
	}
	if b.file == "" {
		f, err := os.CreateTemp("", "kage-captcha-*"+b.ext)
		if err == nil {
			b.file = f.Name()
			_, err = f.Write(b.src.Picture)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
		}
		if err != nil {
			b.removeFile()
			return func() Msg { return openResultMsg{target: "the picture", err: err} }
		}
	}
	file := b.file
	return func() Msg { return openResultMsg{target: "the picture", err: xdgOpen(file)} }
}

func (b *signupBody) removeFile() {
	if b.file != "" {
		os.Remove(b.file) //nolint:errcheck // in the temp directory
		b.file = ""
	}
}

func (b *signupBody) Hints() []modal.Hint {
	hints := b.Form.Hints()
	if !b.Busy() && b.canOpen() {
		// Before the fields' own, dropped first where there's no room.
		hints = slices.Insert(hints, 1, modal.KeyHint(ctrlO, "open picture"))
	}
	return hints
}

func (b *signupBody) SetSize(width, height int) {
	b.Form.SetSize(width, height)
	b.width, b.height = width, height
	b.blocks = ""
	if b.picture == nil {
		return
	}
	// What's left by the instructions, the fields, and a line for an error,
	// each with a blank line.
	room := height - len(b.noteLines()) - len(b.Fields) - 4
	size := b.picture.Bounds()
	b.cols, b.rows = previewSize(size.Dx(), size.Dy(), width, min(signupPictureMaxRows, max(signupPictureMinRows, room)))
	b.blocks = renderImageBlocks(b.picture, b.cols, b.rows)
}

func (b *signupBody) noteLines() []string {
	if b.note == "" {
		return nil
	}
	note := b.note
	if b.width > 0 {
		note = sty.NewStyle().Width(b.width).Render(note)
	}
	return strings.Split(b.Styles.Note.Render(note), "\n")
}

// header is what's above the fields, a blank line after each part.
func (b *signupBody) header() []string {
	var lines []string
	if note := b.noteLines(); note != nil {
		lines = append(append(lines, note...), "")
	}
	if b.blocks != "" {
		marker := imageMarker(signupPictureMark, b.picture, b.cols, b.rows)
		lines = append(append(lines, strings.Split(marker+b.blocks, "\n")...), "")
	}
	return lines
}

func (b *signupBody) View() string {
	return strings.Join(append(b.header(), b.Form.View()), "\n")
}

func (b *signupBody) CursorLine() int { return len(b.header()) + b.Form.CursorLine() }

// onSignupForm shows what the server asks for to register the account the
// add-account form is adding, in place of the form it asked before.
func (m *Model) onSignupForm(form SignupForm) Cmd {
	m.closeSignup()
	md := m.modals.Find(addAccountModalID)
	if md == nil {
		return m.cancelSignup()
	}
	add := md.Body.(*addAccountBody)
	add.SetBusy("")
	_, server, _ := strings.Cut(strings.TrimSpace(add.Values()[0]), "@")
	if form.WebPage != "" {
		detail := server + " has you register on its website, " + form.WebPage
		if form.Instructions != "" && !strings.Contains(form.Instructions, form.WebPage) {
			detail = form.Instructions + "\n" + detail
		}
		open := "Open it?"
		if form.Proxied {
			open = "Copy its address, as your browser would go around the proxy?"
		}
		return m.confirm("Register", detail+"\n"+open+" Then log in with the new account here.", func(*Model) Cmd {
			if form.Proxied {
				return Batch(add.setRegister(false), copyLink(form.WebPage))
			}
			return Batch(add.setRegister(false), func() Msg { return openResultMsg{target: form.WebPage, err: xdgOpen(form.WebPage)} })
		})
	}
	body := m.newSignupBody(form)
	if len(body.Fields) == 0 {
		add.SetError("the server asks for something kage can't fill in")
		return m.cancelSignup()
	}
	return m.openModal(&modal.Modal[*Model]{
		ID:    signupModalID,
		Title: "Register · " + server,
		Body:  body,
		OnAct: func(m *Model, v any) Cmd { return m.submitSignup(body, v.([]string)) },
		OnCancel: func(m *Model) Cmd {
			body.removeFile()
			forgetImageMarks(signupPictureMark)
			return m.cancelSignup()
		},
	})
}

func (m *Model) submitSignup(body *signupBody, values []string) Cmd {
	if i := missingRoomSetting(body.src.Settings, values); i >= 0 {
		body.SetError("fill in everything the server asks for")
		if len(values) > 1 && body.src.Settings[i].Label != "" {
			body.SetError(strings.TrimRight(body.src.Settings[i].Label, ": ") + ": required")
		}
		return nil
	}
	answers := map[string]string{}
	for i, s := range body.src.Settings {
		v := values[i]
		if s.Kind == "bool" {
			v = boolSetting(v == "true")
		}
		if v != "" {
			answers[s.Var] = v
		}
	}
	body.SetBusy("registering…")
	d := m.daemon
	return func() Msg { return d.AnswerSignup(answers) }
}

func (m *Model) cancelSignup() Cmd {
	d := m.daemon
	return func() Msg {
		d.CancelSignup()
		return nil
	}
}

// closeSignup closes the server's form, once it's answered.
func (m *Model) closeSignup() {
	if md := m.modals.Find(signupModalID); md != nil {
		md.Body.(*signupBody).removeFile()
		forgetImageMarks(signupPictureMark)
		m.modals.Remove(signupModalID)
	}
}
