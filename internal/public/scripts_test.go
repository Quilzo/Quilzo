// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/letterbox/js"
)

// Each script this program puts on a page is named on it with what turned
// it on; data in a script element is not a script; and a script nothing
// here put there says so.
func TestThePageSaysWhichScriptsItCarries(t *testing.T) {
	page := `<html><head>` + offlineTag + `<script type="application/ld+json">{"@type":"Thing"}</script>` +
		`<script type="speculationrules">{}</script></head><body>` + liveScript() +
		`<script src="/account.js?v=2" nonce="n" defer></script><script SRC="/ask-live.js"></script>` +
		`<script>` + agentJS + `</script><script>` + askVoiceJS + `</script><script>` + askStaticJS + `</script>` +
		`<script>alert(1)</script><script type="module" src="/theirs.js"></script></body></html>`
	got := ScriptsIn(page)
	want := []string{"site.offline", "boards, on a page with a thread", "site.members", "handoff",
		"an assistant's launcher", "an assistant's voice or translate option", "an assistant, in a static copy",
		"the site's own layout", "the site's own layout"}
	if len(got) != len(want) {
		t.Fatalf("%d scripts named, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if got[i].On != w || got[i].Does == "" {
			t.Errorf("script %d: %+v, want it put there by %s", i, got[i], w)
		}
	}
	if s := ScriptsIn(`<p>no scripts <script type="application/ld+json">{}</script></p>`); len(s) != 0 {
		t.Errorf("data named as a script: %+v", s)
	}
}

// Every script this package writes onto a page is one ScriptsIn knows, so
// a feature that adds a script cannot add it unnamed.
func TestEveryScriptThisPackageWritesIsNamed(t *testing.T) {
	known := map[string]string{"offlineJS": offlineJS, "liveJS": liveJS, "awayJS": awayJS, "remindJS": remindJS, "fieldJS": fieldJS, "agentJS": agentJS,
		"askVoiceJS": askVoiceJS, "askStaticJS": askStaticJS, "frameSizerJS": frameSizerJS, "frameReportJS": frameReportJS,
		"nativeJS": nativeJS, "pushJS": pushJS, "offlineFormsJS": offlineFormsJS}
	bodies, srcs := map[string]bool{}, map[string]bool{}
	for _, s := range pageScripts {
		bodies[s.body], srcs[s.src] = true, true
	}
	inline := regexp.MustCompile(`<script>"\s*\+\s*(\w+)|template\.JS\((\w+)\)`)
	served := regexp.MustCompile(`<script src="(/[^"?]+)`)
	files, _ := filepath.Glob("*.go")
	found := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range inline.FindAllStringSubmatch(string(b), -1) {
			name := m[1] + m[2]
			found++
			if body, ok := known[name]; !ok || !bodies[body] {
				t.Errorf("%s puts %s on a page, and ScriptsIn does not name it", f, name)
			}
		}
		for _, m := range served.FindAllStringSubmatch(string(b), -1) {
			found++
			if !srcs[m[1]] {
				t.Errorf("%s puts %s on a page, and ScriptsIn does not name it", f, m[1])
			}
		}
	}
	// Those of a letterbox are written by their names (intoBox).
	for _, s := range append(slices.Collect(maps.Values(js.ForPart)), js.First, js.Write) {
		found++
		if !srcs[s.Path] {
			t.Errorf("a page may be given %s, and ScriptsIn does not name it", s.Path)
		}
	}
	if found < len(pageScripts) {
		t.Errorf("found %d scripts written, fewer than the %d named: the search is out of date", found, len(pageScripts))
	}
}
