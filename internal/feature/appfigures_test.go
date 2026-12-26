// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/memberdata"
)

const figuresDraft = `{"name":"readings","title":"River readings","purpose":"What each of us measures.",
 "app_data":[{"name":"readings","title":"Readings","seen_by":"nobody","private":[],"purpose":"to watch the river","notice":"Only you see yours.",
   "totals":{"seen_by":"everybody","fields":["level","place","added"],"smallest_group":6},
   "fields":[{"name":"taken","label":"Taken","kind":"date"},
     {"name":"place","label":"Place","kind":"choice","choices":["Bridge","Mill"]},
     {"name":"level","label":"Level","kind":"number","unit":"cm"},
     {"name":"usual","label":"Usual","kind":"number","unit":"cm"},
     {"name":"over","label":"Over the usual","kind":"formula","formula":"level - usual","unit":"cm","decimals":1,"required":true},
     {"name":"state","label":"State","formula":"if(over > 50, \"Flood\", \"Fine\")"}]}],
 "pages":[{"name":"river","body":{"title":"The river","sections":[
   {"app_data":{"name":"readings","view":"figures","figures":[{"label":"Highest","show":"highest","of":"over"}]}},
   {"app_data":{"name":"readings","view":"bars","group":"state"}},
   {"app_data":{"name":"readings","view":"line","group":"added","every":"week","show":"average","of":"level","whose":"totals"}}]}}]}`

func TestADraftHasFiguresAndWhatIsWorkedOut(t *testing.T) {
	kinds := map[string]bool{"app_data": true}
	p, notes, err := ReadDraft(figuresDraft, kinds, "dana", "a river", "m", time.Now(), Around{})
	if err != nil || len(notes) > 0 {
		t.Fatal(err, notes)
	}
	whatChecks(t, p)
	c := &p.AppData[0]
	owner := memberdata.Who{Kind: memberdata.Owner}
	if got := strings.Join(c.FieldsFor(owner, memberdata.Create), " "); got != "taken place level usual" {
		t.Errorf("the writer is asked for %s", got)
	}
	if got := strings.Join(c.FieldsFor(owner, memberdata.Read), " "); got != "taken place level usual over state" {
		t.Errorf("the writer reads %s", got)
	}
	if f, _ := c.Field("state"); f.Kind != form.Formula {
		t.Errorf("what has a formula is %q", f.Kind)
	}
	if got := strings.Join(c.Totalled(false), " "); got != "level place added" || c.Least() != 6 {
		t.Errorf("totals of %s, of %d", got, c.Least())
	}
	lines, why := p.appLines()
	card := ""
	for _, l := range lines {
		card += l.Text + "\n"
	}
	for _, want := range []string{"is worked out, as level - usual", "otal"} {
		if !strings.Contains(card, want) {
			t.Errorf("the card does not say %q:\n%s", want, card)
		}
	}
	if !slices.Contains(why, totalsAgain) {
		t.Errorf("showing totals to everybody is not said again: %v", why)
	}
	// What the model is told of it is what it wrote.
	if d := asDrafted(c); d.Totals == nil || d.Totals.SeenBy != "everybody" || d.Totals.Least != 6 {
		t.Errorf("it is told of totals as %+v", d.Totals)
	}
}

func TestAFigureThatCannotBeIsSaid(t *testing.T) {
	kinds := map[string]bool{"app_data": true}
	for _, x := range [][3]string{
		{`"formula":"level - usual"`, `"formula":"level - normal"`, "normal"},
		{`"formula":"level - usual"`, `"formula":"level - place"`, "place"},
		{`"formula":"level - usual"`, `"formula":"level -"`, "over cannot be worked out: the end is where a number, a field or a bracket should be"},
		{`"of":"over"`, `"of":"place"`, "place"},
		{`"group":"state"`, `"group":"level"`, "level"},
		{`"show":"highest"`, `"show":"median"`, "median"},
		{`"fields":["level","place","added"]`, `"fields":["place","added"]`, "level"},
		{`"fields":["level","place","added"]`, `"fields":["level","depth"]`, "depth"},
		{`"smallest_group":6`, `"smallest_group":2`, "between 3 and 1000"},
		{`"totals":{"seen_by":"everybody"`, `"totals":{"seen_by":"nobody"`, `"members" or "everybody"`},
		{`"show":"average","of":"level","whose"`, `"show":"lowest","of":"level","whose"`, "one person's own"},
	} {
		if !strings.Contains(figuresDraft, x[0]) {
			t.Fatalf("%q is not in the draft", x[0])
		}
		p, _, err := ReadDraft(strings.Replace(figuresDraft, x[0], x[1], 1), kinds, "dana", "x", "m", time.Now(), Around{})
		if err == nil {
			err = p.Validate(Checks{})
		}
		if err == nil || !strings.Contains(err.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], err)
		}
	}
}

// What is worked out from something others do not see is not shown to them
// either, whether it comes at once or later.
func TestWhatIsWorkedOutTellsNothingPrivate(t *testing.T) {
	kinds := map[string]bool{"app_data": true}
	shared := strings.NewReplacer(`"seen_by":"nobody","private":[]`, `"seen_by":"members","private":["usual"]`).Replace(figuresDraft)
	base, _, err := ReadDraft(shared, kinds, "dana", "x", "m", time.Now(), Around{})
	if err != nil {
		t.Fatal(err)
	}
	whatChecks(t, base)
	member := memberdata.Who{Kind: memberdata.Member}
	if got := strings.Join(base.AppData[0].FieldsFor(member, memberdata.Read), " "); got != "taken place level" {
		t.Errorf("others read %s", got)
	}
	more := `{"name":"more","title":"More","purpose":"More of it.","app_data":[{"name":"readings",
	  "totals":{"seen_by":"members","fields":["over"]},"fields":[
	  {"name":"metres","label":"Metres","kind":"formula","formula":"level / 100"},
	  {"name":"under","label":"Under","kind":"formula","formula":"usual - level"}]}]}`
	p, _, err := ReadDraft(more, kinds, "dana", "x", "m", time.Now(), Around{AppData: base.AppData})
	if err != nil {
		t.Fatal(err)
	}
	whatChecks(t, p)
	with, err := p.AppParts[0].With(base.AppData[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := with.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(with.FieldsFor(member, memberdata.Read), " "); got != "taken place level metres" {
		t.Errorf("others read %s", got)
	}
	if !slices.Contains(with.Totalled(true), "over") || slices.Contains(with.Totalled(false), "over") {
		t.Errorf("totals of %v, and for anybody %v", with.Totalled(true), with.Totalled(false))
	}
	without := p.AppParts[0].Without(with, func(string) bool { return true })
	if slices.Contains(without.Totalled(true), "over") {
		t.Error("the totals it brought stay when it is taken out")
	}
}
