package ui

import (
	"encoding/xml"
	"errors"
	"io"
	"strings"

	"github.com/srwiley/oksvg"
)

// What an SVG's <use> elements may draw: how deep one may lead to another,
// and how many bytes of elements they may repeat in all.
const (
	svgMaxUseDepth = 32
	svgMaxUseBytes = 16 << 20
)

// svgElementCost is what an element costs besides its attributes' length.
const svgElementCost = 64

var errSVGUses = errors.New("its <use> elements repeat too much to preview")

// svgElement is an element of a definition: its cost, and the definition it
// repeats if it's a <use>.
type svgElement struct {
	id   string
	cost int
	uses string
}

// svgUses follows what oksvg would draw for each <use>, reading the file as
// it does. oksvg draws them recursively without a limit, and running out of
// stack is fatal: no recover stops it.
type svgUses struct {
	defs    map[string][]svgElement
	current []svgElement
	budget  int
}

// checkSVGUses reads an SVG through, refusing one whose <use> elements lead
// back to themselves or multiply.
func checkSVGUses(r io.Reader) error {
	u := svgUses{defs: map[string][]svgElement{}, budget: svgMaxUseBytes}
	type state struct{ inDefs, inGradient bool }
	states := []state{{}}
	decoder := xml.NewDecoder(r)
	decoder.CharsetReader = oksvg.NewReaderLabel
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		top := states[len(states)-1]
		switch t := token.(type) {
		case xml.StartElement:
			name := t.Name.Local
			top.inGradient = top.inGradient || name == "linearGradient" || name == "radialGradient"
			if top.inDefs && !top.inGradient {
				u.define(t)
			} else if err := u.draw(newSVGElement(t), 0); err != nil {
				return err
			}
			top.inDefs = top.inDefs || name == "defs"
			states = append(states, top)
		case xml.EndElement:
			if t.Name.Local == "g" && top.inDefs {
				u.current = append(u.current, svgElement{})
			}
			if t.Name.Local == "defs" {
				u.closeDefinition()
			}
			states = states[:len(states)-1]
		}
	}
}

func newSVGElement(t xml.StartElement) svgElement {
	e := svgElement{cost: svgElementCost}
	for _, attr := range t.Attr {
		e.cost += len(attr.Value)
		switch attr.Name.Local {
		case "id":
			e.id = attr.Value
		case "href":
			e.uses = attr.Value
		}
	}
	if t.Name.Local != "use" {
		e.uses = ""
	}
	return e
}

// define adds an element inside <defs>: one with an id starts a definition,
// which runs to the next that has one.
func (u *svgUses) define(t xml.StartElement) {
	e := newSVGElement(t)
	if e.id != "" {
		u.closeDefinition()
	}
	u.current = append(u.current, e)
}

func (u *svgUses) closeDefinition() {
	if len(u.current) == 0 {
		return
	}
	u.defs[u.current[0].id] = u.current
	u.current = nil
}

// draw spends the budget on what drawing e takes.
func (u *svgUses) draw(e svgElement, depth int) error {
	id, isUse := strings.CutPrefix(e.uses, "#")
	if !isUse {
		return nil
	}
	if depth == svgMaxUseDepth {
		return errSVGUses
	}
	for _, used := range u.defs[id] {
		if u.budget -= used.cost; u.budget < 0 {
			return errSVGUses
		}
		if err := u.draw(used, depth+1); err != nil {
			return err
		}
	}
	return nil
}
