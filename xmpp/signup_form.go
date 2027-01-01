package xmpp

import (
	"encoding/base64"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// SignupForm is what a server asks for to register, besides the username and
// the password.
type SignupForm struct {
	Instructions string
	// Fields are those to fill in, each of a type taking one value.
	Fields []FormField
	// Picture is the CAPTCHA to solve, as it came with the form (XEP-0231);
	// PictureURL, where to see it if it didn't.
	Picture    []byte
	PictureURL string
	// Refusal is why the server didn't take the last answer, if it's asked
	// again.
	Refusal string
}

// SignupNeedsMoreError is a server asking for something to register that
// can't be answered here.
type SignupNeedsMoreError struct {
	Instructions string
	// URL is a page to register on instead, "" if the server names none.
	URL string
}

func (e *SignupNeedsMoreError) Error() string {
	msg := "the server asks for more than a username and a password"
	for _, s := range []string{e.Instructions, e.URL} {
		if s != "" {
			msg += ": " + s
		}
	}
	return msg
}

func needsMore(info registerInfo) error {
	return &SignupNeedsMoreError{Instructions: strings.TrimSpace(info.Instructions), URL: webURL(info.URL)}
}

// mediaURI is one place a form field's media is at (XEP-0221).
type mediaURI struct {
	Type string `xml:"type,attr"`
	URI  string `xml:",chardata"`
}

// bitsOfBinary is data sent along with what refers to it by cid (XEP-0231).
type bitsOfBinary struct {
	CID  string `xml:"cid,attr"`
	Data string `xml:",chardata"`
}

// captchaFields are XEP-0158's challenges: what to ask where a field has no
// label, and whether it's one that can be answered here. Those not are about
// sound or video, or a computation.
var captchaFields = map[string]struct {
	label      string
	answerable bool
}{
	"ocr":           {"Enter the text you see", true},
	"picture_q":     {"Answer the question you see", true},
	"picture_recog": {"Identify the picture", true},
	"qa":            {"Answer", true},
	"audio_recog":   {}, "speech_q": {}, "speech_recog": {},
	"video_q": {}, "video_recog": {}, "SHA-256": {},
}

// isCaptchaLink is whether the field name isn't a question, but a link to
// the CAPTCHA for clients that don't show it, as ejabberd has.
func isCaptchaLink(name string) bool { return name == "captcha-fallback-url" || name == "url" }

// signupForm is what info asks the user, and whether anything needs asking.
// It fails with a *SignupNeedsMoreError for what can't be answered here.
func signupForm(info registerInfo) (form SignupForm, needed bool, err error) {
	if info.Form == nil {
		form.Instructions = strings.TrimSpace(info.Instructions)
		for _, f := range info.Fields {
			name := f.XMLName.Local
			if f.XMLName.Space == registerNS && !slices.Contains([]string{"username", "password", "registered", "key"}, name) {
				form.Fields = append(form.Fields, FormField{Var: name, Label: registerFieldLabel(name), Required: &struct{}{}})
			}
		}
		if len(form.Fields) == 0 && webURL(info.URL) != "" && !info.asks("username") {
			return SignupForm{}, false, needsMore(info) // only on its page
		}
		return form, len(form.Fields) > 0, nil
	}

	var notes []string
	for _, s := range info.Form.Instructions {
		notes = append(notes, strings.TrimSpace(s))
	}
	if len(notes) == 0 {
		notes = append(notes, strings.TrimSpace(info.Instructions))
	}
	// A CAPTCHA's answers can be any so many of its challenges, besides
	// those required (XEP-0158 §3.2).
	answers, captchas, challenged := 1, 0, false
	var optional []int // the challenges in form.Fields not required
	var link string
	for _, f := range info.Form.Fields {
		if isCaptchaLink(f.Var) && link == "" {
			link = webURL(f.Value())
		}
	}
	for _, f := range info.Form.Fields {
		captcha, isCaptcha := captchaFields[f.Var]
		switch {
		case f.Var == "answers" && f.Type == "hidden":
			if n, err := strconv.Atoi(f.Value()); err == nil {
				answers = n
			}
			continue
		case f.Type == "fixed":
			if f.Var != "captcha-fallback-text" {
				notes = append(notes, strings.TrimSpace(strings.Join(f.Values, "\n")))
			}
			continue
		case isCaptchaLink(f.Var) && webURL(f.Value()) != "":
			continue
		case f.Type == "hidden" || f.Var == "username" || f.Var == "password":
			continue
		}
		challenged = challenged || isCaptcha
		answerable := f.Var != "" && (!isCaptcha || captcha.answerable)
		if answerable && (len(f.Media.URIs) > 0 || isCaptcha && f.Var != "qa") {
			// One picture is shown, so one field about a picture.
			answerable = form.Picture == nil && form.PictureURL == "" && form.setPicture(f.Media.URIs, info.Data, link)
		}
		if !answerable {
			if f.Required != nil {
				return SignupForm{}, false, needsMore(info)
			}
			continue
		}
		field := f.FormField
		if isCaptcha {
			captchas++
			if field.Label == "" {
				field.Label = captcha.label
			}
			if field.Required == nil {
				optional = append(optional, len(form.Fields))
			}
		}
		needed = needed || field.Required != nil
		switch field.Type {
		case "text-multi", "jid-single", "jid-multi":
			field.Type = "text-single"
		case "list-multi":
			field.Type = "list-single"
		}
		form.Fields = append(form.Fields, field)
	}
	if challenged && captchas < answers {
		return SignupForm{}, false, needsMore(info)
	}
	if captchas == answers {
		for _, i := range optional {
			form.Fields[i].Required = &struct{}{}
		}
	}
	form.Instructions = strings.Join(slices.DeleteFunc(notes, func(s string) bool { return s == "" }), "\n")
	return form, needed || challenged, nil
}

// asks is whether info has the field name.
func (info registerInfo) asks(name string) bool {
	return slices.ContainsFunc(info.Fields, func(f registerField) bool { return f.XMLName.Local == name })
}

// setPicture makes the picture at uris the form's, false if there's none:
// the one in data, else a link to it, link if uris have none.
func (form *SignupForm) setPicture(uris []mediaURI, data []bitsOfBinary, link string) bool {
	for _, u := range uris {
		if !strings.HasPrefix(u.Type, "image/") {
			continue
		}
		uri := strings.TrimSpace(u.URI)
		if cid, ok := strings.CutPrefix(uri, "cid:"); ok {
			for _, d := range data {
				if d.CID != cid {
					continue
				}
				if raw, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(d.Data), "")); err == nil && len(raw) > 0 {
					form.Picture, form.PictureURL = raw, ""
					return true
				}
			}
		} else if form.PictureURL == "" {
			form.PictureURL = webURL(uri)
		}
	}
	if form.PictureURL == "" {
		form.PictureURL = link
	}
	return form.PictureURL != ""
}

// registerFieldLabel is how XEP-0077's own field name is asked for.
func registerFieldLabel(name string) string {
	switch name {
	case "first", "last":
		name += " name"
	}
	return strings.ToUpper(name[:1]) + name[1:]
}

// webURL is s if it's a web address, "" if not: a browser is to open it.
func webURL(s string) string {
	s = strings.TrimSpace(s)
	if u, err := url.Parse(s); err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		return ""
	}
	return s
}
