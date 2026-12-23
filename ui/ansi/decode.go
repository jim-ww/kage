package ansi

import "unicode/utf8"

// Decoder states between DecodeSequence calls.
const (
	NormalState byte = iota
	PrefixState
	ParamsState
	IntermedState
	EscapeState
	StringState
)

// DecodeSequence reads the first sequence or grapheme of b: the bytes of
// it, its width (0 for a sequence or control), the bytes taken and the
// state to carry into the next call.
func DecodeSequence(b string, state byte) (seq string, width, n int, newState byte) {
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch state {
		case NormalState:
			switch c {
			case ESC:
				state = EscapeState
				continue
			case CSI, DCS:
				state = PrefixState
				continue
			case OSC, APC, SOS, PM:
				state = StringState
				continue
			}
			if c > US && c < DEL {
				return b[i : i+1], 1, 1, NormalState
			}
			if c <= US || c == DEL || c < 0xC0 {
				return b[i : i+1], 0, 1, NormalState
			}
			if utf8.RuneStart(c) {
				seq, width = FirstGraphemeCluster(b)
				i += len(seq)
				return b[:i], width, i, NormalState
			}
			return b[:i], 0, i, NormalState
		case PrefixState:
			if c >= '<' && c <= '?' {
				break
			}
			state = ParamsState
			fallthrough
		case ParamsState:
			if c >= '0' && c <= '9' || c == ';' || c == ':' {
				break
			}
			state = IntermedState
			fallthrough
		case IntermedState:
			if c >= ' ' && c <= '/' {
				break
			}
			if c >= '@' && c <= '~' {
				if hasDcsPrefix(b) {
					state = StringState
					continue
				}
				return b[:i+1], 0, i + 1, NormalState
			}
			return b[:i], 0, i, NormalState
		case EscapeState:
			switch c {
			case '[', 'P':
				state = PrefixState
				continue
			case ']', 'X', '^', '_':
				state = StringState
				continue
			}
			if c >= ' ' && c <= '/' {
				continue
			} else if c >= '0' && c <= '~' {
				return b[:i+1], 0, i + 1, NormalState
			}
			return b[:i], 0, i, NormalState
		case StringState:
			switch c {
			case BEL:
				if hasOscPrefix(b) {
					return b[:i+1], 0, i + 1, NormalState
				}
			case CAN, SUB:
				return b[:i], 0, i, NormalState
			case ST:
				return b[:i+1], 0, i + 1, NormalState
			case ESC:
				if i+1 < len(b) && b[i+1] == '\\' {
					return b[:i+2], 0, i + 2, NormalState
				}
				return b[:i], 0, i, NormalState
			}
		}
	}
	return b, 0, len(b), state
}

func hasOscPrefix(b string) bool {
	return len(b) > 0 && b[0] == OSC || len(b) > 1 && b[0] == ESC && b[1] == ']'
}

func hasDcsPrefix(b string) bool {
	return len(b) > 0 && b[0] == DCS || len(b) > 1 && b[0] == ESC && b[1] == 'P'
}
