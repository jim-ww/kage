package textsafe

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"plain text":                         "plain text",
		"line\nnext\ttab":                    "line\nnext\ttab",
		"\x1b[31mred\x1b[m":                  "[31mred[m",
		"\x1b]8;;https://evil\x07click":      "]8;;https://evilclick",
		"bell\a cr\r nul\x00 del\x7f":        "bell cr nul del",
		"c1 csi\u009b31m osc\u009d st\u009c": "c1 csi31m osc st",
		"кириллица 🇺🇦":                       "кириллица 🇺🇦",
		"bad\xffutf8":                        "bad�utf8",
	} {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestXMLChars(t *testing.T) {
	if got := XMLChars("a\x1b\x00b\r\n\t￾c\U0001F600"); got != "ab\r\n\tc\U0001F600" {
		t.Fatalf("XMLChars = %q", got)
	}
}

type inner struct {
	Text  string
	Bytes []byte
}

type outer struct {
	Name     string
	When     time.Time
	Inner    inner
	Ptr      *inner
	List     []inner
	Arr      [2]string
	ByName   map[string]string
	Any      any
	Num      int
	unexport string
}

// TestStrings: every string in a value, however nested, comes out clean;
// nothing else changes.
func TestStrings(t *testing.T) {
	esc := "x\x1b[31my"
	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	in := outer{
		Name: esc, When: when, Inner: inner{Text: esc, Bytes: []byte{0x1b}},
		Ptr: &inner{Text: esc}, List: []inner{{Text: esc}}, Arr: [2]string{esc, "ok"},
		ByName: map[string]string{esc: esc}, Any: inner{Text: esc}, Num: 7, unexport: esc,
	}
	got := Strings(in)
	want := "x[31my"
	if got.Name != want || got.Inner.Text != want || got.Ptr.Text != want || got.List[0].Text != want || got.Arr[0] != want || got.ByName[want] != want || got.Any.(inner).Text != want {
		t.Fatalf("not cleaned: %+v", got)
	}
	if !got.When.Equal(when) || got.Num != 7 || string(got.Inner.Bytes) != "\x1b" || got.unexport != esc {
		t.Fatalf("changed what isn't text: %+v", got)
	}

	var ev any = outer{Name: esc}
	if got := Strings(ev).(outer); got.Name != want {
		t.Fatalf("through an interface: %q", got.Name)
	}
	if Strings[any](nil) != nil {
		t.Fatal("nil changed")
	}
}

func TestFileName(t *testing.T) {
	for in, want := range map[string]string{
		"photo\u202egpj.exe":  "photogpj.exe",
		"a\u200bb\u2066c.txt": "abc.txt",
		"two\nlines.txt":      "twolines.txt",
		"👩\u200d💻.png":        "👩\u200d💻.png",
		"отчёт (1).pdf":       "отчёт (1).pdf",
	} {
		if got := FileName(in); got != want {
			t.Errorf("FileName(%q) = %q, want %q", in, got, want)
		}
	}
}

func FuzzClean(f *testing.F) {
	f.Add("plain")
	f.Add("\x1b]0;title\x07 \u009b31m \xff\u202e")
	f.Fuzz(func(t *testing.T, s string) {
		for name, clean := range map[string]func(string) string{"Clean": Clean, "FileName": FileName} {
			got := clean(s)
			if !isClean(got) {
				t.Errorf("%s(%q) = %q, not clean", name, s, got)
			}
			if clean(got) != got {
				t.Errorf("%s of %q changes again", name, got)
			}
		}
		if got := XMLChars(s); !utf8.ValidString(got) || strings.ContainsAny(got, "\x00\x1b") {
			t.Errorf("XMLChars(%q) = %q", s, got)
		}
	})
}
