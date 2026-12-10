// Package site builds kage's documentation website: hand-written pages in
// pages/, with every config option, key binding and command taken from the
// code, so the site can't drift from what kage does.
package site

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/jim-ww/kage/ui"
)

//go:embed pages/*.html layout.html style.css
var files embed.FS

// Page is one page of the site.
type Page struct {
	Name  string // its file, without .html
	Title string
}

// Pages lists the site's pages, in the order the navigation shows them.
var Pages = []Page{
	{"index", "kage"},
	{"install", "Install"},
	{"start", "Getting started"},
	{"how", "How it works"},
	{"encryption", "Encryption"},
	{"groups", "Group chats"},
	{"calls", "Calls"},
	{"keys", "Keys"},
	{"config", "Configuration"},
	{"cli", "Command line"},
	{"trouble", "Troubleshooting"},
}

// Key is a key binding, for the keys page.
type Key struct {
	ui.Keybind
	Keys []string // its default keys
}

// KeyGroup is the bindings that work in one place.
type KeyGroup struct {
	Where string
	Keys  []Key
}

// Command is a command of kage's command line.
type Command struct {
	Anchor string
	Use    string
	Short  string
	Long   string
	Flags  []Flag
}

// Flag is a command-line flag.
type Flag struct {
	Name, Short, Value, Usage, Default string
}

// data is what the pages are executed with.
type data struct {
	Page     Page
	Body     template.HTML // the page's own content, for the layout
	Pages    []Page
	Sections []Section
	Theme    Theme
	Keys     []KeyGroup
	Commands []Command
	Global   []Flag // the root command's persistent flags
}

// Build renders the site, reading doc comments from the source tree at src
// and the command line from root. It returns each file by its path under
// src: the site's under docs/, and config.example.toml.
func Build(src string, root *cobra.Command) (map[string][]byte, error) {
	sections, theme, err := configSections(src)
	if err != nil {
		return nil, err
	}
	d := data{
		Pages:    Pages,
		Sections: sections,
		Theme:    theme,
		Keys:     keyGroups(),
		Global:   flags(root.PersistentFlags()),
	}
	walkCommands(root, &d.Commands)

	out := map[string][]byte{}
	tmpl, err := template.New("").Funcs(funcs(&d)).ParseFS(files, "layout.html", "pages/*.html")
	if err != nil {
		return nil, err
	}
	for _, p := range Pages {
		d.Page = p
		var body, buf bytes.Buffer
		if err := tmpl.ExecuteTemplate(&body, p.Name+".html", d); err != nil {
			return nil, fmt.Errorf("page %s: %w", p.Name, err)
		}
		d.Body = template.HTML(body.String())
		if err := tmpl.ExecuteTemplate(&buf, "layout.html", d); err != nil {
			return nil, fmt.Errorf("page %s: %w", p.Name, err)
		}
		out[filepath.Join("docs", p.Name+".html")] = buf.Bytes()
	}
	css, err := files.ReadFile("style.css")
	if err != nil {
		return nil, err
	}
	out[filepath.Join("docs", "style.css")] = css
	for dst, from := range map[string]string{
		"icon.svg":  "assets/icon/svg/icon.svg",
		"plate.png": "assets/icon/plate/icon-plate-240.png",
	} {
		b, err := os.ReadFile(filepath.Join(src, from))
		if err != nil {
			return nil, err
		}
		out[filepath.Join("docs", dst)] = b
	}
	out["config.example.toml"] = exampleConfig(sections, theme)
	return out, nil
}

// funcs are the helpers pages link to options, keys and commands with: each
// fails the build when what it names doesn't exist.
func funcs(d *data) template.FuncMap {
	return template.FuncMap{
		// opt links to a config option: "mouse_disabled", "accounts.jid".
		"opt": func(anchor string) (template.HTML, error) {
			for _, s := range d.Sections {
				for _, o := range s.Options {
					if o.Anchor == anchor {
						return template.HTML(fmt.Sprintf(`<a href="config.html#%s"><code>%s</code></a>`, anchor, o.Key)), nil
					}
				}
			}
			if anchor == d.Theme.Preset.Anchor {
				return template.HTML(fmt.Sprintf(`<a href="config.html#%s"><code>%s</code></a>`, anchor, anchor)), nil
			}
			return "", fmt.Errorf("no config option %q", anchor)
		},
		// key shows a binding's first default key: "call_menu".
		"key": func(name string) (template.HTML, error) {
			for _, g := range d.Keys {
				for _, k := range g.Keys {
					if k.Name == name {
						return template.HTML(fmt.Sprintf(`<a class="key" href="keys.html#%s"><kbd>%s</kbd></a>`, name, template.HTMLEscapeString(k.Keys[0]))), nil
					}
				}
			}
			return "", fmt.Errorf("no key binding %q", name)
		},
		// cmd links to a command: "daemon stop".
		"cmd": func(path string) (template.HTML, error) {
			anchor := commandAnchor("kage " + path)
			for _, c := range d.Commands {
				if c.Anchor == anchor {
					return template.HTML(fmt.Sprintf(`<a href="cli.html#%s"><code>kage %s</code></a>`, anchor, template.HTMLEscapeString(path))), nil
				}
			}
			return "", fmt.Errorf("no command %q", path)
		},
		"doc":     docHTML,
		"slug":    func(s string) string { return strings.ToLower(strings.ReplaceAll(s, " ", "-")) },
		"tableID": func(table string) string { return strings.Trim(table, "[]") },
		"isHex":   regexp.MustCompile(`^#[0-9a-fA-F]{6}$`).MatchString,
		"join":    strings.Join,
		"safeCSS": func(s string) template.CSS { return template.CSS(s) },
	}
}

func keyGroups() []KeyGroup {
	km := ui.DefaultKeyMap
	var groups []KeyGroup
	for _, kb := range ui.Keybinds {
		if len(groups) == 0 || groups[len(groups)-1].Where != kb.Where {
			groups = append(groups, KeyGroup{Where: kb.Where})
		}
		g := &groups[len(groups)-1]
		g.Keys = append(g.Keys, Key{Keybind: kb, Keys: kb.Binding(&km).Keys()})
	}
	return groups
}

func commandAnchor(path string) string {
	return strings.ReplaceAll(path, " ", "-")
}

func walkCommands(c *cobra.Command, out *[]Command) {
	if c.Hidden || c.Name() == "help" || c.Name() == "completion" {
		return
	}
	*out = append(*out, Command{
		Anchor: commandAnchor(c.CommandPath()),
		Use:    c.UseLine(),
		Short:  c.Short,
		Long:   c.Long,
		Flags:  flags(c.LocalNonPersistentFlags()),
	})
	for _, sub := range c.Commands() {
		walkCommands(sub, out)
	}
}

func flags(fs *pflag.FlagSet) []Flag {
	var out []Flag
	fs.VisitAll(func(f *pflag.Flag) {
		if f.Hidden || f.Name == "help" || f.Name == "version" {
			return
		}
		value, usage := pflag.UnquoteUsage(f)
		def := f.DefValue
		if def == "false" || def == "[]" {
			def = ""
		}
		out = append(out, Flag{Name: f.Name, Short: f.Shorthand, Value: value, Usage: usage, Default: def})
	})
	return out
}
