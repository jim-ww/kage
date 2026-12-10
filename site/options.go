package site

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/doc/comment"
	"go/parser"
	"go/token"
	"html/template"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/ui"
)

// Option is one config.toml setting.
type Option struct {
	Key     string // its toml key
	Anchor  string // its id on the config page: Key, prefixed by its table
	Type    string
	Default string // in toml, "" when unset
	Doc     string // its field's doc comment, the field name dropped
}

// HTML is o.Doc as HTML.
func (o Option) HTML() template.HTML { return docHTML(o.Doc) }

// Section is a table of config.toml: the top level, [[accounts]], ....
type Section struct {
	Table   string // "" for the top level, else its header: "[storage]"
	Options []Option
}

// ThemeColor is one [theme] color, with each preset's value for it.
type ThemeColor struct {
	Option
	Presets []string // in order of Theme.Presets
}

// Theme is the [theme] table.
type Theme struct {
	Preset  Option
	Presets []string
	Colors  []ThemeColor
}

// fieldDocs reads the doc comments of type typeName's fields in the Go files
// matching glob, by field name.
func fieldDocs(glob, typeName string) (map[string]string, error) {
	files, err := filepath.Glob(glob)
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range gen.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok || ts.Name.Name != typeName {
					continue
				}
				st, ok := ts.Type.(*ast.StructType)
				if !ok {
					return nil, fmt.Errorf("%s isn't a struct", typeName)
				}
				docs := map[string]string{}
				for _, field := range st.Fields.List {
					text := field.Doc.Text()
					if text == "" {
						text = field.Comment.Text()
					}
					for _, name := range field.Names {
						docs[name.Name] = text
					}
				}
				return docs, nil
			}
		}
	}
	return nil, fmt.Errorf("type %s not found in %s", typeName, glob)
}

// options lists the settings in v's struct type's fields, documented by
// their doc comments in glob, skipping those in skip.
func options(v any, glob, table string, skip ...string) ([]Option, error) {
	rv := reflect.ValueOf(v)
	rt := rv.Type()
	docs, err := fieldDocs(glob, rt.Name())
	if err != nil {
		return nil, err
	}
	var opts []Option
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		key, _, _ := strings.Cut(f.Tag.Get("toml"), ",")
		if key == "" || key == "-" || contains(skip, key) {
			continue
		}
		doc := strings.TrimSpace(docs[f.Name])
		if doc == "" {
			return nil, fmt.Errorf("%s.%s has no doc comment", rt.Name(), f.Name)
		}
		anchor := key
		if table != "" {
			anchor = table + "." + key
		}
		def, err := tomlValue(rv.Field(i).Interface())
		if err != nil {
			return nil, err
		}
		opts = append(opts, Option{
			Key:     key,
			Anchor:  anchor,
			Type:    typeName(f.Type),
			Default: def,
			Doc:     dropSubject(doc, f.Name),
		})
	}
	return opts, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func typeName(t reflect.Type) string {
	switch t.Kind() {
	case reflect.Bool:
		return "boolean"
	case reflect.Int:
		return "integer"
	case reflect.String:
		return "string"
	case reflect.Map:
		if t.Elem().Kind() == reflect.String {
			return "table of strings"
		}
		return "table of tables"
	}
	return t.Kind().String()
}

// tomlValue is v as a toml value, or "" when it's empty.
func tomlValue(v any) (string, error) {
	rv := reflect.ValueOf(v)
	if rv.IsZero() && rv.Kind() != reflect.Bool && rv.Kind() != reflect.Int {
		return "", nil
	}
	if rv.Kind() == reflect.String {
		return strconv.Quote(rv.String()), nil
	}
	b, err := toml.Marshal(map[string]any{"v": v})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(strings.TrimPrefix(string(b), "v = ")), nil
}

// dropSubject turns a Go doc comment, "Name is a thing.", into a sentence
// about the setting: "A thing.".
func dropSubject(doc, name string) string {
	rest, ok := strings.CutPrefix(doc, name+" ")
	if !ok {
		return doc
	}
	for _, verb := range []string{"is ", "are "} {
		if r, ok := strings.CutPrefix(rest, verb); ok {
			rest = r
			break
		}
	}
	r, size := utf8.DecodeRuneInString(rest)
	return string(unicode.ToUpper(r)) + rest[size:]
}

func docHTML(text string) template.HTML {
	var p comment.Parser
	var pr comment.Printer
	return template.HTML(pr.HTML(p.Parse(text)))
}

// docComment is text as toml comment lines.
func docComment(text string) string {
	var p comment.Parser
	pr := comment.Printer{TextPrefix: "# ", TextCodePrefix: "#   ", TextWidth: 74}
	return string(bytes.TrimRight(pr.Text(p.Parse(text)), "\n")) + "\n"
}

// configSections lists config.toml's settings, from the config package's
// types and defaults.
func configSections(src string) ([]Section, Theme, error) {
	def := config.Defaults()
	cfgGlob := filepath.Join(src, "config", "*.go")
	top, err := options(def, cfgGlob, "", "keybinds", "theme", "storage", "accounts")
	if err != nil {
		return nil, Theme{}, err
	}
	accounts, err := options(config.Account{}, cfgGlob, "accounts")
	if err != nil {
		return nil, Theme{}, err
	}
	storage, err := options(def.Storage, cfgGlob, "storage")
	if err != nil {
		return nil, Theme{}, err
	}
	sections := []Section{
		{Table: "", Options: top},
		{Table: "[[accounts]]", Options: accounts},
		{Table: "[storage]", Options: storage},
	}

	themeOpts, err := options(ui.DefaultTheme(), filepath.Join(src, "ui", "theme.go"), "theme")
	if err != nil {
		return nil, Theme{}, err
	}
	theme := Theme{Presets: []string{ui.ThemeTerminal, ui.ThemeTokyoNight}}
	for _, o := range themeOpts {
		if o.Key == "preset" {
			theme.Preset = o
			continue
		}
		c := ThemeColor{Option: o}
		for _, name := range theme.Presets {
			preset, _ := ui.ThemePreset(name)
			c.Presets = append(c.Presets, tomlField(preset, o.Key))
		}
		theme.Colors = append(theme.Colors, c)
	}
	return sections, theme, nil
}

// tomlField is the string field of struct v whose toml key is key.
func tomlField(v any, key string) string {
	rv := reflect.ValueOf(v)
	for i := 0; i < rv.NumField(); i++ {
		k, _, _ := strings.Cut(rv.Type().Field(i).Tag.Get("toml"), ",")
		if k == key {
			return rv.Field(i).String()
		}
	}
	return ""
}
