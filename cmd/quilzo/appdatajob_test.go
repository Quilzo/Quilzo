// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/event"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/section"
)

const teamApp = `{"name":"team-tasks","title":"Team tasks","purpose":"A board the team keeps its work on.",
 "app_data":[{"name":"tasks","title":"Tasks","seen_by":"members","private":["note"],"members_change":["status"],"named":true,
   "purpose":"to plan the work","basis":"contract","notice":"Your team sees what you add.",
   "fields":[{"name":"what","label":"What","kind":"line","required":true},
     {"name":"status","label":"Status","kind":"choice","choices":["To do","Doing","Done"]},
     {"name":"note","label":"Private note","kind":"para"},{"name":"summary","label":"Summary","kind":"para"}]}],
 "pages":[{"name":"board","body":{"title":"Board","sections":[{"app_data":{"name":"tasks","view":"board","group":"status"}}]}}],
 "jobs":[{"name":"summarise","does":"Sums up each new task.","goal":"Read it and fill in summary.",
   "when":{"on":"app data","of":"tasks"},"sets_app_data":{"tasks":["summary"]}}]}`

const (
	anaID = "a1b2c3d4e5f60718a1b2c3d4e5f60718"
	boID  = "b1b2c3d4e5f60718a1b2c3d4e5f60718"
)

// installApp puts a drafted app in, as its administrator does.
func installApp(t *testing.T, root, draft string) (featureOutcome, error) {
	t.Helper()
	return putAppIn(t, root, appPackage(t, root, draft))
}

// appPackage is the package a draft makes for this site.
func appPackage(t *testing.T, root, draft string) *feature.Package {
	t.Helper()
	kinds := map[string]bool{}
	for _, k := range section.Kinds() {
		kinds[k.Name] = true
	}
	p, notes, err := feature.ReadDraft(draft, kinds, "dana", "x", "m", time.Now(), jobsAround(root))
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) > 0 {
		t.Errorf("left out: %v", notes)
	}
	if err := p.Validate(featureChecks(root)); err != nil {
		t.Fatal(err)
	}
	return p
}

func putAppIn(t *testing.T, root string, p *feature.Package) (featureOutcome, error) {
	t.Helper()
	body, _ := json.Marshal(p)
	o, err := requestFeature(root, p, body, asAdmin("dana"), false, false, nil)
	if err == nil && o.Waiting != nil {
		err = approveInstallAtConsole(root, o.Waiting.ID, asAdmin("sam"))
	}
	return o, err
}

func appStore(t *testing.T) string {
	t.Helper()
	root, _ := identityStore(t)
	if _, err := installApp(t, root, teamApp); err != nil {
		t.Fatal(err)
	}
	return root
}

func tasksOf(t *testing.T, root string) (*memberdata.Collection, *memberdata.Store) {
	t.Helper()
	_, c, err := memberCollection(root, "tasks")
	if err != nil {
		t.Fatal(err)
	}
	st, err := openMemberData(root)
	if err != nil {
		t.Fatal(err)
	}
	return c, st
}

func addTask(t *testing.T, root, owner string, values map[string]string) memberdata.Record {
	t.Helper()
	c, st := tasksOf(t, root)
	r, err := st.Create(c, owner, values)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// steppingModel is a model that says each of these in turn, with what it
// was sent. ID is the id the run was told.
func steppingModel(t *testing.T, says ...string) (asked func() string) {
	t.Helper()
	var mu sync.Mutex
	var all strings.Builder
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		all.Write(b)
		say := says[min(n, len(says)-1)]
		n++
		mu.Unlock()
		if _, after, ok := strings.Cut(string(b), `its id is \"`); ok && len(after) > 32 {
			say = strings.ReplaceAll(say, "ID", after[:32])
		}
		out, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{
			"message": map[string]any{"role": "assistant", "content": say}}}})
		w.Header().Set("Content-Type", "application/json")
		w.Write(out)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("QUILZO_MODEL_URL", srv.URL+"/v1")
	t.Setenv("QUILZO_MODEL", "stand-in")
	t.Setenv("QUILZO_MODEL_KEY", "")
	return func() string { mu.Lock(); defer mu.Unlock(); return all.String() }
}

// untried lets the site's jobs write without being tried first, which the
// trial's own tests are about.
func untried(t *testing.T, root string) {
	t.Helper()
	cfg, err := loadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Set("agents.earned_autonomy", "false", "a test", "dana"); err != nil {
		t.Fatal(err)
	}
	if err := saveConfig(root, cfg); err != nil {
		t.Fatal(err)
	}
}

// Somebody adds a task: the app's job reads that one and no other, fills in
// the one field it may, and its record keeps none of what was written.
func TestAnAppsJobFillsInWhatSomebodyAdded(t *testing.T) {
	root := appStore(t)
	cfg, _ := loadConfig(root)
	if membersMode(cfg) != "invite" {
		t.Errorf("the app needs accounts, for people let in, and the site has %q", membersMode(cfg))
	}
	untried(t, root)
	other := addTask(t, root, boID, map[string]string{"what": "Bo's own business", "status": "To do", "note": "BO-PRIVATE"})
	mine := addTask(t, root, anaID, map[string]string{"what": "Mend the gate", "status": "To do", "note": "The hinge is broken"})
	asked := steppingModel(t,
		`{"op":"member_records","input":{"collection":"tasks","id":"`+other.ID+`"}}`,
		`{"op":"member_records","input":{"collection":"tasks"}}`,
		`{"op":"member_record_set","input":{"collection":"tasks","id":"ID","fields":{"what":"Something else"}}}`,
		`{"op":"member_record_set","input":{"collection":"tasks","id":"`+other.ID+`","fields":{"summary":"x"}}}`,
		`{"op":"member_record_set","input":{"collection":"tasks","id":"ID","fields":{"summary":"The gate needs a hinge."}}}`,
		`{"op":"done","say":"Summed it up."}`)

	siteData := siteMemberData(root)
	siteData.Notify("added", "tasks", mine.ID)
	runs := runDue(t, root)
	if len(runs) != 1 || runs[0].About != "records:tasks/"+mine.ID {
		t.Fatalf("%d runs: %+v", len(runs), runs)
	}
	_, st := tasksOf(t, root)
	now, err := st.Get("tasks", mine.ID)
	if err != nil || now.Values["summary"] != "The gate needs a hinge." || now.Values["what"] != "Mend the gate" {
		t.Errorf("it is now %v, %v\n%s", now.Values, err, describeRun(runs[0].Trace))
	}
	if r, _ := st.Get("tasks", other.ID); r.Values["summary"] != "" {
		t.Error("it wrote in somebody else's")
	}
	if s := asked(); strings.Contains(s, "BO-PRIVATE") || strings.Contains(s, "Bo's own") || !strings.Contains(s, "The hinge is broken") {
		t.Error("the model was sent what the run is not about, or not what it is about")
	}
	kept, _ := os.ReadFile(filepath.Join(agentRunsDir(root), runs[0].ID+".json"))
	for _, w := range []string{"hinge is broken", "needs a hinge"} {
		if strings.Contains(string(kept), w) {
			t.Errorf("the run's record keeps %q", w)
		}
	}
	// What it wrote is an event other jobs may start from, and not itself.
	evs, _, err := adminEvents(root).Read(0, 100)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(evs, func(e event.Event) bool { return e.Type == event.MemberRecordChanged && e.Ref == mine.ID })
	if i < 0 || startsFrom("summarise", evs[i]) || !startsFrom("somebody-else", evs[i]) {
		t.Errorf("what it filled in is not said: %+v", evs)
	}
	// And the run cannot be done again once the task is gone.
	if _, err := st.Erase([]memberdata.Record{now}); err != nil {
		t.Fatal(err)
	}
	if err := messageStands(root, runs[0].About); err == nil {
		t.Error("a run may start again about a task that is gone")
	}
}

// Nobody but a job in its own run changes a record through the interface.
func TestOnlyAJobFillsInARecord(t *testing.T) {
	root := appStore(t)
	mine := addTask(t, root, anaID, map[string]string{"what": "Mend the gate"})
	s, err := open(root)
	if err != nil {
		t.Fatal(err)
	}
	for who, c := range map[string]*Caller{"a person's client": asAdmin("dana"),
		"the agent's own token": {Name: agent.PrincipalPrefix + "summarise", Kind: "ai", Verified: true, Role: "author"}} {
		text, failed := callTool(t, buildMCP(root, s, c, "templates"), "quilzo_write", opMemberRecordSet,
			map[string]any{"collection": "tasks", "id": mine.ID, "fields": map[string]any{"summary": "x"}})
		if !strings.Contains(text, "by a job while it runs") && failed == nil {
			t.Errorf("%s: %s", who, text)
		}
	}
	_, st := tasksOf(t, root)
	if r, _ := st.Get("tasks", mine.ID); r.Values["summary"] != "" {
		t.Error("it was changed")
	}
}

// An app is added to, taken back a part at a time, and not taken away while
// people keep something in it.
func TestAnAppGrowsAndIsNotTakenAwayWithPeoplesWork(t *testing.T) {
	root, _ := identityStore(t)
	app := appPackage(t, root, teamApp)
	if _, err := putAppIn(t, root, app); err != nil {
		t.Fatal(err)
	}
	mine := addTask(t, root, anaID, map[string]string{"what": "Mend the gate"})
	more := `{"name":"priorities","title":"Priorities","purpose":"How urgent each task is.",
	 "app_data":[{"name":"tasks","fields":[{"name":"urgent","label":"Urgent","kind":"choice","choices":["Yes","No"]},
	    {"name":"room","label":"Room","kind":"line"}]}]}`
	if _, err := installApp(t, root, more); err != nil {
		t.Fatal(err)
	}
	c, st := tasksOf(t, root)
	if _, there := c.Field("urgent"); !there || !slices.Contains(c.Shared(true), "urgent") {
		t.Fatalf("it has %+v", c.Fields)
	}
	// Each package's part is what it declared, so putting the app in again
	// changes nothing, and the addition is still there.
	o, err := putAppIn(t, root, app)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range o.Plan.Steps {
		if s.Ref.Kind == kindAppData && s.Action != feature.Keep {
			t.Errorf("putting the same app in again would %s %s", s.Action, s.Ref)
		}
	}
	if c, _ := tasksOf(t, root); len(c.Fields) != 6 {
		t.Errorf("the addition went: %+v", c.Fields)
	}
	r, err := st.Get("tasks", mine.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Rewrite(c, r, memberdata.Reader{ID: anaID}, []string{"urgent"}, map[string]string{"urgent": "Yes"}, ""); err != nil {
		t.Fatal(err)
	}
	// The app is not taken off under the addition, or under people's work.
	if err := removeFeature(root, "team-tasks", asAdmin("dana")); err == nil || !strings.Contains(err.Error(), "people keep 1 record") {
		t.Errorf("taken off with a task in it: %v", err)
	}
	if err := removeFeature(root, "priorities", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	c, st = tasksOf(t, root)
	if _, there := c.Field("urgent"); !there {
		t.Error("what somebody wrote went with the addition")
	}
	if _, there := c.Field("room"); there {
		t.Error("a field nobody wrote in stayed")
	}
	if r, err = st.Get("tasks", mine.ID); err != nil || r.Values["urgent"] != "Yes" {
		t.Errorf("%v %v", r.Values, err)
	}
	if _, err := st.Erase([]memberdata.Record{r}); err != nil {
		t.Fatal(err)
	}
	if err := removeFeature(root, "team-tasks", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := memberCollection(root, "tasks"); err == nil {
		t.Error("it is still declared")
	}
}

// What waits to be seen is in the one list of what waits for a person, and
// is let or kept back by staff and by nobody else, on the record.
func TestStaffLetOthersSeeARecord(t *testing.T) {
	root := appStore(t)
	mine := addTask(t, root, anaID, map[string]string{"what": "Mend the gate"})
	waits := func() int {
		t.Helper()
		items, err := waitingFor(root, asAdmin("dana"), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, it := range items {
			if it.Source == "records" {
				n++
				if it.ID != "tasks" || !strings.Contains(it.What, "“Tasks”") || !strings.Contains(it.Decide, "records tasks --waiting") {
					t.Errorf("%+v", it)
				}
			}
		}
		return n
	}
	if waits() != 0 {
		t.Error("something waits before anything is held")
	}
	agentCaller := &Caller{Name: agent.PrincipalPrefix + "summarise", Kind: "ai", Verified: true, Role: "author"}
	if _, err := letMembersRecord(root, "tasks", mine.ID, false, agentCaller); err == nil {
		t.Error("an agent decides who sees a record")
	}
	if r, err := letMembersRecord(root, "tasks", mine.ID, false, asAdmin("dana")); err != nil || !r.Held {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond) // a look is good for a second
	if waits() != 1 {
		t.Error("what waits is not in the list")
	}
	if err := memberDataRecords(root, []string{"tasks", "--waiting"}, asAdmin("dana")); err != nil {
		t.Error(err)
	}
	if r, err := letMembersRecord(root, "tasks", mine.ID, true, asAdmin("dana")); err != nil || r.Held {
		t.Fatal(err)
	}
	if _, err := letMembersRecord(root, "tasks", strings.Repeat("0", 32), true, asAdmin("dana")); err == nil {
		t.Error("a record that is not there was let")
	}
	evs, _ := audit.Read(auditPath(root))
	var did []string
	for _, e := range evs {
		if e.Action == "memberdata.let" || e.Action == "memberdata.hide" {
			did = append(did, e.Action+" "+e.Principal+" "+e.Detail["id"])
		}
	}
	if len(did) != 2 {
		t.Errorf("on the record: %v", did)
	}
}
