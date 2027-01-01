// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

// The help text and the program agree about what the program can do.
//
// usage() says why it is written the way it is: "`--help` is how an agent
// discovers a CLI… Half a help page is a schema with holes in it." It had
// holes. Three entries named subcommands that do not exist, `timestamp verify`
// among them, and around twenty working subcommands were not in it at all.
//
// A wrong entry is the worse of the two. A missing one costs somebody a
// search; a wrong one sends them, or an agent reading the help as a schema,
// to run a command that fails. For a project whose argument is that the
// documented behaviour and the real behaviour are the same thing, help that
// names a command the binary does not have is the worst-shaped bug available.
//
// So the help is checked against the dispatch rather than proof-read. Both
// halves are read out of the source: the top-level switch in main.go for the
// commands, and each command's own switch for its subcommands.
func TestTheHelpTextAndTheProgramAgree(t *testing.T) {
	claimed := helpClaims(t)
	real := realSubcommands(t)
	dispatched := map[string]bool{}
	for _, c := range dispatchedCommands(t) {
		dispatched[c] = true
	}

	if len(claimed) < 20 || len(real) < 20 {
		t.Fatalf("parsed %d help entries against %d commands; the parse is "+
			"wrong and a test that compares nothing passes", len(claimed), len(real))
	}

	// Every command the help names must be dispatched.
	// Against every case in the switch, not only the ones that call a cmdX
	// function: `version` and `help` are answered inline and are real.
	var ghosts []string
	for cmd := range claimed {
		if !dispatched[cmd] {
			ghosts = append(ghosts, cmd)
		}
	}
	sort.Strings(ghosts)
	for _, c := range ghosts {
		t.Errorf("the help names `quilzo %s` and nothing dispatches it", c)
	}

	// Every subcommand the help names must exist.
	var wrong []string
	for cmd, subs := range claimed {
		groups, ok := real[cmd]
		if !ok || len(groups) == 0 {
			continue // no subcommand switch to check against
		}
		for _, s := range subs {
			if !inAnyGroup(groups, s) {
				wrong = append(wrong, "quilzo "+cmd+" "+s)
			}
		}
	}
	sort.Strings(wrong)
	for _, w := range wrong {
		t.Errorf("the help says `%s` and the code has no such subcommand, so "+
			"anybody following the help runs a command that fails", w)
	}

	// And every subcommand that exists must be in the help — once per
	// behaviour, not once per spelling.
	//
	// `case "remove", "rm":` is one thing you can do with two names for it, so
	// naming either in the help is enough. Requiring both would widen the help
	// to say the same thing twice, and an exemption list of every synonym
	// would be a list nobody maintains. Reading the case clause is what makes
	// the distinction, rather than guessing from the spelling.
	var missing []string
	for cmd, groups := range real {
		subs, ok := claimed[cmd]
		if !ok {
			continue // the command's absence is caught by the test below
		}
		named := map[string]bool{}
		for _, s := range subs {
			named[s] = true
		}
		for _, g := range groups {
			documented := false
			for _, spelling := range g {
				if named[spelling] {
					documented = true
					break
				}
			}
			if !documented {
				missing = append(missing, cmd+" "+strings.Join(g, "|"))
			}
		}
	}
	sort.Strings(missing)
	for _, m := range missing {
		t.Errorf("`quilzo %s` works and the help does not mention it under "+
			"any of its names. Half a help page is a schema with holes in "+
			"it", m)
	}
}

// The help opens by saying what the program is, in the README's words.
//
// `quilzo help` is the first thing a person or an agent asks the program
// about itself, and twice it went on describing an older product after the
// README had changed.
func TestTheHelpSaysWhatQuilzoIs(t *testing.T) {
	want := whatQuilzoIs(t)
	opening, _, _ := strings.Cut(usageText, "\n\n")
	said := strings.ToLower(strings.Join(strings.Fields(opening), " "))
	if !strings.Contains(said, strings.ToLower(want)) {
		t.Errorf("the help opens\n%s\nand the README says Quilzo is %q", opening, want)
	}
}

// whatQuilzoIs is the README's sentence about what Quilzo is, the bold
// line under the wordmark, without its full stop.
func whatQuilzoIs(t *testing.T) string {
	t.Helper()
	readme, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`<strong>([^<]+)</strong>`).FindSubmatch(readme)
	if m == nil {
		t.Fatal("README.md has no line in bold saying what Quilzo is")
	}
	return strings.TrimSuffix(strings.TrimSpace(string(m[1])), ".")
}

// inAnyGroup reports whether sub is one of the spellings the code accepts.
func inAnyGroup(groups [][]string, sub string) bool {
	for _, g := range groups {
		for _, s := range g {
			if s == sub {
				return true
			}
		}
	}
	return false
}

// Every top-level command is in the help.
//
// Separate from the subcommand check because a command missing entirely is a
// different failure from a command whose subcommands drifted: the first means
// a whole capability is undiscoverable.
func TestEveryCommandIsInTheHelp(t *testing.T) {
	help := helpText(t)
	var missing []string
	for _, c := range dispatchedCommands(t) {
		if strings.HasPrefix(c, "__") {
			continue // internal re-exec, not a command anybody types
		}
		if notInHelp[c] {
			continue
		}
		if !regexp.MustCompile(`(?m)^\s+quilzo ` + regexp.QuoteMeta(c) + `\b`).
			MatchString(help) {
			missing = append(missing, c)
		}
	}
	sort.Strings(missing)
	for _, c := range missing {
		t.Errorf("`quilzo %s` is dispatched and the help never names it", c)
	}
}

// notInHelp is for commands deliberately absent from the help, with a reason.
var notInHelp = map[string]bool{
	// Aliases. The command is in the help under its primary spelling.
	"prov": true, "locales": true, "integration": true, "webhooks": true,
	"forms": true, "listings": true, "taxonomy": true, "menus": true,
	"locks": true, "stamp": true, "help": true, "-h": true, "notes": true,
	"environments": true, "extensions": true, "record": true,
	"sections": true, "templates": true, "types": true,
}

// Every subcommand main.go answers itself is in the help, and so is every
// subcommand under it.
//
// The check above reads each command's own switch, found as the first
// function main.go calls for the command. siem is dispatched in main.go
// itself: verify to one function, stream to another, and anything else to
// the export. So the check read the verify function, found no switch, and
// compared nothing, and `quilzo siem stream status|key|send` worked, the
// README and the manual taught it, and neither `quilzo help` nor `quilzo
// siem --help` named it.
func TestEverySubcommandMainAnswersItselfIsInTheHelp(t *testing.T) {
	pkg := parsedSources(t)
	main := pkg[filepath.Join(".", "main.go")]
	if main == nil {
		t.Fatal("main.go did not parse")
	}
	found := 0
	ast.Inspect(main, func(n ast.Node) bool {
		sw, ok := n.(*ast.SwitchStmt)
		if !ok {
			return true
		}
		if id, ok := sw.Tag.(*ast.Ident); !ok || id.Name != "cmd" {
			return true
		}
		for _, stmt := range sw.Body.List {
			cl, ok := stmt.(*ast.CaseClause)
			if !ok || len(cl.List) == 0 {
				continue
			}
			lit, ok := cl.List[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				continue
			}
			cmd := strings.Trim(lit.Value, `"`)
			for _, body := range cl.Body {
				ast.Inspect(body, func(n ast.Node) bool {
					ifs, ok := n.(*ast.IfStmt)
					if !ok {
						return true
					}
					sub := firstArgumentIs(ifs.Cond)
					if sub == "" {
						return true
					}
					found++
					if !slices.Contains(helpSubcommandsOf([]string{cmd}), sub) {
						t.Errorf("main.go answers `quilzo %s %s` and the help does not name it", cmd, sub)
						return true
					}
					fn := calledFunc(ifs.Body.List)
					offered := helpSubcommandsOf([]string{cmd, sub})
					for _, f := range pkg {
						decl := findFunc(f, fn)
						if decl == nil {
							continue
						}
						for _, g := range casesOnArgs(decl) {
							if !slices.ContainsFunc(g, func(s string) bool { return slices.Contains(offered, s) }) {
								t.Errorf("`quilzo %s %s %s` works and the help does not name it",
									cmd, sub, strings.Join(g, "|"))
							}
						}
					}
					return true
				})
			}
		}
		return true
	})
	if found < 2 {
		t.Fatalf("found %d subcommands main.go answers itself; the scan is wrong", found)
	}
}

// firstArgumentIs is the word a condition compares the command's first
// argument with, cmdArgs[0] == "stream", or "" when it compares nothing so.
func firstArgumentIs(cond ast.Expr) string {
	word := ""
	ast.Inspect(cond, func(n ast.Node) bool {
		be, ok := n.(*ast.BinaryExpr)
		if !ok || be.Op != token.EQL {
			return true
		}
		ix, ok := be.X.(*ast.IndexExpr)
		if !ok {
			return true
		}
		id, ok := ix.X.(*ast.Ident)
		zero, zok := ix.Index.(*ast.BasicLit)
		lit, lok := be.Y.(*ast.BasicLit)
		if ok && id.Name == "cmdArgs" && zok && zero.Value == "0" && lok && lit.Kind == token.STRING {
			word = strings.Trim(lit.Value, `"`)
			return false
		}
		return true
	})
	return word
}

// Every command the program tells somebody to run is one it has.
//
// The help is not the only place a command is named. An error says "try
// this", a hint after a result says what to run next, and a screen in the
// console shows the command that does the same from a terminal. Each of
// those is a promise, and the help test never reads them: a hint naming a
// command that was renamed, or never existed in this program, survives every
// other test and fails the one person who follows it.
//
// So every string in the program and every page of the console is read for
// `quilzo WORD`, and WORD must be a command main.go dispatches. Comments are
// not read; they explain the code to whoever is changing it.
func TestEveryCommandTheProgramNamesExists(t *testing.T) {
	dispatched := map[string]bool{}
	for _, c := range dispatchedCommands(t) {
		dispatched[c] = true
	}
	for c := range notInHelp {
		if !dispatched[c] {
			t.Errorf("notInHelp excuses `quilzo %s`, which is not a command", c)
		}
	}

	// A word followed by a colon is a message's prefix ("quilzo box: needs
	// Linux"), not a command somebody is told to run.
	named := regexp.MustCompile("(?:^|[\\s\"'`(>])quilzo ([a-z][a-z0-9-]*)([^a-z0-9-]|$)")
	found := map[string][]string{}
	note := func(where, text string) {
		for _, m := range named.FindAllStringSubmatch(text, -1) {
			if m[2] == ":" || notCommands[m[1]] {
				continue
			}
			found[m[1]] = append(found[m[1]], where)
		}
	}
	for _, top := range []string{".", "../../internal"} {
		err := filepath.WalkDir(top, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			rel := strings.TrimPrefix(filepath.ToSlash(path), "../../")
			switch {
			case strings.HasSuffix(path, "_test.go"):
			case strings.HasSuffix(path, ".go"):
				f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
				if err != nil {
					return err
				}
				ast.Inspect(f, func(n ast.Node) bool {
					if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						note(rel, lit.Value)
					}
					return true
				})
			case strings.HasSuffix(path, ".html"):
				body, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				note(rel, string(body))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(found) < 20 {
		t.Fatalf("found %d commands named in the program; the scan is wrong "+
			"and a test that reads nothing passes", len(found))
	}
	words := make([]string, 0, len(found))
	for w := range found {
		words = append(words, w)
	}
	sort.Strings(words)
	for _, w := range words {
		if !dispatched[w] {
			t.Errorf("%s tells somebody to run `quilzo %s`, and there is no "+
				"such command", strings.Join(found[w], ", "), w)
		}
	}
}

// Every command the documentation names exists, and so does the
// subcommand after it. The README's table listed `quilzo boundary
// show|credentials`, and "there is no "boundary" command": it left with the
// security operations, and the line stayed.
func TestEveryCommandTheDocumentationNamesExists(t *testing.T) {
	dispatched := map[string]bool{}
	for _, c := range dispatchedCommands(t) {
		dispatched[c] = true
	}
	real := realSubcommands(t)
	docs, err := filepath.Glob(filepath.Join("..", "..", "docs", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"README.md", "INSTALL", "CONTRIBUTING.md", "SECURITY.md"} {
		docs = append(docs, filepath.Join("..", "..", f))
	}
	// The command, and the word after it when that is a subcommand or a
	// set of them: "show|credentials", with the pipe escaped in a table.
	named := regexp.MustCompile("(?:^|[\\s\"'`(>])quilzo ([a-z][a-z0-9-]*)" +
		"(?: ([a-z][a-z0-9-]*(?:\\\\?\\|[a-z][a-z0-9-]*)*))?")
	seen := 0
	for _, f := range docs {
		body, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		where := strings.TrimPrefix(filepath.ToSlash(f), "../../")
		for _, m := range named.FindAllStringSubmatch(string(body), -1) {
			seen++
			if !dispatched[m[1]] {
				t.Errorf("%s names `quilzo %s`, and there is no such command", where, m[1])
				continue
			}
			if m[2] == "" || len(real[m[1]]) == 0 {
				continue
			}
			for _, sub := range strings.Split(strings.ReplaceAll(m[2], "\\|", "|"), "|") {
				if !inAnyGroup(real[m[1]], sub) {
					t.Errorf("%s names `quilzo %s %s`, and %s has no %s", where, m[1], sub, m[1], sub)
				}
			}
		}
	}
	if seen < 50 {
		t.Fatalf("found %d commands named in the documentation; the scan is wrong", seen)
	}
}

// Every `quilzo help TOPIC` the program sends somebody to has lines about
// the topic. `quilzo newsletter status` said "(quilzo help mail)", and
// there was no mail command: the help printed all of itself, and nothing in
// it said where a mail server is given.
func TestEveryHelpTheProgramPointsAtSaysSomething(t *testing.T) {
	topic := regexp.MustCompile(`quilzo help ([a-z][a-z0-9-]*)`)
	seen := 0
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
					seen++
					for _, m := range topic.FindAllStringSubmatch(lit.Value, -1) {
						if helpFor(m[1], nil) == "" {
							t.Errorf("%s sends somebody to `quilzo help %s`, which has nothing about %s",
								strings.TrimPrefix(filepath.ToSlash(path), "../../"), m[1], m[1])
						}
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if seen < 10000 {
		t.Fatalf("only %d strings read in the program; the scan is wrong", seen)
	}
	for _, p := range newsletterProblems(t.TempDir()) {
		if strings.HasPrefix(p, "No mail is set up") && (!strings.Contains(p, "quilzo mail set") || !strings.Contains(p, "Settings, Mail")) {
			t.Errorf("the newsletter's advice does not say where a mail server is given: %s", p)
		}
	}
}

// notCommands are "quilzo WORD" in the program's text that are not a
// command somebody is told to run, each with why.
var notCommands = map[string]bool{
	// The realm of the sandbox's proxy, which a program's HTTP client shows.
	"run": true,
	// A domain separator inside a hash, never shown to anybody.
	"handoff": true,
	// The comment at the top of the service worker the public site serves.
	"service": true,
	// What a letter is locked for and what this computer signs, in front of
	// the rest (internal/letterbox).
	"letter": true, "pc": true,
}

// helpText returns the usage string as the program prints it.
func helpText(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile(filepath.Join(".", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	// The raw literal, read from the source rather than by capturing stdout:
	// the point is to check the text somebody edits.
	const open = "const usageText = `"
	i := strings.Index(string(src), open)
	if i < 0 {
		t.Fatal("usageText is no longer a raw string literal")
	}
	rest := string(src)[i+len(open):]
	end := strings.Index(rest, "`")
	if end < 0 {
		t.Fatal("the usage literal is not closed")
	}
	// With the lines each module wrote in its own file, which are printed
	// with these (fullHelp) and are what somebody edits for that module.
	return rest[:end] + moduleHelp()
}

// helpClaims reads what the help says each command can do.
//
// A line looks like
//
//	quilzo timestamp stamp | list | export   RFC 3161 proof of when you published
//
// and the alternatives before the description are the subcommands it claims.
//
// # Why this is not a split on "|"
//
// The help uses a pipe for two different things:
//
//	quilzo siem ocsf|cef|jsonl --envelope F    three subcommands
//	quilzo section move PAGE N up|down         one subcommand, two argument values
//
// What separates them is position, not spacing. A spaced pipe separates whole
// alternatives; an unspaced run of pipes is a set of values, and it names
// subcommands only when it sits in the first position — where a subcommand
// goes — rather than after one, where an argument goes.
//
// So: bracketed spans are dropped first, because a pipe inside them is always
// an argument ("--ref draft|live"). The rest splits on the spaced pipe, and
// each alternative is read from its first field only: a run of pipes there
// expands, a plain lowercase word is taken as-is, and anything else is the
// bare command with its arguments and is skipped.
//
// Being lenient in the wrong direction is what matters here. A parser that
// reads "down" as a subcommand reports a failure that is not there, and a test
// somebody has learned to ignore is worse than no test.
func helpClaims(t *testing.T) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	line := regexp.MustCompile(`(?m)^\s+quilzo (\S+)([^\n]*)$`)
	bracketed := regexp.MustCompile(`\[[^\]]*\]`)
	description := regexp.MustCompile(`\s{2,}`)
	word := regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	for _, m := range line.FindAllStringSubmatch(helpText(t), -1) {
		cmd, rest := m[1], m[2]
		if i := description.FindStringIndex(rest); i != nil {
			rest = rest[:i[0]]
		}
		rest = bracketed.ReplaceAllString(rest, " ")

		subs := out[cmd]
		for _, alt := range strings.Split(rest, " | ") {
			fields := strings.Fields(alt)
			if len(fields) == 0 {
				continue
			}
			for _, w := range strings.Split(fields[0], "|") {
				if word.MatchString(w) {
					subs = append(subs, w)
				}
			}
		}
		out[cmd] = subs
	}
	return out
}

// realSubcommands reads each command's own switch.
//
// main.go maps a command name to the function that runs it; that function
// switches on args[0]. Read from the syntax tree rather than by grepping for
// `case`, because every command file is full of other switches.
func realSubcommands(t *testing.T) map[string][][]string {
	t.Helper()
	pkg := parsedSources(t)
	handler := commandHandlers(t, pkg)
	out := map[string][][]string{}
	for cmd, fn := range handler {
		for _, f := range pkg {
			decl := findFunc(f, fn)
			if decl == nil {
				continue
			}
			out[cmd] = append(out[cmd], casesOnArgs(decl)...)
		}
	}
	return out
}

// parsedSources is every file of the program, without its tests, parsed.
func parsedSources(t *testing.T) map[string]*ast.File {
	t.Helper()
	fset := token.NewFileSet()
	pkg := map[string]*ast.File{}
	files, err := filepath.Glob(filepath.Join(".", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		parsed, perr := parser.ParseFile(fset, f, nil, 0)
		if perr != nil {
			t.Fatal(perr)
		}
		pkg[f] = parsed
	}
	return pkg
}

// commandHandlers maps each dispatched command to the function that runs it.
func commandHandlers(t *testing.T, pkg map[string]*ast.File) map[string]string {
	t.Helper()
	main := pkg[filepath.Join(".", "main.go")]
	if main == nil {
		t.Fatal("main.go did not parse")
	}
	out := map[string]string{}
	ast.Inspect(main, func(n ast.Node) bool {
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
			fn := calledFunc(cl.Body)
			if fn == "" {
				continue
			}
			for _, expr := range cl.List {
				lit, ok := expr.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				out[strings.Trim(lit.Value, `"`)] = fn
			}
		}
		return true
	})
	// A module's command runs the function it registered, and its
	// subcommands are read from that function's switch as any command's.
	for _, m := range cliModules {
		out[m.command] = funcName(m.run)
	}
	return out
}

// calledFunc returns the name of the first cmdX function a case body calls.
func calledFunc(body []ast.Stmt) string {
	var name string
	for _, stmt := range body {
		ast.Inspect(stmt, func(n ast.Node) bool {
			if name != "" {
				return false
			}
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			id, ok := call.Fun.(*ast.Ident)
			if !ok || !strings.HasPrefix(id.Name, "cmd") {
				return true
			}
			name = id.Name
			return false
		})
	}
	return name
}

func findFunc(f *ast.File, name string) *ast.FuncDecl {
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.Name == name &&
			fn.Recv == nil {
			return fn
		}
	}
	return nil
}

// casesOnArgs collects the cases of a switch over args[0], one entry per case
// clause so that `case "remove", "rm":` stays a single thing with two names.
func casesOnArgs(fn *ast.FuncDecl) [][]string {
	var out [][]string
	ast.Inspect(fn, func(n ast.Node) bool {
		sw, ok := n.(*ast.SwitchStmt)
		if !ok {
			return true
		}
		if !switchesOnArgsZero(sw.Tag) {
			return true
		}
		for _, stmt := range sw.Body.List {
			cl, ok := stmt.(*ast.CaseClause)
			if !ok {
				continue
			}
			var group []string
			for _, expr := range cl.List {
				if lit, ok := expr.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					group = append(group, strings.Trim(lit.Value, `"`))
				}
			}
			if len(group) > 0 {
				out = append(out, group)
			}
		}
		return true
	})
	return out
}

// switchesOnArgsZero reports whether a switch tag is args[0] or sub, the two
// shapes the command files use.
func switchesOnArgsZero(tag ast.Expr) bool {
	switch e := tag.(type) {
	case *ast.IndexExpr:
		id, ok := e.X.(*ast.Ident)
		if !ok || id.Name != "args" {
			return false
		}
		lit, ok := e.Index.(*ast.BasicLit)
		return ok && lit.Value == "0"
	case *ast.Ident:
		return e.Name == "sub"
	}
	return false
}

// `menu remove` is described as it is typed, and the word it needs is one
// `menu list` shows.
//
// The help said `menu add NAME | remove NAME`, and `menu remove` takes the
// entry as well, NAME ITEM-ID. The only place an entry's id was shown was
// `menu list --json`, so somebody following the help was refused, and then
// had to ask for JSON to find the word the refusal asked for.
func TestMenuRemoveIsDescribedAsItIsTyped(t *testing.T) {
	root := filepath.Join(t.TempDir(), "st")
	if _, e, code := cliRun(t, root, "", "init"); code != 0 {
		t.Fatalf("init: %s", e)
	}
	addPage(t, root, "", "index", "v1")
	for _, label := range []string{"Home", "Shop"} {
		if _, e, code := cliRun(t, root, "", "menu", "add", "main", "--label", label, "--target", "index"); code != 0 {
			t.Fatalf("menu add %s: %s", label, firstLines(e, 2))
		}
	}

	_, e, _ := cliRun(t, root, "", "menu", "remove")
	takes := regexp.MustCompile(`(?m)quilzo menu remove ((?:[A-Z][A-Z-]*(?: |$))+)`).FindStringSubmatch(e)
	if takes == nil {
		t.Fatalf("`quilzo menu remove` did not say what it takes: %s", firstLines(e, 2))
	}
	said := regexp.MustCompile(`(?m)\| remove ((?:[A-Z][A-Z-]*(?: |$))+)`).FindStringSubmatch(helpFor("menu", nil))
	if said == nil || strings.TrimSpace(said[1]) != strings.TrimSpace(takes[1]) {
		t.Errorf("the help's `menu remove` is not what the command takes, %q:\n%s",
			strings.TrimSpace(takes[1]), helpFor("menu", nil))
	}

	o, _, _ := cliRun(t, root, "", "--json", "menu", "list")
	var set struct {
		Menus []struct{ Items []struct{ ID, Label string } }
	}
	if err := json.Unmarshal([]byte(o), &set); err != nil || len(set.Menus) != 1 || len(set.Menus[0].Items) != 2 {
		t.Fatalf("menu list --json: %v %s", err, firstLines(o, 6))
	}
	text, _, _ := cliRun(t, root, "", "menu", "list")
	for _, it := range set.Menus[0].Items {
		if !regexp.MustCompile(`(?m)\b` + regexp.QuoteMeta(it.ID) + `\b.*\b` + it.Label + `\b`).MatchString(text) {
			t.Errorf("`quilzo menu list` does not show %s's id, %s:\n%s", it.Label, it.ID, text)
		}
	}
	if _, e, code := cliRun(t, root, "", "menu", "remove", "main", set.Menus[0].Items[0].ID); code != 0 {
		t.Errorf("`quilzo menu remove main %s` exited %d: %s", set.Menus[0].Items[0].ID, code, firstLines(e, 2))
	}
}

// Each command in the help is under a heading that describes it.
//
// "sharing a screen" was the heading of the calls, and when they left
// Quilzo what came after them stayed under it: the connected
// apps, the shield and the checks of the binary's own flaws, none of which
// has anything to do with a screen. `annotate follow`, which draws on a
// shared screen, did not say so, so it read as unrelated as the rest.
func TestTheHelpsHeadingsDescribeWhatIsUnderThem(t *testing.T) {
	sections := map[string][]string{}
	heading := ""
	for _, l := range strings.Split(fullHelp(), "\n") {
		switch {
		case l != "" && l[0] != ' ':
			heading = l
		case strings.HasPrefix(l, "  quilzo "):
			sections[heading] = append(sections[heading], l)
		}
	}
	if len(sections["sharing a screen"]) == 0 {
		t.Fatal("the help has no section headed \"sharing a screen\"; the scan is wrong")
	}
	for _, l := range sections["sharing a screen"] {
		if !strings.Contains(l, "shared screen") {
			t.Errorf("under \"sharing a screen\", and nothing of a shared screen:\n%s", l)
		}
	}
	shield := "the shield (Quilzo defends itself)"
	for cmd, under := range map[string]string{
		"webhook": "agents and integrations", "apps": "connected apps", "shield": shield, "self": shield,
	} {
		seen := false
		for h, lines := range sections {
			for _, l := range lines {
				if strings.HasPrefix(l, "  quilzo "+cmd+" ") {
					seen = true
					if h != under {
						t.Errorf("`quilzo %s` is under %q, not %q:\n%s", cmd, h, under, l)
					}
				}
			}
		}
		if !seen {
			t.Errorf("the help has no `quilzo %s` line", cmd)
		}
	}
}

// subsPage finds a command's own page of subcommands, and subsWord the word
// each of its lines begins with. subsLine finds a usage written out whole.
var (
	subsPage = regexp.MustCompile("(?s)usage: quilzo ([a-z-]+) <?[a-z]+>?[^\n`]*\n(.*?)`")
	subsWord = regexp.MustCompile(`(?m)^  ([a-z][a-z-]*)`)
	subsLine = regexp.MustCompile("(?m)(?:^\\s+|usage: ?)quilzo ([a-z-]+) ([a-z][a-z-]*)")
)

// A command's own help names no subcommand the command does not have.
//
// The checks above go from the code to the help. Nothing went the other way:
// bringing agents in from other platforms was taken out, and `quilzo agent`
// went on offering import, export and formats, each of which printed the
// same page again. A page of words is held to its own file, where its switch
// is; a usage written out whole, to the command line as a whole.
func TestACommandsHelpNamesNoSubcommandThatIsGone(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	src := map[string]string{}
	var all strings.Builder
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src[f] = string(b)
		all.Write(b)
	}
	words, lines := 0, 0
	for f, s := range src {
		for _, m := range subsPage.FindAllStringSubmatch(s, -1) {
			for _, w := range subsWord.FindAllStringSubmatch(m[2], -1) {
				words++
				if !strings.Contains(s, `"`+w[1]+`"`) {
					t.Errorf("%s: `quilzo %s` offers %q and never reads that word", f, m[1], w[1])
				}
			}
		}
		if f == "main.go" || f == "commandhelp.go" {
			continue
		}
		for _, m := range subsLine.FindAllStringSubmatch(s, -1) {
			lines++
			if !strings.Contains(all.String(), `"`+m[2]+`"`) {
				t.Errorf("%s offers `quilzo %s %s`, and nothing reads that word", f, m[1], m[2])
			}
		}
	}
	if words < 20 || lines < 200 {
		t.Errorf("read %d words and %d lines of help; a pattern no longer finds them", words, lines)
	}
}
