package runtime

import (
	"strconv"

	"github.com/jim-ww/kage/ui/keyname"
)

// keysTable is the legacy key sequences recognised when one arrives alone,
// and alt+ each of them.
func keysTable() map[string]keyname.Key {
	type K = keyname.Key
	ctrl := keyname.ModCtrl
	table := map[string]K{
		"\x00":   {Code: keyname.KeySpace, Mod: ctrl},
		"\x09":   {Code: keyname.KeyTab},
		"\x0d":   {Code: keyname.KeyEnter},
		"\x1b":   {Code: keyname.KeyEscape},
		"\x1c":   {Code: '\\', Mod: ctrl},
		"\x1d":   {Code: ']', Mod: ctrl},
		"\x1e":   {Code: '^', Mod: ctrl},
		"\x1f":   {Code: '_', Mod: ctrl},
		" ":      {Code: keyname.KeySpace, Text: " "},
		"\x7f":   {Code: keyname.KeyBackspace},
		"\x1b[Z": {Code: keyname.KeyTab, Mod: keyname.ModShift},
		"\x1b[E": {Code: keyname.KeyBegin},
		"\x1b[P": {Code: keyname.KeyF1}, "\x1b[Q": {Code: keyname.KeyF2},
		"\x1b[R": {Code: keyname.KeyF3}, "\x1b[S": {Code: keyname.KeyF4},
		"\x1bOE": {Code: keyname.KeyBegin},
		"\x1bOl": {Code: keyname.KeyKpComma},
	}
	for b := byte(0x01); b <= 0x1a; b++ {
		if _, ok := table[string(b)]; !ok {
			table[string(b)] = K{Code: rune(b + 0x60), Mod: ctrl}
		}
	}
	csiFunc := map[string]K{
		"A": {Code: keyname.KeyUp}, "B": {Code: keyname.KeyDown},
		"C": {Code: keyname.KeyRight}, "D": {Code: keyname.KeyLeft},
		"E": {Code: keyname.KeyBegin}, "F": {Code: keyname.KeyEnd},
		"H": {Code: keyname.KeyHome}, "P": {Code: keyname.KeyF1},
		"Q": {Code: keyname.KeyF2}, "R": {Code: keyname.KeyF3},
		"S": {Code: keyname.KeyF4},
	}
	ss3Func := map[string]K{
		"M": {Code: keyname.KeyKpEnter}, "X": {Code: keyname.KeyKpEqual},
		"j": {Code: keyname.KeyKpMultiply}, "k": {Code: keyname.KeyKpPlus},
		"l": {Code: keyname.KeyKpComma}, "m": {Code: keyname.KeyKpMinus},
		"n": {Code: keyname.KeyKpDecimal}, "o": {Code: keyname.KeyKpDivide},
	}
	for i := 0; i <= 9; i++ {
		ss3Func[string(rune('p'+i))] = K{Code: keyname.KeyKp0 + rune(i)}
	}
	tilde := map[string]K{
		"1": {Code: keyname.KeyHome}, "2": {Code: keyname.KeyInsert},
		"3": {Code: keyname.KeyDelete}, "4": {Code: keyname.KeyEnd},
		"5": {Code: keyname.KeyPgUp}, "6": {Code: keyname.KeyPgDown},
		"7": {Code: keyname.KeyHome}, "8": {Code: keyname.KeyEnd},
	}
	fkeys := []struct {
		n    string
		code rune
	}{{"11", keyname.KeyF1}, {"12", keyname.KeyF2}, {"13", keyname.KeyF3}, {"14", keyname.KeyF4}, {"15", keyname.KeyF5},
		{"17", keyname.KeyF6}, {"18", keyname.KeyF7}, {"19", keyname.KeyF8}, {"20", keyname.KeyF9}, {"21", keyname.KeyF10},
		{"23", keyname.KeyF11}, {"24", keyname.KeyF12}, {"25", keyname.KeyF13}, {"26", keyname.KeyF14},
		{"28", keyname.KeyF15}, {"29", keyname.KeyF16}, {"31", keyname.KeyF17}, {"32", keyname.KeyF18},
		{"33", keyname.KeyF19}, {"34", keyname.KeyF20}}
	for _, f := range fkeys {
		tilde[f.n] = K{Code: f.code}
	}
	for k, v := range csiFunc {
		table["\x1b["+k] = v
	}
	for k, v := range ss3Func {
		table["\x1bO"+k] = v
	}
	for k, v := range csiFunc {
		if k == "E" || k == "P" || k == "Q" || k == "R" || k == "S" || k == "A" || k == "B" || k == "C" || k == "D" || k == "F" || k == "H" {
			table["\x1bO"+k] = v
		}
	}
	for k, v := range tilde {
		table["\x1b["+k+"~"] = v
	}
	for i, k := range []string{"a", "b", "c", "d"} {
		table["\x1b["+k] = K{Code: keyname.KeyUp + rune(i), Mod: keyname.ModShift}
		table["\x1bO"+k] = K{Code: keyname.KeyUp + rune(i), Mod: ctrl}
	}
	for k, v := range tilde {
		v.Mod = keyname.ModShift
		table["\x1b["+k+"$"] = v
		v.Mod = ctrl
		table["\x1b["+k+"^"] = v
		v.Mod = keyname.ModShift | ctrl
		table["\x1b["+k+"@"] = v
	}
	alt := map[string]K{}
	for seq, k := range table {
		k.Mod |= keyname.ModAlt
		k.Text = ""
		alt["\x1b"+seq] = k
	}
	for seq, k := range alt {
		table[seq] = k
	}
	other := map[int]K{0x08: {Code: keyname.KeyBackspace}, 0x09: {Code: keyname.KeyTab}, 0x0d: {Code: keyname.KeyEnter},
		0x1b: {Code: keyname.KeyEscape}, 0x7f: {Code: keyname.KeyBackspace}}
	for m := keyname.Mod(1); m <= 15; m++ {
		mod := keyname.Mod(0)
		for bit, km := range []keyname.Mod{keyname.ModShift, keyname.ModAlt, ctrl, keyname.ModMeta} {
			if m&(1<<bit) != 0 {
				mod |= km
			}
		}
		x := strconv.Itoa(int(m) + 1)
		for k, v := range csiFunc {
			v.Mod = mod
			table["\x1b[1;"+x+k] = v
		}
		for k, v := range ss3Func {
			v.Mod = mod
			table["\x1bO"+x+k] = v
		}
		for k, v := range tilde {
			v.Mod = mod
			table["\x1b["+k+";"+x+"~"] = v
		}
		for code, v := range other {
			v.Mod = mod
			table["\x1b[27;"+x+";"+strconv.Itoa(code)+"~"] = v
		}
	}
	return table
}

// kittyKeys is the Kitty protocol's codes for keys that aren't
// characters, and the C0 controls' keys.
var kittyKeys = func() map[int]keyname.Key {
	m := map[int]keyname.Key{
		0x08: {Code: keyname.KeyBackspace}, 0x09: {Code: keyname.KeyTab}, 0x0d: {Code: keyname.KeyEnter},
		0x1b: {Code: keyname.KeyEscape}, 0x7f: {Code: keyname.KeyBackspace},
	}
	// 57344 on, in order (the Kitty protocol's functional keys).
	functional := []rune{
		keyname.KeyEscape, keyname.KeyEnter, keyname.KeyTab, keyname.KeyBackspace, keyname.KeyInsert,
		keyname.KeyDelete, keyname.KeyLeft, keyname.KeyRight, keyname.KeyUp, keyname.KeyDown,
		keyname.KeyPgUp, keyname.KeyPgDown, keyname.KeyHome, keyname.KeyEnd, keyname.KeyCapsLock,
		keyname.KeyScrollLock, keyname.KeyNumLock, keyname.KeyPrintScreen, keyname.KeyPause, keyname.KeyMenu,
	}
	for i, c := range functional {
		m[57344+i] = keyname.Key{Code: c}
	}
	for i := range 35 { // F1-F35
		m[57364+i] = keyname.Key{Code: keyname.KeyF1 + rune(i)}
	}
	keypad := []rune{
		keyname.KeyKp0, keyname.KeyKp1, keyname.KeyKp2, keyname.KeyKp3, keyname.KeyKp4, keyname.KeyKp5,
		keyname.KeyKp6, keyname.KeyKp7, keyname.KeyKp8, keyname.KeyKp9, keyname.KeyKpDecimal,
		keyname.KeyKpDivide, keyname.KeyKpMultiply, keyname.KeyKpMinus, keyname.KeyKpPlus,
		keyname.KeyKpEnter, keyname.KeyKpEqual, keyname.KeyKpSep, keyname.KeyKpLeft, keyname.KeyKpRight,
		keyname.KeyKpUp, keyname.KeyKpDown, keyname.KeyKpPgUp, keyname.KeyKpPgDown, keyname.KeyKpHome,
		keyname.KeyKpEnd, keyname.KeyKpInsert, keyname.KeyKpDelete, keyname.KeyKpBegin,
		keyname.KeyMediaPlay, keyname.KeyMediaPause, keyname.KeyMediaPlayPause, keyname.KeyMediaReverse,
		keyname.KeyMediaStop, keyname.KeyMediaFastForward, keyname.KeyMediaRewind, keyname.KeyMediaNext,
		keyname.KeyMediaPrev, keyname.KeyMediaRecord, keyname.KeyLowerVol, keyname.KeyRaiseVol,
		keyname.KeyMute, keyname.KeyLeftShift, keyname.KeyLeftCtrl, keyname.KeyLeftAlt,
		keyname.KeyLeftSuper, keyname.KeyLeftHyper, keyname.KeyLeftMeta, keyname.KeyRightShift,
		keyname.KeyRightCtrl, keyname.KeyRightAlt, keyname.KeyRightSuper, keyname.KeyRightHyper,
		keyname.KeyRightMeta, keyname.KeyIsoLevel3Shift, keyname.KeyIsoLevel5Shift,
	}
	for i, c := range keypad {
		m[57399+i] = keyname.Key{Code: c}
	}
	m[0x00] = keyname.Key{Code: keyname.KeySpace, Mod: keyname.ModCtrl}
	for i := 0x01; i <= 0x1a; i++ {
		if _, ok := m[i]; !ok {
			m[i] = keyname.Key{Code: rune(i + 0x60), Mod: keyname.ModCtrl}
		}
	}
	for i := 0x1c; i <= 0x1f; i++ {
		m[i] = keyname.Key{Code: rune(i + 0x40), Mod: keyname.ModCtrl}
	}
	return m
}()
