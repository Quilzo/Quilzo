// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// teamsWords are what a team says of a page that is worked on and of one that
// is public. One person has the page they work on, Put it online, and what
// people see now: a second word for the same thing had them ask whether a page
// that was published was online.
var teamsWords = regexp.MustCompile(`(?i)\b(un)?(publish(es|ed|ing)?|drafts?)\b`)

// onePersonsScreens are those drawn for one person, each as it is for them.
func onePersonsScreens(t *testing.T, srv *Server) map[string]string {
	t.Helper()
	out := map[string]string{}
	stands := map[string]bool{}
	for team := range deskPages {
		stands[team] = true
	}
	files, err := fs.Glob(assets, "assets/*.html")
	if err != nil {
		t.Fatal(err)
	}
	open := []string{"pages.html", "media.html", "mediapick.html", "records.html", "assist.html", "talk.html", "talk_turns.html", "change.html",
		"message.html", "pagesonline.html", "confirmremove.html", "build.html", "pay.html", "visitors.html", "conflict.html"}
	for _, f := range files {
		name := filepath.Base(f)
		if stands[name] || !strings.HasPrefix(name, "desk") && !slices.Contains(open, name) {
			continue
		}
		text, ok := deskText(t, srv, name)
		if !ok {
			t.Errorf("there is no %s", name)
		}
		out[name] = text
	}
	if len(out) < len(open)+10 {
		t.Fatalf("only %d screens are read", len(out))
	}
	return out
}

func TestOnePersonHasOneWordForGoingOnline(t *testing.T) {
	srv, _ := atTheDesk(t)
	shown := regexp.MustCompile(`>[^<>]*<|\b(?:title|aria-label|placeholder|alt)="[^"]*"`)
	for name, text := range onePersonsScreens(t, srv) {
		text = regexp.MustCompile(`(?s)<!--.*?-->|<script.*?</script>`).ReplaceAllString(text, "")
		for _, said := range shown.FindAllString(text, -1) {
			if teamsWords.MatchString(said) {
				t.Errorf("%s says to one person: %s", name, strings.Join(strings.Fields(said), " "))
			}
		}
	}
	// And what the program says to them: the second of says, and every
	// sentence in the files that are theirs alone.
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	set := token.NewFileSet()
	checked := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		tree, err := parser.ParseFile(set, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		theirs := strings.HasPrefix(f, "desk") || slices.Contains([]string{"build.go", "pagesonline.go", "aswas.go"}, f)
		say := func(n ast.Node) {
			ast.Inspect(n, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.KeyValueExpr:
					// What somebody may type to find it, and why a team's
					// screen is not theirs.
					if k, ok := n.Key.(*ast.Ident); ok && slices.Contains([]string{"Words", "Verbs", "Not"}, k.Name) {
						return false
					}
				case *ast.BasicLit:
					words, err := strconv.Unquote(n.Value)
					if n.Kind != token.STRING || err != nil || !strings.Contains(words, " ") {
						return true
					}
					checked++
					if teamsWords.MatchString(words) {
						t.Errorf("%s says to one person: %s", set.Position(n.Pos()), words)
					}
				}
				return true
			})
		}
		ast.Inspect(tree, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if on, ok := call.Fun.(*ast.SelectorExpr); ok && on.Sel.Name == "says" && len(call.Args) == 2 {
					if theirs {
						return true
					}
					say(call.Args[1])
				}
			}
			return true
		})
		if theirs {
			say(tree)
		}
	}
	if checked < 300 {
		t.Errorf("only %d sentences are read", checked)
	}
}
