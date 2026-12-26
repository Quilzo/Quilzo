// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package lazyre

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

func TestAPatternDoesWhatTheStandardOneDoes(t *testing.T) {
	const src = `(?i)(?P<word>[a-z]+)-(\d+)`
	r, std, s := New(src), regexp.MustCompile(src), "one-1, Two-22 three-x"
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if got, want := r.ReplaceAllString(s, "$2"), std.ReplaceAllString(s, "$2"); got != want {
				t.Errorf("%q, not %q", got, want)
			}
		})
	}
	wg.Wait()
	if r.String() != src || r.NumSubexp() != 2 || r.SubexpIndex("word") != 1 || !r.MatchString(s) ||
		len(r.FindAllStringSubmatch(s, -1)) != 2 || r.FindString("none") != "" {
		t.Error("it does not answer as the standard one does")
	}
}

func TestAPatternThatDoesNotCompileIsNamed(t *testing.T) {
	saved := all
	defer func() { all = saved }()
	New(`(unclosed`)
	if _, err := Check(); err == nil || !strings.Contains(err.Error(), "(unclosed") {
		t.Errorf("a broken pattern: %v", err)
	}
}

// No pattern is compiled as the program starts, and none is made here while it
// runs, where the list of them would grow with every call.
func TestPatternsAreDeclaredAndNotCompiledAtTheStart(t *testing.T) {
	for _, dir := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			for _, d := range f.Decls {
				_, inFunc := d.(*ast.FuncDecl)
				ast.Inspect(d, func(n ast.Node) bool {
					if _, ok := n.(*ast.FuncLit); ok && !inFunc {
						return false
					}
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					sel, ok := call.Fun.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					pkg, _ := sel.X.(*ast.Ident)
					switch {
					case pkg == nil:
					case !inFunc && pkg.Name == "regexp" && sel.Sel.Name == "MustCompile":
						t.Errorf("%s: compiled at every start; use lazyre.New", fset.Position(call.Pos()))
					case inFunc && pkg.Name == "lazyre" && sel.Sel.Name == "New":
						t.Errorf("%s: made while the program runs; use regexp.Compile", fset.Position(call.Pos()))
					}
					return true
				})
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
