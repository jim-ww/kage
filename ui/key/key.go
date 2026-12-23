// Package key is key bindings: the keys, as config.toml names them
// ("ctrl+e", "j"), that do something, and their help.
package key

import "fmt"

// Binding is the keys bound to one action, and its help.
type Binding struct {
	keys     []string
	help     Help
	disabled bool
}

// Help is a binding's help: its key's label and what it does.
type Help struct {
	Key  string
	Desc string
}

// BindingOpt sets up a Binding.
type BindingOpt func(*Binding)

// NewBinding is a binding set up by opts.
func NewBinding(opts ...BindingOpt) Binding {
	var b Binding
	for _, opt := range opts {
		opt(&b)
	}
	return b
}

// WithKeys binds keys.
func WithKeys(keys ...string) BindingOpt { return func(b *Binding) { b.keys = keys } }

// WithHelp sets the help.
func WithHelp(key, desc string) BindingOpt {
	return func(b *Binding) { b.help = Help{Key: key, Desc: desc} }
}

// WithDisabled starts the binding disabled.
func WithDisabled() BindingOpt { return func(b *Binding) { b.disabled = true } }

// SetKeys rebinds b to keys.
func (b *Binding) SetKeys(keys ...string) { b.keys = keys }

// Keys are the keys bound.
func (b Binding) Keys() []string { return b.keys }

// SetHelp sets the help.
func (b *Binding) SetHelp(key, desc string) { b.help = Help{Key: key, Desc: desc} }

// Help is the help.
func (b Binding) Help() Help { return b.help }

// Enabled reports whether b has keys and isn't disabled.
func (b Binding) Enabled() bool { return !b.disabled && b.keys != nil }

// SetEnabled enables or disables b.
func (b *Binding) SetEnabled(v bool) { b.disabled = !v }

// Unbind drops b's keys and help.
func (b *Binding) Unbind() {
	b.keys = nil
	b.help = Help{}
}

// Matches reports whether k's name is a key of an enabled binding among b.
func Matches[K fmt.Stringer](k K, b ...Binding) bool {
	name := k.String()
	for _, binding := range b {
		for _, v := range binding.keys {
			if name == v && binding.Enabled() {
				return true
			}
		}
	}
	return false
}
