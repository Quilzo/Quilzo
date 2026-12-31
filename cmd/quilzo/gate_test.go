// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// This project has three times shipped a rule that one interface enforced and
// another did not: the accessibility gate lived in the CLI while the web UI
// published around it, the provenance mark did the same, and a read-only token
// was checked when it was issued and never when it was used. Each time the
// finding was the same sentence — a control present in one interface and absent
// from another is a control with a hole in whichever one people actually use.
//
// So this is not a test of behaviour. It is a test of the source: every place
// that writes content must sit in a function that also consults the type gate.
// A fourth write surface added later fails here rather than in production.
func TestEveryWriteSurfaceConsultsTheTypeGate(t *testing.T) {
	// The known gate calls. The CLI and the MCP server call gateWrite directly;
	// the admin server is a separate package and reaches the same schema.Store
	// through the CheckTypes function field, wired in serve.go.
	// gateWrite and CheckTypes are wrappers; Gate is the underlying call on
	// schema.Store. Recognising the underlying one as well makes this stronger
	// rather than weaker — a surface that calls it directly is gated, and a
	// surface that calls neither is not.
	//
	// The API was the fifth write surface this test found, which is what it is
	// for.
	//
	// newFault is CheckTypes asked twice, before and after: what the editor of a
	// page puts right or wrong, without what was wrong already.
	gates := []string{"gateWrite", "CheckTypes", "Gate", "newFault"}

	roots := []string{"..", filepath.Join("..", "..", "internal")}
	found := 0

	for _, root := range roots {
		err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") ||
				strings.HasSuffix(path, "_test.go") {
				return err
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}

			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				if !saves(fn) {
					continue
				}
				found++
				gated := false
				for _, g := range gates {
					if mentions(fn, g) {
						gated = true
						break
					}
				}
				if !gated {
					t.Errorf("%s:%s writes content but never consults the type "+
						"gate.\n  Every write surface must call one of %v before "+
						"site.SaveDraft, or type validation is a rule about "+
						"whichever interface you happened to read.",
						path, fn.Name.Name, gates)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	// If the walk finds nothing, the test passes vacuously and would keep
	// passing after someone renamed SaveDraft. Four is the count today: the CLI
	// add command, the assist command, the MCP write operation and the admin
	// save handler. The assist path is the one this test found on its first
	// run, which is the argument for having written it.
	if found < 5 {
		t.Fatalf("expected at least 5 write surfaces, found %d — this test has "+
			"stopped looking at anything", found)
	}
}

// saves is whether a function writes a draft, by every name there is for that.
//
// The test found only one surface when SaveDraft was renamed to SaveDraftFrom
// at the call sites, which is the vacuity guard doing its job: a test that walks
// the source and silently stops matching passes for ever. SaveDraftOver is for
// a writer that read the draft itself, SaveDraftOnce for a press that may arrive
// twice, SaveDraftLocked for one that holds the lock already, and MergeDraftFrom
// for one that joins what somebody else wrote.
//
// saveBeside is the admin's own step between its forms and those. It is handed
// pages that are ready to be written, so it is its callers that are looked at.
func saves(fn *ast.FuncDecl) bool {
	if fn.Name.Name == "saveBeside" {
		return false
	}
	for _, name := range []string{"SaveDraft", "SaveDraftFrom", "SaveDraftOver", "SaveDraftOnce", "SaveDraftLocked", "MergeDraftFrom", "saveBeside"} {
		if calls(fn, name) {
			return true
		}
	}
	return false
}

func calls(fn *ast.FuncDecl, name string) bool {
	seen := false
	ast.Inspect(fn, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == name {
			seen = true
		}
		return true
	})
	return seen
}

func mentions(fn *ast.FuncDecl, name string) bool {
	seen := false
	ast.Inspect(fn, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.Ident:
			if v.Name == name {
				seen = true
			}
		case *ast.SelectorExpr:
			if v.Sel.Name == name {
				seen = true
			}
		}
		return true
	})
	return seen
}

// Every write surface must go through compare-and-swap.
//
// SaveDraft takes whatever the draft is now as its parent, which is correct for
// a single writer and silently loses the earlier write when there are two. The
// package exists to make that impossible, and it only does if the callers use
// it — this project has shipped a library nobody called before.
//
// An empty base is allowed, and the point is that the call site had to decide.
// It is not a way to say "I read the draft myself": `quilzo add` without
// --based-on passed one for that, and ten adds run at once lost eight pages.
// A writer that read the draft writes through SaveDraftOver with the commit it
// read, and is counted here as a write surface like the rest.
func TestEveryWriteSurfaceUsesCompareAndSwap(t *testing.T) {
	roots := []string{"..", filepath.Join("..", "..", "internal")}
	found := 0

	for _, root := range roots {
		err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") ||
				strings.HasSuffix(path, "_test.go") {
				return err
			}
			// The site package defines both; it is not a caller.
			if strings.Contains(path, filepath.Join("internal", "site")) {
				return nil
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				if !saves(fn) {
					continue
				}
				found++
				if calls(fn, "SaveDraft") && !calls(fn, "SaveDraftFrom") {
					t.Errorf("%s:%s writes through SaveDraft, which takes "+
						"whatever the draft is now as its parent. Two writers "+
						"from the same base lose one edit silently. Use "+
						"SaveDraftFrom and pass the commit that was read — an "+
						"empty base is allowed, but the call site has to decide.",
						path, fn.Name.Name)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if found < 5 {
		t.Fatalf("only %d write surfaces found; this test has stopped looking",
			found)
	}
}

// A token's own limits have to be checked wherever the token is used.
//
// `--read-only` was enforced in internal/api and nowhere else, because that is
// the one surface holding the token object directly. Both the command line and
// the admin resolved a token into a name and a role and threw the rest away, so
// a read-only token could save a page and publish it from either — which is
// every interface a person actually uses.
//
// This is the same failure this file already guards against for the type gate:
// a control present in one interface and absent from another. So it is checked
// the same way, on the source, because the next surface somebody adds will
// resolve a token too.
//
// It now asserts the shared call rather than one dimension of it, and the
// reason is that the earlier version passed while the hole was open. A token
// carries three limits — a role cap, a subtree, and a scope of actions, types
// and locales — and this test only ever looked for Scope.AllowsAction. The
// admin called exactly that one and nothing else, so it was green while a
// credential issued `--role reader` could POST /people/grant and make somebody
// an administrator. A test that checks one of three and reports on all three
// is worse than no test, because it is believed.
//
// auth.CheckCredential is the whole check. Requiring the call is what makes
// "the next surface somebody adds" get all of it rather than the part they
// remembered.
func TestEverySurfaceChecksTheTokensOwnLimits(t *testing.T) {
	// Each surface, and the file that turns a token into a decision.
	surfaces := []struct{ what, file string }{
		{"the command line", "caller.go"},
		{"the admin interface", "../../internal/admin/server.go"},
		{"the content API", "../../internal/api/server.go"},
	}
	for _, s := range surfaces {
		body := readFile(t, s.file)
		// auth.CheckGranted is CheckCredential for a decision already made,
		// and ends in it on every path that does not refuse: the admin asks
		// it of every place, so that a permission granted on its own is
		// capped by the credential's path and limits rather than its role.
		// Asking for CheckCredential alone failed the admin once its last
		// direct call became that one.
		if !strings.Contains(body, "auth.CheckCredential") &&
			!strings.Contains(body, "CheckCredential(") && !strings.Contains(body, "auth.CheckGranted(") {
			t.Errorf("%s (%s) resolves a token and never calls "+
				"auth.CheckCredential.\n  A token may carry less authority "+
				"than the principal holding it: a narrower role, a subtree, "+
				"read-only, or a set of types and locales. Checking a subset "+
				"is how the browser interface came to accept a reader token "+
				"for an admin action — enforce all of it through the one "+
				"function, or the next gap is the one you did not think of.",
				s.what, s.file)
		}
	}

	// And the limits must survive being carried: a surface that checks a zero
	// Scope is a surface that always allows.
	for _, pair := range []struct{ file, field string }{
		{"caller.go", "Limits"},
		{"../../internal/admin/server.go", "Limits"},
	} {
		body := readFile(t, pair.file)
		if !strings.Contains(body, pair.field+": tok.Scope") &&
			!strings.Contains(body, pair.field+" auth.Scope") {
			t.Errorf("%s never copies the token's Scope onto the identity it "+
				"builds, so whatever it checks is a zero value", pair.file)
		}
	}

	// The same for the subtree. This is the one the admin never carried at
	// all: `token issue --on /blog` was stored, shown in the token list, and
	// then dropped on the floor by the interface, so the flag described a
	// restriction that existed only on the command line.
	for _, pair := range []struct{ file, field string }{
		{"caller.go", "Scope"},
		{"../../internal/admin/server.go", "Scope"},
	} {
		body := readFile(t, pair.file)
		if !strings.Contains(body, pair.field+": tok.Resource") {
			t.Errorf("%s never copies the token's Resource onto the identity "+
				"it builds, so a token scoped to a subtree reaches the whole "+
				"store here", pair.file)
		}
	}
}

// Every record write consults the type gate.
//
// The mirror of TestEveryWriteSurfaceConsultsTheTypeGate, and it exists because
// records had no gate at all. Types bound to pages only, so `records add`
// stored a product with no price while the equivalent page write was refused —
// and that stopped being academic when /catalogue.json began publishing records
// to shopping agents.
//
// collection.Put now takes the check, so a surface cannot forget it silently:
// the compiler asks. What the compiler cannot ask is whether the answer was
// real, and nil type-checks. So this reads the source and refuses a call that
// passes nothing.
func TestEveryRecordWriteConsultsTheTypeGate(t *testing.T) {
	// Every file in the repository that writes a record, and there are four
	// surfaces: the command line, the agent interface, the browser and the
	// content API.
	files := []string{
		"records.go",
		"mcpops.go",
		"../../internal/admin/records.go",
		"../../internal/api/records.go",
	}

	found := 0
	for _, f := range files {
		body := readFile(t, f)
		idx := strings.Index(body, "collection.Put(")
		if idx < 0 {
			t.Errorf("%s no longer writes records; if a surface moved, this "+
				"list has to move with it or the gate stops being checked "+
				"where the writing actually happens", f)
			continue
		}
		found++
		// The call, up to its closing line. Crude on purpose: a parser here
		// would be a second thing to get wrong, and the shape being looked for
		// is one argument on one call.
		call := body[idx:]
		if end := strings.Index(call, "\n\t\tif err"); end > 0 && end < 400 {
			call = call[:end]
		} else if len(call) > 400 {
			call = call[:400]
		}
		if strings.Contains(call, ", nil)") || strings.Contains(call, "nil)\n") {
			t.Errorf("%s passes nil as the record type gate, so this surface "+
				"stores whatever it is given. nil compiles; that is the whole "+
				"reason this test reads the source rather than trusting the "+
				"signature.", f)
		}
		if !strings.Contains(call, "RecordGate") && !strings.Contains(call, "recordGate") {
			t.Errorf("%s writes a record without a gate built from the site's "+
				"content types:\n%s", f, call)
		}
	}
	if found < 4 {
		t.Fatalf("found %d record-writing surfaces; there are four, and a "+
			"parse that sees fewer passes by checking less than it claims",
			found)
	}
}
