package keyname

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// Detect asks the desktop which keyboard layouts the user has, as setxkbmap
// names them, nil if it can't tell. It may run a few programs (swaymsg,
// hyprctl, gsettings, setxkbmap, localectl), so it's best called off the UI
// goroutine.
func Detect() []string {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	desktop := strings.ToUpper(os.Getenv("XDG_CURRENT_DESKTOP"))
	sources := []func(context.Context) []string{
		func(context.Context) []string {
			return zip(os.Getenv("XKB_DEFAULT_LAYOUT"), os.Getenv("XKB_DEFAULT_VARIANT"))
		},
	}
	if os.Getenv("SWAYSOCK") != "" {
		sources = append(sources, sway)
	}
	if os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") != "" {
		sources = append(sources, hyprland)
	}
	if strings.Contains(desktop, "GNOME") || strings.Contains(desktop, "UNITY") || strings.Contains(desktop, "CINNAMON") || strings.Contains(desktop, "BUDGIE") {
		sources = append(sources, gnome)
	}
	if strings.Contains(desktop, "KDE") {
		sources = append(sources, kde)
	}
	// Under Wayland setxkbmap reads Xwayland's keymap, which needn't be the
	// compositor's.
	if os.Getenv("DISPLAY") != "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		sources = append(sources, x11)
	}
	sources = append(sources, localectl)
	for _, source := range sources {
		if layouts := source(ctx); len(layouts) > 0 {
			return layouts
		}
	}
	return nil
}

// zip pairs comma-separated layouts and variants ("us,ru", ",phonetic")
// into names ("us", "ru(phonetic)").
func zip(layouts, variants string) []string {
	if strings.TrimSpace(layouts) == "" {
		return nil
	}
	vs := strings.Split(variants, ",")
	var names []string
	for i, l := range strings.Split(layouts, ",") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if i < len(vs) && strings.TrimSpace(vs[i]) != "" {
			l += "(" + strings.TrimSpace(vs[i]) + ")"
		}
		names = append(names, l)
	}
	return names
}

func output(ctx context.Context, name string, args ...string) string {
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// field is the value of the "key: value" line of out whose key is key.
func field(out, key string) string {
	for line := range strings.SplitSeq(out, "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(k) == key {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// sway reports layouts by description ("Russian (phonetic)").
func sway(ctx context.Context) []string {
	var inputs []struct {
		Type    string   `json:"type"`
		Layouts []string `json:"xkb_layout_names"`
	}
	if json.Unmarshal([]byte(output(ctx, "swaymsg", "-r", "-t", "get_inputs")), &inputs) != nil {
		return nil
	}
	for _, in := range inputs {
		if in.Type != "keyboard" || len(in.Layouts) == 0 {
			continue
		}
		var names []string
		for _, desc := range in.Layouts {
			if name, ok := LayoutName(desc); ok {
				names = append(names, name)
			}
		}
		if len(names) > 0 {
			return names
		}
	}
	return nil
}

func hyprland(ctx context.Context) []string {
	option := func(name string) string {
		var v struct {
			Str string `json:"str"`
		}
		if json.Unmarshal([]byte(output(ctx, "hyprctl", "-j", "getoption", name)), &v) != nil {
			return ""
		}
		return v.Str
	}
	return zip(option("input:kb_layout"), option("input:kb_variant"))
}

var gnomeSourceRe = regexp.MustCompile(`\('xkb',\s*'([^']+)'\)`)

// gnome lists sources as [('xkb', 'us'), ('xkb', 'ru+phonetic')].
func gnome(ctx context.Context) []string {
	return gnomeSources(output(ctx, "gsettings", "get", "org.gnome.desktop.input-sources", "sources"))
}

func gnomeSources(out string) []string {
	var names []string
	for _, m := range gnomeSourceRe.FindAllStringSubmatch(out, -1) {
		l, v, _ := strings.Cut(m[1], "+")
		names = append(names, zip(l, v)...)
	}
	return names
}

func kde(context.Context) []string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		dir = filepath.Join(home, ".config")
	}
	f, err := os.Open(filepath.Join(dir, "kxkbrc"))
	if err != nil {
		return nil
	}
	defer f.Close()
	var layouts, variants string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, _ := strings.Cut(sc.Text(), "=")
		switch k {
		case "LayoutList":
			layouts = v
		case "VariantList":
			variants = v
		}
	}
	return zip(layouts, variants)
}

func x11(ctx context.Context) []string {
	out := output(ctx, "setxkbmap", "-query")
	return zip(field(out, "layout"), field(out, "variant"))
}

func localectl(ctx context.Context) []string {
	out := output(ctx, "localectl", "status")
	return zip(field(out, "X11 Layout"), field(out, "X11 Variant"))
}
