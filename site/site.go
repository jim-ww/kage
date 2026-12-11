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
	Group string // the sidebar's heading it's under
	Lead  string // one sentence saying what's on it
}

// Pages lists the site's pages, in the order the sidebar shows them.
var Pages = []Page{
	{"index", "Overview", "Guide", "A chat client for XMPP that runs in your terminal: end-to-end encrypted by default, with group chats, files, and voice and video calls."},
	{"install", "Install", "Guide", "kage runs on Linux. Pick whichever way you install software."},
	{"start", "Getting started", "Guide", "Add your account, learn the few keys that matter, and start a chat."},
	{"how", "How it works", "Guide", "What runs when, where your data is kept, and a little about XMPP."},
	{"messages", "Messages", "Features", "Writing, replying, files, searching, and what deleting does."},
	{"encryption", "Encryption", "Features", "Who can read your messages, and how to choose."},
	{"groups", "Group chats", "Features", "Joining, creating and using rooms."},
	{"calls", "Calls", "Features", "Voice, video and screen sharing."},
	{"keys", "Keys", "Reference", "Every key binding, where it works, and how to change it."},
	{"config", "Configuration", "Reference", "Everything you can set in config.toml."},
	{"cli", "Command line", "Reference", "kage with nothing else opens it; the commands are for scripts and the occasional fix."},
	{"xeps", "XEP support", "Reference", "The XMPP specifications kage implements, and how far."},
}

// NavGroup is a heading of the sidebar and its pages.
type NavGroup struct {
	Title string
	Pages []Page
}

// Heading is a section of a page, for the sidebar.
type Heading struct {
	ID    string
	Title template.HTML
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
	Page       Page
	Body       template.HTML // the page's own content, for the layout
	Headings   []Heading     // the page's sections
	Nav        []NavGroup
	Prev, Next *Page
	Sections   []Section
	Theme      Theme
	Keys       []KeyGroup
	Commands   []Command
	Global     []Flag // the root command's persistent flags
	Specs      []Spec // what kage.doap lists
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
		Nav:      navGroups(),
		Sections: sections,
		Theme:    theme,
		Keys:     keyGroups(),
		Global:   flags(root.PersistentFlags()),
	}
	walkCommands(root, &d.Commands)
	if d.Specs, err = specs(src); err != nil {
		return nil, err
	}

	out := map[string][]byte{}
	tmpl, err := template.New("").Funcs(funcs(&d)).ParseFS(files, "layout.html", "pages/*.html")
	if err != nil {
		return nil, err
	}
	var full strings.Builder
	for i, p := range Pages {
		d.Page = p
		d.Prev, d.Next = nil, nil
		if i > 0 {
			d.Prev = &Pages[i-1]
		}
		if i+1 < len(Pages) {
			d.Next = &Pages[i+1]
		}
		var body, buf bytes.Buffer
		if err := tmpl.ExecuteTemplate(&body, p.Name+".html", d); err != nil {
			return nil, fmt.Errorf("page %s: %w", p.Name, err)
		}
		html := headingIDs(body.String())
		d.Body = template.HTML(html)
		d.Headings = headings(html)
		if err := tmpl.ExecuteTemplate(&buf, "layout.html", d); err != nil {
			return nil, fmt.Errorf("page %s: %w", p.Name, err)
		}
		out[filepath.Join("docs", p.Name+".html")] = buf.Bytes()

		md, err := markdown(p.Name, html)
		if err != nil {
			return nil, fmt.Errorf("page %s: %w", p.Name, err)
		}
		out[filepath.Join("docs", p.Name+".html.md")] = []byte(md)
		full.WriteString(md + "\n")
	}
	out[filepath.Join("docs", "llms.txt")] = llmsTxt()
	out[filepath.Join("docs", "llms-full.txt")] = []byte(strings.TrimSpace(full.String()) + "\n")
	css, err := files.ReadFile("style.css")
	if err != nil {
		return nil, err
	}
	out[filepath.Join("docs", "style.css")] = css
	// Served as is: GitHub Pages' Jekyll would turn the .md copies into
	// HTML.
	out[filepath.Join("docs", ".nojekyll")] = nil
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
		// opt links to a config option: "debug", "ui.mouse_disabled".
		"opt": func(anchor string) (template.HTML, error) {
			for _, s := range d.Sections {
				for _, o := range s.Options {
					if o.Anchor == anchor {
						return template.HTML(fmt.Sprintf(`<a href="config.html#%s"><code>%s</code></a>`, anchor, anchor)), nil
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
		"slug":    slug,
		"list":    func(o ...Option) []Option { return o },
		"isHex":   regexp.MustCompile(`^#[0-9a-fA-F]{6}$`).MatchString,
		"join":    strings.Join,
		"safeCSS": func(s string) template.CSS { return template.CSS(s) },
	}
}

// llmsTxt is the site's index for language models (llmstxt.org): what
// kage is, and a link to each page's Markdown version.
func llmsTxt() []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "# kage\n\n> %s\n\n", Pages[0].Lead)
	b.WriteString("Every page is also available as Markdown, linked below; llms-full.txt has them all in one file. The configuration, key and command references are generated from kage's code.\n")
	for _, g := range navGroups() {
		fmt.Fprintf(&b, "\n## %s\n\n", g.Title)
		for _, p := range g.Pages {
			fmt.Fprintf(&b, "- [%s](%s%s.html.md): %s\n", p.Title, BaseURL, p.Name, p.Lead)
		}
	}
	return []byte(b.String())
}

func navGroups() []NavGroup {
	var groups []NavGroup
	for _, p := range Pages {
		if len(groups) == 0 || groups[len(groups)-1].Title != p.Group {
			groups = append(groups, NavGroup{Title: p.Group})
		}
		g := &groups[len(groups)-1]
		g.Pages = append(g.Pages, p)
	}
	return groups
}

var (
	bareH2  = regexp.MustCompile(`<h2>(.*?)</h2>`)
	h2      = regexp.MustCompile(`<h2 id="([^"]+)"[^>]*>(.*?)</h2>`)
	tags    = regexp.MustCompile(`<[^>]+>`)
	nonWord = regexp.MustCompile(`[^a-z0-9]+`)
)

// headingIDs gives each <h2> in html without an id one, from its text.
func headingIDs(html string) string {
	return bareH2.ReplaceAllStringFunc(html, func(m string) string {
		title := bareH2.FindStringSubmatch(m)[1]
		return fmt.Sprintf(`<h2 id="%s">%s</h2>`, slug(tags.ReplaceAllString(title, "")), title)
	})
}

func slug(s string) string {
	return strings.Trim(nonWord.ReplaceAllString(strings.ToLower(s), "-"), "-")
}

// headings lists html's <h2>s.
func headings(html string) []Heading {
	var hs []Heading
	for _, m := range h2.FindAllStringSubmatch(html, -1) {
		hs = append(hs, Heading{ID: m[1], Title: template.HTML(tags.ReplaceAllString(m[2], ""))})
	}
	return hs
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
