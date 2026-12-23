package runtime

// The terminal's input decoded into the UI's events: key presses in every
// encoding kage asks for or meets (legacy, xterm modifyOtherKeys, the Kitty
// keyboard protocol), SGR and X10 mouse reports, focus, bracketed paste.
// Everything else a terminal sends (replies to queries) is consumed and
// dropped. It decodes as ultraviolet's terminal reader (MIT, Copyright (c)
// 2023-2025 Charmbracelet, Inc) did under Bubble Tea.

import (
	"context"
	"io"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/clipperhouse/uax29/v2/graphemes"

	"github.com/jim-ww/kage/ui/event"
	"github.com/jim-ww/kage/ui/keyname"
)

// escTimeout is how long a lone escape (or the start of a sequence) waits
// for what follows before it's taken as it is.
const escTimeout = 50 * time.Millisecond

const (
	esc = 0x1b
	del = 0x7f
	sp  = 0x20
	// 8-bit C1 introducers.
	c1SS3 = 0x8f
	c1DCS = 0x90
	c1SOS = 0x98
	c1CSI = 0x9b
	c1ST  = 0x9c
	c1OSC = 0x9d
	c1PM  = 0x9e
	c1APC = 0x9f
	can   = 0x18
	sub   = 0x1a
	bel   = 0x07
)

// KeyRelease is a key let go (Kitty protocol); the UI ignores them.
type KeyRelease keyname.Key

type (
	// unknown is bytes that may be the start of a sequence: waited on
	// until more come or the escape timeout passes.
	unknown struct{}
	// ignored is a sequence consumed and dropped (a cancelled one).
	ignored struct{}
	// reply is a terminal's reply to a query, or a sequence kage doesn't
	// use: consumed and dropped.
	reply      struct{}
	pasteStart struct{}
	pasteEnd   struct{}
	// multi is several events from one sequence.
	multi []any
)

// param is one CSI parameter.
type param struct {
	v       int
	missing bool
	// more: a sub-parameter follows (':').
	more bool
}

type params []param

// get is parameter i's value, def if it's missing or absent; ok is false
// when absent.
func (p params) get(i, def int) (v int, ok bool) {
	if i < 0 || i >= len(p) {
		return def, false
	}
	if p[i].missing {
		return def, true
	}
	return p[i].v, true
}

func (p param) or(def int) int {
	if p.missing {
		return def
	}
	return p.v
}

// decoder turns bytes into events.
type decoder struct {
	paste []byte
	// inPaste is set between a paste's start and end.
	inPaste bool
	table   map[string]keyname.Key
}

func newDecoder() *decoder { return &decoder{table: keysTable()} }

// decode reads one event from buf: the bytes it took and the event.
func (d *decoder) decode(buf []byte) (int, any) {
	if len(buf) == 0 {
		return 0, nil
	}
	switch b := buf[0]; b {
	case esc:
		if len(buf) == 1 {
			return 1, keyname.Key{Code: keyname.KeyEscape}
		}
		switch buf[1] {
		case 'O':
			return d.parseSS3(buf)
		case 'P':
			return d.parseDCS(buf)
		case '[':
			return d.parseCSI(buf)
		case ']':
			return d.parseOSC(buf)
		case '_':
			return d.parseStTerminated(c1APC, '_')(buf)
		case '^':
			return d.parseStTerminated(c1PM, '^')(buf)
		case 'X':
			return d.parseStTerminated(c1SOS, 'X')(buf)
		default:
			n, e := d.decode(buf[1:])
			if k, ok := e.(keyname.Key); ok {
				k.Text = ""
				k.Mod |= keyname.ModAlt
				return n + 1, k
			}
			return 1, keyname.Key{Code: keyname.KeyEscape}
		}
	case c1SS3:
		return d.parseSS3(buf)
	case c1DCS:
		return d.parseDCS(buf)
	case c1CSI:
		return d.parseCSI(buf)
	case c1OSC:
		return d.parseOSC(buf)
	case c1APC:
		return d.parseStTerminated(c1APC, '_')(buf)
	case c1PM:
		return d.parseStTerminated(c1PM, '^')(buf)
	case c1SOS:
		return d.parseStTerminated(c1SOS, 'X')(buf)
	default:
		if b <= 0x1f || b == del || b == sp {
			return 1, parseControl(b)
		} else if b >= 0x80 && b <= c1APC {
			return 1, keyname.Key{Code: rune(b) - 0x40, Mod: keyname.ModCtrl | keyname.ModAlt}
		}
		return parseUTF8(buf)
	}
}

// csiCmd is a CSI sequence's final byte with its prefix (<=>?) and
// intermediate byte.
type csiCmd struct {
	prefix, intermed, final byte
}

func (d *decoder) parseCSI(b []byte) (int, any) {
	if len(b) == 2 && b[0] == esc {
		return 2, keyname.Key{Code: rune(b[1]), Mod: keyname.ModAlt}
	}
	var cmd csiCmd
	var pa params
	i := 0
	if b[i] == c1CSI || b[i] == esc {
		i++
	}
	if i < len(b) && b[i-1] == esc && b[i] == '[' {
		i++
	}
	if i < len(b) && b[i] >= '<' && b[i] <= '?' {
		cmd.prefix = b[i]
	}
	const maxParams = 32
	cur := param{missing: true}
	j := 0
	for ; i < len(b) && len(pa) < maxParams && b[i] >= 0x30 && b[i] <= 0x3f; i, j = i+1, j+1 {
		if b[i] >= '0' && b[i] <= '9' {
			if cur.missing {
				cur.missing, cur.v = false, 0
			}
			cur.v = cur.v*10 + int(b[i]-'0')
		}
		if b[i] == ':' {
			cur.more = true
		}
		if b[i] == ';' || b[i] == ':' {
			pa = append(pa, cur)
			cur = param{missing: true}
		}
	}
	if j > 0 && len(pa) < maxParams {
		pa = append(pa, cur)
	}
	for ; i < len(b) && b[i] >= 0x20 && b[i] <= 0x2f; i++ {
		cmd.intermed = b[i]
	}
	if i >= len(b) || b[i] < 0x40 || b[i] > 0x7e {
		if cmd.intermed == '$' && b[i-1] == '$' {
			buf := append(append([]byte(nil), b[:i-1]...), '~')
			n, ev := d.parseCSI(buf)
			if k, ok := ev.(keyname.Key); ok {
				k.Mod |= keyname.ModShift
				return n, k
			}
		}
		return i, unknown{}
	}
	cmd.final = b[i]
	i++
	if cmd.prefix != 0 && cmd.prefix != '<' && cmd.prefix != '?' && cmd.prefix != '>' {
		return i, reply{}
	}
	switch {
	case cmd.prefix == '<' && cmd.intermed == 0 && (cmd.final == 'm' || cmd.final == 'M'):
		if len(pa) == 3 {
			return i, sgrMouse(cmd.final == 'm', pa)
		}
		return i, reply{}
	case cmd.prefix != 0:
		// Replies: mode, device attributes, keyboard flags, cursor
		// position, colour scheme.
		return i, reply{}
	}
	if cmd.intermed != 0 {
		return i, reply{}
	}
	switch cmd.final {
	case 'I':
		return i, FocusMsg{}
	case 'O':
		return i, BlurMsg{}
	case 'R', 'a', 'b', 'c', 'd', 'A', 'B', 'C', 'D', 'E', 'F', 'H', 'P', 'Q', 'S', 'Z':
		if cmd.final == 'R' {
			row, rok := pa.get(0, 1)
			col, cok := pa.get(1, 1)
			if len(pa) == 2 && rok && cok {
				// A cursor position report, or shift/alt/ctrl+F3 encoded
				// as one.
				if row == 1 && col-1 <= int(keyname.ModMeta|keyname.ModShift|keyname.ModAlt|keyname.ModCtrl) {
					return i, multi{keyname.Key{Code: keyname.KeyF3, Mod: keyname.Mod(col - 1)}, reply{}}
				}
				return i, reply{}
			}
			if len(pa) != 0 {
				return i, reply{}
			}
		}
		var k keyname.Key
		switch f := cmd.final; f {
		case 'a', 'b', 'c', 'd':
			k = keyname.Key{Code: keyname.KeyUp + rune(f-'a'), Mod: keyname.ModShift}
		case 'A', 'B', 'C', 'D':
			k = keyname.Key{Code: keyname.KeyUp + rune(f-'A')}
		case 'E':
			k = keyname.Key{Code: keyname.KeyBegin}
		case 'F':
			k = keyname.Key{Code: keyname.KeyEnd}
		case 'H':
			k = keyname.Key{Code: keyname.KeyHome}
		case 'P', 'Q', 'R', 'S':
			k = keyname.Key{Code: keyname.KeyF1 + rune(f-'P')}
		case 'Z':
			k = keyname.Key{Code: keyname.KeyTab, Mod: keyname.ModShift}
		}
		id, _ := pa.get(0, 1)
		mod, _ := pa.get(1, 1)
		if len(pa) > 2 && !pa[1].more || id != 1 {
			return i, reply{}
		}
		if len(pa) > 1 && id == 1 && mod != -1 {
			k.Mod |= keyname.Mod(mod - 1)
		}
		return i, kittyExt(pa, k)
	case 'M':
		if i+3 > len(b) {
			return i, reply{}
		}
		return i + 3, x10Mouse(b[i : i+3])
	case 'u':
		if len(pa) == 0 {
			return i, reply{}
		}
		return i, kittyKey(pa)
	case '@', '^', '~':
		if len(pa) == 0 {
			return i, reply{}
		}
		p0, _ := pa.get(0, 0)
		if cmd.final == '~' {
			switch p0 {
			case 27:
				if len(pa) != 3 {
					return i, reply{}
				}
				return i, modifyOtherKeys(pa)
			case 200:
				return i, pasteStart{}
			case 201:
				return i, pasteEnd{}
			}
		}
		k, ok := tildeKey(p0)
		if !ok {
			return i, reply{}
		}
		if mod, _ := pa.get(1, -1); len(pa) > 1 && mod != -1 {
			k.Mod |= keyname.Mod(mod - 1)
		}
		switch cmd.final {
		case '~':
			return i, kittyExt(pa, k)
		case '^':
			k.Mod |= keyname.ModCtrl
		case '@':
			k.Mod |= keyname.ModCtrl | keyname.ModShift
		}
		return i, k
	}
	return i, reply{}
}

// tildeKey is the key CSI n ~ reports.
func tildeKey(n int) (keyname.Key, bool) {
	switch {
	case n == 1:
		return keyname.Key{Code: keyname.KeyHome}, true
	case n == 2:
		return keyname.Key{Code: keyname.KeyInsert}, true
	case n == 3:
		return keyname.Key{Code: keyname.KeyDelete}, true
	case n == 4:
		return keyname.Key{Code: keyname.KeyEnd}, true
	case n == 5:
		return keyname.Key{Code: keyname.KeyPgUp}, true
	case n == 6:
		return keyname.Key{Code: keyname.KeyPgDown}, true
	case n == 7:
		return keyname.Key{Code: keyname.KeyHome}, true
	case n == 8:
		return keyname.Key{Code: keyname.KeyEnd}, true
	case n >= 11 && n <= 15:
		return keyname.Key{Code: keyname.KeyF1 + rune(n-11)}, true
	case n >= 17 && n <= 21:
		return keyname.Key{Code: keyname.KeyF6 + rune(n-17)}, true
	case n >= 23 && n <= 26:
		return keyname.Key{Code: keyname.KeyF11 + rune(n-23)}, true
	case n == 28 || n == 29:
		return keyname.Key{Code: keyname.KeyF15 + rune(n-28)}, true
	case n >= 31 && n <= 34:
		return keyname.Key{Code: keyname.KeyF17 + rune(n-31)}, true
	}
	return keyname.Key{}, false
}

func (d *decoder) parseSS3(b []byte) (int, any) {
	if len(b) == 2 && b[0] == esc {
		return 2, keyname.Key{Code: unicode.ToLower(rune(b[1])), Mod: keyname.ModShift | keyname.ModAlt}
	}
	i := 0
	if b[i] == c1SS3 || b[i] == esc {
		i++
	}
	if i < len(b) && b[i-1] == esc && b[i] == 'O' {
		i++
	}
	mod := 0
	for ; i < len(b) && b[i] >= '0' && b[i] <= '9'; i++ {
		mod = mod*10 + int(b[i]-'0')
	}
	if i >= len(b) || b[i] < 0x21 || b[i] > 0x7e {
		return i, unknown{}
	}
	gl := b[i]
	i++
	var k keyname.Key
	switch gl {
	case 'a', 'b', 'c', 'd':
		k = keyname.Key{Code: keyname.KeyUp + rune(gl-'a'), Mod: keyname.ModCtrl}
	case 'A', 'B', 'C', 'D':
		k = keyname.Key{Code: keyname.KeyUp + rune(gl-'A')}
	case 'E':
		k = keyname.Key{Code: keyname.KeyBegin}
	case 'F':
		k = keyname.Key{Code: keyname.KeyEnd}
	case 'H':
		k = keyname.Key{Code: keyname.KeyHome}
	case 'P', 'Q', 'R', 'S':
		k = keyname.Key{Code: keyname.KeyF1 + rune(gl-'P')}
	case 'M':
		k = keyname.Key{Code: keyname.KeyKpEnter}
	case 'X':
		k = keyname.Key{Code: keyname.KeyKpEqual}
	case 'j', 'k', 'l', 'm', 'n', 'o', 'p', 'q', 'r', 's', 't', 'u', 'v', 'w', 'x', 'y':
		k = keyname.Key{Code: keyname.KeyKpMultiply + rune(gl-'j')}
	default:
		return i, reply{}
	}
	if mod > 0 {
		k.Mod |= keyname.Mod(mod - 1)
	}
	return i, k
}

func isAny(b byte, set ...byte) bool {
	for _, s := range set {
		if b == s {
			return true
		}
	}
	return false
}

func (d *decoder) parseOSC(b []byte) (int, any) {
	defaultKey := func() keyname.Key { return keyname.Key{Code: rune(b[1]), Mod: keyname.ModAlt} }
	if len(b) == 2 && b[0] == esc {
		return 2, defaultKey()
	}
	i := 0
	if b[i] == c1OSC || b[i] == esc {
		i++
	}
	if i < len(b) && b[i-1] == esc && b[i] == ']' {
		i++
	}
	var start, end int
	cmd := -1
	for ; i < len(b) && b[i] >= '0' && b[i] <= '9'; i++ {
		if cmd == -1 {
			cmd = 0
		} else {
			cmd *= 10
		}
		cmd += int(b[i] - '0')
	}
	if i < len(b) && b[i] == ';' {
		i++
		start = i
	}
	for ; i < len(b); i++ {
		if isAny(b[i], bel, esc, c1ST, can, sub) {
			break
		}
	}
	if i >= len(b) {
		return i, unknown{}
	}
	end = i
	i++
	switch b[i-1] {
	case can, sub:
		return i, ignored{}
	case esc:
		if i >= len(b) || b[i] != '\\' {
			if cmd == -1 || (start == 0 && end == 2) {
				return 2, defaultKey()
			}
			return i, ignored{}
		}
		i++
	}
	if end <= start {
		return i, unknown{}
	}
	return i, reply{}
}

// parseStTerminated reads a string sequence ended by ST (SOS, PM, APC).
func (d *decoder) parseStTerminated(intro8, intro7 byte) func([]byte) (int, any) {
	defaultKey := func(b []byte) (int, any) {
		switch intro8 {
		case c1SOS:
			return 2, keyname.Key{Code: unicode.ToLower(rune(b[1])), Mod: keyname.ModShift | keyname.ModAlt}
		case c1PM, c1APC:
			return 2, keyname.Key{Code: rune(b[1]), Mod: keyname.ModAlt}
		}
		return 0, nil
	}
	return func(b []byte) (int, any) {
		if len(b) == 2 && b[0] == esc {
			return defaultKey(b)
		}
		i := 0
		if b[i] == intro8 || b[i] == esc {
			i++
		}
		if i < len(b) && b[i-1] == esc && b[i] == intro7 {
			i++
		}
		start := i
		for ; i < len(b); i++ {
			if isAny(b[i], esc, c1ST, can, sub) {
				break
			}
		}
		if i >= len(b) {
			return i, unknown{}
		}
		end := i
		i++
		switch b[i-1] {
		case can, sub:
			return i, ignored{}
		case esc:
			if i >= len(b) || b[i] != '\\' {
				if start == end {
					return defaultKey(b)
				}
				return i, ignored{}
			}
			i++
		}
		return i, reply{}
	}
}

func (d *decoder) parseDCS(b []byte) (int, any) {
	if len(b) == 2 && b[0] == esc {
		return 2, keyname.Key{Code: unicode.ToLower(rune(b[1])), Mod: keyname.ModShift | keyname.ModAlt}
	}
	i := 0
	if b[i] == c1DCS || b[i] == esc {
		i++
	}
	if i < len(b) && b[i-1] == esc && b[i] == 'P' {
		i++
	}
	nparams := 0
	for j := 0; i < len(b) && nparams < 16 && b[i] >= 0x30 && b[i] <= 0x3f; i, j = i+1, j+1 {
		if b[i] == ';' || b[i] == ':' {
			nparams++
		}
	}
	for ; i < len(b) && b[i] >= 0x20 && b[i] <= 0x2f; i++ {
	}
	if i >= len(b) || b[i] < 0x40 || b[i] > 0x7e {
		return i, unknown{}
	}
	i++
	start := i
	for ; i < len(b); i++ {
		if b[i] == c1ST || b[i] == esc {
			break
		}
	}
	if i >= len(b) {
		return i, unknown{}
	}
	end := i
	i++
	if i < len(b) && b[i-1] == esc && b[i] == '\\' {
		i++
	}
	_ = start
	_ = end
	return i, reply{}
}

func parseUTF8(b []byte) (int, any) {
	c := b[0]
	if c <= 0x1f || c == del {
		return 1, parseControl(c)
	} else if c > 0x1f && c < del {
		code := rune(c)
		k := keyname.Key{Code: code, Text: string(code)}
		if unicode.IsUpper(code) {
			k.Code = unicode.ToLower(code)
			k.ShiftedCode = code
			k.Mod |= keyname.ModShift
		}
		return 1, k
	}
	code, _ := utf8.DecodeRune(b)
	if code == utf8.RuneError {
		// Invalid, or cut short: the rest may still come.
		return 1, unknown{}
	}
	cluster := firstCluster(b)
	if utf8.RuneCountInString(cluster) > 1 {
		code = keyname.KeyExtended
	}
	return len(cluster), keyname.Key{Code: code, Text: cluster}
}

// firstCluster is b's first grapheme cluster, from its valid UTF-8 only.
func firstCluster(b []byte) string {
	valid := 0
	for valid < len(b) {
		r, size := utf8.DecodeRune(b[valid:])
		if r == utf8.RuneError && size <= 1 {
			break
		}
		valid += size
	}
	b = b[:valid]
	g := graphemes.FromBytes(b)
	if g.Next() {
		return string(g.Value())
	}
	return string(b)
}

func parseControl(b byte) any {
	switch b {
	case 0x00:
		return keyname.Key{Code: keyname.KeySpace, Mod: keyname.ModCtrl}
	case 0x08:
		return keyname.Key{Code: 'h', Mod: keyname.ModCtrl}
	case 0x09:
		return keyname.Key{Code: keyname.KeyTab}
	case 0x0d:
		return keyname.Key{Code: keyname.KeyEnter}
	case esc:
		return keyname.Key{Code: keyname.KeyEscape}
	case del:
		return keyname.Key{Code: keyname.KeyBackspace}
	case sp:
		return keyname.Key{Code: keyname.KeySpace, Text: " "}
	}
	switch {
	case b >= 0x01 && b <= 0x1a:
		return keyname.Key{Code: rune(b + 0x60), Mod: keyname.ModCtrl}
	case b >= 0x1c && b <= 0x1f:
		return keyname.Key{Code: rune(b + 0x40), Mod: keyname.ModCtrl}
	}
	return reply{}
}

func modifyOtherKeys(pa params) any {
	xmod, _ := pa.get(1, 1)
	xrune, _ := pa.get(2, 1)
	mod := keyname.Mod(xmod - 1)
	r := rune(xrune)
	switch r {
	case 0x08, del:
		return keyname.Key{Mod: mod, Code: keyname.KeyBackspace}
	case 0x09:
		return keyname.Key{Mod: mod, Code: keyname.KeyTab}
	case 0x0d:
		return keyname.Key{Mod: mod, Code: keyname.KeyEnter}
	case esc:
		return keyname.Key{Mod: mod, Code: keyname.KeyEscape}
	}
	k := keyname.Key{Code: r, Mod: mod}
	if k.Mod <= keyname.ModShift {
		k.Text = string(r)
	}
	return k
}

// fromKittyMod is the Kitty protocol's modifier bits as Mods.
func fromKittyMod(mod int) keyname.Mod {
	var m keyname.Mod
	for bit, km := range []keyname.Mod{keyname.ModShift, keyname.ModAlt, keyname.ModCtrl, keyname.ModSuper,
		keyname.ModHyper, keyname.ModMeta, keyname.ModCapsLock, keyname.ModNumLock} {
		if mod&(1<<bit) != 0 {
			m |= km
		}
	}
	return m
}

// kittyKey reads a CSI u key report: code:shifted:base ; mods:event ; text.
func kittyKey(pa params) any {
	var release bool
	var key keyname.Key
	paramIdx, subIdx := 0, 0
	for _, p := range pa {
		switch paramIdx {
		case 0:
			switch subIdx {
			case 0:
				code := p.or(1)
				if k, ok := kittyKeys[code]; ok {
					key = k
				} else {
					r := rune(code)
					if !utf8.ValidRune(r) {
						r = utf8.RuneError
					}
					key.Code = r
				}
			case 2:
				if b := rune(p.or(1)); unicode.IsPrint(b) {
					key.BaseCode = b
				}
				fallthrough
			case 1:
				if s := rune(p.or(1)); unicode.IsPrint(s) {
					key.ShiftedCode = s
				}
			}
		case 1:
			switch subIdx {
			case 0:
				if mod := p.or(1); mod > 1 {
					key.Mod = fromKittyMod(mod - 1)
					if key.Mod > keyname.ModShift {
						key.Text = ""
					}
				}
			case 1:
				switch p.or(1) {
				case 2:
					key.IsRepeat = true
				case 3:
					release = true
				}
			}
		case 2:
			if code := p.or(0); code != 0 {
				key.Text += string(rune(code))
			}
		}
		subIdx++
		if !p.more {
			paramIdx++
			subIdx = 0
		}
	}
	mod := key.Mod &^ keyname.ModNumLock
	printMod := mod <= keyname.ModShift || mod == keyname.ModCapsLock || mod == (keyname.ModShift|keyname.ModCapsLock)
	keypad := key.Code >= keyname.KeyKpEqual && key.Code <= keyname.KeyKpSep
	if key.Text == "" && keypad && printMod {
		switch {
		case key.Code >= keyname.KeyKp0 && key.Code <= keyname.KeyKp9:
			key.Text = string('0' + key.Code - keyname.KeyKp0)
		case key.Code == keyname.KeyKpEqual:
			key.Text = "="
		case key.Code == keyname.KeyKpMultiply:
			key.Text = "*"
		case key.Code == keyname.KeyKpPlus:
			key.Text = "+"
		case key.Code == keyname.KeyKpMinus:
			key.Text = "-"
		case key.Code == keyname.KeyKpDecimal:
			key.Text = "."
		case key.Code == keyname.KeyKpDivide:
			key.Text = "/"
		case key.Code == keyname.KeyKpSep:
			key.Text = ","
		}
	}
	if key.Text == "" && unicode.IsPrint(key.Code) && printMod {
		if mod == 0 {
			key.Text = string(key.Code)
		} else {
			desiredCase := unicode.ToLower
			if mod.Contains(keyname.ModShift) || mod.Contains(keyname.ModCapsLock) {
				desiredCase = unicode.ToUpper
			}
			if key.ShiftedCode != 0 {
				key.Text = string(key.ShiftedCode)
			} else {
				key.Text = string(desiredCase(key.Code))
			}
		}
	}
	if release {
		return KeyRelease(key)
	}
	return key
}

// kittyExt applies the Kitty protocol's event type (repeat, release) to a
// legacy-encoded key.
func kittyExt(pa params, k keyname.Key) any {
	if len(pa) > 2 && pa[1].more {
		switch pa[2].or(1) {
		case 2:
			k.IsRepeat = true
		case 3:
			return KeyRelease(k)
		}
	}
	return k
}

func sgrMouse(release bool, pa params) any {
	x, ok := pa.get(1, 1)
	if !ok {
		x = 1
	}
	y, ok := pa.get(2, 1)
	if !ok {
		y = 1
	}
	b, _ := pa.get(0, 0)
	mod, btn, _, motion := mouseButton(b)
	m := event.Mouse{X: x - 1, Y: y - 1, Button: btn, Mod: mod}
	switch {
	case isWheel(btn):
		return event.MouseWheel(m)
	case !motion && release:
		return event.MouseRelease(m)
	case motion:
		return event.MouseMotion(m)
	}
	return event.MouseClick(m)
}

func x10Mouse(v []byte) any {
	b := int(v[0])
	if b >= 32 {
		b -= 32
	}
	mod, btn, release, motion := mouseButton(b)
	m := event.Mouse{X: int(v[1]) - 32 - 1, Y: int(v[2]) - 32 - 1, Button: btn, Mod: mod}
	switch {
	case isWheel(btn):
		return event.MouseWheel(m)
	case motion:
		return event.MouseMotion(m)
	case release:
		return event.MouseRelease(m)
	}
	return event.MouseClick(m)
}

func mouseButton(b int) (mod keyname.Mod, btn event.MouseButton, release, motion bool) {
	const (
		bitShift  = 0b0000_0100
		bitAlt    = 0b0000_1000
		bitCtrl   = 0b0001_0000
		bitMotion = 0b0010_0000
		bitWheel  = 0b0100_0000
		bitAdd    = 0b1000_0000
		bitsMask  = 0b0000_0011
	)
	if b&bitAlt != 0 {
		mod |= keyname.ModAlt
	}
	if b&bitCtrl != 0 {
		mod |= keyname.ModCtrl
	}
	if b&bitShift != 0 {
		mod |= keyname.ModShift
	}
	switch {
	case b&bitAdd != 0:
		btn = event.MouseBackward + event.MouseButton(b&bitsMask)
	case b&bitWheel != 0:
		btn = event.MouseWheelUp + event.MouseButton(b&bitsMask)
	default:
		btn = event.MouseLeft + event.MouseButton(b&bitsMask)
		if b&bitsMask == bitsMask {
			btn = event.MouseNone
			release = true
		}
	}
	if b&bitMotion != 0 && !isWheel(btn) {
		motion = true
	}
	return mod, btn, release, motion
}

func isWheel(b event.MouseButton) bool { return b >= event.MouseWheelUp && b <= event.MouseWheelRight }

// scan decodes the events at the start of buf: the bytes taken and the
// events. Unless expired, a sequence cut short (or an escape that may
// start one) is left for more bytes to arrive.
func (d *decoder) scan(buf []byte, expired bool) (total int, events []any) {
	if len(buf) == 0 {
		return 0, nil
	}
	if len(buf) > 2 && buf[0] == esc {
		if k, ok := d.table[string(buf)]; ok {
			return len(buf), []any{k}
		}
	}
	for len(buf) > 0 {
		startsEsc := buf[0] == esc
		n, ev := d.decode(buf)
		if d.inPaste {
			if _, end := ev.(pasteEnd); !end {
				switch e := ev.(type) {
				case keyname.Key:
					if len(e.Text) > 0 {
						d.paste = append(d.paste, e.Text...)
					} else {
						if startsEsc && n <= 2 && !expired {
							return total, events
						}
						d.paste = append(d.paste, buf[:n]...)
					}
				case unknown:
					if !expired {
						return total, events
					}
				}
				buf = buf[n:]
				total += n
				continue
			}
		}
		var isUnknown bool
		switch ev.(type) {
		case ignored:
			ev = nil
		case unknown:
			isUnknown = true
			if !expired {
				return total, events
			}
			if k, ok := d.table[string(buf[:n])]; ok {
				return total + n, append(events, k)
			}
		case pasteStart:
			d.inPaste, d.paste = true, d.paste[:0]
		case pasteEnd:
			var paste []rune
			for p := d.paste; len(p) > 0; {
				r, w := utf8.DecodeRune(p)
				if r != utf8.RuneError {
					paste = append(paste, r)
				}
				p = p[w:]
			}
			d.inPaste, d.paste = false, nil
			ev = event.Paste{Content: string(paste)}
		}
		if !isUnknown && ev != nil {
			if startsEsc && n <= 2 && !expired {
				return total, events
			}
			if m, ok := ev.(multi); ok {
				events = append(events, m...)
			} else {
				events = append(events, ev)
			}
		}
		buf = buf[n:]
		total += n
	}
	return total, events
}

// streamInput reads r until ctx ends or it fails, sending each decoded
// event, as the UI takes it, to post. A sequence cut short is completed by
// the next read, or taken as it is after escTimeout.
func streamInput(ctx context.Context, r io.Reader, post func(Msg)) error {
	d := newDecoder()
	readc := make(chan []byte)
	errc := make(chan error, 1)
	go func() {
		for {
			buf := make([]byte, 4096)
			n, err := r.Read(buf)
			if err != nil {
				errc <- err
				return
			}
			select {
			case readc <- buf[:n]:
			case <-ctx.Done():
				return
			}
		}
	}()
	var pending []byte
	timer := time.NewTimer(escTimeout)
	timer.Stop()
	deadline := time.Now()
	send := func(expired bool) {
		n, events := d.scan(pending, expired)
		pending = pending[n:]
		for _, ev := range events {
			if msg := inputMsg(ev); msg != nil {
				post(msg)
			}
		}
	}
	rearm := func() {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		if len(pending) > 0 {
			timer.Reset(escTimeout)
		}
	}
	for {
		select {
		case <-ctx.Done():
			send(true)
			return nil
		case err := <-errc:
			send(true)
			if err == io.EOF {
				return nil
			}
			return err
		case <-timer.C:
			if len(pending) > 0 && time.Now().After(deadline) {
				send(true)
			}
			rearm()
		case read := <-readc:
			pending = append(pending, read...)
			deadline = time.Now().Add(escTimeout)
			send(false)
			rearm()
		}
	}
}

// inputMsg is a decoded event as the UI takes it; nil for what it doesn't
// (releases, replies).
func inputMsg(ev any) Msg {
	switch e := ev.(type) {
	case keyname.Key, event.MouseClick, event.MouseRelease, event.MouseMotion, event.MouseWheel, event.Paste, FocusMsg, BlurMsg:
		return e
	}
	return nil
}

// DecodeInput is every event in b, as the terminal reader takes it once
// nothing more arrives: key presses and releases (KeyRelease), mouse,
// paste, focus; replies dropped.
func DecodeInput(b []byte) []any {
	d := newDecoder()
	var out []any
	for len(b) > 0 {
		n, events := d.scan(b, true)
		for _, ev := range events {
			switch ev.(type) {
			case reply, ignored, unknown, pasteStart, pasteEnd:
				continue
			}
			out = append(out, ev)
		}
		if n == 0 {
			break
		}
		b = b[n:]
	}
	return out
}
