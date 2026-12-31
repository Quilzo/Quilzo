// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/auth"
	foundpkg "github.com/quilzo/quilzo/internal/found"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/starter"
)

// liveWith puts pages live beside those there are.
func liveWith(t *testing.T, root string, more map[string]any) {
	t.Helper()
	s, err := openEncrypted(root)
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string]any{"index": map[string]any{"title": "Home", "description": "The first page."}}
	if live := s.GetRef(site.RefLive); live != "" {
		if pages, err = site.PagesAt(s, live); err != nil {
			t.Fatal(err)
		}
	}
	maps.Copy(pages, more)
	c, err := site.SaveDraft(s, pages, "pages", "dana")
	if err == nil {
		_, err = site.Publish(s, c)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// servedPage is a page as a visitor is sent it, in the layout every new site
// has.
func servedPage(t *testing.T, root, path string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	siteAsServed(t, root).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "https://harts.example"+path, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("%s: %d", path, rec.Code)
	}
	return rec.Body.String()
}

// siteAsServed is the store's site as quilzo site serves it.
func siteAsServed(t *testing.T, root string) http.Handler {
	t.Helper()
	return servedNow(t, root).Handler()
}

// servedNow is the site itself, for a test that gives it more.
func servedNow(t *testing.T, root string) *public.Site {
	t.Helper()
	st, ok := starter.Get("sections")
	if !ok {
		t.Fatal("no layout")
	}
	src, err := st.HTML()
	if err != nil {
		t.Fatal(err)
	}
	served, err := siteFor(root, &Design{Layouts: render.OneLayout(src)}, siteOpts{})
	if err != nil {
		t.Fatal(err)
	}
	return served
}

// setSite gives the site an address, without which nothing says whose it is.
func setSite(t *testing.T, root string) {
	t.Helper()
	c, err := loadConfig(root)
	if err == nil {
		err = c.Set("site.base_url", "https://harts.example", "", "")
	}
	if err == nil {
		err = saveConfig(root, c)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// runBusiness is the command, run by dana, who may publish.
func runBusiness(t *testing.T, root string, args ...string) error {
	t.Helper()
	if args[0] == "off" {
		return forgetBusiness(root, asAdmin("dana"))
	}
	pieces := map[string]string{}
	for _, a := range args[1:] {
		k, v, _ := strings.Cut(a, "=")
		pieces[k] = v
	}
	_, err := changeBusiness(root, pieces, asAdmin("dana"))
	return err
}

// Said once, it is on every page that shows it, in the head of the first
// page, in the plain copies and in llms.txt, at once and with no publish; and
// taken back, it is gone from all of them.
func TestTheBusinessIsSaidOnce(t *testing.T) {
	root, _ := siteStore(t)
	setSite(t, root)
	liveWith(t, root, map[string]any{"contact": map[string]any{"title": "Contact", "description": "How to reach us.",
		"sections": []any{map[string]any{"business": map[string]any{"title": "Come and see us", "name": "An invented name", "phone": "999"}}}}})
	if got := servedPage(t, root, "/contact"); strings.Contains(got, "invented") || strings.Contains(got, "999") || strings.Contains(got, "Come and see us") {
		t.Error("with nothing said, the page shows a business of its own")
	}
	if err := runBusiness(t, root, "set", "kind=bakery", "reach=visit", "name=Hart & Sons", "street=4 Mill Lane", "town=Leeds", "postcode=LS1 4AB", "country=GB",
		"phone=+44 113 496 0000", "hours=Tue-Fri 7:00-15:30"); err != nil {
		t.Fatal(err)
	}
	page := servedPage(t, root, "/contact")
	for _, w := range []string{"Come and see us", "Hart &amp; Sons", "<span><bdi>4 Mill Lane</bdi></span>", `href="tel:+441134960000"`, "Tuesday to Friday", "07:00 to 15:30", `"@type":"Bakery"`, `"openingHoursSpecification"`} {
		if !strings.Contains(page, w) {
			t.Errorf("%s is not on the page", w)
		}
	}
	if strings.Contains(page, "invented") {
		t.Error("a page's own words stand beside what was said once")
	}
	if first := servedPage(t, root, "/"); !strings.Contains(first, `"@type":"Bakery"`) {
		t.Error("the first page does not tell a search engine who this is")
	}
	for path, w := range map[string]string{"/llms.txt": "- Address: 4 Mill Lane, Leeds, LS1 4AB, United Kingdom", "/contact.md": "- Tuesday to Friday: 07:00 to 15:30"} {
		if got := servedPage(t, root, path); !strings.Contains(got, w) {
			t.Errorf("%s does not say %q:\n%s", path, w, got)
		}
	}

	// The rest stays when one piece changes.
	if err := runBusiness(t, root, "set", "phone=+44 113 496 0009"); err != nil {
		t.Fatal(err)
	}
	if d, err := loadBusiness(root); err != nil || d.Street != "4 Mill Lane" || d.Phone != "+44 113 496 0009" {
		t.Errorf("%+v %v", d, err)
	}
	for _, bad := range []string{"phone=ring us", "colour=red", "hours=late", "reach="} {
		if err := runBusiness(t, root, "set", bad); err == nil {
			t.Errorf("%s was kept", bad)
		}
	}
	if err := runBusiness(t, root, "off"); err != nil {
		t.Fatal(err)
	}
	if got := servedPage(t, root, "/contact"); strings.Contains(got, "Mill Lane") || strings.Contains(got, "Bakery") {
		t.Error("forgotten, and still on the page")
	}
}

// A person who may publish changes it. A reader, a writer and a job do not,
// and the record says which pieces changed and nothing of what they say.
func TestWhoMayChangeTheBusiness(t *testing.T) {
	root, _ := siteStore(t)
	want := map[string]string{"kind": "plumber", "reach": "come", "street": "9 Quiet Close", "town": "Leeds", "phone": "+44 113 496 0000"}
	for _, role := range []auth.Role{auth.RoleReader, auth.RoleAuthor} {
		c := human("rae")
		c.Role = role
		if _, err := changeBusiness(root, want, c); err == nil {
			t.Errorf("a %s changed it", role)
		}
	}
	job := asAdmin("dana")
	job.Actor = agent.PrincipalPrefix + "helper"
	if _, err := changeBusiness(root, want, job); err == nil || !strings.Contains(err.Error(), "a person changes it") {
		t.Errorf("a job changed it: %v", err)
	}
	d, err := changeBusiness(root, want, asAdmin("dana"))
	if err != nil || d.Street != "" {
		t.Fatalf("%+v %v", d, err)
	}
	b, err := os.ReadFile(businessPath(root))
	if err != nil || strings.Contains(string(b), "Quiet") {
		t.Errorf("a home's street is kept: %s %v", b, err)
	}
	var said string
	for _, r := range ownRecords(t, root, "business.set") {
		said += fmt.Sprint(r.Detail)
	}
	if !strings.Contains(said, "kind, phone, reach, street, town") || strings.Contains(said, "496") || strings.Contains(said, "Leeds") {
		t.Errorf("the record: %s", said)
	}
	// What cannot be read says nothing on the site, and is said here.
	if err := os.WriteFile(businessPath(root), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	liveWith(t, root, nil)
	servedPage(t, root, "/")
	s, _ := foundSite(root)
	if s.Broken == "" {
		t.Error("nobody is told that it cannot be read")
	}
	if _, err := changeBusiness(root, map[string]string{"phone": "+44 113 496 0000"}, asAdmin("dana")); err == nil {
		t.Error("one piece was changed over details nobody can read")
	}
}

// The checks look at what is live, as search engines are offered it.
func TestTheChecksLookAtWhatIsLive(t *testing.T) {
	root, _ := siteStore(t)
	is := func(id string) foundpkg.Point {
		s, err := foundSite(root)
		if err != nil {
			t.Fatal(err)
		}
		points := foundpkg.Look(s)
		i := slices.IndexFunc(points, func(p foundpkg.Point) bool { return p.ID == id })
		if i < 0 {
			t.Fatalf("nothing about %s", id)
		}
		return points[i]
	}
	liveWith(t, root, map[string]any{"prices": map[string]any{"title": "Prices", "description": "What it costs.", "body": "From £35."}})
	if !is("priced").Done {
		t.Error("a price that is live is not seen")
	}
	liveWith(t, root, map[string]any{"hidden": map[string]any{"title": "Prices", "noindex": true}})
	if p := is("described"); strings.Contains(p.Detail, "hidden") {
		t.Errorf("a page that wants to be left out is complained of: %s", p.Detail)
	}
	h := foundHooks(root, func(admin.Actor) *Caller { return asAdmin("dana") })
	if is("told").Done {
		t.Error("search engines are told before anybody asked for it")
	}
	if err := h.Tell(admin.Actor{Name: "dana"}); err != nil || !is("told").Done {
		t.Errorf("they are not told: %v", err)
	}
}

// What a page shows by way of a block it reuses is on the page: for the check
// of the first page, for the week's advice and for a friend's code.
func TestABlockIsOnThePagesThatReuseIt(t *testing.T) {
	root, _ := siteStore(t)
	setSite(t, root)
	liveWith(t, root, map[string]any{
		"times": map[string]any{"title": "Times", "block": true, "sections": []any{
			map[string]any{"booking": map[string]any{"title": "Book", "service": "consultation"}},
			map[string]any{"prose": map[string]any{"text": "There is parking behind the shop."}}}},
		"visit":   map[string]any{"title": "Visit us", "description": "Come and see us.", "sections": []any{map[string]any{"block": map[string]any{"page": "times"}}}},
		"members": map[string]any{"title": "Members", "description": "For members.", "members_only": true, "body": "The wifi word is on the wall."}})
	s, err := foundSite(root)
	if err != nil || !s.Leads(s.Pages["visit"]) {
		t.Errorf("a page with a booking form leads nowhere: %v %v", err, s.Pages["visit"])
	}
	for path, only := range map[string]bool{"/visit": true, "/visit#book": true, "/": false} {
		if got := onlyBooks(root, path); got != only {
			t.Errorf("onlyBooks(%s) is %v", path, got)
		}
	}
	liveWith(t, root, map[string]any{"index": map[string]any{"title": "Home", "sections": []any{map[string]any{"block": map[string]any{"page": "times"}}}}})
	if !onlyBooks(root, "/") {
		t.Error("the first page takes bookings, and nobody is told that a code does nothing there")
	}
	days := []analytics.Day{{NoResults: map[string]int{"parking": 9, "wifi": 4}}}
	if err := leaveOutMended(root, days, time.Now()); err != nil {
		t.Fatal(err)
	}
	if left := days[0].NoResults; len(left) != 1 || left["wifi"] != 4 {
		t.Errorf("a visitor finds parking and not the members' page, and still said is %v", left)
	}
}
