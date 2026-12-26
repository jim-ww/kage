// Package textsafe makes text from other people safe to show: what
// arrives over the network, or is decoded from it (a URL's escapes, a web
// page's entities, a decrypted payload), may hold control characters a
// terminal - or kage's own drawing, which reads escape sequences in the
// lines it draws - would act on instead of showing.
package textsafe

import (
	"reflect"
	"strings"
	"sync"
	"unicode/utf8"
)

// Clean is s as plain text to show: C0 controls other than tab and newline,
// DEL and C1 controls (among them ESC, CSI and OSC, which begin escape
// sequences) dropped, and invalid UTF-8 replaced with U+FFFD.
func Clean(s string) string {
	if isClean(s) {
		return s
	}
	return strings.Map(func(r rune) rune {
		if dropped(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "�"))
}

// FileName is a file's name Cleaned, without the characters that change how
// it reads: direction marks and overrides, which can show "exe.jpg" for a
// name ending in ".exe", and invisible ones. Joiners, which some scripts and
// emoji need, stay.
func FileName(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t', r == '\n',
			r == 0x061c, r == 0x200b, r == 0x200e, r == 0x200f, r == 0x2060, r == 0xfeff,
			r >= 0x202a && r <= 0x202e,
			r >= 0x2066 && r <= 0x2069:
			return -1
		}
		return r
	}, Clean(s))
}

func dropped(r rune) bool {
	return r < 0x20 && r != '\t' && r != '\n' || r >= 0x7f && r <= 0x9f
}

func isClean(s string) bool {
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size <= 1 || dropped(r) {
			return false
		}
		i += size
	}
	return true
}

// XMLChars is s kept to the characters XML 1.0 allows (its Char
// production): what a <body> can hold, for text that arrived some other
// way than parsed out of a stanza, such as a legacy OMEMO payload.
func XMLChars(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r',
			r >= 0x20 && r <= 0xd7ff,
			r >= 0xe000 && r <= 0xfffd,
			r >= 0x10000 && r <= 0x10ffff:
			return r
		}
		return -1
	}, strings.ToValidUTF8(s, "�"))
}

// Strings is v with every string in it Cleaned, however deeply nested:
// in exported struct fields, slices, arrays, maps (keys too), pointers and
// interfaces. Unexported fields are left alone; nothing decoded by gob
// has any set. Slices, maps and pointed-to values in v may be changed in
// place.
func Strings[T any](v T) T {
	rv := reflect.ValueOf(&v).Elem()
	if rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return v
		}
		if !holdsStrings(rv.Elem().Type()) {
			return v
		}
	} else if !holdsStrings(rv.Type()) {
		return v
	}
	clean(rv)
	return v
}

func clean(v reflect.Value) {
	switch v.Kind() {
	case reflect.String:
		if s := v.String(); !isClean(s) && v.CanSet() {
			v.SetString(Clean(s))
		}
	case reflect.Pointer:
		if !v.IsNil() && holdsStrings(v.Type().Elem()) {
			clean(v.Elem())
		}
	case reflect.Interface:
		if v.IsNil() || !v.CanSet() || !holdsStrings(v.Elem().Type()) {
			return
		}
		cp := reflect.New(v.Elem().Type()).Elem()
		cp.Set(v.Elem())
		clean(cp)
		v.Set(cp)
	case reflect.Struct:
		t := v.Type()
		for i := range t.NumField() {
			if t.Field(i).IsExported() && holdsStrings(t.Field(i).Type) {
				clean(v.Field(i))
			}
		}
	case reflect.Slice, reflect.Array:
		if !holdsStrings(v.Type().Elem()) {
			return
		}
		for i := range v.Len() {
			clean(v.Index(i))
		}
	case reflect.Map:
		if v.IsNil() || !v.CanSet() {
			return
		}
		t := v.Type()
		out := reflect.MakeMapWithSize(t, v.Len())
		for it := v.MapRange(); it.Next(); {
			k := reflect.New(t.Key()).Elem()
			k.Set(it.Key())
			clean(k)
			e := reflect.New(t.Elem()).Elem()
			e.Set(it.Value())
			clean(e)
			out.SetMapIndex(k, e)
		}
		v.Set(out)
	}
}

// stringHolders caches holdsStrings by type.
var stringHolders sync.Map // reflect.Type -> bool

// holdsStrings is whether a value of t can hold a string Strings would
// reach, so a []byte or a struct of numbers isn't walked.
func holdsStrings(t reflect.Type) bool {
	if v, ok := stringHolders.Load(t); ok {
		return v.(bool)
	}
	// A recursive type is taken to hold strings while its own answer is
	// worked out.
	stringHolders.Store(t, true)
	var holds bool
	switch t.Kind() {
	case reflect.String, reflect.Interface:
		holds = true
	case reflect.Pointer, reflect.Slice, reflect.Array:
		holds = holdsStrings(t.Elem())
	case reflect.Map:
		holds = holdsStrings(t.Key()) || holdsStrings(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			if t.Field(i).IsExported() && holdsStrings(t.Field(i).Type) {
				holds = true
				break
			}
		}
	}
	stringHolders.Store(t, holds)
	return holds
}
