// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/config"
)

// What the documents tell somebody to type, set or open is there.
//
// The manual is read by people who have never used a command line, and they
// follow it word for word. An option that was renamed, a setting that is gone
// or a file that moved stops them at that line, and they cannot tell whose
// mistake it was. The commands themselves are checked in helptruth_test.go;
// these check what comes after the command, and what is named beside it.

// guides are the documents people follow: every Markdown file in the
// repository but the ones a program reads or a test keeps, and INSTALL.
func guides(t *testing.T) map[string]string {
	t.Helper()
	top := filepath.Join("..", "..")
	cmd := exec.Command("git", "ls-files", "*.md")
	cmd.Dir = top
	out, err := cmd.Output()
	if err != nil {
		t.Skipf("git ls-files: %v", err)
	}
	read := map[string]string{}
	for _, name := range append(strings.Fields(string(out)), "INSTALL") {
		body, err := os.ReadFile(filepath.Join(top, filepath.FromSlash(name)))
		if os.IsNotExist(err) {
			continue // removed, and not committed yet
		}
		if err != nil {
			t.Fatal(err)
		}
		read[name] = string(body)
	}
	if len(read) < 10 || len(read["docs/cms.md"]) < 100_000 {
		t.Fatalf("%d documents were found, and a manual of %d bytes; the scan is wrong",
			len(read), len(read["docs/cms.md"]))
	}
	return read
}

// aSpan is something a document shows as code, and the line it is on.
type aSpan struct {
	line int
	text string
}

var (
	fencedBlock = regexp.MustCompile("(?ms)^[ ]*```[a-z]*\n(.*?)^[ ]*```")
	inlineCode  = regexp.MustCompile("`([^`]+)`")
)

// spansOf is each line of a document's code blocks and each piece of code in
// its sentences. A file that is no Markdown is all lines.
func spansOf(name, body string) []aSpan {
	var out []aSpan
	at := func(i int) int { return strings.Count(body[:i], "\n") + 1 }
	block := func(from int, text string) {
		line := from
		for _, l := range strings.Split(text, "\n") {
			// A command written over two lines is one command.
			if n := len(out); n > 0 && strings.HasSuffix(out[n-1].text, `\`) && out[n-1].line >= from {
				out[n-1].text = strings.TrimSuffix(out[n-1].text, `\`) + " " + strings.TrimSpace(l)
			} else {
				out = append(out, aSpan{line, strings.TrimSpace(l)})
			}
			line++
		}
	}
	if !strings.HasSuffix(name, ".md") {
		block(1, body)
		return out
	}
	for _, m := range fencedBlock.FindAllStringSubmatchIndex(body, -1) {
		block(at(m[2]), body[m[2]:m[3]])
	}
	prose := fencedBlock.ReplaceAllStringFunc(body, func(b string) string {
		return strings.Repeat("\n", strings.Count(b, "\n"))
	})
	for _, m := range inlineCode.FindAllStringSubmatchIndex(prose, -1) {
		out = append(out, aSpan{strings.Count(prose[:m[0]], "\n") + 1,
			strings.Join(strings.Fields(prose[m[2]:m[3]]), " ")})
	}
	return out
}

// Every option the documents give a command is one it takes.
func TestEveryOptionTheDocumentsNameExists(t *testing.T) {
	takes := optionsOf(t)
	command := regexp.MustCompile(`(?:^|[\s(|$/])quilzo (?:--root \S+ )?([a-z][a-z0-9-]*)((?:[^|;>#&]|\|[a-z])*)`)
	option := regexp.MustCompile(`(?:^|[\s\[|])--([a-z][a-z0-9-]*)`)
	seen := 0
	for name, body := range guides(t) {
		for _, s := range spansOf(name, body) {
			for _, m := range command.FindAllStringSubmatch(s.text, -1) {
				for _, o := range option.FindAllStringSubmatch(m[2], -1) {
					if everywhere[o[1]] {
						continue
					}
					seen++
					if known := takes[m[1]]; known != nil && !known[o[1]] {
						t.Errorf("%s:%d gives `quilzo %s` the option --%s, which it does not take",
							name, s.line, m[1], o[1])
					}
				}
			}
		}
	}
	if seen < 150 {
		t.Fatalf("%d options were read in the documents; the scan is wrong", seen)
	}
}

// everywhere is the options main reads before it looks at the command.
var everywhere = map[string]bool{"root": true, "token": true, "json": true, "yes": true, "help": true, "version": true}

// optionsOf is the options each command takes: every flag declared, and every
// word that begins with a hyphen compared, in the functions its case in
// main.go leads to. It is more than one subcommand takes, so a wrong option
// under the right command can pass, and a right one is never refused.
func optionsOf(t *testing.T) map[string]map[string]bool {
	t.Helper()
	type function struct {
		calls   []string
		options []string
	}
	functions := map[string]*function{}
	declares := map[string]bool{}
	for _, kind := range []string{"String", "Bool", "Int", "Int64", "Uint", "Uint64", "Float64", "Duration"} {
		declares[kind], declares[kind+"Var"] = true, true
	}
	for _, kind := range []string{"Var", "Func", "BoolFunc", "TextVar"} {
		declares[kind] = true
	}
	literal := regexp.MustCompile(`^--?([a-z][a-z0-9-]*)=?$`)
	word := regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	look := func(n ast.Node, f *function) {
		ast.Inspect(n, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.Ident:
				f.calls = append(f.calls, n.Name)
			case *ast.BasicLit:
				if n.Kind == token.STRING {
					if s, err := strconv.Unquote(n.Value); err == nil {
						if m := literal.FindStringSubmatch(s); m != nil {
							f.options = append(f.options, m[1])
						}
					}
				}
			case *ast.CallExpr:
				// fs.String("name", ...), or one of the program's own that is
				// given the flag set: durationFlag(fs, "for", ...).
				if sel, ok := n.Fun.(*ast.SelectorExpr); ok && !declares[sel.Sel.Name] {
					break
				} else if !ok && (len(n.Args) == 0 || !isNamed(n.Args[0], "fs")) {
					break
				}
				for _, a := range n.Args[:min(2, len(n.Args))] {
					if lit, ok := a.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						if s, err := strconv.Unquote(lit.Value); err == nil && word.MatchString(s) {
							f.options = append(f.options, s)
						}
						break
					}
				}
			}
			return true
		})
	}
	pkg := parsedSources(t)
	for _, file := range pkg {
		for _, d := range file.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			f := functions[fn.Name.Name]
			if f == nil {
				f = &function{}
				functions[fn.Name.Name] = f
			}
			look(fn.Body, f)
		}
	}
	out := map[string]map[string]bool{}
	reach := func(cmd string, start *function) {
		seen, known := map[string]bool{"usage": true}, map[string]bool{}
		for todo := []*function{start}; len(todo) > 0; {
			f := todo[len(todo)-1]
			todo = todo[:len(todo)-1]
			for _, o := range f.options {
				known[o] = true
			}
			for _, c := range f.calls {
				if next := functions[c]; next != nil && !seen[c] {
					seen[c] = true
					todo = append(todo, next)
				}
			}
		}
		out[cmd] = known
	}
	ast.Inspect(pkg["main.go"], func(n ast.Node) bool {
		sw, ok := n.(*ast.SwitchStmt)
		if !ok {
			return true
		}
		if id, ok := sw.Tag.(*ast.Ident); !ok || id.Name != "cmd" {
			return true
		}
		for _, stmt := range sw.Body.List {
			cl, ok := stmt.(*ast.CaseClause)
			if !ok {
				continue
			}
			f := &function{}
			for _, s := range cl.Body {
				look(s, f)
			}
			for _, e := range cl.List {
				if lit, ok := e.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					reach(strings.Trim(lit.Value, `"`), f)
				}
			}
		}
		return true
	})
	for _, m := range cliModules {
		reach(m.command, &function{calls: []string{funcName(m.run)}})
	}
	if len(out) < 60 || !out["serve"]["addr"] || out["serve"]["no-such-option"] {
		t.Fatalf("read the options of %d commands; the scan is wrong", len(out))
	}
	return out
}

func isNamed(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}

// Every setting the documents name is one Quilzo has.
//
// One given to `quilzo config`, and one written as a setting is in a
// sentence: `site.scripts`. The words before the dot are the settings' own,
// so a file or an address is not taken for one. The names of records in the
// audit log and of checks are written the same way, `approval.signed`, and
// those are words the program has in it.
func TestEverySettingTheDocumentsNameExists(t *testing.T) {
	groups := map[string]bool{}
	for _, s := range config.All() {
		group, _, _ := strings.Cut(s.Key, ".")
		groups[group] = true
	}
	typed := regexp.MustCompile(`quilzo config (?:set|unset|explain) ([a-z][a-z0-9_.]*)`)
	inWords := regexp.MustCompile(`^([a-z][a-z0-9]*)(?:\.[a-z][a-z0-9_]*)+$`)
	files := []string{".json", ".jsonl", ".md", ".html", ".css", ".js", ".txt", ".xml", ".go", ".key"}
	says := whatTheProgramSays(t)
	seen := 0
	check := func(where string, line int, key string, orSaid bool) {
		if _, ok := config.Lookup(key); ok {
			seen++
		} else if !orSaid || !strings.Contains(says, key) && !notWhole[key] {
			t.Errorf("%s:%d names the setting %s, and there is none by that name", where, line, key)
		}
	}
	for name, body := range guides(t) {
		for _, s := range spansOf(name, body) {
			for _, m := range typed.FindAllStringSubmatch(s.text, -1) {
				check(name, s.line, m[1], false)
			}
			m := inWords.FindStringSubmatch(s.text)
			if m == nil || !groups[m[1]] || slices.Contains(files, filepath.Ext(s.text)) {
				continue
			}
			check(name, s.line, s.text, true)
		}
	}
	if seen < 80 {
		t.Fatalf("%d settings were read in the documents; the scan is wrong", seen)
	}
}

// notWhole is what is written like a setting, is right, and is not in the
// program's source in one piece, each with what it is.
var notWhole = map[string]bool{
	"review.keep":        true, // a record's name: "review." and what was decided
	"review.revoke":      true,
	"mcp.tool.arguments": true, // what another gateway's rules call a call's arguments
}

// whatTheProgramSays is every string in the program's source, its tests left
// out.
func whatTheProgramSays(t *testing.T) string {
	t.Helper()
	var all strings.Builder
	for _, top := range []string{".", "../../internal"} {
		err := filepath.WalkDir(top, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(f, func(n ast.Node) bool {
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					all.WriteString(lit.Value + "\n")
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return all.String()
}

// Every file of this repository the documents name is there.
func TestEveryFileTheDocumentsNameExists(t *testing.T) {
	top := filepath.Join("..", "..")
	named := regexp.MustCompile(`^(?:\./)?((?:cmd|internal|docs|deploy|scripts|examples|integrations|\.github)/[A-Za-z0-9_./*-]+?)(?::[0-9]+(?:-[0-9]+)?)?$`)
	seen := 0
	for name, body := range guides(t) {
		for _, s := range spansOf(name, body) {
			for _, w := range strings.Fields(s.text) {
				m := named.FindStringSubmatch(strings.Trim(w, `"',`))
				if m == nil || elsewhere[m[1]] {
					continue
				}
				seen++
				found, err := filepath.Glob(filepath.Join(top, filepath.FromSlash(m[1])))
				if err != nil || len(found) == 0 {
					t.Errorf("%s:%d names %s, and this repository has no such file", name, s.line, m[1])
				}
			}
		}
	}
	if seen < 20 {
		t.Fatalf("%d files were read in the documents; the scan is wrong", seen)
	}
}

// elsewhere is what is named like a file of this repository and is one of
// another's, each with whose.
var elsewhere = map[string]bool{
	"cmd/gofmt":                      true, // the Go toolchain's own, run with go run
	"examples/mcp-authzen":           true, // the gateway's, which the manual names it for
	".github/workflows/evidence.yml": true, // the reader's, in the pipeline they write
}

// The manual says what every command is for.
//
// `quilzo help` lists them all, in the terminal's words. Somebody looking for
// what they can do looks in the manual, and a command it never names is one
// they never find.
func TestTheManualNamesEveryCommand(t *testing.T) {
	manual := guides(t)["docs/cms.md"]
	for _, c := range dispatchedCommands(t) {
		if strings.HasPrefix(c, "_") || strings.HasPrefix(c, "-") || notInHelp[c] {
			continue
		}
		if !regexp.MustCompile("quilzo " + regexp.QuoteMeta(c) + `(?:[^a-z0-9-]|$)`).MatchString(manual) {
			t.Errorf("docs/cms.md never names `quilzo %s`; give it a line in \"Every feature, and where it is\"", c)
		}
	}
}
