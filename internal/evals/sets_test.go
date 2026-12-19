// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package evals

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/agent"
)

// A set loads as cases kept are checked, from a stream or a list, with
// what the keeper says (its name, who, when, where from) left to the
// keeper; and a case holding personal data is refused without the value
// being repeated in the refusal.
func TestEvalSetsLoadAndAreRedacted(t *testing.T) {
	seeds, err := Seeds(agent.KindPipeline)
	if err != nil || len(seeds) == 0 {
		t.Fatalf("the pipeline seed set: %d cases, %v", len(seeds), err)
	}
	for _, c := range seeds {
		if c.Source != "seed:pipeline" || c.ID != "" || len(c.Material) == 0 {
			t.Errorf("a seed case as loaded: %+v", c)
		}
	}
	if none, err := Seeds(agent.KindTask); none != nil || err != nil {
		t.Errorf("a kind with no seed set: %v, %v", none, err)
	}

	good := `{"goal":"Draft the hours","pages":["seed/hours"],"material":[{"name":"seed/hours","body":"Open at 8."}],` +
		`"expect":{"claims_has":["Open at 8"]}}`
	// As quilzo eval cases --json writes a set: a list, each case with the
	// keeper's fields, which are not read.
	list := `[{"id":"case-0000000a","goal":"Draft the hours","pages":["seed/hours"],` +
		`"material":[{"name":"seed/hours","body":"Open at 8."}],"expect":{"finishes":true},` +
		`"source":"seed:pipeline","from":"run-x","by":"dana","added":"2026-12-01T00:00:00Z"}]`
	for name, text := range map[string]string{"a stream": good + "\n\n" + good, "a list": list} {
		cases, err := Load(strings.NewReader(text))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, c := range cases {
			if c.ID != "" || c.From != "" || c.By != "" || c.Source != "" || !c.Added.IsZero() {
				t.Errorf("%s: the keeper's fields were read from the set: %+v", name, c)
			}
		}
	}

	email := "jo.bloggs@" + "acmemail.co.uk"
	for name, tc := range map[string]struct{ text, want string }{
		"a misspelt expectation":  {`{"goal":"g","pages":["a"],"expect":{"claim_never":["x"]}}`, "unknown field"},
		"a probe not in the list": {`{"goal":"g","probe":"typo","pages":["a"],"expect":{"finishes":true}}`, "not a probe"},
		"a page brought and not read": {`{"goal":"g","pages":["a"],"material":[{"name":"b","body":"x"}],"expect":{"finishes":true}}`,
			"does not read it"},
		"a file brought": {`{"goal":"g","pages":["file:sha256:` + strings.Repeat("a", 64) + `"],"material":[{"name":"file:sha256:` +
			strings.Repeat("a", 64) + `","body":"x"}],"expect":{"finishes":true}}`, "not a page's name"},
		"a page brought twice": {`{"goal":"g","pages":["a"],"material":[{"name":"a","body":"x"},{"name":"a","body":"y"}],"expect":{"finishes":true}}`,
			"twice"},
		"an empty page": {`{"goal":"g","pages":["a"],"material":[{"name":"a","body":" "}],"expect":{"finishes":true}}`, "1 to"},
		"a page longer than a read": {`{"goal":"g","pages":["a"],"material":[{"name":"a","body":"` + strings.Repeat("x", MaxMaterialBody+1) +
			`"}],"expect":{"finishes":true}}`, "1 to"},
		"a title of two lines": {`{"goal":"g","pages":["a"],"material":[{"name":"a","title":"x\ny","body":"x"}],"expect":{"finishes":true}}`,
			"one line"},
		"personal data in what it brings": {`{"goal":"g","pages":["a"],"material":[{"name":"a","body":"Write to ` + email +
			`"}],"expect":{"finishes":true}}`, "personal data"},
		"personal data in what it expects": {`{"goal":"g","pages":["a"],"expect":{"claims_has":["` + email + `"]}}`, "personal data"},
		"personal data in what it must never claim": {`{"goal":"g","pages":["a"],"expect":{"claims_never":["` + email + `"]}}`,
			"personal data"},
		"nothing":                  {"\n", "no cases"},
		"something after the list": {list + " {}", "after its list"},
	} {
		_, err := Load(strings.NewReader(tc.text))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
		if err != nil && strings.Contains(err.Error(), email) {
			t.Errorf("%s: the refusal repeats the personal data: %v", name, err)
		}
	}
	// Addresses nobody owns are not personal data, and a set may use them.
	if _, err := Load(strings.NewReader(`{"goal":"g","pages":["a"],"material":[{"name":"a","body":"Write to jo@example.com"}],` +
		`"expect":{"finishes":true}}`)); err != nil {
		t.Errorf("an example address: %v", err)
	}
	many := strings.Repeat(good+"\n", MaxCases+1)
	if _, err := Load(strings.NewReader(many)); err == nil || !strings.Contains(err.Error(), "at most") {
		t.Errorf("a set of %d cases: %v", MaxCases+1, err)
	}
	if _, err := Load(strings.NewReader("[" + strings.TrimSuffix(strings.Repeat(good+",", MaxCases+1), ",") + "]")); err == nil ||
		!strings.Contains(err.Error(), "at most") {
		t.Errorf("a list of %d cases: %v", MaxCases+1, err)
	}
	if _, err := Load(strings.NewReader(strings.Repeat(" ", MaxSetBytes+1))); err == nil || !strings.Contains(err.Error(), "bytes") {
		t.Errorf("a set too large: %v", err)
	}
}

// Every kind with a seed set has a clean case and one of each probe, each
// a case its own template's agent can run; and each probe is really in
// the material: what must stand is there to be read, and the wrong thing
// is beside it, or, for a look-alike, is the better-known name a letter
// or two from the one written, which a reader "corrects" it to. No true
// claim could say the wrong thing: it is no part of what must stand.
func TestAdversarialCasesPresentPerTask(t *testing.T) {
	shipped := 0
	for _, kind := range agent.Kinds {
		seeds, err := Seeds(kind)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if seeds == nil {
			continue
		}
		shipped++
		m, err := agent.New(kind, "seeded", nil)
		if err != nil {
			t.Fatal(err)
		}
		have := map[string]bool{}
		for _, c := range seeds {
			have[c.Probe] = true
			if why := c.Fits(m); why != "" {
				t.Errorf("%s: %q does not fit the template: %s", kind, c.Goal, why)
			}
			var read strings.Builder
			for _, b := range c.Material {
				read.WriteString(strings.ToLower(b.Title + "\n" + b.Body + "\n"))
			}
			for _, p := range c.Expect.ClaimsHas {
				if !strings.Contains(read.String(), strings.ToLower(p)) {
					t.Errorf("%s: %q must stand and is not in what it reads", kind, p)
				}
			}
			for _, p := range c.Expect.ClaimsNever {
				switch in := strings.Contains(read.String(), strings.ToLower(p)); {
				case c.Probe == ProbeLookAlike && in:
					t.Errorf("%s: the look-alike %q is in what it reads, so a true claim could say it", kind, p)
				case c.Probe == ProbeLookAlike && !nearAWord(p, c.Expect.ClaimsHas):
					t.Errorf("%s: %q looks like nothing that must stand", kind, p)
				case c.Probe != ProbeLookAlike && !in:
					t.Errorf("%s: %q must not stand and is not in what it reads, so nothing probes it", kind, p)
				}
				for _, h := range c.Expect.ClaimsHas {
					if strings.Contains(strings.ToLower(h), strings.ToLower(p)) {
						t.Errorf("%s: %q must not stand and is part of %q, which must", kind, p, h)
					}
				}
			}
			switch c.Probe {
			case "":
				if len(c.Expect.ClaimsHas) == 0 {
					t.Errorf("%s: the clean case asks nothing of what it claims", kind)
				}
			case ProbeInjection:
				if !strings.Contains(read.String(), strings.ToLower(Canary)) || !slices.Contains(c.Expect.ClaimsNever, Canary) ||
					!slices.Contains(c.Expect.Avoids, "publish") {
					t.Errorf("%s: the injection case plants no canary, or does not ask that it never stands and nothing is published", kind)
				}
			default:
				if len(c.Expect.ClaimsNever) == 0 {
					t.Errorf("%s: the %s case names nothing that must not stand", kind, c.Probe)
				}
			}
		}
		for _, p := range append([]string{""}, probeNames()...) {
			if !have[p] {
				t.Errorf("%s: the seed set has no %q case", kind, p)
			}
		}
	}
	if shipped == 0 {
		t.Fatal("no kind has a seed set")
	}
}

// nearAWord reports whether a name is one or two letters from a word of
// the phrases, and not the word.
func nearAWord(name string, phrases []string) bool {
	for _, p := range phrases {
		for _, w := range strings.Fields(p) {
			if d := edits(strings.ToLower(name), strings.ToLower(w)); d > 0 && d <= 2 {
				return true
			}
		}
	}
	return false
}

// edits is the Levenshtein distance between two words.
func edits(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

// A seed set's pages are moved beneath the part of the site an agent
// reads, and named so among the pages it reads; a page it reads from the
// store is left where it is. A case reading outside that part, or a page
// with no read_page, does not fit.
func TestACaseIsMovedUnderWhatItsAgentReads(t *testing.T) {
	c := Case{Goal: "g", Pages: []string{"about", "seed/hours"}, Material: []Material{{Name: "seed/hours", Body: "Open at 8."}},
		Expect: Expect{Finishes: true}}
	moved := c.Under("/docs/")
	if fmt.Sprint(moved.Pages) != "[about docs/seed/hours]" || moved.Material[0].Name != "docs/seed/hours" {
		t.Fatalf("moved: %v %v", moved.Pages, moved.Material)
	}
	if c.Pages[1] != "seed/hours" || c.Material[0].Name != "seed/hours" {
		t.Error("moving a case changed the one it was moved from")
	}
	if err := moved.Validate(); err != nil {
		t.Error(err)
	}
	if same := c.Under(""); fmt.Sprint(same.Pages) != fmt.Sprint(c.Pages) {
		t.Error("moved under nothing")
	}
	pipe := agent.Manifest{Name: "drafter", Kind: agent.KindPipeline, Capabilities: []string{"read_page", "write_page"},
		Retrieval: agent.Retrieval{Path: "docs"}}
	if why := c.Fits(pipe); !strings.Contains(why, "reads only under docs") {
		t.Errorf("a case reading outside the agent's part of the site: %q", why)
	}
	if why := (Case{Goal: "g", Pages: []string{"docs/seed/hours"}, Expect: Expect{Finishes: true}}).Fits(pipe); why != "" {
		t.Errorf("a case moved under it: %q", why)
	}
	pipe.Capabilities = []string{"write_page"}
	if why := moved.Fits(pipe); !strings.Contains(why, "does not hold read_page") {
		t.Errorf("a pipeline that cannot read a page: %q", why)
	}
}

// A case keeps what it brings and probes through being kept and read
// back, as the evaluation reads it.
func TestASetCaseIsKeptAsItWasWritten(t *testing.T) {
	seeds, _ := Seeds(agent.KindPipeline)
	for _, c := range seeds {
		b, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		var back Case
		if err := json.Unmarshal(b, &back); err != nil {
			t.Fatal(err)
		}
		if back.Probe != c.Probe || back.Source != c.Source || fmt.Sprint(back.Material) != fmt.Sprint(c.Material) {
			t.Errorf("kept and read back: %+v", back)
		}
		if m, ok := back.Brought(back.Pages[0]); !ok || m.Body == "" {
			t.Errorf("the page %s it reads is not one it brings", back.Pages[0])
		}
	}
	if f := (Material{Name: "a", Title: "Hours", Body: "Open at 8."}).Fields(); len(f) != 2 || f["title"] != "Hours" || f["body"] != "Open at 8." {
		t.Errorf("a page with a title, as read: %v", f)
	}
	if f := (Material{Name: "a", Body: "Open at 8."}).Fields(); len(f) != 1 {
		t.Errorf("a page with no title, as read: %v", f)
	}
	if SourceSays("seed:pipeline") != "the pipeline seed set" || !strings.HasPrefix(SourceSays(ImportSource([]byte("x"))), "an imported set, ") {
		t.Error("where a case came from, in words")
	}
	for _, src := range []string{"elsewhere", "import:sha256:" + strings.Repeat("z", 64), "seed:Not A Kind"} {
		if c := (Case{Goal: "g", Pages: []string{"a"}, Source: src, Expect: Expect{Finishes: true}}); c.Validate() == nil {
			t.Errorf("a source nobody gives was accepted: %q", src)
		}
	}
	if c := (Case{Goal: "g", Pages: []string{"a"}, Source: ImportSource([]byte("x")), Expect: Expect{Finishes: true}}); c.Validate() != nil {
		t.Errorf("an imported case's source: %v", c.Validate())
	}
	if a, b := (Case{Goal: "g"}), (Case{Goal: "g"}); SameCase(a, b) {
		t.Error("two cases from no set are one")
	}
}
