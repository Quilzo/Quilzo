// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package site

import (
	"slices"
	"strings"
	"testing"
)

func scriptPage(decl map[string]any) map[string]any {
	return map[string]any{"title": "A script", ScriptField: decl}
}

// A declaration is read with its defaults, and each thing wrong with one
// is refused with what is wrong.
func TestAScriptSaysWhatItIsAndWhereItRuns(t *testing.T) {
	sc, err := ScriptOf(scriptPage(map[string]any{"purpose": "works out repayments", "code": "1"}))
	if err != nil {
		t.Fatal(err)
	}
	if sc.Runs != Boxed || sc.Consent != Necessary {
		t.Errorf("defaults: runs %q, consent %q", sc.Runs, sc.Consent)
	}
	for _, c := range []struct {
		decl map[string]any
		want string
	}{
		{map[string]any{"code": "1"}, "purpose"},
		{map[string]any{"purpose": "p", "code": " "}, "has code"},
		{map[string]any{"purpose": "p", "code": "1", "colour": "red"}, "colour"},
		{map[string]any{"purpose": "p", "code": strings.Repeat("x", MaxScript+1)}, "at most"},
		{map[string]any{"purpose": "p", "code": "a='</SCRIPT>'"}, "may not contain"},
		{map[string]any{"purpose": "p", "code": "a='<!--'"}, "may not contain"},
		{map[string]any{"purpose": "p", "code": "a='\x00'"}, "NUL"},
		{map[string]any{"purpose": "p", "code": "a='</script>'", "from": "https://cdn.example/a.js"}, "loads it (loads)"},
		{map[string]any{"purpose": "p", "code": "1", "from": "http://cdn.example/a.js"}, "https address"},
		{map[string]any{"purpose": "p", "from": "https://cdn.example/a.js"}, "until its copy is fetched"},
		{map[string]any{"purpose": "p", "code": "1", "from": "https://u@cdn.example/a.js"}, "https address"},
		{map[string]any{"purpose": "p", "code": "1", "from": "https://cdn.example/a.js#x"}, "https address"},
		{map[string]any{"purpose": "p", "code": "1", "loads": []any{"https://tags.example/gtm.js"}}, "https://HOST"},
		{map[string]any{"purpose": "p", "code": "1", "loads": []any{"https://a.example 'unsafe-inline'"}}, "https://HOST"},
		{map[string]any{"purpose": "p", "code": "1", "style": "p{}</style>"}, "</style"},
		{map[string]any{"purpose": "p", "code": "1", "on": []any{"*"}}, "component section"},
		{map[string]any{"purpose": "p", "code": "1", "runs": "page"}, "names the pages"},
		{map[string]any{"purpose": "p", "code": "1", "runs": "page", "on": []any{"/about"}}, "not a page"},
		{map[string]any{"purpose": "p", "code": "1", "runs": "page", "on": []any{"a*b"}}, "not a page"},
		{map[string]any{"purpose": "p", "code": "1", "runs": "page", "on": []any{"../x"}}, "not a page"},
		{map[string]any{"purpose": "p", "code": "1", "runs": "page", "on": []any{"*"}, "style": "p{}"}, "boxed script's"},
		{map[string]any{"purpose": "p", "code": "1", "runs": "everywhere"}, "not \"everywhere\""},
		{map[string]any{"purpose": "p", "code": "1", "consent": "always"}, "consent"},
		{map[string]any{"purpose": "p", "code": "1", "connects": []any{"http://api.example"}}, "https://HOST"},
		{map[string]any{"purpose": "p", "code": "1", "connects": []any{"https://api.example/v1"}}, "https://HOST"},
		{map[string]any{"purpose": "p", "code": "1", "connects": []any{"https://*.example"}}, "https://HOST"},
		{map[string]any{"purpose": "p", "code": "1", "connects": []any{"https://a.example; script-src *"}}, "https://HOST"},
		{map[string]any{"purpose": "p", "code": "1", "inputs": []any{"a b"}}, "name of an input"},
	} {
		if _, err := ScriptOf(scriptPage(c.decl)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v, want it refused for %q", c.decl, err, c.want)
		}
	}
	if _, err := ScriptOf(map[string]any{"title": "a page"}); err == nil {
		t.Error("a page with no script read as one")
	}
	// An opening tag is only read as one after a comment opener, which is
	// refused; libraries that look for one in a string are served as they are.
	if _, err := ScriptOf(scriptPage(map[string]any{"purpose": "p", "code": "var r=/<script|<style/i"})); err != nil {
		t.Errorf("code naming <script refused: %v", err)
	}
}

// The code is the text a browser hashes: its parser makes every CR LF and
// CR a LF before the content policy compares the hash.
func TestAScriptsCodeIsWhatTheBrowserHashes(t *testing.T) {
	sc, err := ScriptOf(scriptPage(map[string]any{"purpose": "p", "code": "a=1;\r\nb=2;\rc=`x\r\ny`", "style": "p{}\r\n"}))
	if err != nil {
		t.Fatal(err)
	}
	if sc.Code != "a=1;\nb=2;\nc=`x\ny`" || sc.Style != "p{}\n" {
		t.Errorf("code %q, style %q", sc.Code, sc.Style)
	}
	if sc.CodeHash() != HashSource("a=1;\nb=2;\nc=`x\ny`") {
		t.Error("the hash is not of the text the browser has")
	}
	if BrowserText("a\nb") != "a\nb" {
		t.Error("text with no CR changed")
	}
}

// A loader is approved by two, and its origins are what script-src adds.
func TestAScriptThatLoadsCodeSaysWhereFrom(t *testing.T) {
	sc, err := ScriptOf(scriptPage(map[string]any{"purpose": "tags", "code": "1",
		"loads": []any{"https://Tags.Example", "https://cdn.example/"}}))
	if err != nil {
		t.Fatal(err)
	}
	if !sc.NeedsTwo() || !slices.Equal(sc.LoadOrigins(), []string{"https://tags.example", "https://cdn.example"}) {
		t.Errorf("two: %v, origins %v", sc.NeedsTwo(), sc.LoadOrigins())
	}
	boxed, _ := ScriptOf(scriptPage(map[string]any{"purpose": "p", "code": "1"}))
	page, _ := ScriptOf(scriptPage(map[string]any{"purpose": "p", "code": "1", "runs": "page", "on": []any{"*"}}))
	if boxed.NeedsTwo() || !page.NeedsTwo() {
		t.Errorf("boxed takes two: %v; on the page: %v", boxed.NeedsTwo(), page.NeedsTwo())
	}
}

// The origin a policy is given is the origin, written one way.
func TestAConnectOriginIsAnOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"https://API.example.com":       "https://api.example.com",
		"https://api.example.com/":      "https://api.example.com",
		" https://api.example.com:8443": "https://api.example.com:8443",
	} {
		if got, err := ConnectOrigin(in); err != nil || got != want {
			t.Errorf("%q: %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "api.example.com", "https://u@api.example.com", "https://api.example.com/?a", "https://api.example.com/#x", "wss://api.example.com"} {
		if _, err := ConnectOrigin(in); err == nil {
			t.Errorf("%q taken as an origin", in)
		}
	}
}

// A script on the page runs where it says: one page, the pages under one,
// or all; and a boxed one runs on no page by itself.
func TestAScriptRunsOnThePagesItNames(t *testing.T) {
	sc := Script{Runs: OnPage, On: []string{"pricing", "docs/*"}}
	for page, want := range map[string]bool{"pricing": true, "docs/start": true, "docs": false,
		"pricing/old": false, "index": false, "documents": false} {
		if sc.RunsOn(page) != want {
			t.Errorf("%s: runs %v", page, !want)
		}
	}
	if !(Script{Runs: OnPage, On: []string{"*"}}).RunsOn("anything") {
		t.Error("* did not run everywhere")
	}
	if (Script{Runs: Boxed, On: []string{"*"}}).RunsOn("index") {
		t.Error("a boxed script ran on a page by itself")
	}
}

// What is approved is the whole declaration: any change is another digest,
// and the order lists were written in is not a change.
func TestAScriptsDigestIsTheWholeDeclaration(t *testing.T) {
	base := Script{Purpose: "p", Runs: OnPage, On: []string{"a", "b"}, Connects: []string{"https://x.example"},
		Consent: Necessary, Code: "1", Inputs: nil}
	d := base.Digest()
	if !strings.HasPrefix(d, "sha256-") {
		t.Fatalf("digest %q", d)
	}
	same := base
	same.On = []string{"b", "a"}
	if same.Digest() != d {
		t.Error("the order of the pages changed the digest")
	}
	loads := base
	loads.Loads = []string{"https://a.example", "https://b.example"}
	other := loads
	other.Loads = []string{"https://b.example", "https://a.example"}
	if loads.Digest() != other.Digest() {
		t.Error("the order of the origins a script loads from changed the digest")
	}
	for name, change := range map[string]func(*Script){
		"code":     func(s *Script) { s.Code = "2" },
		"purpose":  func(s *Script) { s.Purpose = "q" },
		"on":       func(s *Script) { s.On = []string{"a", "b", "c"} },
		"connects": func(s *Script) { s.Connects = []string{"https://y.example"} },
		"consent":  func(s *Script) { s.Consent = "marketing" },
		"module":   func(s *Script) { s.Module = true },
		"style":    func(s *Script) { s.Style = "p{}" },
		"inputs":   func(s *Script) { s.Inputs = []string{"rate"} },
		"runs":     func(s *Script) { s.Runs = Boxed },
		"from":     func(s *Script) { s.From = "https://cdn.example/a.js" },
		"loads":    func(s *Script) { s.Loads = []string{"https://tags.example"} },
	} {
		c := base
		c.On = append([]string(nil), base.On...)
		change(&c)
		if c.Digest() == d {
			t.Errorf("a change to %s kept the digest", name)
		}
	}
	if base.CodeHash() != HashSource("1") || !strings.HasPrefix(HashSource("1"), "'sha256-") {
		t.Errorf("code hash %s", base.CodeHash())
	}
}

// A component section is found where it is, and a script is given only
// the inputs it declares.
func TestAComponentIsGivenOnlyWhatItDeclares(t *testing.T) {
	page := map[string]any{"sections": []any{
		map[string]any{"text": map[string]any{"title": "x"}},
		map[string]any{"component": map[string]any{"script": "calc", "title": "Work it out",
			"inputs": map[string]any{"rate": "4.5", "secret": "no"}}},
		"not a section",
		map[string]any{"component": map[string]any{"script": "map"}},
	}}
	cs := ComponentsOn(page)
	if len(cs) != 2 || cs[0].Index != 1 || cs[0].Script != "calc" || cs[0].Title != "Work it out" || cs[1].Index != 3 {
		t.Fatalf("components %+v", cs)
	}
	in := Script{Inputs: []string{"rate", "term"}}.InputsFor(cs[0])
	if len(in) != 1 || in["rate"] != "4.5" {
		t.Errorf("inputs %v", in)
	}
	if got := (Script{}).InputsFor(cs[1]); len(got) != 0 {
		t.Errorf("inputs %v from a section with none", got)
	}
	if ComponentsOn("x") != nil || ComponentsOn(map[string]any{}) != nil {
		t.Error("components found in no page")
	}
}

// A script is never a page of its own, and neither is a block.
func TestAScriptIsNotListed(t *testing.T) {
	if !Unlisted(scriptPage(map[string]any{})) || !Unlisted(map[string]any{"block": true}) || Unlisted(map[string]any{"title": "x"}) {
		t.Error("Unlisted is wrong")
	}
	if IsScript(map[string]any{ScriptField: "text"}) {
		t.Error("a field holding text read as a script")
	}
}
