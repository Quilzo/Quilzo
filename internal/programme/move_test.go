// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package programme

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/assurance"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/crosswalk"
	sealed "github.com/quilzo/quilzo/internal/evidence"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/register/side"
)

// day is a day of the quarter the old files' evidence is about.
func day(n int) time.Time { return time.Date(2026, 8, 1, 9, 0, 0, 0, time.UTC).AddDate(0, 0, n) }

const filedControls = `[
  {"id":"SEC-01","name":"Accounts are reviewed","cadence":"quarterly","owner":"dana","maps":["SOC2:CC6.1"]},
  {"id":"SEC-02","name":"Changes are approved","cadence":"continuous","owner":"omar","entity":"acme-us","per_entity":true,"automated":true},
  {"id":"SEC-03","name":"Backups are restored","cadence":"annual"}
]
`

func filedEvidence() []assurance.Evidence {
	stated := func(control string, from, to int, what, ref string) assurance.Evidence {
		return assurance.Evidence{Control: control, From: day(from), To: day(to), Outcome: assurance.Operated, What: what,
			Source: "access review", Ref: ref, At: day(to).Add(90 * time.Minute), By: "dana", Kind: audit.KindHuman}
	}
	failed := stated("SEC-02", 30, 60, "a change went out with nobody's approval", "https://tickets.example.com/CHG-9?token=s3cret")
	failed.Outcome, failed.Entity, failed.By, failed.Kind = assurance.Failed, "acme-us", "change-connector", audit.KindService
	unread := stated("SEC-02", 60, 61, "the export was empty", "export:61")
	unread.Outcome, unread.Kind = assurance.NotObserved, ""
	return []assurance.Evidence{
		stated("SEC-01", 0, 60, "every account was looked at, says dana", "ticket:7"),
		stated("SEC-01", 60, 91, "every account was looked at again", "ticket:7"),
		failed, unread,
		stated("quilzo/two-people", 0, 91, "nothing was published by one person", "auditlog:12"),
		stated("GONE-1", 0, 91, "a control nobody declares", "ticket:8"),
		stated("SEC-03", 5, 5, "a restore took four hours", strings.Repeat("a long reference ", 20)),
	}
}

func filedMappings() []crosswalk.Mapping {
	m := func(control, req, rel, why, left, by string, at time.Time) crosswalk.Mapping {
		return crosswalk.Mapping{Control: control, Requirement: req, Relation: crosswalk.Relation(rel), Rationale: why, Remainder: left, At: at,
			By: by, Kind: audit.KindHuman}
	}
	return []crosswalk.Mapping{
		m("SEC-01", "SOC2:CC6.1", "equal", "the review is the criterion", "", "omar", day(1)),
		m("SEC-01", "SOC2:CC6.1", "subset-of", "the review is one part of it", "joiners are not covered", "dana", day(9)),
		m("SEC-02", "SOC2:CC8.1", "equal", "each change is approved", "", "omar", day(2)),
		m("SEC-02", "SOC2:CC9.9", "equal", "a clause that is not there", "", "omar", day(2)),
	}
}

const filedRequirements = `# the criteria we answer
{"framework":"SOC2","id":"CC6.1","title":"Logical access is controlled","family":"CC6"}

{"framework":"SOC2","id":"CC8.1","title":"Changes are authorised, designed, tested and approved","family":"CC8"}
`

// filed writes the files an organisation kept beside its store.
func (b *bench) filed(t testing.TB) Files {
	t.Helper()
	f := Files{Root: b.Reg.Store.Root()}
	if err := os.MkdirAll(filepath.Dir(f.ControlsPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{f.ControlsPath(): filedControls, f.RequirementsPath(): filedRequirements} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.AddEvidence(filedEvidence()...); err != nil {
		t.Fatal(err)
	}
	for _, m := range filedMappings() {
		if err := f.AddMapping(m); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func builtIn(control string) bool { return strings.HasPrefix(control, "quilzo/") }

// said is what a person says so the files can move.
func said() MoveAsk {
	return MoveAsk{Domains: map[string]register.Domain{"": "identity", "SEC-02": "code"}, Owner: "lee", BuiltIn: builtIn}
}

func (b *bench) book(t testing.TB) *Book {
	t.Helper()
	return must(OpenBook(b.Reg))
}

// told is a book as somebody reading a report has it, as text, with what a
// move changes on purpose left alone.
func told(t testing.TB, k *Book) (controls, evidence string) {
	t.Helper()
	text := func(v any) string { return string(must(json.MarshalIndent(v, "", " "))) }
	cs, es := must(k.Controls()), must(k.Evidence())
	slices.SortFunc(cs, func(a, b assurance.Control) int { return strings.Compare(a.ID, b.ID) })
	slices.SortFunc(es, func(a, b assurance.Evidence) int { return strings.Compare(a.Control+a.What, b.Control+b.What) })
	return text(cs), text(es)
}

// A store with its files beside it, and nothing of a programme in the
// register, is read as it always was.
func TestOldFilesStillRead(t *testing.T) {
	b := newBench(t)
	f := b.filed(t)
	k := b.book(t)
	if held := must(k.Holds()); held {
		t.Error("an empty register holds a programme")
	}
	if got := must(k.Controls()); len(got) != 3 || got[1].Entity != "acme-us" || !got[1].PerEntity || got[0].Maps[0] != "SOC2:CC6.1" {
		t.Errorf("controls %+v", got)
	}
	if got := must(k.Evidence()); len(got) != len(filedEvidence()) {
		t.Errorf("%d pieces of evidence of %d", len(got), len(filedEvidence()))
	}
	if got := must(k.Requirements()); len(got) != 2 || got[1].Family != "CC8" {
		t.Errorf("requirements %+v", got)
	}
	if got := must(k.Mappings()); len(got) != 4 {
		t.Errorf("mappings %+v", got)
	}
	// A file that cannot be read is said, with the line, and never read as
	// one that holds nothing.
	for path, bad := range map[string]string{f.EvidencePath(): "{\"control\":\"SEC-01\"}\n", f.MappingsPath(): "{not json\n",
		f.RequirementsPath(): "{\"framework\":\"SOC2\"}\n", f.ControlsPath(): "[{\"id\":\"SEC-09\"}]"} {
		was := must(os.ReadFile(path))
		if err := os.WriteFile(path, append(slices.Clone(was), bad...), 0o600); err != nil {
			t.Fatal(err)
		}
		if path == f.ControlsPath() {
			if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		_, err1 := k.Controls()
		_, err2 := k.Evidence()
		_, err3 := k.Requirements()
		_, err4 := k.Mappings()
		if err := errors.Join(err1, err2, err3, err4); err == nil || !strings.Contains(err.Error(), filepath.Base(path)) {
			t.Errorf("%s unreadable was answered %v", filepath.Base(path), err)
		}
		if _, err := b.PlanMove(dana, said()); err == nil {
			t.Errorf("a move was planned over an unreadable %s", filepath.Base(path))
		}
		if err := os.WriteFile(path, was, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// A plan says what would move, what stays and why, and what a person has to
// say, and writes nothing at all.
func TestAPlanWritesNothing(t *testing.T) {
	b := newBench(t)
	f := b.filed(t)
	before := tree(t, b.Reg.Store.Root())
	plan := must(b.PlanMove(dana, MoveAsk{BuiltIn: builtIn}))
	needs := strings.Join(plan.Needs, "\n")
	if len(plan.Needs) != 2 || !strings.Contains(needs, "SEC-01, SEC-02, SEC-03 are about") || !strings.Contains(needs, "who answers for SEC-03 with --owner") {
		t.Errorf("a plan nobody said anything for needs\n%s", needs)
	}
	plan = must(b.PlanMove(dana, said()))
	if len(plan.Needs) != 0 || plan.Controls != 3 || plan.Requirements != 2 || plan.Mappings != 2 || plan.Folded != 1 || plan.Evidence != 4 || plan.Held != 0 ||
		plan.Writes() != 11 || plan.Frameworks["SOC2"] != "soc2" {
		t.Errorf("the plan is %+v", plan)
	}
	stays := strings.Join(plan.Stays, "\n")
	for _, want := range []string{"mappings.jsonl line 4: no framework here has the requirement SOC2:CC9.9",
		"evidence.jsonl line 6: nothing declares the control GONE-1", "evidence.jsonl line 7: "} {
		if !strings.Contains(stays, want) {
			t.Errorf("what stays does not say %q:\n%s", want, stays)
		}
	}
	if strings.Contains(stays, "quilzo/") || len(plan.Stays) != 3 {
		t.Errorf("Quilzo's own evidence belongs in the file, and what stays is\n%s", stays)
	}
	for _, m := range plan.Files {
		if m.Name == "evidence.jsonl" && (m.Moves != 4 || m.Stays != 3) {
			t.Errorf("%+v", m)
		}
	}
	if after := tree(t, b.Reg.Store.Root()); after != before {
		t.Errorf("a plan wrote something:\n%s\nwas\n%s", after, before)
	}
	if b.Reg.Head() != "" || len(b.log) != 0 {
		t.Errorf("a plan moved the register to %q and logged %d things", b.Reg.Head(), len(b.log))
	}
	if _, err := os.Stat(f.ControlsPath()); err != nil {
		t.Error(err)
	}
}

// tree is every file under a directory with its length.
func tree(t testing.TB, root string) string {
	t.Helper()
	var out []string
	if err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			raw, _ := os.ReadFile(p)
			out = append(out, hashOf(string(raw))[:16]+" "+strings.TrimPrefix(p, root))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return strings.Join(out, "\n")
}

// Moved, the programme reads as it did from the files, each record names
// the line it came from in the sealed file, and moving again moves nothing.
func TestMigrateIsIdempotent(t *testing.T) {
	b := newBench(t)
	f := b.filed(t)
	controls, evidence := told(t, b.book(t))
	was := map[string][]byte{}
	for _, p := range []string{f.ControlsPath(), f.EvidencePath(), f.RequirementsPath(), f.MappingsPath()} {
		was[filepath.Base(p)] = must(os.ReadFile(p))
	}
	planned := must(b.PlanMove(dana, said()))
	plan := must(b.Move(dana, said()))
	if plan.Receipt == nil || plan.Receipt.Commit != b.Reg.Head() || plan.Writes() != planned.Writes() {
		t.Fatalf("moved %+v, planned %+v", plan, planned)
	}
	k := b.book(t)
	if held := must(k.Holds()); !held || !k.InRegister("SEC-02") || k.InRegister("GONE-1") {
		t.Error("the register does not hold what moved")
	}
	// The one thing it changes: SEC-03 has the owner a person named, and a
	// credential in a reference is left out, as the log leaves it.
	controls = strings.Replace(controls, `"name": "Backups are restored",
  "cadence": "annual"`, `"name": "Backups are restored",
  "cadence": "annual",
  "owner": "lee"`, 1)
	evidence = strings.Replace(evidence, "?token=s3cret", audit.WithoutCredentials("https://tickets.example.com/CHG-9?token=s3cret")[len("https://tickets.example.com/CHG-9"):], 1)
	gotControls, gotEvidence := told(t, k)
	if gotControls != controls {
		t.Errorf("controls read\n%s\nand were\n%s", gotControls, controls)
	}
	// Evidence with no kind was a person's by name, and is one.
	if strings.ReplaceAll(gotEvidence, ",\n  \"kind\": \"human\"", "") != strings.ReplaceAll(evidence, ",\n  \"kind\": \"human\"", "") {
		t.Errorf("evidence reads\n%s\nand was\n%s", gotEvidence, evidence)
	}
	latest := crosswalk.Latest(must(k.Mappings()))
	var said1 string
	for _, m := range latest {
		if m.Control == "SEC-01" {
			said1 = string(m.Relation) + ": " + m.Rationale + "; " + m.Remainder + "; " + m.By + " " + m.Requirement + " " + m.At.Format(time.DateOnly)
		}
	}
	if said1 != "subset-of: the review is one part of it; joiners are not covered; dana soc2:CC6.1 2026-08-10" {
		t.Errorf("the mapping reads %q", said1)
	}

	// Each file is sealed as it was, and each record says where it was read.
	raw := sealed.OpenRaw(b.Reg.Side())
	for _, file := range plan.Files {
		body, err := raw.Open(file.Digest)
		if err != nil || string(body) != string(was[file.Name]) {
			t.Errorf("%s is not sealed as it was: %v", file.Name, err)
		}
	}
	n := 0
	if err := b.view(t).Each(register.KindEvidence, func(e register.Entry, _ map[string]any) error {
		n++
		ev := e.Record.(register.Evidence)
		var line int
		if _, err := fmt.Sscanf(ev.Place, "line %d", &line); err != nil {
			t.Errorf("a record names %q", ev.Place)
			return nil
		}
		var there assurance.Evidence
		if err := json.Unmarshal([]byte(strings.Split(string(must(raw.Open(ev.Raw))), "\n")[line-1]), &there); err != nil {
			t.Error(err)
		}
		if TextOf(there.What) != ev.What || there.Outcome != outcomeOf(ev.Outcome) || register.TimeOf(there.To) != ev.At {
			t.Errorf("%s is %+v, and the record is %+v", ev.Place, there, ev)
		}
		return nil
	}); err != nil || n != 4 {
		t.Errorf("%d records of evidence (%v)", n, err)
	}

	// Only what stays is left.
	left := string(must(os.ReadFile(f.EvidencePath())))
	if strings.Count(left, "\n") != 3 || strings.Contains(left, "SEC-01") || !strings.Contains(left, "quilzo/two-people") {
		t.Errorf("the evidence file is left holding\n%s", left)
	}
	for _, p := range []string{f.ControlsPath(), f.RequirementsPath()} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is still there (%v)", filepath.Base(p), err)
		}
	}

	head, logged, before := b.Reg.Head(), len(b.log), tree(t, b.Reg.Store.Root())
	again := must(b.Move(dana, said()))
	if again.Moves() || again.Receipt != nil || b.Reg.Head() != head || len(b.log) != logged {
		t.Errorf("moving again did %+v", again)
	}
	if after := tree(t, b.Reg.Store.Root()); after != before {
		t.Errorf("moving again changed the store:\n%s\nwas\n%s", after, before)
	}
}

// Cut off after the register was written and before the files were taken
// away, nothing is counted twice, and moving again finishes it.
func TestAMoveCutOffIsFinishedByMovingAgain(t *testing.T) {
	b := newBench(t)
	f := b.filed(t)
	was := map[string][]byte{}
	for _, p := range []string{f.ControlsPath(), f.EvidencePath(), f.RequirementsPath(), f.MappingsPath()} {
		was[p] = must(os.ReadFile(p))
	}
	must(b.Move(dana, said()))
	_, evidence := told(t, b.book(t))
	head := b.Reg.Head()
	for p, body := range was {
		if err := os.WriteFile(p, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, got := told(t, b.book(t)); got != evidence {
		t.Errorf("with the files still there it reads\n%s\nand without them\n%s", got, evidence)
	}
	plan := must(b.Move(dana, said()))
	if !plan.Moves() || plan.Writes() != 0 || plan.Held != 11 || plan.Receipt != nil || b.Reg.Head() != head || len(plan.Stands) != 0 {
		t.Errorf("finishing the move did %+v", plan)
	}
	if _, err := os.Stat(f.ControlsPath()); !errors.Is(err, os.ErrNotExist) {
		t.Error("the files are still there")
	}
}

// What is decided in the register stands when a file says otherwise, and is
// said; what is new in a file moves on its own.
func TestWhatTheRegisterSaysStands(t *testing.T) {
	b := newBench(t)
	f := b.filed(t)
	must(b.Move(dana, said()))
	b.clock.forward(time.Hour)
	if _, _, err := b.MapControl(lee, Judgement{Control: "SEC-02", Framework: "soc2", Ref: "CC8.1", Relation: "intersects-with",
		Why: "only some of it", Remainder: "emergency changes"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.ControlsPath(), []byte(`[{"id":"SEC-01","name":"Something else","cadence":"daily"},
		{"id":"SEC-04","name":"Logs are kept","cadence":"continuous","owner":"dana"},
		{"id":"SEC-04","name":"Logs are kept, twice","cadence":"continuous","owner":"dana"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.RequirementsPath(), []byte(`{"framework":"SOC2","id":"CC6.1","title":"Another title"}`+"\n"+
		`{"framework":"SOC2","id":"CC7.2","title":"`+strings.Repeat("Anomalies are looked for. ", 20)+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	newer := filedMappings()[2]
	newer.Rationale, newer.At = "an older judgement in the file", day(3)
	if err := f.AddMapping(newer); err != nil {
		t.Fatal(err)
	}
	later := filedMappings()[1]
	later.Rationale, later.At = "somebody judged it again in the file", b.clock.now().Add(time.Hour)
	if err := f.AddMapping(later); err != nil {
		t.Fatal(err)
	}
	plan := must(b.Move(dana, said()))
	if plan.Controls != 1 || plan.Requirements != 1 || plan.Mappings != 1 {
		t.Errorf("moved %+v", plan)
	}
	stands := strings.Join(plan.Stands, "\n")
	for _, want := range []string{"the control SEC-01 says otherwise", "declares the control SEC-04 more than once", `soc2:CC6.1 is "Logical access is controlled" in the register`,
		"SEC-02 to SOC2:CC8.1 was judged again in the register since"} {
		if !strings.Contains(stands, want) {
			t.Errorf("what stands does not say %q:\n%s", want, stands)
		}
	}
	k := b.book(t)
	for _, m := range crosswalk.Latest(must(k.Mappings())) {
		if m.Control == "SEC-02" && m.Requirement == "soc2:CC8.1" && (m.Rationale != "only some of it" || m.By != "lee") ||
			m.Control == "SEC-01" && m.Rationale != later.Rationale {
			t.Errorf("%s to %s stands as %q by %s", m.Control, m.Requirement, m.Rationale, m.By)
		}
	}
	for _, c := range must(k.Controls()) {
		if c.ID == "SEC-01" && c.Name != "Accounts are reviewed" || c.ID == "SEC-04" && c.Name != "Logs are kept" {
			t.Errorf("%s is %q", c.ID, c.Name)
		}
	}
	for _, q := range must(k.Requirements()) {
		if q.ID == "CC7.2" && (len(q.Title) > register.MaxLabel || !strings.HasSuffix(q.Title, "…")) {
			t.Errorf("a long title is %q", q.Title)
		}
	}
}

// Only a person moves people's statements, nothing moves while something
// is left to say, and a file that cannot be sealed moves nothing.
func TestAMoveIsAPersonsAndWhole(t *testing.T) {
	b := newBench(t)
	b.filed(t)
	before := tree(t, b.Reg.Store.Root())
	for _, who := range []register.Actor{importer, model} {
		if _, err := b.Move(who, said()); !errors.Is(err, register.ErrModel) {
			t.Errorf("%s moving the files was answered %v", who.Name, err)
		}
	}
	plan, err := b.Move(dana, MoveAsk{BuiltIn: builtIn, Domains: map[string]register.Domain{"SEC-01": "identity"}, Owner: "lee"})
	if !errors.Is(err, ErrNeeds) || len(plan.Needs) != 1 || !strings.Contains(plan.Needs[0], "SEC-02, SEC-03 are about") {
		t.Errorf("a move with something left to say was answered %v, %+v", err, plan)
	}
	refused := dana
	refused.May = func(auth.Action, string) error { return errors.New("not yours") }
	if _, err := b.Move(refused, said()); err == nil {
		t.Error("somebody who may not write the register moved the files")
	}
	after := tree(t, b.Reg.Store.Root())
	for _, line := range strings.Split(before, "\n") {
		if !strings.Contains(after, line) {
			t.Errorf("a refused move changed %s", line)
		}
	}
	if b.Reg.Head() != "" {
		t.Error("a refused move wrote the register")
	}
}

// Somebody the files name asks to be erased: the sealed file that names
// them goes, with the words that do, and that a control operated stays.
func TestErasingSomebodyReachesTheSealedFile(t *testing.T) {
	b := newBench(t)
	b.filed(t)
	plan := must(b.Move(dana, said()))
	entries := must(b.Reg.Side().About(string(dana.Subject)))
	has := func(d string) bool {
		return slices.ContainsFunc(entries, func(e side.Entry) bool { return e.Digest == d })
	}
	for _, f := range plan.Files {
		if want := f.Name != "requirements.jsonl"; has(string(f.Digest)) != want {
			t.Errorf("an erasure of dana reaches %s: %v", f.Name, !want)
		}
	}
	if !has(string(TextOf(filedEvidence()[0].What))) || has(string(TextOf(filedEvidence()[1].What))) {
		t.Error("an erasure of dana reaches the words that name them, and no others")
	}
	if err := b.Reg.Side().EraseEntries(entries, "consent-withdrawn"); err != nil {
		t.Fatal(err)
	}
	if err := b.Reg.Side().EraseSubject(string(dana.Subject), "consent-withdrawn"); err != nil {
		t.Fatal(err)
	}
	k := b.book(t)
	n := 0
	for _, e := range must(k.Evidence()) {
		if e.Control == "SEC-01" {
			n++
			if e.By != "" || strings.Contains(e.What, "dana") || e.Outcome != assurance.Operated {
				t.Errorf("after the erasure it reads %+v", e)
			}
		}
	}
	if n != 2 || must(k.Controls())[0].Owner != "" {
		t.Errorf("%d pieces of evidence, and the controls are %+v", n, must(k.Controls()))
	}
}

// What a plan says reads as a sentence, however many it names.
func TestAPlanNamesWhatItIsAbout(t *testing.T) {
	names := strings.Fields("a b c d e f g h i j k l")
	for n, want := range map[int]string{1: "a is", 2: "a, b are", 10: "a, b, c, d, e, f, g, h, i, j are",
		12: "a, b, c, d, e, f, g, h, i, j and 2 more are"} {
		if got := listed(names[:n], "is", "are"); got != want {
			t.Errorf("%d: %q", n, got)
		}
	}
}

// Two frameworks that would be filed under one name wait for a person to
// say what one of them is called, and saying so for either is enough.
func TestTwoFrameworksNeedTwoNames(t *testing.T) {
	b := newBench(t)
	f := b.filed(t)
	body := string(must(os.ReadFile(f.RequirementsPath()))) + `{"framework":"SOC 2","id":"CC6.1","title":"Another edition","family":"CC6"}` + "\n" +
		`{"framework":"soc-2","id":"CC6.2","title":"A third spelling","family":"CC6"}` + "\n"
	if err := os.WriteFile(f.RequirementsPath(), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	plan := must(b.PlanMove(dana, said()))
	if len(plan.Needs) != 1 || !strings.Contains(plan.Needs[0], "SOC 2 and soc-2 would both be called soc-2") {
		t.Fatalf("it needs %q", plan.Needs)
	}
	for _, name := range []string{"SOC 2", "soc-2"} {
		ask := said()
		ask.Frameworks = map[string]string{name: "soc2-2022"}
		if plan := must(b.PlanMove(dana, ask)); len(plan.Needs) != 0 || plan.Requirements != 4 || plan.Frameworks[name] != "soc2-2022" {
			t.Errorf("with %s named: %+v", name, plan)
		}
	}
}

// A control the register holds stands, and the plan says so whichever part
// of it the file says otherwise, and says nothing when they agree.
func TestAnyPartOfAControlSaidOtherwiseIsNamed(t *testing.T) {
	b := newBench(t)
	f := b.filed(t)
	must(b.Move(dana, said()))
	for body, differs := range map[string]bool{
		`{"id":"SEC-02","name":"Changes are approved","cadence":"continuous","owner":"omar","entity":"acme-us","per_entity":true}`: false,
		`{"id":"SEC-02","name":"Changes are looked at","cadence":"continuous","entity":"acme-us","per_entity":true}`:               true,
		`{"id":"SEC-02","name":"Changes are approved","cadence":"daily","entity":"acme-us","per_entity":true}`:                     true,
		`{"id":"SEC-02","name":"Changes are approved","cadence":"continuous","entity":"acme-de","per_entity":true}`:                true,
		`{"id":"SEC-02","name":"Changes are approved","cadence":"continuous","entity":"acme-us"}`:                                  true,
	} {
		if err := os.WriteFile(f.ControlsPath(), []byte("["+body+"]"), 0o600); err != nil {
			t.Fatal(err)
		}
		plan := must(b.PlanMove(dana, said()))
		if said := len(plan.Stands) == 1; said != differs || plan.Controls != 0 || plan.Held != 1 {
			t.Errorf("%s: %+v", body, plan)
		}
	}
}

// A file nothing moves from is left byte for byte as it is, one that is
// not there is not in the plan, and a line the register refuses stays in
// its file as the line it was.
func TestWhatDoesNotMoveIsNotTouched(t *testing.T) {
	b := newBench(t)
	f := b.filed(t)
	for _, p := range []string{f.MappingsPath(), f.ControlsPath()} {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	bad := `{"framework":"SOC2","id":"` + strings.Repeat("9", register.MaxLabel+1) + `","title":"A clause nobody could cite"}`
	kept := "# a note somebody left\n" + string(must(os.ReadFile(f.EvidencePath())))
	for p, body := range map[string]string{f.EvidencePath(): kept, f.RequirementsPath(): filedRequirements + bad + "\n"} {
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	plan := must(b.Move(dana, said()))
	var files []string
	for _, m := range plan.Files {
		files = append(files, m.Name)
	}
	if strings.Join(files, " ") != "requirements.jsonl evidence.jsonl" || plan.Requirements != 2 || plan.Evidence != 0 {
		t.Errorf("moved %+v", plan)
	}
	if got := string(must(os.ReadFile(f.EvidencePath()))); got != kept {
		t.Errorf("the evidence file is now\n%s", got)
	}
	if got := string(must(os.ReadFile(f.RequirementsPath()))); got != bad+"\n" {
		t.Errorf("the requirements file is now\n%s", got)
	}
}
