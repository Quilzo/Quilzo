// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/posture"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

const vendorScript = `{"title":"Chart","script":{"purpose":"draws the price chart","from":"https://cdn.example/chart.js"}}`

// aVendor stands in for a vendor's server: what it serves now, and each
// address it was asked for.
type aVendor struct {
	res   fetch.Result
	err   error
	asked []string
}

func vendorFor(t *testing.T, code string) *aVendor {
	t.Helper()
	v := &aVendor{res: fetch.Result{Status: 200, ContentType: "text/javascript; charset=utf-8", Body: []byte(code)}}
	saved := vendorGet
	vendorGet = func(_ context.Context, from string) (*fetch.Result, error) {
		v.asked = append(v.asked, from)
		if v.err != nil {
			return nil, v.err
		}
		r := v.res
		return &r, nil
	}
	t.Cleanup(func() { vendorGet = saved })
	return v
}

func publishNow(t *testing.T, root string) {
	t.Helper()
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(s, ""); err != nil {
		t.Fatal(err)
	}
}

func scriptsOnFor(t *testing.T, root string) {
	t.Helper()
	c := mustConfig(root)
	if err := c.Set("site.scripts", "true", "a test", "dana"); err != nil {
		t.Fatal(err)
	}
	if err := saveConfig(root, c); err != nil {
		t.Fatal(err)
	}
}

// A vendor's script has its code fetched into the draft by a person, as the
// browser will read it; a file that is not a script, or cannot be served
// inline, is refused and the draft left as it was.
func TestAVendorsScriptIsFetchedIntoTheDraft(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, dana, lee := twoAdmins(t)
	t.Setenv("QUILZO_TOKEN", dana)
	addScriptPage(t, root, "chart", vendorScript)
	// Its record is lee's, saying a program made it, until dana takes the
	// vendor's copy in.
	t.Setenv("QUILZO_TOKEN", lee)
	if err := cmdProvenance(root, []string{"set", "chart", "--source", "algorithmicMedia", "--author", "lee"}); err != nil {
		t.Fatal(err)
	}
	if idx, _ := loadProvenance(root); idx.Records["chart"].Author != "lee" {
		t.Fatalf("the record before the fetch: %+v", idx.Records["chart"])
	}
	t.Setenv("QUILZO_TOKEN", dana)
	v := vendorFor(t, "draw(1);\r\n")

	if err := siteScriptsCmd(root, []string{"fetch", "chart"}); err != nil {
		t.Fatal(err)
	}
	if sc := draftScript(t, root, "chart"); sc.Code != "draw(1);\n" || sc.From != "https://cdn.example/chart.js" {
		t.Fatalf("the draft's copy: %q from %q", sc.Code, sc.From)
	}
	// Its record is moved to the copy, as dana's edit, so the publish gate
	// does not refuse what the fetch wrote.
	s, _ := store.Open(root)
	ids, err := site.PageIDsAt(s, s.GetRef(site.RefDraft))
	if err != nil {
		t.Fatal(err)
	}
	idx, _ := loadProvenance(root)
	if r := idx.Records["chart"]; r.ContentHash != ids["chart"] || r.Author != "dana" || r.SourceType != provenance.HumanEdits ||
		!strings.Contains(r.Note, "https://cdn.example/chart.js") {
		t.Errorf("the copy's provenance: %+v", r)
	}
	unmarked, err := unmarkedAt(root, s, s.GetRef(site.RefDraft))
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(unmarked, "chart") {
		t.Errorf("the publish gate finds the fetched copy unmarked: %v", unmarked)
	}
	if len(v.asked) != 1 || v.asked[0] != "https://cdn.example/chart.js" {
		t.Errorf("the vendor was asked for %v", v.asked)
	}
	if got := lastLogged(t, root, "site.script.fetch"); got.Detail["code"] != codeDigest("draw(1);\n") {
		t.Errorf("the fetch is logged as %v", got.Detail)
	}
	if changed, err := fetchVendorScript(root, resolveCaller(root, dana), "chart"); err != nil || changed {
		t.Errorf("fetching the same copy again changed the draft: %v %v", changed, err)
	}

	for _, c := range []struct {
		name string
		res  fetch.Result
		want string
	}{
		{"a page", fetch.Result{Status: 200, ContentType: "text/html", Body: []byte("<p>moved</p>")}, "not a script"},
		{"gone", fetch.Result{Status: 404, ContentType: "text/javascript", Body: []byte("x")}, "answered 404"},
		{"too long", fetch.Result{Status: 200, ContentType: "text/javascript", Body: []byte("x"), Truncated: true}, "a program"},
		{"not text", fetch.Result{Status: 200, ContentType: "application/javascript", Body: []byte{0xff, 0xfe}}, "UTF-8"},
		{"a closing tag", fetch.Result{Status: 200, ContentType: "text/javascript", Body: []byte(`a="</script>"`)}, "(loads)"},
	} {
		v.res = c.res
		if _, err := fetchVendorScript(root, resolveCaller(root, dana), "chart"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want it refused for %q", c.name, err, c.want)
		}
	}
	if sc := draftScript(t, root, "chart"); sc.Code != "draw(1);\n" {
		t.Errorf("a refused copy changed the draft: %q", sc.Code)
	}
	agent := &Caller{Name: "dana", Kind: audit.KindAI, Actor: "helper"}
	if _, err := fetchVendorScript(root, agent, "chart"); err == nil || !strings.Contains(err.Error(), "person") {
		t.Errorf("a model fetched a vendor's script: %v", err)
	}
	// An entry with no record keeps none, for a person to say.
	addScriptPage(t, root, "map", strings.Replace(vendorScript, "chart.js", "map.js", 1))
	v.res = fetch.Result{Status: 200, ContentType: "text/javascript", Body: []byte("map(1);")}
	if _, err := fetchVendorScript(root, resolveCaller(root, dana), "map"); err != nil {
		t.Fatal(err)
	}
	if idx, _ := loadProvenance(root); idx.Records["map"].ContentHash != "" {
		t.Errorf("a record was made up for an entry that had none: %+v", idx.Records["map"])
	}
	addScriptPage(t, root, "calc", boxedScript)
	if _, err := fetchVendorScript(root, resolveCaller(root, dana), "calc"); err == nil || !strings.Contains(err.Error(), "no from") {
		t.Errorf("a script that is no copy was fetched: %v", err)
	}
	var nf errNotFound
	if _, err := fetchVendorScript(root, resolveCaller(root, dana), "index"); !errors.As(err, &nf) {
		t.Errorf("fetching a page that is no script: %v", err)
	}
}

// Each day the published copy is compared with the vendor's. A change is
// logged once, held (the copy served is the one approved), said in the
// inventory and told to the posture scan; a check that fails is said too,
// and a week of them is a finding of its own.
func TestAVendorsChangeIsNoticedAndHeld(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, dana, _ := twoAdmins(t)
	t.Setenv("QUILZO_TOKEN", dana)
	addScriptPage(t, root, "chart", vendorScript)
	// A vendor whose file has CR LF line breaks: the site's copy is the
	// browser's text, and the vendor's is compared as the same.
	v := vendorFor(t, "draw(1);\r\n")
	if _, err := fetchVendorScript(root, resolveCaller(root, dana), "chart"); err != nil {
		t.Fatal(err)
	}
	if err := siteScriptsCmd(root, []string{"approve", "chart"}); err != nil {
		t.Fatal(err)
	}
	publishNow(t, root)
	job := vendorScriptsJob(root)
	start := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	v.asked = nil
	if n, err := job.Do(start); err != nil || n != 0 || len(v.asked) != 0 {
		t.Fatalf("with the site's scripts off the job asked the vendor %d times (%d, %v)", len(v.asked), n, err)
	}
	scriptsOnFor(t, root)
	pagesNow := func() map[string]any {
		s, _ := store.Open(root)
		p, err := site.PagesAt(s, site.RefLive)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if changed, unchecked := vendorFacts(root, pagesNow(), start); len(unchecked) != 1 || unchecked[0] != "chart (never)" || changed != nil {
		t.Errorf("before any check the scan is told %v, %v", changed, unchecked)
	}

	if n, err := job.Do(start); err != nil || n != 1 {
		t.Fatalf("the first check: %d %v", n, err)
	}
	if changed, unchecked := vendorFacts(root, pagesNow(), start); changed != nil || unchecked != nil {
		t.Errorf("the same copy: changed %v, unchecked %v", changed, unchecked)
	}
	if got := lastLogged(t, root, "site.script.vendor-check"); got.Detail["same"] != "true" {
		t.Errorf("the check is logged as %v", got.Detail)
	}

	v.res.Body = []byte("draw(2);")
	if n, _ := job.Do(start.Add(time.Hour)); n != 0 {
		t.Error("the vendor was asked again within the day")
	}
	later := start.Add(25 * time.Hour)
	if n, err := job.Do(later); err != nil || n != 1 {
		t.Fatalf("the next day's check: %d %v", n, err)
	}
	if got := lastLogged(t, root, "site.script.vendor-changed"); got.Detail["vendor"] != codeDigest("draw(2);") ||
		got.Detail["published"] != codeDigest("draw(1);\n") {
		t.Errorf("the change is logged as %v", got.Detail)
	}
	changed, _ := vendorFacts(root, pagesNow(), later)
	if len(changed) != 1 || changed[0] != "chart (since 16 Dec 2026)" {
		t.Errorf("the scan is told %v", changed)
	}
	if got := Observe(root, t.TempDir(), posture.ServerFacts{}).Content.VendorChanged; len(got) != 1 {
		t.Errorf("the posture scan's own observation has %v", got)
	}
	if found, _ := checkVendorScripts(root, later.Add(time.Hour), true); len(found) != 1 || found[0].Same {
		t.Errorf("checked again on request: %+v", found)
	}
	if n := countLogged(t, root, "site.script.vendor-changed"); n != 1 {
		t.Errorf("one change was logged as one %d times", n)
	}
	a, _ := loadScriptApprovals(root)
	vc, _ := loadVendorChecks(root)
	list := scriptsAt(pagesNow(), a, vc, true, later)
	if len(list) != 1 || list[0].State != "runs" || !strings.Contains(list[0].Vendor, "different, since") ||
		!strings.Contains(list[0].Vendor, "quilzo site scripts fetch chart") {
		t.Errorf("the inventory says %+v", list)
	}

	// Taken in, approved and published, it is the vendor's again.
	if _, err := fetchVendorScript(root, resolveCaller(root, dana), "chart"); err != nil {
		t.Fatal(err)
	}
	if err := siteScriptsCmd(root, []string{"approve", "chart"}); err != nil {
		t.Fatal(err)
	}
	publishNow(t, root)
	if changed, _ := vendorFacts(root, pagesNow(), later); changed != nil {
		t.Errorf("the vendor's copy published, and the scan is still told %v", changed)
	}

	// A vendor that does not answer: said, logged, and a finding after a week.
	v.err = errors.New("connection refused")
	if found, _ := checkVendorScripts(root, later.Add(2*time.Hour), true); len(found) != 1 || !strings.Contains(found[0].Problem, "refused") {
		t.Errorf("a failed check: %+v", found)
	}
	if got := lastLogged(t, root, "site.script.vendor-check"); got.Outcome != audit.Failure {
		t.Errorf("a failed check is logged as %v", got.Outcome)
	}
	vc, _ = loadVendorChecks(root)
	if s := vendorState("chart", draftScript(t, root, "chart"), vc.Scripts["chart"], later); !strings.Contains(s, "the last check failed: connection refused") ||
		!strings.Contains(s, "the same as the vendor's copy") {
		t.Errorf("the inventory says %q", s)
	}
	if _, unchecked := vendorFacts(root, pagesNow(), later.Add(8*24*time.Hour)); len(unchecked) != 1 ||
		unchecked[0] != "chart (since 16 Dec 2026)" {
		t.Errorf("a week without an answer: %v", unchecked)
	}
	if s := vendorState("chart", draftScript(t, root, "chart"), vc.Scripts["chart"], later.Add(8*24*time.Hour)); !strings.Contains(s, "not checked for over a week") {
		t.Errorf("a week without an answer, the inventory says %q", s)
	}
	// An answer again clears what the failure said.
	v.err = nil
	checkVendorScripts(root, later.Add(3*time.Hour), true)
	vc, _ = loadVendorChecks(root)
	if c := vc.Scripts["chart"]; c.Problem != "" || !c.Checked.Equal(later.Add(3*time.Hour)) {
		t.Errorf("after the vendor answered again: %+v", c)
	}

	// A new address is a new vendor: checked at once, whatever the last
	// check of the old one, and its record starts again.
	addScriptPage(t, root, "chart", strings.Replace(vendorScript, "chart.js", "chart2.js", 1))
	if _, err := fetchVendorScript(root, resolveCaller(root, dana), "chart"); err != nil {
		t.Fatal(err)
	}
	if err := siteScriptsCmd(root, []string{"approve", "chart"}); err != nil {
		t.Fatal(err)
	}
	publishNow(t, root)
	if _, unchecked := vendorFacts(root, pagesNow(), later.Add(3*time.Hour)); len(unchecked) != 1 || unchecked[0] != "chart (never)" {
		t.Errorf("a copy from a new address is told as %v", unchecked)
	}
	v.asked = nil
	if n, _ := job.Do(later.Add(4 * time.Hour)); n != 1 || len(v.asked) != 1 || v.asked[0] != "https://cdn.example/chart2.js" {
		t.Errorf("a new address was not checked at once: %d %v", n, v.asked)
	}
}

// With the site's scripts off, the scan is told nothing of the copies,
// which run nowhere; and a vendor's script with nothing fetched yet says
// where it is fetched from, so the screen can offer to.
func TestAVendorsScriptOffOrUnfetchedIsSaidSo(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, dana, _ := twoAdmins(t)
	t.Setenv("QUILZO_TOKEN", dana)
	addScriptPage(t, root, "chart", vendorScript)
	s, _ := store.Open(root)
	pages, _ := site.PagesAt(s, site.RefDraft)
	list := scriptsAt(pages, scriptApprovals{}, vendorChecks{}, false, time.Now())
	if len(list) != 1 || list[0].State != "wrong" || list[0].From != "https://cdn.example/chart.js" ||
		!strings.Contains(list[0].Problem, "until its copy is fetched") {
		t.Errorf("an unfetched copy: %+v", list)
	}
	vendorFor(t, "draw(1);")
	if _, err := fetchVendorScript(root, resolveCaller(root, dana), "chart"); err != nil {
		t.Fatal(err)
	}
	publishNow(t, root)
	pages, _ = site.PagesAt(s, site.RefLive)
	if changed, unchecked := vendorFacts(root, pages, time.Now()); changed != nil || unchecked != nil {
		t.Errorf("with scripts off the scan is told %v, %v", changed, unchecked)
	}
}

// A script that loads code from elsewhere runs what nobody here approves,
// so a second administrator approves it, boxed or not, and is told so.
func TestAScriptThatLoadsCodeTakesTwoAdministrators(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, dana, _ := twoAdmins(t)
	t.Setenv("QUILZO_TOKEN", dana)
	addScriptPage(t, root, "tags", `{"title":"Tags","script":{"purpose":"the marketing tags","code":"load()",`+
		`"loads":["https://tags.example"],"consent":"marketing"}}`)
	if err := siteScriptsCmd(root, []string{"approve", "tags"}); err != nil {
		t.Fatal(err)
	}
	if a, _ := loadScriptApprovals(root); a.Approved["tags"].Digest != "" {
		t.Fatal("a loader was approved on one administrator's word")
	}
	r := waiting(t, root)
	if r.Kind != dual.Script || !strings.Contains(r.What, "boxed") || !strings.Contains(r.What, "loads code from https://tags.example") {
		t.Errorf("waiting: %+v", r)
	}
}

func countLogged(t *testing.T, root, action string) int {
	t.Helper()
	evs, err := audit.Read(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range evs {
		if e.Action == action {
			n++
		}
	}
	return n
}
