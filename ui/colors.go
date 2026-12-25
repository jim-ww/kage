package ui

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"

	"github.com/jim-ww/kage/ui/sty"
)

// Presence colors are fixed semantics, independent of the theme — "online"
// should read as green and "do not disturb" as red in every theme.
var (
	presenceOnlineStyle    = sty.NewStyle().Foreground(sty.Color("10"))  // green
	presenceChatStyle      = sty.NewStyle().Foreground(sty.Color("14"))  // bright cyan
	presenceAwayStyle      = sty.NewStyle().Foreground(sty.Color("136")) // amber/brown
	presenceXAStyle        = sty.NewStyle().Foreground(sty.Color("208")) // orange
	presenceDNDStyle       = sty.NewStyle().Foreground(sty.Color("9"))   // red
	presenceOfflineStyle   = sty.NewStyle().Foreground(sty.Color("8"))   // gray
	presenceInvisibleStyle = sty.NewStyle().Foreground(sty.Color("13"))  // magenta — distinct from offline's gray, since this is our own status, not how contacts see us
)

// presenceGlyphs maps each Presence to its (style, symbol) pair, shared by
// presenceGlyph/presenceGlyphOn so the two never drift out of sync.
var presenceGlyphs = map[Presence]struct {
	style  sty.Style
	symbol string
}{
	PresenceOnline:    {presenceOnlineStyle, "●"},
	PresenceChat:      {presenceChatStyle, "●"},
	PresenceAway:      {presenceAwayStyle, "◐"},
	PresenceXA:        {presenceXAStyle, "◔"},
	PresenceDND:       {presenceDNDStyle, "⊘"},
	PresenceOffline:   {presenceOfflineStyle, "○"},
	PresenceInvisible: {presenceInvisibleStyle, "◌"},
}

// pinnedChatGlyph prefixes a pinned chat's row in the chat list (see
// Chat.Title).
const pinnedChatGlyph = "📌"

// mutedChatGlyph follows a muted chat's name in the chat list (see
// Chat.Title).
const mutedChatGlyph = "🔕"

// blockedChatGlyph follows a blocked contact's name in the chat list.
const blockedChatGlyph = "⊘"

// presenceGlyph renders a presence as a single colored symbol.
func presenceGlyph(p Presence) string {
	g, ok := presenceGlyphs[p]
	if !ok {
		g = presenceGlyphs[PresenceOffline]
	}
	return g.style.Render(g.symbol)
}

// presenceLabel is a Presence's plain-text name, for notifications/menus.
func presenceLabel(p Presence) string {
	switch p {
	case PresenceOnline:
		return "online"
	case PresenceChat:
		return "free to chat"
	case PresenceAway:
		return "away"
	case PresenceXA:
		return "extended away"
	case PresenceDND:
		return "do not disturb"
	case PresenceInvisible:
		return "invisible"
	default:
		return "offline"
	}
}

// deviceGlyph renders a resource's presence as a colored device icon,
// mirroring presenceGlyph but with a square "device" symbol instead of the
// round per-chat presence dot — visually distinct so the device-list popup
// doesn't read as another presence-dot row.
func deviceGlyph(p Presence) string {
	g, ok := presenceGlyphs[p]
	if !ok {
		g = presenceGlyphs[PresenceOffline]
	}
	return g.style.Render("■")
}

type uiColors struct {
	appBg       color.Color
	panelEdge   color.Color
	themFg      color.Color
	textMuted   color.Color
	time        color.Color
	borderD     color.Color
	borderA     color.Color
	accentCyan  color.Color
	replyFg     color.Color
	popupDanger color.Color
	filterMatch color.Color
	nickMe      color.Color
	nickThem    color.Color
	statusFg    color.Color
	noticeBg    color.Color
	noticeFg    color.Color
	rowHoverBg  color.Color
	buttonBg    color.Color
	dimButtonBg color.Color
	// tinted is set when the background is known, so the colours blended
	// from it (buttonBg, panelEdge, ...) are real ones.
	tinted bool
}

func newUIColors(theme Theme) uiColors {
	// appBg is drawn as text on accent-colored backgrounds (a highlighted
	// button, the calendar cursor), so it needs a real color: the terminal's
	// background, filled in by the caller when it could ask (see
	// TerminalTheme), else black as the likeliest.
	appBg := theme.AppBg
	if appBg == "" {
		appBg = "0"
	}
	noticeBg := theme.NoticeBg
	if noticeBg == "" {
		noticeBg = tint(theme, 0.5)
	}
	panelEdge := theme.PanelEdge
	if panelEdge == "" {
		panelEdge = tint(theme, 0.45)
	}
	return uiColors{
		appBg:       sty.Color(appBg),
		panelEdge:   sty.Color(panelEdge),
		themFg:      sty.Color(theme.ThemFg),
		textMuted:   sty.Color(theme.TextMuted),
		time:        sty.Color(theme.Time),
		borderD:     sty.Color(theme.BorderD),
		borderA:     sty.Color(theme.BorderA),
		accentCyan:  sty.Color(theme.AccentCyan),
		replyFg:     sty.Color(theme.ReplyFg),
		popupDanger: sty.Color(theme.PopupDanger),
		filterMatch: sty.Color(theme.FilterMatch),
		nickMe:      sty.Color(theme.NickMe),
		nickThem:    sty.Color(theme.NickThem),
		statusFg:    sty.Color(theme.StatusFg),
		noticeBg:    sty.Color(noticeBg),
		noticeFg:    sty.Color(theme.NoticeFg),
		// rowHoverBg is a hover highlight barely a shade off the app
		// background - blending most of the way toward it rather than using
		// borderD outright, which reads as a jarringly bright box around the
		// row instead of a subtle "this one's highlighted" cue.
		rowHoverBg: sty.Color(tint(theme, 0.22)),
		// dimButtonBg is a subtler button background than attachButton's
		// borderD - just enough to read as "this is a button" without
		// competing with the message text around it.
		dimButtonBg: sty.Color(tint(theme, 0.45)),
		// buttonBg is a button's block: BorderD itself when that's a known
		// color, else the background a step off (see tint) - never a
		// palette color behind palette-colored text.
		buttonBg: sty.Color(tint(theme, 1)),
		tinted:   tint(theme, 1) != "",
	}
}

// tint is a background a shade off the app's own, t (0-1) of the way from
// it toward BorderD - or, when BorderD is a palette color whose real value
// isn't known, toward white on a dark background and black on a light one,
// by a similarly small step. Without a known background it's none at all:
// a palette color behind palette-colored text is whatever pair the
// terminal's theme happens to have in those slots, often unreadable.
func tint(theme Theme, t float64) string {
	if _, _, _, ok := parseHexRGB(theme.AppBg); !ok {
		return ""
	}
	if _, _, _, ok := parseHexRGB(theme.BorderD); ok {
		return blendHex(theme.AppBg, theme.BorderD, t)
	}
	toward := "#ffffff"
	if !isDarkHex(theme.AppBg) {
		toward = "#000000"
	}
	return blendHex(theme.AppBg, toward, t*0.2)
}

// isDarkHex reports whether the "#rrggbb" color hex is dark, by perceived
// luminance.
func isDarkHex(hex string) bool {
	r, g, b, _ := parseHexRGB(hex)
	return 0.299*float64(r)+0.587*float64(g)+0.114*float64(b) < 128
}

// blendHex linearly interpolates between two "#rrggbb" hex colors, t=0
// returning a and t=1 returning b. Falls back to a on any parse failure
// (e.g. a theme override that isn't valid hex) rather than panicking.
func blendHex(a, b string, t float64) string {
	ar, ag, ab, ok1 := parseHexRGB(a)
	br, bg, bb, ok2 := parseHexRGB(b)
	if !ok1 || !ok2 {
		return a
	}
	lerp := func(x, y uint8) uint8 {
		return uint8(float64(x) + t*(float64(y)-float64(x)))
	}
	return fmt.Sprintf("#%02x%02x%02x", lerp(ar, br), lerp(ag, bg), lerp(ab, bb))
}

func parseHexRGB(hex string) (r, g, b uint8, ok bool) {
	hex = strings.TrimPrefix(hex, "#")
	if len(hex) != 6 {
		return 0, 0, 0, false
	}
	v, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return 0, 0, 0, false
	}
	return uint8(v >> 16), uint8(v >> 8), uint8(v), true
}
