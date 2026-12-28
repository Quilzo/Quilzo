// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// Every file the program reads is opened so that it can be replaced
// meanwhile, and every one it replaces is replaced so.
//
// Windows refuses to rename over a file that os.Open or os.ReadFile has
// open, and to open one that is being replaced: a server saving a page while
// another request read it failed one or the other. internal/atomicfile does
// both so that neither happens, and one read that goes round it is enough to
// bring the failure back.
func TestEveryFileReadMayBeReplacedMeanwhile(t *testing.T) {
	instead := map[string]string{"ReadFile": "atomicfile.Read", "Open": "atomicfile.Open", "Rename": "atomicfile.Replace"}
	// A folder opened to be flushed, and one given its name once whole.
	allowed := map[string]int{
		"internal/store/durability.go Open":  1,
		"internal/browser/install.go Rename": 1,
		"cmd/quilzo/copy.go Rename":          2,
	}
	seen, read := map[string]int{}, 0
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			path = filepath.ToSlash(path)
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") ||
				strings.HasPrefix(path, "internal/atomicfile/") {
				return err
			}
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ParseComments)
			if err != nil || !onWindows(path, f) {
				return err
			}
			read++
			ast.Inspect(f, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "os" && pkg.Obj == nil && instead[sel.Sel.Name] != "" {
					seen[path+" "+sel.Sel.Name]++
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if read < 500 {
		t.Fatalf("read %d files; it is looking in the wrong place", read)
	}
	for at, n := range seen {
		if n != allowed[at] {
			path, name, _ := strings.Cut(at, " ")
			t.Errorf("%s uses os.%s %d times and may %d: use %s, so that the file can be replaced while it is read",
				path, name, n, allowed[at], instead[name])
		}
	}
	for at := range allowed {
		if seen[at] == 0 {
			t.Errorf("%s is allowed and not there", at)
		}
	}
}

// onWindows says whether a file is part of the program there.
func onWindows(path string, f *ast.File) bool {
	if strings.HasSuffix(path, "_linux.go") || strings.HasSuffix(path, "_darwin.go") {
		return false
	}
	for _, g := range f.Comments {
		if g.Pos() > f.Package {
			break
		}
		for _, c := range g.List {
			if x, err := constraint.Parse(c.Text); err == nil && !x.Eval(func(tag string) bool { return tag == "windows" || tag == "amd64" }) {
				return false
			}
		}
	}
	return true
}
