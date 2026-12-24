// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package profile

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/oscal"
)

func off(st *State) string { return strings.Join(names(st.Off()), " ") }

func choose(t *testing.T, st *State, c *clock, on bool, reason string, which ...string) Difference {
	t.Helper()
	d, err := st.SwitchSolutions(which, on, nil, reason, "dana", c.now())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Every feature is some solution's, or nobody could ever have a use for it;
// every solution uses features there are, and brings only what it offers.
func TestTheSolutionsCoverTheCatalogue(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range Solutions() {
		if s.Title == "" || !strings.HasSuffix(s.Summary, ".") || seen[s.Name] {
			t.Errorf("%+v", s)
		}
		seen[s.Name] = true
		for _, f := range s.Uses {
			if _, ok := Lookup(f); !ok {
				t.Errorf("%s uses %s, which is no feature", s.Name, f)
			}
		}
		for _, p := range s.Brings {
			if !slices.Contains(s.Packages, p) {
				t.Errorf("%s brings %s and does not offer it", s.Name, p)
			}
		}
		if _, ok := SolutionNamed(s.Name); !ok {
			t.Errorf("%s is not found by its name", s.Name)
		}
	}
	for _, f := range Catalogue() {
		if len(f.UsedBy()) == 0 {
			t.Errorf("no solution uses %s", f.Name)
		}
	}
	if sec, _ := SolutionNamed(Security); len(sec.Uses) != 0 || sec.Preview == "" {
		t.Errorf("the security solution is the security profile, and a preview: %+v", sec)
	}
	// A copy, so what a caller does with one changes nobody else's.
	Solutions()[0].Uses[0] = "nothing"
	if s, _ := SolutionNamed(Websites); s.Uses[0] == "nothing" {
		t.Error("the solutions can be changed by whoever reads them")
	}
}

// What runs is what the chosen solutions use: everything before any is
// chosen, one's own afterwards, and either's of two.
func TestAnInstallationRunsWhatItsSolutionsUse(t *testing.T) {
	c, st := newClock(), &State{}
	if off(st) != "" || st.Name() != Standard || st.InForce() != "the standard profile" {
		t.Fatalf("before anybody has said: %s, %q off", st.InForce(), off(st))
	}
	// The first needs no reason, and one decision may choose several.
	d := choose(t, st, c, true, "", Websites)
	if off(st) != "desktop browser-hands" || st.Name() != BySolution || st.InForce() != "the websites solution" {
		t.Errorf("%s runs with %q off", st.InForce(), off(st))
	}
	if on, gone, kept := d.Record(); on != "" || gone != "desktop browser-hands" || kept != "" {
		t.Errorf("it changed %q on, %q off, %q kept", on, gone, kept)
	}
	d = choose(t, st, c, true, "the newsroom has agents now", Agents)
	if on, gone, _ := d.Record(); off(st) != "" || on != "desktop browser-hands" || gone != "" || st.InForce() != "the websites and agents solutions" {
		t.Errorf("%s runs with %q off, %q switched on", st.InForce(), off(st), on)
	}
	choose(t, st, c, true, "and a programme", Security)
	if st.InForce() != "the websites, agents and security solutions" || off(st) != "" {
		t.Errorf("%s with %q off", st.InForce(), off(st))
	}
	choose(t, st, c, false, "the site moved", Websites, Agents)
	if st.Name() != Security || st.Profile != Security || st.InForce() != "the security profile" || len(st.Off()) != len(Catalogue()) {
		t.Errorf("the security programme alone is %s with %q off", st.InForce(), off(st))
	}
	// Who chose each, when and why stays with it.
	both := &State{}
	choose(t, both, c, true, "the start", Agents)
	first := both.Solutions[0]
	choose(t, both, c, true, "a site too", Websites)
	if len(both.Solutions) != 2 || both.Solutions[0].Name != Websites || both.Solutions[1].At != first.At || both.Solutions[1].Reason != "the start" ||
		both.Solutions[0].Reason != "a site too" || both.Reason != "a site too" {
		t.Errorf("%+v", both.Solutions)
	}
}

// A decision that cannot be made says why, and changes nothing.
func TestASolutionThatCannotBeSwitchedChangesNothing(t *testing.T) {
	c, st := newClock(), &State{}
	choose(t, st, c, true, "", Websites)
	before, _ := json.Marshal(st)
	for want, do := range map[string]func() error{
		"not a solution": func() error {
			_, err := st.SwitchSolutions([]string{"shop"}, true, nil, "why", "dana", c.now())
			return err
		},
		"on already": func() error {
			_, err := st.SwitchSolutions([]string{Websites}, true, nil, "why", "dana", c.now())
			return err
		},
		"off already": func() error {
			_, err := st.SwitchSolutions([]string{Agents}, false, nil, "why", "dana", c.now())
			return err
		},
		"named twice": func() error {
			_, err := st.SwitchSolutions([]string{Agents, Agents}, true, nil, "why", "dana", c.now())
			return err
		},
		"name the solution": func() error { _, err := st.SwitchSolutions(nil, true, nil, "why", "dana", c.now()); return err },
		"a reason is required": func() error {
			_, err := st.SwitchSolutions([]string{Agents}, true, nil, " ", "dana", c.now())
			return err
		},
		"nobody was named": func() error {
			_, err := st.SwitchSolutions([]string{Agents}, true, nil, "why", " ", c.now())
			return err
		},
		// Nothing chosen is everything running, which is no way to read
		// "switch it off".
		"quilzo profile apply standard": func() error {
			_, err := st.SwitchSolutions([]string{Websites}, false, nil, "why", "dana", c.now())
			return err
		},
	} {
		err := do()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", want, err)
		}
		if errors.Is(err, ErrUnknown) != (want == "not a solution") {
			t.Errorf("%v is unknown: %v", err, errors.Is(err, ErrUnknown))
		}
	}
	if after, _ := json.Marshal(st); !bytes.Equal(before, after) {
		t.Errorf("it is now %s", after)
	}
}

// What a person decided about one feature stands when the solutions change,
// and the difference says so; applying a profile starts again.
func TestAPersonsDecisionStandsWhenSolutionsChange(t *testing.T) {
	c, st := newClock(), &State{}
	if _, err := st.Switch("boards", false, "nobody moderates them", "sam", c.now()); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Switch("desktop", false, "no desktops here", "sam", c.now()); err != nil {
		t.Fatal(err)
	}
	asked, err := st.If([]string{Websites}, true)
	if err != nil {
		t.Fatal(err)
	}
	did := choose(t, st, c, true, "", Websites)
	if a, b := must(json.Marshal(asked)), must(json.Marshal(did)); !bytes.Equal(a, b) {
		t.Errorf("asked what it would change and told\n%s\nand it changed\n%s", a, b)
	}
	if on, gone, kept := did.Record(); on != "" || gone != "browser-hands" || kept != "boards" {
		t.Errorf("%q on, %q off, %q kept", on, gone, kept)
	}
	if st.On("boards") {
		t.Error("the boards somebody switched off are on")
	}
	if err := st.Apply(Security, "a programme instead", "dana", c.now()); err != nil {
		t.Fatal(err)
	}
	if !st.Runs(Security) || st.Runs(Websites) || len(st.Changes) != 0 {
		t.Errorf("%+v", st)
	}
	if err := st.Apply(Standard, "everything", "dana", c.now()); err != nil || len(st.Solutions) != 0 || off(st) != "" {
		t.Errorf("the standard profile is %+v: %v", st, err)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// A profile kept before there were solutions is the security solution, and
// one that says two things, or a solution there is none of, is refused,
// which is everything off.
func TestAProfileFromBeforeSolutions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profile.json")
	load := func(body string) (*State, error) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return Load(path)
	}
	st, err := load(`{"profile": "security", "since": "2026-11-20T09:00:00Z", "by": "sam", "reason": "the audit",
		"changes": [{"feature": "social", "on": true, "reason": "news", "by": "sam", "at": "2026-11-21T09:00:00Z"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Runs(Security) || st.Solutions[0].By != "sam" || st.Solutions[0].Reason != "the audit" || st.On("commerce") || !st.On("social") {
		t.Errorf("%+v", st)
	}
	c := newClock()
	choose(t, st, c, true, "a site for it", Websites)
	if !st.On("commerce") || !st.On("social") || st.On("desktop") {
		t.Errorf("with a site as well, %q off", off(st))
	}
	if err := Save(path, st); err != nil {
		t.Fatal(err)
	}
	if back := must(Load(path)); back.InForce() != "the websites and security solutions" || back.Solutions[1].By != "sam" {
		t.Errorf("it came back as %+v", back)
	}
	for _, body := range []string{`{"profile": "standard", "solutions": [{"name": "agents", "by": "x", "at": "2026-11-20T09:00:00Z"}]}`,
		`{"profile": "solutions"}`, `{"profile": "solutions", "solutions": [{"name": "shop", "by": "x", "at": "2026-11-20T09:00:00Z"}]}`,
		`{"profile": "security", "solutions": [{"name": "security", "by": "x", "at": "2026-11-20T09:00:00Z"}, {"name": "security", "by": "x", "at": "2026-11-20T09:00:00Z"}]}`,
		`{"profile": "tidy"}`} {
		if st, err := load(body); err == nil {
			t.Errorf("%s is read as %+v", body, st)
		}
	}
	if st := Closed(); len(st.Off()) != len(Catalogue()) || st.Name() != Security {
		t.Errorf("a profile that cannot be read stands for %+v", st)
	}
}

// The manifest names the solutions and what was asked for with them, is
// attached with their names, and is evidence only of the ones that run.
func TestTheManifestNamesTheSolutions(t *testing.T) {
	c, st := newClock(), &State{}
	pack := map[string][]PackageRef{Agents: {{Name: "first-agents", Version: "1.0.0", Digest: "sha256:ab"}}}
	if _, err := st.SwitchSolutions([]string{Agents, Security}, true, pack, "", "dana", c.now()); err != nil {
		t.Fatal(err)
	}
	s := signer(t, 7)
	sm := must(Sign(Build(st, "1.2.3", c.now()), s))
	m := must(sm.Verify(s.Verifier()))
	if m.Format != 2 || m.Profile != BySolution || len(m.Solutions) != 2 || m.Solutions[0].Title != "Agents" ||
		len(m.Solutions[0].Packages) != 1 || m.Solutions[0].Packages[0] != pack[Agents][0] || len(m.Solutions[1].Packages) != 0 {
		t.Fatalf("%+v", m)
	}
	if err := m.Says(st); err != nil {
		t.Error(err)
	}
	for _, e := range m.Features {
		if want := e.Name == "browser-hands" || e.Name == "desktop"; (e.State == "on") != want || (strings.Join(e.UsedBy, " ") == Agents) != want {
			t.Errorf("%s is %s, used by %v", e.Name, e.State, e.UsedBy)
		}
	}
	// The same features off, and another solution chosen: not the same
	// installation.
	alone := &State{}
	choose(t, alone, c, true, "", Agents)
	if off(alone) != off(st) {
		t.Fatal("this needs two that switch the same features off")
	}
	if err := m.Says(alone); err == nil || !strings.Contains(err.Error(), "the agents and security solutions") ||
		!strings.Contains(err.Error(), "in force is the agents solution") {
		t.Errorf("a manifest of two solutions says it is of one: %v", err)
	}
	var cd oscal.ComponentDefinition
	body := `{"component-definition": {"components": [{"control-implementations": [{"implemented-requirements": [{"control-id": "cm-7",
		"props": [{"name": "solution", "ns": "` + oscal.Namespace + `", "value": "websites"}]}]}]}]}}`
	if err := json.Unmarshal([]byte(body), &cd); err != nil {
		t.Fatal(err)
	}
	if !Annotate(&cd, sm, m) {
		t.Fatal("there was no CM-7")
	}
	ir := cd.ComponentDefinition.Components[0].ControlImplementations[0].ImplementedRequirements[0]
	var got []string
	for _, p := range ir.Props {
		if p.Name == "solution" {
			got = append(got, p.Value)
		}
	}
	if strings.Join(got, " ") != "agents security" || !strings.Contains(ir.Remarks, "This installation runs the agents and security solutions, with these switched off: Payments") {
		t.Errorf("solutions %v, and it says %s", got, ir.Remarks)
	}
}

// A manifest signed before there were solutions still verifies, and still
// says what an installation of the security profile runs.
func TestAManifestFromBeforeSolutionsIsStillEvidence(t *testing.T) {
	st := secured(t, newClock())
	old := Build(st, "0.1.1", st.Since)
	old.Format, old.Solutions = 1, nil
	for i := range old.Features {
		old.Features[i].UsedBy = nil
	}
	s := signer(t, 3)
	m, err := must(Sign(old, s)).Verify(s.Verifier())
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Says(st); err != nil {
		t.Error(err)
	}
	if m.InForce() != "the security profile" {
		t.Errorf("it is of %s", m.InForce())
	}
	old.Format = 3
	if _, err := must(Sign(old, s)).Verify(s.Verifier()); err == nil {
		t.Error("a format this version does not know was read")
	}
}

// A refusal says why in terms of what the installation is for, names what
// would use the feature, and names nobody.
func TestARefusalSaysWhatTheInstallationIsFor(t *testing.T) {
	c, st := newClock(), &State{}
	choose(t, st, c, true, "", Agents)
	pay, _ := Lookup("commerce")
	if got := st.Because(pay); got != "This installation runs the agents solution, and it does not use it. The websites solution does." {
		t.Error(got)
	}
	choose(t, st, c, true, "a programme too", Security)
	if got := st.Because(pay); !strings.Contains(got, "the agents and security solutions, and none of them uses it") {
		t.Error(got)
	}
	if got := secured(t, c).Because(pay); !strings.Contains(got, "runs the security profile, which switches it off, because taking money") {
		t.Error(got)
	}
	if _, err := st.Switch("desktop", false, "a private matter", "sam", c.now()); err != nil {
		t.Fatal(err)
	}
	desk, _ := Lookup("desktop")
	if got := st.Because(desk); !strings.Contains(got, "switched it off on 1 March 2027") || strings.Contains(got, "sam") || strings.Contains(got, "private") {
		t.Error(got)
	}
	gate := Gate(http.NotFoundHandler(), AdminSurface, func() *State { return st })
	r := httptest.NewRequest(http.MethodGet, "/pay", nil)
	r.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()
	gate.ServeHTTP(rec, r)
	var said map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &said); err != nil || said["detail"] != st.Because(pay) || !strings.Contains(said["fix"], "enable commerce") {
		t.Errorf("a program is told %s: %v", rec.Body.String(), err)
	}
}
