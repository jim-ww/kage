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

// Section is a table of config.toml, or its top level.
type Section struct {
	ID      string // its id on the config page; its key, or "general"
	Header  string // its header: "[ui]", "[[accounts]]"; "" at the top level
	Intro   string // its type's doc comment, the type name dropped
	Options []Option
}

// HTML is s.Intro as HTML.
func (s Section) HTML() template.HTML { return docHTML(s.Intro) }

// ThemeColor is one [theme] color, with each preset's value for it.
type ThemeColor struct {
	Option
	Presets []string // in order of Theme.Presets
}

// Theme is the [theme] table.
type Theme struct {
	Intro   string
	Preset  Option
	Presets []string
	Colors  []ThemeColor
}

// HTML is t.Intro as HTML.
func (t Theme) HTML() template.HTML { return docHTML(t.Intro) }

// docs are the doc comments of the struct types in a set of Go files.
type docs map[string]typeDoc

type typeDoc struct {
	doc    string
	fields map[string]string
}

// readDocs reads the doc comments of the struct types, and their fields, in
// the Go files matching each glob.
func readDocs(globs ...string) (docs, error) {
	d := docs{}
	fset := token.NewFileSet()
	for _, glob := range globs {
		files, err := filepath.Glob(glob)
		if err != nil {
			return nil, err
		}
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
					if !ok {
						continue
					}
					st, ok := ts.Type.(*ast.StructType)
					if !ok {
						continue
					}
					td := typeDoc{doc: gen.Doc.Text(), fields: map[string]string{}}
					if ts.Doc != nil {
						td.doc = ts.Doc.Text()
					}
					for _, field := range st.Fields.List {
						text := field.Doc.Text()
						if text == "" {
							text = field.Comment.Text()
						}
						for _, name := range field.Names {
							td.fields[name.Name] = text
						}
					}
					d[ts.Name.Name] = td
				}
			}
		}
	}
	return d, nil
}

// options lists the settings among struct v's fields, documented by their
// doc comments; table is the key of the table they're in. Fields that are
// tables of their own are left out.
func (d docs) options(v reflect.Value, table string) ([]Option, error) {
	rt := v.Type()
	td, ok := d[rt.Name()]
	if !ok {
		return nil, fmt.Errorf("no source for type %s", rt.Name())
	}
	var opts []Option
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		key := tomlKey(f)
		if key == "" || isTable(f.Type) {
			continue
		}
		doc := strings.TrimSpace(td.fields[f.Name])
		if doc == "" {
			return nil, fmt.Errorf("%s.%s has no doc comment", rt.Name(), f.Name)
		}
		if strings.HasPrefix(doc, "Deprecated:") {
			continue
		}
		def, err := tomlValue(v.Field(i).Interface())
		if err != nil {
			return nil, err
		}
		anchor := key
		if table != "" {
			anchor = table + "." + key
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

// isTable reports whether a field of type t is a table of config.toml with
// settings of its own.
func isTable(t reflect.Type) bool {
	return t.Kind() == reflect.Struct || t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Struct
}

func tomlKey(f reflect.StructField) string {
	key, _, _ := strings.Cut(f.Tag.Get("toml"), ",")
	if key == "-" {
		return ""
	}
	return key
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
	case reflect.Slice:
		if t.Elem().Kind() == reflect.String {
			return "array of strings"
		}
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
// types and defaults: the top level, then a section per table in the order
// config.Config has them. [theme] is apart, and [keybinds] is the keys
// page's.
func configSections(src string) ([]Section, Theme, error) {
	d, err := readDocs(filepath.Join(src, "config", "*.go"), filepath.Join(src, "ui", "theme.go"))
	if err != nil {
		return nil, Theme{}, err
	}
	def := reflect.ValueOf(config.Defaults())
	general, err := d.options(def, "")
	if err != nil {
		return nil, Theme{}, err
	}
	kept := general[:0]
	for _, o := range general {
		if o.Key != "keybinds" {
			kept = append(kept, o)
		}
	}
	sections := []Section{{ID: "general", Options: kept}}
	var theme Theme
	for i := 0; i < def.NumField(); i++ {
		f := def.Type().Field(i)
		key := tomlKey(f)
		switch {
		case key == "" || !isTable(f.Type):
		case key == "theme":
			if theme, err = d.theme(def.Field(i)); err != nil {
				return nil, Theme{}, err
			}
		case f.Type.Kind() == reflect.Struct:
			s, err := d.section(def.Field(i), key, "["+key+"]")
			if err != nil {
				return nil, Theme{}, err
			}
			sections = append(sections, s)
		default:
			s, err := d.section(reflect.New(f.Type.Elem()).Elem(), key, "[["+key+"]]")
			if err != nil {
				return nil, Theme{}, err
			}
			sections = append(sections, s)
		}
	}
	return sections, theme, nil
}

func (d docs) section(v reflect.Value, key, header string) (Section, error) {
	opts, err := d.options(v, key)
	if err != nil {
		return Section{}, err
	}
	name := v.Type().Name()
	intro := strings.TrimSpace(d[name].doc)
	if intro == "" {
		return Section{}, fmt.Errorf("type %s has no doc comment", name)
	}
	return Section{ID: key, Header: header, Intro: dropSubject(intro, name), Options: opts}, nil
}

func (d docs) theme(v reflect.Value) (Theme, error) {
	opts, err := d.options(v, "theme")
	if err != nil {
		return Theme{}, err
	}
	theme := Theme{
		Intro:   dropSubject(strings.TrimSpace(d["Theme"].doc), "Theme"),
		Presets: []string{ui.ThemeTerminal, ui.ThemeTokyoNight},
	}
	for _, o := range opts {
		if o.Key == "preset" {
			o.Default = strconv.Quote(tomlField(reflect.ValueOf(ui.DefaultTheme()), "preset"))
			theme.Preset = o
			continue
		}
		c := ThemeColor{Option: o}
		for _, name := range theme.Presets {
			preset, _ := ui.ThemePreset(name)
			c.Presets = append(c.Presets, tomlField(reflect.ValueOf(preset), o.Key))
		}
		theme.Colors = append(theme.Colors, c)
	}
	return theme, nil
}

// tomlField is the string field of struct v whose toml key is key.
func tomlField(v reflect.Value, key string) string {
	for i := 0; i < v.NumField(); i++ {
		if tomlKey(v.Type().Field(i)) == key {
			return v.Field(i).String()
		}
	}
	return ""
}
