package ui

import (
	"reflect"
	"testing"

	"github.com/jim-ww/kage/ui/keyname"

	"github.com/jim-ww/kage/ui/key"
)

// TestKeybindsCoverKeyMap checks every key.Binding in KeyMap can be rebound
// from config.toml, under one name each.
func TestKeybindsCoverKeyMap(t *testing.T) {
	km := DefaultKeyMap
	covered := map[*key.Binding]string{}
	for _, kb := range Keybinds {
		b := kb.Binding(&km)
		if prev, ok := covered[b]; ok {
			t.Errorf("%q and %q rebind the same binding", prev, kb.Name)
		}
		covered[b] = kb.Name
	}
	names := map[string]bool{}
	for _, kb := range Keybinds {
		if names[kb.Name] {
			t.Errorf("keybind name %q listed twice", kb.Name)
		}
		names[kb.Name] = true
	}
	v := reflect.ValueOf(&km).Elem()
	bindingType := reflect.TypeOf(key.Binding{})
	for i := 0; i < v.NumField(); i++ {
		f := v.Field(i)
		if f.Type() != bindingType {
			continue
		}
		if _, ok := covered[f.Addr().Interface().(*key.Binding)]; !ok {
			t.Errorf("KeyMap.%s has no entry in Keybinds", v.Type().Field(i).Name)
		}
	}
}

// TestDefaultKeysAreKeyNames checks every key a default binding lists is
// a name some key press has, so none is dead on arrival.
func TestDefaultKeysAreKeyNames(t *testing.T) {
	km := DefaultKeyMap
	for _, kb := range Keybinds {
		for _, name := range kb.Binding(&km).Keys() {
			k, ok := keyname.Parse(name)
			if !ok || k.String() != name {
				t.Errorf("%s: %q isn't a key name (parsed %+v, %t)", kb.Name, name, k, ok)
			}
		}
	}
}
