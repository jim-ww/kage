package grid

import (
	"bufio"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/clipperhouse/uax29/v2/graphemes"
)

// The golden format, readable in a diff:
//
//	grid W H
//	|row text, wide graphemes once, framed by bars|
//	... (H rows)
//	wide
//	y x w            (each cell whose Width isn't 1, rows in order)
//	styles
//	id fg=.. bg=.. ul=.. attrs=a,b underline=.. url=..   (only set fields)
//	runs
//	y x+n:id x+n:id  (style runs on row y; style 0 is the default and skipped)
//
// Style ids are numbered in order of first use, top-left to bottom-right,
// so a golden stays stable across runs.

// Encode writes g in the golden format.
func Encode(g Grid) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "grid %d %d\n", g.W, g.H)
	for y := 0; y < g.H; y++ {
		sb.WriteString("|" + g.Row(y) + "|\n")
	}
	sb.WriteString("wide\n")
	for y := 0; y < g.H; y++ {
		for x := 0; x < g.W; x++ {
			c := g.At(x, y)
			if c.Width > 1 {
				fmt.Fprintf(&sb, "%d %d %d\n", y, x, c.Width)
				x += c.Width - 1
			} else if c.Width == 0 {
				// A zero-width cell not covered by a wide one before it.
				fmt.Fprintf(&sb, "%d %d 0\n", y, x)
			}
		}
	}
	ids := map[Style]int{{}: 0}
	var order []Style
	var runs strings.Builder
	for y := 0; y < g.H; y++ {
		var row []string
		for x := 0; x < g.W; {
			st := g.At(x, y).Style
			n := 1
			for x+n < g.W && g.At(x+n, y).Style == st {
				n++
			}
			id, ok := ids[st]
			if !ok {
				id = len(order) + 1
				ids[st] = id
				order = append(order, st)
			}
			if id != 0 {
				row = append(row, fmt.Sprintf("%d+%d:%d", x, n, id))
			}
			x += n
		}
		if len(row) > 0 {
			fmt.Fprintf(&runs, "%d %s\n", y, strings.Join(row, " "))
		}
	}
	sb.WriteString("styles\n")
	for i, st := range order {
		fmt.Fprintf(&sb, "%d%s\n", i+1, styleFields(st))
	}
	sb.WriteString("runs\n")
	sb.WriteString(runs.String())
	return sb.String()
}

func styleFields(st Style) string {
	var sb strings.Builder
	if st.Fg != "" {
		sb.WriteString(" fg=" + string(st.Fg))
	}
	if st.Bg != "" {
		sb.WriteString(" bg=" + string(st.Bg))
	}
	if st.UL != "" {
		sb.WriteString(" ul=" + string(st.UL))
	}
	if st.Attrs != 0 {
		sb.WriteString(" attrs=" + attrString(st.Attrs))
	}
	if st.Underline != UnderlineNone {
		name := strconv.Itoa(int(st.Underline))
		if int(st.Underline) < len(underlineNames) {
			name = underlineNames[st.Underline]
		}
		sb.WriteString(" underline=" + name)
	}
	if st.URL != "" {
		sb.WriteString(" url=" + st.URL)
	}
	return sb.String()
}

func attrString(a uint16) string {
	var names []string
	for i, n := range attrNames {
		if a&(1<<i) != 0 {
			names = append(names, n)
		}
	}
	return strings.Join(names, ",")
}

// Decode parses the golden format.
func Decode(s string) (Grid, error) {
	sc := bufio.NewScanner(strings.NewReader(s))
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	line := 0
	next := func() (string, bool) {
		if !sc.Scan() {
			return "", false
		}
		line++
		return sc.Text(), true
	}
	errf := func(format string, a ...any) (Grid, error) {
		return Grid{}, fmt.Errorf("grid line %d: "+format, append([]any{line}, a...)...)
	}
	hdr, _ := next()
	var w, h int
	if _, err := fmt.Sscanf(hdr, "grid %d %d", &w, &h); err != nil {
		return errf("bad header %q", hdr)
	}
	rows := make([]string, h)
	for y := range rows {
		l, ok := next()
		if !ok || len(l) < 2 || l[0] != '|' || l[len(l)-1] != '|' {
			return errf("bad row %q", l)
		}
		rows[y] = l[1 : len(l)-1]
	}
	if l, _ := next(); l != "wide" {
		return errf("want \"wide\", got %q", l)
	}
	widths := map[[2]int]int{}
	var l string
	for {
		var ok bool
		if l, ok = next(); !ok {
			return errf("missing styles section")
		}
		if l == "styles" {
			break
		}
		var y, x, cw int
		if _, err := fmt.Sscanf(l, "%d %d %d", &y, &x, &cw); err != nil {
			return errf("bad wide entry %q", l)
		}
		widths[[2]int{y, x}] = cw
	}
	g := Grid{W: w, H: h, Cells: make([]Cell, w*h)}
	for y, r := range rows {
		x := 0
		seg := graphemes.FromString(r)
		for seg.Next() {
			if x >= w {
				return errf("row %d longer than %d", y, w)
			}
			cw, ok := widths[[2]int{y, x}]
			if !ok {
				cw = 1
			}
			if cw == 0 {
				g.Cells[y*w+x] = Cell{}
				x++
				cw, ok = widths[[2]int{y, x}]
				if !ok {
					cw = 1
				}
			}
			g.Cells[y*w+x] = Cell{Text: seg.Value(), Width: cw}
			x += max(cw, 1)
		}
		for x < w {
			if _, ok := widths[[2]int{y, x}]; ok {
				g.Cells[y*w+x] = Cell{}
				x++
				continue
			}
			return errf("row %d shorter than %d", y, w)
		}
	}
	styles := map[int]Style{0: {}}
	for {
		var ok bool
		if l, ok = next(); !ok {
			return errf("missing runs section")
		}
		if l == "runs" {
			break
		}
		f := strings.Fields(l)
		id, err := strconv.Atoi(f[0])
		if err != nil {
			return errf("bad style %q", l)
		}
		st, err := parseStyle(f[1:])
		if err != nil {
			return errf("%v", err)
		}
		styles[id] = st
	}
	for {
		var ok bool
		if l, ok = next(); !ok {
			break
		}
		f := strings.Fields(l)
		y, err := strconv.Atoi(f[0])
		if err != nil || y >= h {
			return errf("bad run row %q", l)
		}
		for _, r := range f[1:] {
			var x, n, id int
			if _, err := fmt.Sscanf(r, "%d+%d:%d", &x, &n, &id); err != nil {
				return errf("bad run %q", r)
			}
			st, ok := styles[id]
			if !ok || x+n > w {
				return errf("bad run %q", r)
			}
			for i := x; i < x+n; i++ {
				g.Cells[y*w+i].Style = st
			}
		}
	}
	return g, sc.Err()
}

func parseStyle(fields []string) (Style, error) {
	var st Style
	for _, f := range fields {
		k, v, ok := strings.Cut(f, "=")
		if !ok {
			return st, fmt.Errorf("bad style field %q", f)
		}
		switch k {
		case "fg":
			st.Fg = Color(v)
		case "bg":
			st.Bg = Color(v)
		case "ul":
			st.UL = Color(v)
		case "attrs":
			for _, a := range strings.Split(v, ",") {
				i := sort.SearchStrings(sortedAttrNames, a)
				if i == len(sortedAttrNames) || sortedAttrNames[i] != a {
					return st, fmt.Errorf("unknown attr %q", a)
				}
				st.Attrs |= attrBits[a]
			}
		case "underline":
			found := false
			for i, n := range underlineNames {
				if n == v {
					st.Underline, found = uint8(i), true
				}
			}
			if !found {
				n, err := strconv.Atoi(v)
				if err != nil {
					return st, fmt.Errorf("unknown underline %q", v)
				}
				st.Underline = uint8(n)
			}
		case "url":
			st.URL = v
		default:
			return st, fmt.Errorf("unknown style field %q", k)
		}
	}
	return st, nil
}

var (
	attrBits        = map[string]uint16{}
	sortedAttrNames []string
)

func init() {
	for i, n := range attrNames {
		attrBits[n] = 1 << i
		sortedAttrNames = append(sortedAttrNames, n)
	}
	sort.Strings(sortedAttrNames)
}
