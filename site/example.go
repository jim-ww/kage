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
// commented out. The tables' headers aren't, so that uncommenting an option
// is enough: under a commented one, it would land in the table before.
func exampleConfig(sections []Section, theme Theme) []byte {
	var b strings.Builder
	b.WriteString(`# An example of ~/.config/kage/config.toml, kage's one configuration file:
# accounts, settings, keys and colors are all in it. Every option is here
# with its default value, commented out; uncomment one to change it. The
# [table] headers have to stay above their options.
#
# You don't need all of this: a config.toml with only what you change is
# enough, or none at all, as accounts can be added in kage. Adding or
# removing one there, or changing its password or the storage password, may
# rewrite config.toml, which drops its comments and what's set to its
# default.
#
# What kage remembers by itself (the last open chat, pinned, muted and
# hidden chats, each account's status, the call devices, ...) is in
# state.toml next to it, not meant to be edited. Passwords kage saves go to
# the system keyring, if there is one.
#
# Generated from kage's code (see site/), don't edit by hand.
`)
	for _, s := range sections {
		if s.Header != "" {
			b.WriteString("\n\n")
			b.WriteString(docComment(s.Intro))
			fmt.Fprintf(&b, "%s\n", headerLine(s.Header))
		}
		for _, o := range s.Options {
			b.WriteString("\n")
			b.WriteString(docComment(o.Doc))
			if v, ok := exampleAccount[o.Key]; ok && s.Header == "[[accounts]]" {
				fmt.Fprintf(&b, "%s = %s\n", o.Key, v)
				continue
			}
			fmt.Fprintf(&b, "# %s = %s\n", o.Key, exampleValue(o))
		}
	}

	b.WriteString("\n\n# Keys, each a key or a list of keys.\n[keybinds]\n")
	km := ui.DefaultKeyMap
	for _, kb := range ui.Keybinds {
		keys := kb.Binding(&km).Keys()
		quoted := make([]string, len(keys))
		for i, k := range keys {
			quoted[i] = fmt.Sprintf("%q", k)
		}
		fmt.Fprintf(&b, "# %s = [%s] # %s\n", kb.Name, strings.Join(quoted, ", "), kb.Desc)
	}

	b.WriteString("\n\n")
	b.WriteString(docComment(theme.Intro + "\n\nThe colors shown are the tokyonight preset's."))
	fmt.Fprintf(&b, "[theme]\n\n%s# preset = %s\n\n", docComment(theme.Preset.Doc), exampleValue(theme.Preset))
	for _, c := range theme.Colors {
		fmt.Fprintf(&b, "# %s = %q # %s\n", c.Key, c.Presets[len(c.Presets)-1], strings.TrimSuffix(c.Doc, "."))
	}
	return []byte(b.String())
}

// headerLine is a table's header, commented out if it would add an empty
// item to a list.
func headerLine(table string) string {
	if strings.HasPrefix(table, "[[") && table != "[[accounts]]" {
		return "# Uncomment this line too, once per item.\n# " + table
	}
	return table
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
	case "array of strings":
		return "[]"
	}
	return o.Default
}
