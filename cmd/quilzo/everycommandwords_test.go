// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// mayWriteWords are the ones that print without asking for whom, and why.
var mayWriteWords = map[string]string{
	"usage":       "the help, which is words however it is asked for",
	"commandHelp": "the help of one command",
	"servePublic": "a server says where it listens, and answers nobody on its output",
	"serveAdmin":  "a server says where it listens, and answers nobody on its output",
	"serverWork":  "what a server says while it runs",
	"sayServing":  "what a server says while it runs",
	"serveSite":   "a server says where it listens, and answers nobody on its output",
}

// A command that is asked for its answer as a program reads it (--json) does
// not write words in its place.
//
// The table (everycommand.txt) finds one that does, where it has a line for it
// that goes well. Fourteen had none, `agent stop`, `auth recover`, `token proof`
// and `research cite` among them, and a program asking one of those was told in
// a sentence, or was handed a key with nothing around it. So this reads the
// code: what prints has asked first, or everybody who calls it has.
func TestWordsAreNotWrittenWhereAProgramAsked(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	type unit struct {
		name, at string
		words    token.Pos // the first thing it prints
		asks     token.Pos // where it first asks for whom
	}
	fset := token.NewFileSet()
	asks, calls := map[string]bool{}, map[string][]string{}
	var units []unit
	look := func(name string, n ast.Node) unit {
		u := unit{name: name}
		ast.Inspect(n, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				if id, ok := n.Fun.(*ast.Ident); ok {
					calls[id.Name] = append(calls[id.Name], name)
				}
				sel, ok := n.Fun.(*ast.SelectorExpr)
				if !ok {
					break
				}
				x, _ := sel.X.(*ast.Ident)
				switch {
				case x == nil:
				case x.Name == "w" && sel.Sel.Name == "JSON":
					u.asks = cmpPos(u.asks, n.Pos())
				case x.Name == "fmt" && strings.HasPrefix(sel.Sel.Name, "Print") && !aDocument(n):
					u.words = cmpPos(u.words, n.Pos())
				}
			case *ast.SelectorExpr:
				if x, ok := n.X.(*ast.Ident); ok && x.Name == "out" && n.Sel.Name == "JSON" {
					u.asks = cmpPos(u.asks, n.Pos())
				}
			}
			return true
		})
		if u.words != 0 {
			u.at = fset.Position(u.words).String()
		}
		return u
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") || strings.HasSuffix(file, "_js.go") {
			continue
		}
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			whole := look(fn.Name.Name, fn.Body)
			asks[fn.Name.Name] = asks[fn.Name.Name] || whole.asks != 0
			if whole.asks == 0 {
				units = append(units, whole)
				continue
			}
			// Each subcommand of a command is one of its own: that `research
			// list` asks says nothing of `research cite`.
			split := false
			for _, st := range fn.Body.List {
				sw, ok := st.(*ast.SwitchStmt)
				if !ok {
					continue
				}
				for _, c := range sw.Body.List {
					c := c.(*ast.CaseClause)
					if len(c.List) == 0 {
						continue
					}
					word, ok := c.List[0].(*ast.BasicLit)
					if !ok || word.Kind != token.STRING {
						continue
					}
					split = true
					sub, _ := strconv.Unquote(word.Value)
					units = append(units, look(fn.Name.Name+" "+sub, &ast.BlockStmt{List: c.Body}))
				}
			}
			if !split {
				units = append(units, whole)
			}
		}
	}
	found := map[string]bool{}
	for _, u := range units {
		if u.words == 0 || u.asks != 0 && u.asks < u.words {
			continue
		}
		if mayWriteWords[u.name] != "" {
			found[u.name] = true
			continue
		}
		asked := len(calls[u.name]) > 0 && u.asks == 0
		for _, by := range calls[u.name] {
			by, _, _ = strings.Cut(by, " ")
			asked = asked && asks[by]
		}
		if !asked {
			t.Errorf("%s: %s writes words without asking whether a program reads them (w.JSON, or w.Human in place of fmt)", u.at, u.name)
		}
	}
	for name := range mayWriteWords {
		if !found[name] {
			t.Errorf("%s writes no words of its own any more: take it out of the list", name)
		}
	}
	if len(units) < 2000 {
		t.Errorf("only %d functions and subcommands read", len(units))
	}
}

// cmpPos is the earlier of two places, where 0 is none yet.
func cmpPos(a, b token.Pos) token.Pos {
	if a == 0 || b < a {
		return b
	}
	return a
}

// aDocument is whether what is printed is a document made already, as
// fmt.Println(string(body)).
func aDocument(call *ast.CallExpr) bool {
	if len(call.Args) != 1 {
		return false
	}
	conv, ok := call.Args[0].(*ast.CallExpr)
	if !ok {
		return false
	}
	id, ok := conv.Fun.(*ast.Ident)
	return ok && id.Name == "string"
}
