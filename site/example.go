package site

import (
	"fmt"
	"strings"

	"github.com/jim-ww/kage/ui"
)

// exampleAccount is what the example config's account is filled in with,
// uncommented: the least an account needs.
var exampleAccount = map[string]string{
	"jid":          `"user@example.com"`,
	"password_cmd": `"pass show xmpp/user"`,
}

// exampleConfig is config.example.toml: every option with its default,
// commented out.
func exampleConfig(sections []Section, theme Theme) []byte {
	var b strings.Builder
	b.WriteString(`# kage's configuration, ~/.config/kage/config.toml. Every option is
# here with its default value, commented out; uncomment one to change it.
# Generated from kage's code (see site/), don't edit by hand.
#
# Top-level options must come before the first [table] header: toml puts
# every key after a header into that table.
`)
	for _, s := range sections {
		if s.Table != "" {
			fmt.Fprintf(&b, "\n%s\n", headerLine(s.Table, s.Table == "[[accounts]]"))
		}
		for _, o := range s.Options {
			b.WriteString("\n")
			b.WriteString(docComment(o.Doc))
			if v, ok := exampleAccount[o.Key]; ok && s.Table == "[[accounts]]" {
				fmt.Fprintf(&b, "%s = %s\n", o.Key, v)
				continue
			}
			fmt.Fprintf(&b, "# %s = %s\n", o.Key, exampleValue(o))
		}
	}

	b.WriteString("\n# Key bindings: each is a key or a list of keys.\n# [keybinds]\n")
	km := ui.DefaultKeyMap
	for _, kb := range ui.Keybinds {
		keys := kb.Binding(&km).Keys()
		quoted := make([]string, len(keys))
		for i, k := range keys {
			quoted[i] = fmt.Sprintf("%q", k)
		}
		fmt.Fprintf(&b, "# %s = [%s] # %s\n", kb.Name, strings.Join(quoted, ", "), kb.Desc)
	}

	b.WriteString("\n")
	b.WriteString(docComment(theme.Preset.Doc))
	b.WriteString("#\n")
	b.WriteString(docComment(`Any color below overrides the preset's: a "#rrggbb" hex value, or a
terminal palette number ("0"-"15" are the terminal's own colors). Values
shown are the tokyonight preset's.`))
	fmt.Fprintf(&b, "# [theme]\n# preset = %s\n", exampleValue(theme.Preset))
	for _, c := range theme.Colors {
		fmt.Fprintf(&b, "# %s = %q # %s\n", c.Key, c.Presets[len(c.Presets)-1], strings.TrimSuffix(c.Doc, "."))
	}
	return []byte(b.String())
}

// headerLine is a table's header, commented out unless uncommented.
func headerLine(table string, uncommented bool) string {
	if uncommented {
		return table
	}
	return "# " + table
}

func exampleValue(o Option) string {
	if o.Default != "" {
		return o.Default
	}
	switch o.Type {
	case "string":
		return `""`
	case "table of strings", "table of tables":
		return "{}"
	}
	return o.Default
}
