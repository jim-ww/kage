package ui

import (
	"reflect"
	"testing"

	"charm.land/bubbles/v2/key"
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
