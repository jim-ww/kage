package main

import (
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"go/types"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/jim-ww/kage/ui"
)

// source is a package's code with its types, those of the packages it imports
// unknown but ui's.
type source struct {
	files []*ast.File
	pkg   *types.Package
	info  *types.Info
}

type importer func(path string) *types.Package

func (i importer) Import(path string) (*types.Package, error) { return i(path), nil }

func readSource(t *testing.T, dir string, imported importer) source {
	t.Helper()
	listed, err := build.ImportDir(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	s := source{info: &types.Info{Types: map[ast.Expr]types.TypeAndValue{}}}
	for _, name := range slices.Concat(listed.GoFiles, listed.CgoFiles) {
		f, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		s.files = append(s.files, f)
	}
	conf := types.Config{Importer: imported, FakeImportC: true, Error: func(error) {}} // what's imported is unknown
	s.pkg, _ = conf.Check(listed.Name, fset, s.files, s.info)
	return s
}

func readSources(t *testing.T) (daemon, tui source) {
	t.Helper()
	unknown := func(p string) *types.Package {
		pkg := types.NewPackage(p, path.Base(p))
		pkg.MarkComplete()
		return pkg
	}
	tui = readSource(t, "ui", unknown)
	daemon = readSource(t, ".", func(p string) *types.Package {
		if p == reflect.TypeFor[ui.Chat]().PkgPath() {
			return tui.pkg
		}
		return unknown(p)
	})
	return daemon, tui
}

// typeName is t as reflect names it.
func typeName(t types.Type) string {
	return types.TypeString(t, func(p *types.Package) string { return p.Name() })
}

// inspect calls visit with each node of s of type N.
func inspect[N ast.Node](s source, visit func(N)) {
	for _, f := range s.files {
		ast.Inspect(f, func(n ast.Node) bool {
			if n, ok := n.(N); ok {
				visit(n)
			}
			return true
		})
	}
}

// withMethod is the types of s, not interfaces, that have method name.
func withMethod(s source, name string) (found []string) {
	for _, n := range s.pkg.Scope().Names() {
		obj, ok := s.pkg.Scope().Lookup(n).(*types.TypeName)
		if !ok || types.IsInterface(obj.Type()) {
			continue
		}
		if types.NewMethodSet(obj.Type()).Lookup(s.pkg, name) != nil {
			found = append(found, typeName(obj.Type()))
		}
	}
	return found
}

// sameTypes reports what's in only one of the lists. Few found means the
// code wasn't understood, not that there's little of it.
func sameTypes(t *testing.T, inCode, listed []string, unlisted, unused string) {
	t.Helper()
	if len(inCode) < 5 {
		t.Fatalf("only %q found in the code", inCode)
	}
	for _, name := range inCode {
		if !slices.Contains(listed, name) {
			t.Errorf("%s %s", name, unlisted)
		}
	}
	for _, name := range listed {
		if !slices.Contains(inCode, name) {
			t.Errorf("%s %s", name, unused)
		}
	}
}

// TestWireListsComplete: whatever crosses the socket is on the list that lets
// it: one that isn't only fails, or is dropped, once it's sent.
func TestWireListsComplete(t *testing.T) {
	daemon, tui := readSources(t)
	var listedEvents []string
	for _, ev := range events {
		listedEvents = append(listedEvents, reflect.TypeOf(ev).String())
	}

	t.Run("events broadcast", func(t *testing.T) {
		var sent []string
		inspect(daemon, func(call *ast.CallExpr) {
			if f, ok := call.Fun.(*ast.Ident); !ok || f.Name != "broadcast" || len(call.Args) != 2 {
				return
			}
			name := typeName(daemon.info.TypeOf(call.Args[1]))
			if !slices.Contains(sent, name) {
				sent = append(sent, name)
			}
		})
		sameTypes(t, sent, listedEvents, "is broadcast but not one of events: it's dropped", "is one of events but never broadcast")
	})

	t.Run("events taken", func(t *testing.T) {
		var taken []string
		inspect(tui, func(sw *ast.TypeSwitchStmt) {
			if _, ok := sw.Assign.(*ast.AssignStmt); !ok {
				return // only tells kinds of message apart, reading none
			}
			for _, clause := range sw.Body.List {
				for _, e := range clause.(*ast.CaseClause).List {
					if tv := tui.info.Types[e]; tv.IsType() {
						taken = append(taken, typeName(tv.Type))
					}
				}
			}
		})
		for _, name := range listedEvents {
			if !slices.Contains(taken, name) {
				t.Errorf("%s is broadcast but the TUI has no case for it", name)
			}
		}
	})

	t.Run("requests", func(t *testing.T) {
		var handled []string
		for c := range handlers {
			handled = append(handled, c.String())
		}
		sameTypes(t, withMethod(daemon, "run"), handled, "has a run but no handle: calling it fails", "is handled but wasn't found")
	})

	var wire []string
	for _, w := range wireTypes {
		wire = append(wire, w.String())
	}
	for _, method := range []string{"stateChange", "callAction"} {
		t.Run(method, func(t *testing.T) {
			kinds := withMethod(tui, method)
			listed := slices.DeleteFunc(slices.Clone(wire), func(name string) bool { return !slices.Contains(kinds, name) })
			sameTypes(t, kinds, listed, "isn't registered: sending it fails", "")
		})
	}
}
