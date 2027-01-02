// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The manual used to be compiled in, and a test read it to prove that the Help
// link on every screen landed on a section that existed.
//
// It is published separately now, so that proof is no longer available at
// compile time. What is available is the contract: docSections names every
// anchor the site carries, and these tests hold both ends of it — no screen
// may point outside the list, and nothing may sit in the list that no screen
// and no reading path needs.
//
// The site checks the other half, that its own pages actually carry these
// anchors. Neither half proves the other. Each fails loudly on its own side,
// and the failure a reader suffers — Help landing on nothing — needs both to
// be wrong at once.

func TestEveryScreenPointsAtASectionTheManualCarries(t *testing.T) {
	if len(docSections) < 20 {
		t.Fatalf("docSections has %d entries; that is not a manual and a test "+
			"checking against an empty list passes by checking nothing",
			len(docSections))
	}
	for _, d := range destinations {
		if d.Doc == "" {
			t.Errorf("%q names no documentation section. Every screen has to "+
				"be explained somewhere, and the Help link in its footer is "+
				"where somebody looks.", d.Key)
			continue
		}
		if !docSections[d.Doc] {
			t.Errorf("%q sends Help to #%s, which is not a section the manual "+
				"publishes. Add it to the site and to docSections, or point "+
				"the screen at the section that replaced it.", d.Key, d.Doc)
		}
	}
}

// Nothing sits in the list unused.
//
// The other direction, and the one that rots quietly: a screen is renamed, its
// anchor stops being referenced, and the entry stays behind describing a
// section nobody arrives at. The standalone set is the exception, written out
// so that each unlinked section is a decision rather than a leftover.
func TestNoDeclaredSectionIsUnaccountedFor(t *testing.T) {
	linked := map[string]bool{}
	for _, d := range destinations {
		linked[d.Doc] = true
	}
	// Sections no screen owns, because they explain a concept or a surface
	// rather than a destination.
	standalone := map[string]bool{
		"install":        true,
		"concepts":       true,
		"agent-limits":   true,
		"agent-identity": true,
		"evals":          true,
		"programs":       true,
		"chatbot-safety": true,
		"a2a":            true,
		"ai-evidence":    true,
		"compliance":     true,
		"isolated":       true,
		"privacy":        true,
		"licence":        true,
	}
	var loose []string
	for id := range docSections {
		if !linked[id] && !standalone[id] {
			loose = append(loose, id)
		}
	}
	if len(loose) > 0 {
		sort.Strings(loose)
		t.Errorf("these sections are declared and nothing points at them:\n  %s\n"+
			"Either link a screen to it or list it as standalone.",
			strings.Join(loose, "\n  "))
	}
}

// The footer links have to be absolute, and to the published manual.
//
// A relative "/docs#..." survived a move once already: it kept rendering, kept
// looking like a link, and 404'd on every screen against an origin that had
// stopped serving documentation. An absolute URL fails visibly at the target
// instead of invisibly at the source.
func TestTheFooterLinksToThePublishedManual(t *testing.T) {
	srv, token := setup(t)
	w := get(t, srv, "/", token)
	body := w.Body.String()

	if !strings.Contains(body, DocsBase) {
		t.Fatalf("no screen links to the manual at %s", DocsBase)
	}
	if strings.Contains(body, `href="/docs`) {
		t.Error(`a footer still links to "/docs", which this server no longer ` +
			`serves`)
	}
	// Help lands on the section for the screen being looked at, not the top.
	want := DocURL("pages")
	if !strings.Contains(body, want) {
		t.Errorf("the pages screen does not send Help to %s, so Help means "+
			"\"help\" rather than \"help with this\"", want)
	}
	// Leaving this origin without handing the target a window handle.
	if !strings.Contains(body, `rel="noopener noreferrer"`) {
		t.Error("the outbound documentation links carry no rel=noopener")
	}
}

// The manual is gone from this binary, and stays gone.
//
// Asserted because a removed feature that leaves its route behind is worse
// than one that was never removed: /docs answering anything at all makes a
// stale in-app copy look current.
func TestTheInAppManualIsNotServed(t *testing.T) {
	srv, token := setup(t)
	for _, path := range []string{"/docs", "/docs/img/pages.png"} {
		if w := get(t, srv, path, token); w.Code != 404 {
			t.Errorf("GET %s gave %d, want 404 — the manual is published at %s "+
				"and this binary should not be answering for it",
				path, w.Code, DocsBase)
		}
	}
}

// Every navigation destination is served, and every screen is a destination.
//
// This lived in docs_test.go, which went when the manual did. It has nothing to
// do with documentation and is one of the load-bearing structural checks: the
// navigation is data, so the link test cannot see its hrefs, and without this
// a screen can be registered in the mux and reachable by nobody.
func TestEveryDestinationIsServedAndEveryScreenIsADestination(t *testing.T) {
	served := servedRoutes(t)
	for _, d := range destinations {
		if !resolves(served, d.Path) {
			t.Errorf("the navigation offers %q at %s and nothing serves it",
				d.Label, d.Path)
		}
	}

	// The other direction: a screen registered in the mux and absent from the
	// table is a screen nobody can navigate to. Sub-paths and write endpoints
	// are not destinations, so only top-level GET screens are required.
	inNav := map[string]bool{}
	for _, d := range destinations {
		inNav[d.Path] = true
	}
	for route := range served {
		if strings.Count(route, "/") != 1 || strings.HasSuffix(route, "/") {
			continue // a sub-path, or the root pattern
		}
		if _, excused := notADestination[route]; inNav[route] || excused {
			continue
		}
		t.Errorf("%s is served and is not in the navigation table, so nobody "+
			"can reach it by clicking. Add a row, or list it as not a "+
			"destination with a reason.", route)
	}
}

// notADestination is every top-level route that is not a place to navigate to.
var notADestination = map[string]string{
	"/build":                 "is in the menu one person has at their own computer (deskmenu.go), and answers 404 where many share a server",
	"/orders":                "is in the menu of one person who sells something (deskmenu.go), and answers 404 where many share a server",
	"/shares":                "the editor's form that makes and revokes a link to a draft; POST only",
	"/save":                  "a form target",
	"/publish":               "a form target",
	"/rollback":              "a form target",
	"/theme":                 "a preference toggle",
	"/sidebar":               "a preference toggle",
	"/signin":                "reached when not signed in",
	"/signout":               "a form target",
	"/tell":                  "the form that says who is told by mail; it is on Bookings, the inbox and Reviews",
	"/mcp":                   "the agent interface, posted to by programs; Connected apps says where it is",
	"/a2a":                   "where other agents hand tasks over A2A 1.0, posted to by programs; the agent card says where it is",
	"/style.css":             "a stylesheet",
	"/brand.css":             "the operator's accent colour, as a stylesheet",
	"/admin.js":              "the interface's script, fetched by every page's head",
	"/change.js":             "the script of Change a page, fetched by that screen",
	"/live":                  "the stream an open screen hears changes on, at the address its head carries",
	"/fonts/quilzo-ui.woff2": "the interface's typeface, fetched by the stylesheet",
	"/manifest.webmanifest": "the install manifest, linked from every page's " +
		"head and opened by the browser rather than by a person",
	"/icon.svg": "the mark, fetched as a favicon and as the installed " +
		"application's icon; an image, not a screen",
	"/preview.css": "the editing panel's stylesheet, fetched by a preview opened in a tab. A stylesheet is not a screen, and the policy on these responses is style-src 'self', so it cannot be inline",
	"/app.css":     "how an app's data is drawn on a page, fetched by the framed preview",
	"/art/":        "a picture that comes with the program, fetched by the framed preview of a page that shows one",
	"/site.css": "the site's own stylesheet, fetched by the framed preview " +
		"so it looks like the page; not the interface's own, which is " +
		"/style.css",
	"/preview":      "a subtree",
	"/media":        "in the table",
	"/languages":    "in the table",
	"/transfer":     "in the table",
	"/assist":       "in the table",
	"/types":        "in the table",
	"/publishing":   "in the table",
	"/integrations": "in the table",
	"/profile":      "in the table",
}

// The manual names the screens as the menu does, and leaves none out.
//
// "Open Fleet" is a sentence somebody follows until they cannot find Fleet,
// and a screen the manual never names is one they never open. So the table of
// the menu holds every screen in it, each in its own place, and every table
// that says which screen does something names one there is.
func TestTheManualNamesTheScreensThereAre(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("..", "..", "docs", "cms.md"))
	if err != nil {
		t.Fatal(err)
	}
	manual := string(body)
	section := func(heading string) string {
		_, after, ok := strings.Cut(manual, "\n"+heading+"\n")
		if !ok {
			t.Fatalf("docs/cms.md has no heading %q", heading)
		}
		level := heading[:strings.Index(heading, " ")]
		for n := 2; n <= len(level); n++ { // one # begins a comment in a command too
			if before, _, ok := strings.Cut(after, "\n"+level[:n]+" "); ok {
				after = before
			}
		}
		return after
	}
	rows := func(table string) [][]string {
		var out [][]string
		for _, l := range strings.Split(table, "\n") {
			if !strings.HasPrefix(l, "|") || strings.HasPrefix(l, "|--") {
				continue
			}
			cells := strings.Split(strings.Trim(l, "|"), "|")
			for i := range cells {
				cells[i] = strings.TrimSpace(strings.ReplaceAll(cells[i], "**", ""))
			}
			out = append(out, cells)
		}
		return out[min(1, len(out)):] // without the row that names the columns
	}

	place := map[string]string{} // a screen's label, and the place it is in
	for _, d := range destinations {
		place[d.Label] = d.Group
	}

	// The menu, both ways.
	said := map[string]bool{}
	for _, r := range rows(section("### Where everything is")) {
		for _, name := range strings.FieldsFunc(strings.ReplaceAll(r[1], " and Register", ", Register"),
			func(c rune) bool { return c == ',' || c == ';' }) {
			name = strings.TrimSpace(name)
			said[name] = true
			if place[name] == "" {
				t.Errorf("the manual's table of the menu has %q under %s, and the menu has no such screen", name, r[0])
			} else if place[name] != r[0] {
				t.Errorf("the manual's table of the menu has %q under %s, and the menu has it under %s", name, r[0], place[name])
			}
		}
	}
	for _, r := range rows(section("## The security programme")) {
		if len(r) == 3 && strings.Contains(r[2], "`quilzo ") {
			said[r[0]] = true
			if place[r[0]] == "" {
				t.Errorf("the manual's table of the security programme has %q, and the menu has no such screen", r[0])
			}
		}
	}
	for label, group := range place {
		if !said[label] {
			t.Errorf("the menu has %q under %s, and the manual's tables of the screens leave it out", label, group)
		}
	}

	// What does what: a screen of the menu, or one opened from another.
	heading := regexp.MustCompile(`<h1[^>]*>([^<{]+)</h1>`)
	screen := map[string]bool{"-": true}
	for label := range place {
		screen[label] = true
	}
	err = fs.WalkDir(os.DirFS("assets"), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(path, ".html") {
			return err
		}
		page, err := os.ReadFile(filepath.Join("assets", path))
		for _, m := range heading.FindAllStringSubmatch(string(page), -1) {
			screen[strings.TrimSpace(m[1])] = true
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, r := range rows(section("## Every feature, and where it is")) {
		if len(r) != 3 || r[1] == "Screen" {
			continue
		}
		for _, name := range strings.Split(r[1], ", ") {
			seen++
			if !screen[name] {
				t.Errorf("the manual says to %q on the screen %q, and there is none by that name", r[0], name)
			}
		}
	}
	if len(said) < 40 || seen < 60 {
		t.Fatalf("read %d screens of the menu and %d in the table of features; the scan is wrong", len(said), seen)
	}
}

// A document that sends somebody to the published manual names a page of it
// that every version carries.
func TestTheDocumentsLinkToPagesThePublishedManualHas(t *testing.T) {
	top := filepath.Join("..", "..")
	to := regexp.MustCompile(regexp.QuoteMeta(DocsBase) + `([a-z0-9-]+)`)
	docs, err := filepath.Glob(filepath.Join(top, "docs", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"README.md", "INSTALL", "CONTRIBUTING.md", "SECURITY.md", "GOVERNANCE.md", "deploy/README.md"} {
		docs = append(docs, filepath.Join(top, filepath.FromSlash(name)))
	}
	for _, name := range docs {
		body, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range to.FindAllStringSubmatch(string(body), -1) {
			if !docSections[m[1]] {
				t.Errorf("%s links to %s, which is not a section the published manual carries", name, m[0])
			}
		}
	}
}
