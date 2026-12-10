// Package cmdline merges the options a user sets for a capture program
// (config.toml's video_args) into the command line kage builds for it, so
// the program gets each flag once, whatever it would make of a repeat.
package cmdline

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Program is a capture program, as video_args names it.
type Program string

const (
	WFRecorder        Program = "wf_recorder"
	GPUScreenRecorder Program = "gpu_screen_recorder"
	// CameraInput is the camera's ffmpeg options before -i, the device's.
	CameraInput Program = "camera_input"
	// Camera is the camera's ffmpeg options after -i, the encoder's.
	Camera Program = "camera"
	// VP8Transcode is the ffmpeg re-encoding gpu-screen-recorder's H.264
	// for a peer that only takes VP8.
	VP8Transcode Program = "vp8_transcode"
)

// Option is one option: Flag and its Value, or Flag alone when Bare.
type Option struct {
	Flag, Value string
	Bare        bool
}

// Opt is flag with value.
func Opt(flag, value string) Option { return Option{Flag: flag, Value: value} }

// Line is a command line kage builds: Options, which the user's settings
// merge into, then Tail (the output, an input device), left as is.
type Line struct {
	Options []Option
	Tail    []string
}

// Setting is what the user set for one flag.
type Setting struct {
	Flag  string
	Value string
	// Bare passes Flag alone; Remove drops kage's.
	Bare, Remove bool
	// Sub is set for a flag holding key=value settings, merged into
	// kage's per key.
	Sub []SubSetting
}

// SubSetting is one key=value setting of a flag holding several.
type SubSetting struct {
	Key, Value string
	Remove     bool
}

// Args is video_args parsed: each program's settings, by flag.
type Args map[Program][]Setting

// subSpec describes a flag holding key=value settings: given once per
// setting (repeated), or once with them joined by sep.
type subSpec struct {
	repeated bool
	sep      string
	locked   map[string]bool
}

// spec is what a program's settings may do.
type spec struct {
	// locked are the flags the call depends on: output, codec, container,
	// and what the peer was promised (H.264 Baseline).
	locked map[string]bool
	// aliases maps another spelling of a flag to the one kage uses.
	aliases map[string]string
	sub     map[string]subSpec
}

func set(s ...string) map[string]bool {
	m := make(map[string]bool, len(s))
	for _, v := range s {
		m[v] = true
	}
	return m
}

var ffmpegEncoder = spec{
	locked: set("-i", "-f", "-c", "-codec", "-c:v", "-codec:v", "-vcodec", "-profile", "-profile:v", "-pix_fmt"),
}

var specs = map[Program]spec{
	WFRecorder: {
		locked: set("-f", "-c", "-m", "-y"),
		aliases: map[string]string{
			"--file": "-f", "--codec": "-c", "--muxer": "-m", "--overwrite": "-y",
			"--codec-param": "-p", "--framerate": "-r",
		},
		sub: map[string]subSpec{"-p": {repeated: true, locked: set("profile")}},
	},
	GPUScreenRecorder: {
		locked: set("-o", "-c", "-k"),
		sub:    map[string]subSpec{"-ffmpeg-video-opts": {sep: ";", locked: set("profile", "coder", "flags")}},
	},
	CameraInput:  {locked: set("-i")},
	Camera:       ffmpegEncoder,
	VP8Transcode: ffmpegEncoder,
}

// Parse checks video_args, as config.toml has it: a table per program of
// flag = value, where a value is a string or number, true for a flag
// without one, false to drop kage's, or for a flag holding key=value
// settings a table of them (false dropping one).
func Parse(raw map[string]map[string]any) (Args, error) {
	args := Args{}
	for _, prog := range slices.Sorted(maps.Keys(raw)) {
		sp, ok := specs[Program(prog)]
		if !ok {
			names := make([]string, 0, len(specs))
			for p := range specs {
				names = append(names, string(p))
			}
			slices.Sort(names)
			return nil, fmt.Errorf("calls.video_args.%s: unknown program, want one of %s", prog, strings.Join(names, ", "))
		}
		for _, flag := range slices.Sorted(maps.Keys(raw[prog])) {
			s, err := sp.setting(flag, raw[prog][flag])
			if err != nil {
				return nil, fmt.Errorf("calls.video_args.%s: %w", prog, err)
			}
			args[Program(prog)] = append(args[Program(prog)], s)
		}
	}
	return args, nil
}

func (sp spec) setting(flag string, v any) (Setting, error) {
	if !strings.HasPrefix(flag, "-") {
		return Setting{}, fmt.Errorf("%q: not a flag, want it with its dash", flag)
	}
	name := flag
	if canon, ok := sp.aliases[flag]; ok {
		flag = canon
	}
	if sp.locked[flag] {
		return Setting{}, fmt.Errorf("%s: set by kage, the call depends on it", name)
	}
	s := Setting{Flag: flag}
	if sub, ok := sp.sub[flag]; ok {
		table, ok := v.(map[string]any)
		if !ok {
			return Setting{}, fmt.Errorf("%s: want a table of its settings, like { key = \"value\" }", name)
		}
		for _, key := range slices.Sorted(maps.Keys(table)) {
			if sub.locked[key] {
				return Setting{}, fmt.Errorf("%s %s: set by kage, the call depends on it", name, key)
			}
			ss := SubSetting{Key: key}
			switch x := table[key].(type) {
			case bool:
				if x {
					return Setting{}, fmt.Errorf("%s %s: want a value, or false to drop it", name, key)
				}
				ss.Remove = true
			default:
				value, err := scalar(x)
				if err != nil {
					return Setting{}, fmt.Errorf("%s %s: %w", name, key, err)
				}
				ss.Value = value
			}
			s.Sub = append(s.Sub, ss)
		}
		return s, nil
	}
	switch x := v.(type) {
	case bool:
		s.Bare, s.Remove = x, !x
	default:
		value, err := scalar(x)
		if err != nil {
			return Setting{}, fmt.Errorf("%s: %w", name, err)
		}
		s.Value = value
	}
	return s, nil
}

func scalar(v any) (string, error) {
	switch x := v.(type) {
	case string:
		return x, nil
	case int64, float64, int:
		return fmt.Sprint(x), nil
	}
	return "", fmt.Errorf("want a string, number or bool, not %T", v)
}

// Build is l with the user's settings for prog merged in: a flag kage
// sets takes the user's value where it is, a new one goes after kage's
// options.
func (a Args) Build(prog Program, l Line) []string {
	opts := slices.Clone(l.Options)
	sp := specs[prog]
	for _, s := range a[prog] {
		if sub, ok := sp.sub[s.Flag]; ok {
			opts = mergeSub(opts, s, sub)
			continue
		}
		i := slices.IndexFunc(opts, func(o Option) bool { return o.Flag == s.Flag })
		switch {
		case s.Remove:
			opts = slices.DeleteFunc(opts, func(o Option) bool { return o.Flag == s.Flag })
		case i >= 0:
			opts[i] = Option{Flag: s.Flag, Value: s.Value, Bare: s.Bare}
		default:
			opts = append(opts, Option{Flag: s.Flag, Value: s.Value, Bare: s.Bare})
		}
	}
	var out []string
	for _, o := range opts {
		out = append(out, o.Flag)
		if !o.Bare {
			out = append(out, o.Value)
		}
	}
	return append(out, l.Tail...)
}

func subKey(kv string) string {
	key, _, _ := strings.Cut(kv, "=")
	return key
}

func mergeSub(opts []Option, s Setting, sub subSpec) []Option {
	if sub.repeated {
		for _, kv := range s.Sub {
			i := slices.IndexFunc(opts, func(o Option) bool { return o.Flag == s.Flag && subKey(o.Value) == kv.Key })
			switch {
			case kv.Remove:
				if i >= 0 {
					opts = slices.Delete(opts, i, i+1)
				}
			case i >= 0:
				opts[i].Value = kv.Key + "=" + kv.Value
			default:
				at := len(opts)
				for j, o := range opts {
					if o.Flag == s.Flag {
						at = j + 1
					}
				}
				opts = slices.Insert(opts, at, Opt(s.Flag, kv.Key+"="+kv.Value))
			}
		}
		return opts
	}

	i := slices.IndexFunc(opts, func(o Option) bool { return o.Flag == s.Flag })
	var pairs []string
	if i >= 0 && opts[i].Value != "" {
		pairs = strings.Split(opts[i].Value, sub.sep)
	}
	for _, kv := range s.Sub {
		j := slices.IndexFunc(pairs, func(p string) bool { return subKey(p) == kv.Key })
		switch {
		case kv.Remove:
			if j >= 0 {
				pairs = slices.Delete(pairs, j, j+1)
			}
		case j >= 0:
			pairs[j] = kv.Key + "=" + kv.Value
		default:
			pairs = append(pairs, kv.Key+"="+kv.Value)
		}
	}
	value := strings.Join(pairs, sub.sep)
	switch {
	case i >= 0 && value == "":
		opts = slices.Delete(opts, i, i+1)
	case i >= 0:
		opts[i].Value = value
	case value != "":
		opts = append(opts, Opt(s.Flag, value))
	}
	return opts
}
