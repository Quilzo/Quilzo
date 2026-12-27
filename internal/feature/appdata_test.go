// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/memberdata"
)

const teamDraft = `{"name":"team-tasks","title":"Team tasks","purpose":"A board the team keeps its work on.",
 "app_data":[{"name":"tasks","title":"Tasks","seen_by":"members","private":["note"],"members_change":["status"],
   "staff_change":["agreed"],"named":true,"purpose":"to plan the work","basis":"contract","notice":"Your team sees what you add.",
   "fields":[{"name":"what","label":"What","kind":"line","required":true},
     {"name":"status","label":"Status","kind":"choice","choices":["To do","Doing","Done"]},
     {"name":"due","label":"Due","kind":"date"},{"name":"note","label":"Private note","kind":"para"},
     {"name":"summary","label":"Summary","kind":"para"},{"name":"agreed","label":"Agreed","kind":"choice","choices":["Yes","No"]},
     {"name":"key","label":"Door code","kind":"line","sensitive":true}]}],
 "pages":[{"name":"board","body":{"title":"Board","members_only":true,"sections":[
   {"app_data":{"name":"tasks","view":"board","group":"status"}}]}}],
 "jobs":[{"name":"summarise","does":"Sums up each new task.","goal":"Read it and fill in summary.",
   "when":{"on":"app data","of":"tasks"},"sets_app_data":{"tasks":["summary"]}}]}`

func whatChecks(t *testing.T, p *Package) {
	t.Helper()
	if err := p.Validate(Checks{Agent: func(m agent.Manifest) error { return nil }}); err != nil {
		t.Fatal(err)
	}
}

func TestADraftSaysWhatPeopleKeepInAnApp(t *testing.T) {
	kinds := map[string]bool{"app_data": true}
	p, notes, err := ReadDraft(teamDraft, kinds, "dana", "a team board", "m", time.Now(), Around{})
	if err != nil || len(notes) > 0 {
		t.Fatal(err, notes)
	}
	whatChecks(t, p)
	if len(p.AppData) != 1 || p.Accounts != AccountsInvite {
		t.Fatalf("app data %+v, accounts %q: people who see each other's work are let in", p.AppData, p.Accounts)
	}
	c := &p.AppData[0]
	may := func(who memberdata.Who, does string) string { return strings.Join(c.FieldsFor(who, does), " ") }
	owner, member, staff := memberdata.Who{Kind: memberdata.Owner}, memberdata.Who{Kind: memberdata.Member}, memberdata.Who{Kind: memberdata.Staff}
	job := memberdata.Who{Kind: memberdata.Agent, Name: "summarise"}
	for _, x := range [][3]string{
		{"the writer reads", may(owner, memberdata.Read), "what status due note summary agreed key"},
		{"the writer writes", may(owner, memberdata.Create), "what status due note key"},
		{"the team reads", may(member, memberdata.Read), "what status due summary agreed"},
		{"the team changes", may(member, memberdata.Change), "status"},
		{"staff set", may(staff, memberdata.Change), "agreed"},
		{"the job reads", may(job, memberdata.Read), "what status due note summary agreed"},
		{"the job fills in", may(job, memberdata.Change), "summary"},
	} {
		if x[1] != x[2] {
			t.Errorf("%s %q, not %q", x[0], x[1], x[2])
		}
	}
	if !c.UntilErased || !c.OwnerDeletes() || !c.Signed || c.Shared(false) != nil {
		t.Errorf("%+v", c)
	}
	m := p.Agents[0]
	if got, held := m.Only("member_record_set", "collection"); !held || !slices.Equal(got, []string{"tasks"}) ||
		!m.ReadsOne("member_records") || m.ReadsMany("member_records") {
		t.Errorf("the job is held to %v: %+v", got, m)
	}

	card := p.MakeCard()
	text, _ := json.Marshal(card)
	for _, w := range []string{"Other people with an account here can see “What”, “Status”, “Due”, “Summary” and “Agreed”.",
		"Other people with an account can change “Status”.", "Your staff set “Agreed”.", "until they delete it",
		"The job summarise reads", "and fills in summary.", "for people you invite", "fills in some of it in tasks"} {
		if !strings.Contains(string(text), w) {
			t.Errorf("the card does not say %q:\n%s", w, text)
		}
	}
	if card.Approvers != 2 {
		t.Errorf("one person alone may put it in: %v", card.Because)
	}
	if p.Block(Ref{"app-data", "tasks"}) == nil || !slices.Contains(p.Refs(), Ref{"app-data", "tasks"}) {
		t.Error("the plan does not know it")
	}
	// The same package read again is the same package.
	raw, _ := json.Marshal(p)
	if q, err := Decode(strings.NewReader(string(raw))); err != nil {
		t.Error(err)
	} else if a, _ := p.Digest(); a == "" {
		t.Error("no digest")
	} else if b, _ := q.Digest(); a != b {
		t.Error("read again it is another package")
	}
}

// An app may keep pictures and papers: who sees one is who sees its field,
// and no job sets one.
func TestADraftMayAskForPicturesAndPapers(t *testing.T) {
	kinds := map[string]bool{"app_data": true}
	const at = `{"name":"key",`
	with := func(accept string) string {
		return strings.Replace(teamDraft, at, `{"name":"photo","label":"Photo","kind":"file","accept":`+accept+`},`+at, 1)
	}
	if !strings.Contains(teamDraft, at) {
		t.Fatal("the draft has no such field to put one before")
	}
	p, _, err := ReadDraft(with(`["image","document"]`), kinds, "dana", "x", "m", time.Now(), Around{})
	if err != nil {
		t.Fatal(err)
	}
	whatChecks(t, p)
	c := &p.AppData[0]
	if !c.HasFiles() || !slices.Contains(c.Shared(true), "photo") || !slices.Contains(c.FieldsFor(memberdata.Who{Kind: memberdata.Owner}, memberdata.Create), "photo") {
		t.Errorf("the picture is not everybody's to see and its writer's to send: %+v", c.Rules)
	}
	if text, _ := json.Marshal(p.MakeCard()); !strings.Contains(string(text), "“Photo”") {
		t.Errorf("the card does not say who sees it: %s", text)
	}
	if _, _, err = ReadDraft(with(`["programs"]`), kinds, "dana", "x", "m", time.Now(), Around{}); err == nil {
		t.Error("a field that takes programs was taken")
	}
	set := strings.Replace(with(`["image"]`), `"sets_app_data":{"tasks":["summary"]}`, `"sets_app_data":{"tasks":["photo"]}`, 1)
	if p, _, err = ReadDraft(set, kinds, "dana", "x", "m", time.Now(), Around{}); err == nil {
		err = p.Validate(Checks{Agent: func(agent.Manifest) error { return nil }})
	}
	if err == nil || !strings.Contains(err.Error(), "photo") {
		t.Errorf("a job that sets a picture: %v", err)
	}
}

func TestADraftOfAppDataThatCannotWorkIsSaid(t *testing.T) {
	kinds := map[string]bool{"app_data": true}
	for why, x := range map[string][2]string{
		"names no field":         {`"private":["note"]`, `"private":["nothing"]`},
		"they do not see":        {`"members_change":["status"]`, `"members_change":["note"]`},
		"there is none":          {`{"app_data":{"name":"tasks"`, `{"app_data":{"name":"chores"`},
		"a board of tasks":       {`"group":"status"`, `"group":"due"`},
		"not a field it may":     {`"sets_app_data":{"tasks":["summary"]}`, `"sets_app_data":{"tasks":["key"]}`},
		"no app data called":     {`"when":{"on":"app data","of":"tasks"}`, `"when":{"on":"app data","of":"chores"}`},
		`"nobody", "members" or`: {`"seen_by":"members"`, `"seen_by":"friends"`},
	} {
		want := strings.NewReplacer("names no field", "which is not one of its fields", "they do not see", "other people do not see").Replace(why)
		if !strings.Contains(teamDraft, x[0]) {
			t.Fatalf("%q is not in the draft", x[0])
		}
		_, _, err := ReadDraft(strings.Replace(teamDraft, x[0], x[1], 1), kinds, "dana", "x", "m", time.Now(), Around{})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	// No package gives its data to an agent that does not come with it.
	p, _, err := ReadDraft(teamDraft, kinds, "dana", "x", "m", time.Now(), Around{})
	if err != nil {
		t.Fatal(err)
	}
	for _, who := range []string{"agent:somebody", "token:theirs"} {
		q := *p
		q.AppData = []memberdata.Collection{p.AppData[0]}
		q.AppData[0].Rules = append(slices.Clone(p.AppData[0].Rules), memberdata.Rule{Who: who, May: memberdata.Read, Fields: []string{"what"}})
		if err := q.Validate(Checks{}); err == nil || !strings.Contains(err.Error(), "no agent but its own") {
			t.Errorf("%s: %v", who, err)
		}
	}
}

// What a site has is added to, and nothing people wrote is lost when the
// addition goes.
func TestAnAppIsAddedToALittleAtATime(t *testing.T) {
	kinds := map[string]bool{"app_data": true}
	base, _, err := ReadDraft(teamDraft, kinds, "dana", "x", "m", time.Now(), Around{})
	if err != nil {
		t.Fatal(err)
	}
	have := Around{AppData: base.AppData}
	more := `{"name":"priorities","title":"Priorities","purpose":"How urgent each task is.",
	 "app_data":[{"name":"tasks","fields":[{"name":"what","label":"What","kind":"line"},
	   {"name":"urgent","label":"Urgent","kind":"choice","choices":["Yes","No"],"required":true}],"members_change":["status","urgent"]}],
	 "jobs":[{"name":"chase","does":"Drafts a nudge.","goal":"Look.","when":{"every":"day","at":"08:00"},
	   "reads_app_data":["tasks"],"sets_app_data":{"tasks":["urgent"]}}]}`
	p, _, err := ReadDraft(more, kinds, "dana", "x", "m", time.Now(), have)
	if err != nil {
		t.Fatal(err)
	}
	whatChecks(t, p)
	if len(p.AppData) != 0 || len(p.AppParts) != 1 || p.Accounts != "" {
		t.Fatalf("%+v %+v %q", p.AppData, p.AppParts, p.Accounts)
	}
	part := p.AppParts[0]
	if len(part.Fields) != 1 || part.Fields[0].Name != "urgent" || part.Fields[0].Required {
		t.Errorf("it adds %+v", part.Fields)
	}
	with, err := part.With(base.AppData[0])
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(with.FieldsFor(memberdata.Who{Kind: memberdata.Member}, memberdata.Change), " "); got != "status urgent" {
		t.Errorf("the team changes %s", got)
	}
	if got := with.FieldsFor(memberdata.Who{Kind: memberdata.Agent, Name: "chase"}, memberdata.Change); !slices.Equal(got, []string{"urgent"}) {
		t.Errorf("the job fills in %v", got)
	}
	if !p.Agents[0].ReadsMany("member_records") {
		t.Error("a job that looks at everybody's is taken for one that reads one")
	}
	same := func(a, b memberdata.Collection) bool {
		x, _ := json.Marshal(a)
		y, _ := json.Marshal(b)
		return string(x) == string(y)
	}
	if out := part.Without(with, nil); !same(out, base.AppData[0]) {
		t.Errorf("taken out again it is\n%+v, and was\n%+v", out, base.AppData[0])
	}
	kept := part.Without(with, func(f string) bool { return f == "urgent" })
	if _, there := kept.Field("urgent"); !there || kept.Validate() != nil {
		t.Error("what somebody wrote in it went with the addition")
	}
	if kept.Allows(memberdata.Who{Kind: memberdata.Agent, Name: "chase"}, memberdata.Read) {
		t.Error("its job still reads them")
	}
	// What people wrote is not made another kind.
	if _, _, err := ReadDraft(strings.Replace(more, `"label":"What","kind":"line"`, `"label":"What","kind":"number"`, 1), kinds, "d", "x", "m",
		time.Now(), have); err == nil || !strings.Contains(err.Error(), "is not made number") {
		t.Errorf("%v", err)
	}
}

func TestABuiltSiteCanBeAnApp(t *testing.T) {
	b := SiteBrief{Name: "Allotment", Description: "a site where our allotment club keeps its jobs"}
	start, err := BuildSite(b, "dana", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(start)
	var d map[string]any
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	var app map[string]any
	if err := json.Unmarshal([]byte(teamDraft), &app); err != nil {
		t.Fatal(err)
	}
	d["app_data"], d["jobs"], d["accounts"] = app["app_data"], app["jobs"], "invite"
	d["pages"] = append(d["pages"].([]any), map[string]any{"name": "board", "body": map[string]any{"title": "Board",
		"sections": []any{map[string]any{"app_data": map[string]any{"name": "tasks", "view": "board", "group": "status"}},
			map[string]any{"app_data": map[string]any{"name": "nothing"}}}}})
	answer, _ := json.Marshal(d)
	p, notes, err := ReadSiteDraft(string(answer), b, start, "dana", "m", time.Now(), Around{})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.AppData) != 1 || len(p.Agents) != 1 || p.Accounts != AccountsInvite {
		t.Fatalf("%d of app data, %d jobs, accounts %q: %v", len(p.AppData), len(p.Agents), p.Accounts, notes)
	}
	if n := strings.Join(notes, "\n"); !strings.Contains(n, `app data "nothing", and there is none`) {
		t.Errorf("a part of a page that shows nothing is not said: %s", n)
	}
	for _, pg := range p.Pages {
		body, _ := json.Marshal(pg.Body)
		switch pg.Name {
		case "board":
			if got := sectionsOf(pg.Body, "app_data"); len(got) != 1 || got[0]["name"] != "tasks" {
				t.Errorf("the board shows %v", got)
			}
		case "privacy":
			for _, w := range []string{"Tasks: when you are signed in you can add what, status, due", "Your name is shown with it",
				"An account is a name and a passkey"} {
				if !strings.Contains(string(body), w) {
					t.Errorf("the privacy page does not say %q:\n%s", w, body)
				}
			}
		}
	}
	whatChecks(t, p)
}

// A drafted field that is asked for as sensitive stays between its writer
// and the staff.
func TestASensitiveFieldIsNotShared(t *testing.T) {
	c, err := AppDraft{Name: "keys", SeenBy: "everybody", Review: true, Fields: []form.Field{
		{Name: "what", Label: "What", Kind: form.Line}, {Name: "code", Label: "Code", Kind: form.Line, Sensitive: true}}}.collection()
	if err != nil || c.Validate() != nil {
		t.Fatal(err, c.Validate())
	}
	if got := c.Shared(true); !slices.Equal(got, []string{"what"}) || !c.Review || c.Title != "Keys" {
		t.Errorf("%v %+v", got, c)
	}
}

// An app is what it is for and nothing else: asked for a board, the builder
// put a contact page and a question box beside it.
func TestAnAppIsStartedAsAnAppAndNothingElse(t *testing.T) {
	brief := SiteBrief{Name: "Shed", Description: "A board where our team keeps its tasks"}
	start, err := BuildSite(brief, "dana", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	whatChecks(t, start)
	names := func(p *Package) string {
		var out []string
		for _, pg := range p.Pages {
			out = append(out, pg.Name)
		}
		return strings.Join(out, " ")
	}
	if got := names(start); got != "index privacy" || len(start.Forms)+len(start.Chatbots) != 0 {
		t.Fatalf("pages %s, %d forms, %d chatbots", got, len(start.Forms), len(start.Chatbots))
	}
	if len(start.AppData) != 1 || start.Accounts != AccountsInvite || len(start.AppData[0].Shared(false)) != 0 {
		t.Fatalf("a team's board is for those it is shared with: %+v, accounts %q", start.AppData, start.Accounts)
	}
	privacy, _ := json.Marshal(start.Pages[1].Body)
	if s := string(privacy); strings.Contains(s, "contact form") || !strings.Contains(s, "[[an email address people can reach you at]]") {
		t.Errorf("who to write to is not said: %s", s)
	}
	for _, m := range start.Menus {
		for _, it := range m.Items {
			if it.Target == "contact" {
				t.Errorf("the %s menu points at a contact page there is not", m.Name)
			}
		}
	}

	// A model is shown what people keep in it the way it is to write it, and
	// what it writes back unchanged is the same app.
	request, err := SiteRequest(brief, start)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(request, `"seen_by": "members"`) || strings.Contains(request, `"rules"`) {
		t.Errorf("the start is not shown as a model writes one:\n%s", request)
	}
	same, notes, err := ReadSiteDraft(request[strings.Index(request, "{"):], brief, start, "dana", "m", time.Now(), Around{})
	if err != nil || len(notes) != 0 {
		t.Fatal(err, notes)
	}
	if a, b := start.AppData, same.AppData; !reflect.DeepEqual(a, b) || names(same) != "index privacy" || len(same.Chatbots) != 0 {
		t.Errorf("written back, it is %s with\n%+v\nand was\n%+v", names(same), b, a)
	}
	whatChecks(t, same)

	// What a model names otherwise is the home page all the same.
	p, notes, err := ReadSiteDraft(teamDraft, brief, start, "dana", "m", time.Now(), Around{})
	if err != nil {
		t.Fatal(err)
	}
	if got := names(p); got != "index privacy" || len(sectionsOf(p.Pages[0].Body, "app_data")) != 1 || len(p.Agents) != 1 {
		t.Errorf("pages %s, %d jobs: %v", got, len(p.Agents), notes)
	}
	whatChecks(t, p)

	// One whose pages were left out has the start's, and what they show.
	p, _, err = ReadSiteDraft(`{"name":"x","title":"X","purpose":"x"}`, brief, start, "dana", "m", time.Now(), Around{})
	if err != nil {
		t.Fatal(err)
	}
	if names(p) != "index privacy" || len(p.AppData) != 1 || p.Accounts != AccountsInvite {
		t.Errorf("pages %s, app data %+v, accounts %q", names(p), p.AppData, p.Accounts)
	}
	whatChecks(t, p)

	// And a website that also keeps something is still a website.
	shop := SiteBrief{Name: "Hart's", Description: "A bakery in Leeds"}
	site, err := BuildSite(shop, "dana", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(site)
	p, _, err = ReadSiteDraft(string(raw), shop, site, "dana", "m", time.Now(), Around{})
	if err != nil || !hasPage(p, "contact") || len(p.Chatbots) != 1 || len(p.Chatbots[0].Actions) != 1 {
		t.Errorf("%v: %s, %+v", err, names(p), p.Chatbots)
	}
}

// What a model is shown of app data comes back as what it was.
func TestAppDataIsShownAsItWasWritten(t *testing.T) {
	for _, d := range []AppDraft{
		{Name: "a", SeenBy: "everybody", Review: true, Named: true, Private: []string{"note"}, KeepDays: 40},
		{Name: "a", SeenBy: "members", MembersChange: []string{"what"}, StaffChange: []string{"said"}, Named: true},
		{Name: "a", SeenBy: "nobody", StaffChange: []string{"said"}},
		{Name: "a", SeenBy: "nobody", Named: true, History: true, AddedBy: "roles", Roles: []RoleDraft{
			{Role: "crew", Read: []string{"what", "note"}, Change: []string{"note"}, Add: true}, {Role: "site-manager", Read: []string{"what", "said"}, Decide: []string{"said"}}}},
	} {
		d.Fields = []form.Field{{Name: "what", Label: "What", Kind: form.Line, Required: true}, {Name: "note", Label: "Note", Kind: form.Para},
			{Name: "said", Label: "Said", Kind: form.Line}, {Name: "code", Label: "Code", Kind: form.Line, Sensitive: true}}
		c, err := d.collection()
		if err != nil {
			t.Fatal(err)
		}
		again, err := asDrafted(&c).collection()
		if err != nil || !reflect.DeepEqual(c, again) {
			t.Errorf("%s: %v\n%+v\nis read back as\n%+v", d.SeenBy, err, c, again)
		}
	}
}

// crewDraft is an app of two kinds of thing, where one belongs to the other,
// somebody with a role starts one and somebody with a role decides the other.
const crewDraft = `{"name":"crew-hours","title":"Crew hours","purpose":"Hours the crew keep on each job.",
 "app_data":[{"name":"jobs","title":"Jobs","seen_by":"nobody","added_by":"roles","purpose":"to plan the work","basis":"contract",
     "fields":[{"name":"name","label":"Name","kind":"line","required":true},{"name":"price","label":"Price","kind":"number"}],
     "roles":[{"role":"Manager","add":true},{"role":"crew","read":["name"]}]},
   {"name":"hours","title":"Hours","seen_by":"nobody","history":true,"purpose":"to pay you","basis":"contract",
     "fields":[{"name":"job","label":"Job","kind":"record","in":"jobs","required":true},{"name":"worked","label":"Hours","kind":"number"},
       {"name":"decision","label":"Decision","kind":"choice","choices":["Approved","Declined"]}],
     "roles":[{"role":"manager","decide":["decision"]}]}],
 "pages":[{"name":"jobs","body":{"title":"Jobs","members_only":true,"sections":[{"app_data":{"name":"jobs"}}]}},
   {"name":"hours","body":{"title":"Hours","members_only":true,"sections":[{"app_data":{"name":"hours"}},
     {"app_data":{"name":"hours","view":"bars","group":"job","figures":[{"label":"Hours","show":"sum","of":"worked"}]}}]}}]}`

func TestADraftMayBeForATeam(t *testing.T) {
	kinds := map[string]bool{"app_data": true}
	p, notes, err := ReadDraft(crewDraft, kinds, "dana", "hours for a crew", "m", time.Now(), Around{})
	if err != nil || len(notes) > 0 {
		t.Fatal(err, notes)
	}
	whatChecks(t, p)
	jobs, hours := &p.AppData[0], &p.AppData[1]
	role := func(c *memberdata.Collection, name, may string) string {
		return strings.Join(c.FieldsFor(memberdata.Who{Kind: memberdata.Role, Name: name}, may), " ")
	}
	for _, x := range [][3]string{
		{"anybody starts a job with", strings.Join(jobs.FieldsFor(memberdata.Who{Kind: memberdata.Owner}, memberdata.Create), " "), ""},
		{"a manager starts one with", role(jobs, "manager", memberdata.Create), "name price"},
		{"the crew read of a job", role(jobs, "crew", memberdata.Read), "name"},
		{"the crew write", strings.Join(hours.FieldsFor(memberdata.Who{Kind: memberdata.Owner}, memberdata.Create), " "), "job worked"},
		{"a manager reads of the hours", role(hours, "manager", memberdata.Read), "job worked decision"},
		{"a manager decides", role(hours, "manager", memberdata.Approve), "decision"},
	} {
		if x[1] != x[2] {
			t.Errorf("%s %q, not %q", x[0], x[1], x[2])
		}
	}
	if !hours.History || jobs.History || p.Accounts != AccountsInvite {
		t.Errorf("history %v and %v, accounts %q", hours.History, jobs.History, p.Accounts)
	}
	text, _ := json.Marshal(p.MakeCard())
	for _, w := range []string{"people with the role manager keep “Name” and “Price”", "People with the role crew can see “Name”.",
		"decide “Decision”, never on their own", "“Job” says which of jobs it belongs to"} {
		if !strings.Contains(string(text), w) {
			t.Errorf("the card does not say %q:\n%s", w, text)
		}
	}
	for _, x := range [][3]string{
		{`"in":"jobs"`, `"in":"clients"`, "there is no app data called that"},
		{`"decide":["decision"]`, `"decide":["verdict"]`, "not one of its fields"},
		{`"role":"Manager","add":true`, `"role":"Manager"`, "no role says add"},
		{`"role":"Manager"`, `"role":"<b>"`, "not a usable role"},
		{`"added_by":"roles"`, `"added_by":"nobody"`, "added_by is"},
	} {
		if _, _, err := ReadDraft(strings.Replace(crewDraft, x[0], x[1], 1), kinds, "d", "x", "m", time.Now(), Around{}); err == nil || !strings.Contains(err.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], err)
		}
	}
}

// What a site has is given a role that decides, a history and something to
// belong to, and is as it was once they are taken out.
// Work away from a desk: what a model means by a kind is an ordinary field,
// and what waits on somebody's phone is said on the card.
func TestADraftMayBeForAPhoneInTheHand(t *testing.T) {
	kinds := map[string]bool{"app_data": true}
	draft := `{"name":"checks","title":"Checks","purpose":"Record checks of machines.",
	 "app_data":[{"name":"checks","title":"Checks","offline":true,"fields":[
	   {"name":"machine","label":"Machine","kind":"scan","required":true},
	   {"name":"at","label":"Where","kind":"place"},
	   {"name":"signed","label":"Signed","kind":"signature"}],
	  "notice":"We keep the check.","purpose":"to keep machines safe","basis":"contract"}],
	 "pages":[{"name":"checks","body":{"title":"Checks","sections":[{"app_data":{"name":"checks"}}]}}]}`
	p, _, err := ReadDraft(draft, kinds, "dana", "x", "m", time.Now(), Around{})
	if err != nil {
		t.Fatal(err)
	}
	whatChecks(t, p)
	c := p.AppData[0]
	if f := c.Fields; !c.Offline || f[0].Kind != form.Line || f[0].By != "scan" || f[1].By != "place" || f[2].Kind != form.File || f[2].By != "sign" {
		t.Errorf("%+v", c)
	}
	var card []string
	lines, _ := p.appLines()
	for _, l := range lines {
		card = append(card, l.Text)
	}
	for _, want := range []string{"waits on their own device", "is where somebody is"} {
		if !strings.Contains(strings.Join(card, "\n"), want) {
			t.Errorf("the card does not say %q:\n%s", want, strings.Join(card, "\n"))
		}
	}
	// And one there is already is given it.
	have := c
	have.Offline = false
	more, _, err := ReadDraft(`{"name":"no-signal","title":"No signal","purpose":"Checks are added in the basement.","app_data":[{"name":"checks","offline":true}]}`,
		kinds, "dana", "x", "m", time.Now(), Around{AppData: []memberdata.Collection{have}})
	if err != nil {
		t.Fatal(err)
	}
	if with, err := more.AppParts[0].With(have); err != nil || !with.Offline {
		t.Errorf("%v %+v", err, with)
	}
}

// An app that reminds people says so, is given to one there is, and is taken
// off it again whole.
func TestADraftMayRemindPeopleOfADay(t *testing.T) {
	kinds := map[string]bool{"app_data": true}
	fields := `[{"name":"what","label":"What","kind":"line"},{"name":"runs_out","label":"Runs out","kind":"date"},{"name":"stage","label":"Stage","kind":"choice","choices":["Valid","Replaced"]}]`
	p, _, err := ReadDraft(`{"name":"papers","title":"Papers","purpose":"Certificates.","app_data":[{"name":"papers","title":"Papers","fields":`+fields+`,
	  "notice":"Kept.","purpose":"to renew them in time","basis":"contract"}],"pages":[{"name":"papers","body":{"title":"Papers","sections":[{"app_data":{"name":"papers"}}]}}]}`,
		kinds, "dana", "x", "m", time.Now(), Around{})
	if err != nil {
		t.Fatal(err)
	}
	have := p.AppData[0]
	more, _, err := ReadDraft(`{"name":"nudge","title":"Reminders","purpose":"Nobody misses one.","app_data":[{"name":"papers","remind":{"on":"runs_out","before":30,"unless":{"stage":["Replaced"]}}}]}`,
		kinds, "dana", "x", "m", time.Now(), Around{AppData: p.AppData})
	if err != nil {
		t.Fatal(err)
	}
	whatChecks(t, more)
	lines, _ := more.appLines()
	if len(lines) == 0 || !strings.Contains(lines[0].Text, "30 days before") || !strings.Contains(lines[0].Text, "app.push") {
		t.Errorf("the card: %+v", lines)
	}
	with, err := more.AppParts[0].With(have)
	if err != nil || with.Remind == nil || with.Remind.Before != 30 {
		t.Fatalf("%v %+v", err, with.Remind)
	}
	if left := more.AppParts[0].Without(with, nil); left.Remind != nil {
		t.Errorf("taken off, it still reminds: %+v", left.Remind)
	}
	// A field it is about goes, and the rest of it stays sound.
	left := AppPart{Of: "papers", Fields: with.Fields[2:]}.Without(with, nil)
	if err := left.Validate(); err != nil || left.Remind == nil || len(left.Remind.Unless) != 0 || len(with.Remind.Unless) != 1 {
		t.Errorf("%v %+v", err, left.Remind)
	}
}

func TestATeamIsAddedToWhatThereIs(t *testing.T) {
	kinds := map[string]bool{"app_data": true}
	base, _, err := ReadDraft(teamDraft, kinds, "dana", "x", "m", time.Now(), Around{})
	if err != nil {
		t.Fatal(err)
	}
	more := `{"name":"sign-off","title":"Sign-off","purpose":"A lead signs off tasks.",
	 "app_data":[{"name":"clients","seen_by":"members","fields":[{"name":"name","label":"Name","kind":"line","required":true}]},
	   {"name":"tasks","history":true,"fields":[{"name":"client","label":"Client","kind":"record","in":"clients"},
	   {"name":"signed","label":"Signed off","kind":"choice","choices":["Yes","No"]}],"roles":[{"role":"lead","read":["what","note"],"decide":["signed"]}]}]}`
	p, _, err := ReadDraft(more, kinds, "dana", "x", "m", time.Now(), Around{AppData: base.AppData})
	if err != nil {
		t.Fatal(err)
	}
	whatChecks(t, p)
	part := p.AppParts[0]
	with, err := part.With(base.AppData[0])
	if err != nil {
		t.Fatal(err)
	}
	lead := memberdata.Who{Kind: memberdata.Role, Name: "lead"}
	if got := strings.Join(with.FieldsFor(lead, memberdata.Read), " "); got != "what note signed" || !with.Allows(lead, memberdata.Approve) || !with.History {
		t.Errorf("the lead reads %q: %+v", got, with)
	}
	if slices.Contains(with.Creatable(), "signed") {
		t.Error("whoever asks signs it off")
	}
	if kept := part.Without(with, func(string) bool { return true }); kept.Allows(lead, memberdata.Read) || kept.Validate() != nil {
		t.Errorf("taken out again, the lead still reads them: %v", kept.Validate())
	}
}
