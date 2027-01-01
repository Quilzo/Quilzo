// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"text/template/parse"
	"time"

	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/site"
)

// atTheDesk is an admin with something in it, opened by the one person whose
// computer it is on. ask is their browser, inside.
func atTheDesk(t *testing.T) (*Server, *deskBrowser) {
	t.Helper()
	srv, _ := setup(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	if srv.Desk, err = NewDesk(ln, "editor"); err != nil {
		t.Fatal(err)
	}
	b := &deskBrowser{t: t, desk: srv.Desk, handler: srv.Desk.Guard(srv.Handler())}
	link, err := srv.Desk.Open("/build")
	if err != nil {
		t.Fatal(err)
	}
	w := b.do(http.MethodGet, strings.TrimPrefix(link, srv.Desk.Address()), nil)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/build" {
		t.Fatalf("the link answers %d to %q", w.Code, w.Header().Get("Location"))
	}
	b.cookie = w.Result().Cookies()[0]
	return srv, b
}

type deskBrowser struct {
	t       *testing.T
	desk    *Desk
	handler http.Handler
	cookie  *http.Cookie
}

// request is one as the person's own window sends it.
func (b *deskBrowser) request(method, path string, form url.Values) *http.Request {
	var r *http.Request
	if form == nil {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	r.Host, r.RemoteAddr = b.desk.host, "127.0.0.1:40000"
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	if b.cookie != nil {
		r.AddCookie(b.cookie)
	}
	return r
}

func (b *deskBrowser) send(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	b.handler.ServeHTTP(w, r)
	return w
}

func (b *deskBrowser) do(method, path string, form url.Values) *httptest.ResponseRecorder {
	return b.send(b.request(method, path, form))
}

// Every entry of the menu is shown to one person or left out for a reason, and
// one added later fails here until somebody decides.
func TestEveryEntryOfTheMenuIsDecidedAboutForOnePerson(t *testing.T) {
	decided := map[string]deskScreen{}
	for _, c := range deskScreens {
		if _, twice := decided[c.Key]; twice {
			t.Errorf("%s is decided about twice", c.Key)
		}
		decided[c.Key] = c
		if (c.Place == "") == (c.Not == "") {
			t.Errorf("%s has to be shown in a place or left out for a reason, and one of the two", c.Key)
		}
		if c.Place != "" && !slices.Contains(deskPlaces, c.Place) {
			t.Errorf("%s is shown under %q, which is no place", c.Key, c.Place)
		}
	}
	for _, d := range destinations {
		if _, ok := decided[d.Key]; !ok {
			t.Errorf("nobody decided whether one person at their own computer sees %q (%s): give it a line in deskScreens", d.Key, d.Label)
		}
	}
	for _, c := range deskScreens {
		if c.Key != deskBuild.Key && !slices.ContainsFunc(destinations, func(d destination) bool { return d.Key == c.Key }) {
			t.Errorf("%s is decided about, and the menu has no such entry", c.Key)
		}
		if c.Beside != "" && decided[c.Beside].Place != c.Place {
			t.Errorf("%s is a tab of %s, which is not shown in the same place", c.Key, c.Beside)
		}
	}
	// Few and plain is the point of it.
	inMenu := 0
	for _, d := range deskDestinations() {
		if d.Beside == "" {
			inMenu++
		}
		if regexp.MustCompile(`(?i)admin|passkey|approv|role|audit|polic`).MatchString(d.Label) {
			t.Errorf("one person is shown the word %q", d.Label)
		}
	}
	if inMenu > 15 {
		t.Errorf("one person's menu has %d entries", inMenu)
	}
}

// Every entry says how it stands with it once the web app is online: it works
// there, it stays on this computer, or it waits, and then the one list of what
// waits says why. What waits is said where somebody would look for it.
func TestEveryEntrySaysWhetherItWorksOnline(t *testing.T) {
	waits := map[string]bool{}
	places := map[string]bool{}
	for _, c := range deskScreens {
		places[c.Key] = c.Place != ""
	}
	for _, w := range deskWaits {
		if !public.KnownOnline(w.Part) {
			t.Errorf("%s waits, and the one list has no %q", w.Says, w.Part)
		}
		if w.Says == "" || w.Why == "" || len(w.At) == 0 {
			t.Errorf("%+v is not said, has no reason, or is said nowhere", w)
		}
		if !slices.Contains(w.At, "online") {
			t.Errorf("%s is not said where somebody puts it online", w.Says)
		}
		for _, at := range w.At {
			if !places[at] {
				t.Errorf("%s is said on %q, which one person does not see", w.Says, at)
			}
			if strings.Contains(waitsAt(at), w.Says) == public.WorksOnline(w.Part) {
				t.Errorf("%s does not say %q", at, w.Says)
			}
		}
		for _, key := range w.Is {
			if _, ok := places[key]; !ok {
				t.Errorf("%s waits, and the menu has no such entry", key)
			}
			waits[key] = true
		}
	}
	for _, c := range deskScreens {
		if c.Online != worksThere && c.Online != staysHere && c.Online != notYet {
			t.Errorf("nobody said whether %s works online", c.Key)
		}
		if (c.Online == notYet) != waits[c.Key] {
			t.Errorf("%s is %q, and the list of what waits says %v", c.Key, c.Online, waits[c.Key])
		}
	}
	for _, c := range deskScreens {
		for _, w := range deskWaits {
			if slices.Contains(w.Is, c.Key) && (c.online() == worksThere) != public.WorksOnline(w.Part) {
				t.Errorf("%s is %s, and the one list says %v", c.Key, c.online(), public.WorksOnline(w.Part))
			}
		}
	}
	if said := waitsAt("settings"); said != "" {
		t.Errorf("where nothing waits it says %q", said)
	}
}

// closedToOnePerson are the addresses that answer a team, or a program on the
// internet, and nobody at one person's computer. A route that is neither here
// nor open there is one nobody decided about.
var closedToOnePerson = strings.Fields(`
/.well-known/agent-credentials.json /.well-known/oauth-authorization-server /.well-known/oauth-protected-resource
/.well-known/oauth-protected-resource/mcp /.well-known/oauth-protected-resource/mcp/ /a2a /access /analytics/redirect
/agents /agents/act /agents/bundle/ /agents/cost /agents/edit/ /agents/evals /agents/evals/ /agents/evals/act /agents/frame/
/agents/learning /agents/learning/act /agents/new /agents/output/ /agents/prove/ /agents/run/ /agents/runs /agents/unused/
/api/ /approvals /apps /apps/act /apps/receipt /assistants /assistants/ /assistants/action /assistants/gaps
/assistants/remove /assistants/save /auth/callback /boards /boards/act /checked/own /checked/set
/connections /connections/service /connections/change /connections/callback /connections/callback/ /connections/client.json /connections/client/
/decentralised /decentralised/bundle /decentralised/verify /decisions /decisions/ /decisions/remove /decisions/save
/enrol/ /experiments /experiments/change /features/check /features/install
/forms/expire /found /found/do /inbox /inbox/ /inbox/act /inbox/enquiry
/integrations /integrations/extension /integrations/extension/remove /integrations/held /integrations/held/ /integrations/siem
/integrations/undelivered /integrations/undelivered/resend /integrations/webhook /integrations/webhook/remove
/languages /languages/add /languages/glossary /languages/review/ /languages/reviewer /languages/translate /languages/translated
/letters /letters/do /letters/look /listings /listings/remove /listings/save /logs /mail /mail/do
/make /make/act /make/check /make/draft /make/fill /make/from /make/import /make/import-file /make/pending/ /make/proposal /make/site
/mcp /mcp/browser/ /mcp/gateway/ /members /members/act /memory /memory/act /memory/receipt /nav/order /newsletter /newsletter/act /newsletter/export.csv
/notes /notes/add /notes/resolve /oauth/authorize /oauth/revoke /oauth/token /passkeys /passkeys/challenge /passkeys/register /passkeys/remove 
/people /people/enrol /people/enrol/revoke /people/grant /people/pending /people/pending/ /people/review/close /people/review/decide
/people/review/start /people/revoke /personalise /personalise/change /playground /profile /profile/session/end
/provenance /provenance/review/ /provenance/set /provisioning /provisioning/act
/publishing /publishing/environment /publishing/environment/remove /publishing/lock/release /publishing/promote /publishing/schedule
/publishing/schedule/cancel /research /research/ /review/approval/ /review/approve /review/propose /reviews /reviews/do
/saml/ /scim/v2/ /scripts /scripts/change /sections
/security /security/agents /security/controls /security/controls/component /security/controls/ksi /security/controls/ssp
/security/frameworks /security/frameworks/ /security/integrity /security/inventory /security/parameters /security/parameters/act
/security/parameters/export /security/policy /security/rule/ /security/rules /security/scan /security/shield /security/shield/act
/security/signins /security/signins/act /security/signins/unlock /security/site /security/verify
/session/alive /sessions/revoke /shares
/signin /signin/oidc /signin/passkey /signin/passkey/challenge /signin/passkey/verify /signin/saml/ /signin/sso /signin/verify
/signin/verify/report /signout /skills /skills/change /skills/one /skills/rule /skills/rule/change /sso /sso/act /sso/signals
/start /start/done /structure/term/remove /structure/vocabulary /tell /today /today/ask /today/not /today/pin /today/start
/token/exchange /transfer/starter /types /types/bind /types/delete /types/field/remove /types/save
/v1/chat/completions /v1/messages /v1/models /v1/responses`)

func TestEveryAddressIsOpenToOnePersonOrClosedOnPurpose(t *testing.T) {
	served := servedRoutes(t)
	closed := map[string]bool{}
	for _, c := range closedToOnePerson {
		closed[c] = true
		if deskAllows(c) {
			t.Errorf("%s is said to be closed to one person, and it answers them", c)
		}
	}
	inModules := map[string]bool{}
	for _, routes := range ModuleRoutes() {
		for _, r := range routes {
			inModules[r] = true
		}
	}
	for r := range served {
		// The security modules' own screens are each an entry of the menu,
		// left out in deskScreens, and none of them is opened by name.
		if !deskAllows(r) && !closed[r] && !inModules[r] {
			t.Errorf("nobody decided whether %s answers one person at their own computer: open it in deskOpens, or close it here", r)
		}
	}
	for r := range deskOpens {
		if !served[r] && r != "/art/" && r != public.ReportsPath {
			t.Errorf("%s is open to one person, and nothing answers there", r)
		}
	}
}

// What is closed is closed: a person who is inside is told in their words that
// there is nothing there, and whoever is not inside is told nothing.
func TestTheRestDoesNotAnswerOnePerson(t *testing.T) {
	_, b := atTheDesk(t)
	for _, path := range []string{"/people", "/approvals", "/signin", "/passkeys", "/api/", "/mcp", "/a2a", "/v1/models",
		"/security", "/enrol/x", "/skills", "/nothing-like-this", "/desk", "/scim/v2/Users"} {
		w := b.do(http.MethodGet, path, nil)
		if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "There is nothing here") {
			t.Errorf("%s answers %d", path, w.Code)
		}
	}
	if w := b.do(http.MethodPost, "/people/grant", url.Values{"principal": {"mallory"}, "role": {"admin"}}); w.Code != http.StatusNotFound {
		t.Errorf("somebody can be let in: %d", w.Code)
	}
	b.cookie = nil
	for _, path := range []string{"/build", "/", "/people", "/preview/index", "/settings", "/nothing-like-this"} {
		if w := b.do(http.MethodGet, path, nil); w.Code != http.StatusUnauthorized || strings.Contains(w.Body.String(), "Welcome.") {
			t.Errorf("%s answers %d to somebody who is not inside", path, w.Code)
		}
	}
}

// A page that crosses over from another program of this computer is taken on
// by a page of the admin's own, because its browser holds a strict cookie back
// from a redirect it did not begin.
func TestALinkOpenedFromTheWindowsOwnPageArrives(t *testing.T) {
	srv, b := atTheDesk(t)
	b.cookie = nil
	link, err := srv.Desk.Open(`/change?page=about&x="><script>`)
	if err != nil {
		t.Fatal(err)
	}
	r := b.request(http.MethodGet, strings.TrimPrefix(link, srv.Desk.Address()), nil)
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	r.Header.Set("Sec-Fetch-Mode", "navigate")
	r.Header.Set("Sec-Fetch-Dest", "document")
	w := b.send(r)
	if w.Code != http.StatusOK || len(w.Result().Cookies()) != 1 || !strings.Contains(w.Body.String(), `http-equiv="refresh"`) ||
		strings.Contains(w.Body.String(), "<script>") {
		t.Errorf("%d: %s", w.Code, w.Body)
	}
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("the link may be kept or passed on: %v", w.Header())
	}
}

// Every other admin has never heard of the way in, nor of the first screen.
func TestNoOtherAdminHasTheWayIn(t *testing.T) {
	srv, token := setup(t)
	for _, path := range []string{"/desk/" + strings.Repeat("a", 43), "/desk/", "/build", "/build/anything"} {
		for _, who := range []string{"", token} {
			w := get(t, srv, path, who)
			if w.Code == http.StatusOK || strings.HasPrefix(w.Header().Get("Set-Cookie"), "quilzo_desk") {
				t.Errorf("%s answers %d (signed in: %v)", path, w.Code, who != "")
			}
		}
	}
	// A cookie that would open one person's opens nothing here.
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(&http.Cookie{Name: "quilzo_desk_80", Value: strings.Repeat("a", 43)})
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	if w.Code == http.StatusOK {
		t.Error("the cookie signs somebody in to a server")
	}
	// And what signs in to a server is not read at one person's.
	desk, b := atTheDesk(t)
	token, _, err := desk.Tokens.Issue("cli", "editor", "admin", "/", time.Hour, "admin")
	if err != nil {
		t.Fatal(err)
	}
	b.cookie = nil
	r = b.request(http.MethodGet, "/", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	if w := b.send(r); w.Code != http.StatusUnauthorized {
		t.Errorf("a token opens one person's admin: %d", w.Code)
	}
}

// Every link and form a screen shows one person leads somewhere that answers
// them. The templates are read the way one person's admin runs them, so what
// they say to a team alone is not in it.
func TestEveryLinkOnOnePersonsScreensIsOpen(t *testing.T) {
	srv, _ := atTheDesk(t)
	inScript := regexp.MustCompile(`\s(?:href|action|formaction)="(/[^"]*)"`)
	inside := func(at string) bool {
		for p := range deskOpens {
			if p != "/" && strings.HasSuffix(p, "/") && strings.HasPrefix(at, p) {
				return true
			}
		}
		return false
	}
	// The screens that are drawn there. A template of a screen that is closed
	// is not one of them, and one opened later is added by name.
	for _, name := range []string{"pages.html", "edit.html", "media.html", "records.html", "design.html", "assist.html", "talk.html", "talk_turns.html", "change.html", "find.html", "message.html", "pagesonline.html",
		"confirmremove.html", "build.html", "deskpublish.html", "deskpublished.html", "deskhistory.html", "deskmenus.html",
		"deskmodels.html", "desksettings.html", "deskbackup.html", "deskcopy.html",
		"deskforms.html", "deskbookings.html", "visitors.html", "desklinks.html", "pay.html"} {
		text, ok := deskText(t, srv, name)
		if !ok {
			t.Errorf("there is no %s", name)
			continue
		}
		for _, m := range inScript.FindAllStringSubmatch(text, -1) {
			at, _, _ := strings.Cut(m[1], "\x00")
			at, _, _ = strings.Cut(at, "?")
			at, _, _ = strings.Cut(at, "#")
			open := deskAllows(at) || inside(at)
			if at != "" && !open {
				t.Errorf("%s leads one person to %s, which does not answer them", name, at)
			}
		}
		if m := regexp.MustCompile(`(?i)>[^<]*\b(administrators?|passkeys?|second person|colleagues?)\b[^<]*<`).FindString(text); m != "" {
			t.Errorf("%s says to one person: %s", name, strings.TrimSpace(m))
		}
	}
}

// deskText is a template's own words as one person's admin runs it: a choice
// on whether they are alone is made, both ways of every other are taken, and a
// value stands as a mark.
func deskText(t *testing.T, srv *Server, name string) (string, bool) {
	t.Helper()
	first := srv.tpl.Lookup(name)
	if first == nil || first.Tree == nil {
		return "", false
	}
	var out strings.Builder
	seen := map[string]bool{}
	var walk func(n parse.Node)
	list := func(l *parse.ListNode) {
		if l != nil {
			for _, n := range l.Nodes {
				walk(n)
			}
		}
	}
	walk = func(n parse.Node) {
		switch n := n.(type) {
		case *parse.TextNode:
			out.Write(n.Text)
		case *parse.ActionNode:
			out.WriteString("\x00")
			// Words a value is chosen from are words on the screen too.
		case *parse.IfNode:
			switch yes, known := aloneSays(n.Pipe); {
			case known && yes:
				list(n.List)
			case known:
				list(n.ElseList)
			default:
				list(n.List)
				list(n.ElseList)
			}
		case *parse.WithNode:
			list(n.List)
			list(n.ElseList)
		case *parse.RangeNode:
			list(n.List)
			list(n.ElseList)
		case *parse.TemplateNode:
			// The frame around every screen is chosen for one person where
			// its data is made, and read in a page that was drawn
			// (cmd/quilzo's walk of the studio).
			if seen[n.Name] || n.Name == "head" || n.Name == "foot" {
				return
			}
			seen[n.Name] = true
			if sub := srv.tpl.Lookup(n.Name); sub != nil && sub.Tree != nil {
				list(sub.Tree.Root)
			}
		}
	}
	list(first.Tree.Root)
	return out.String(), true
}

// aloneSays is what a condition comes to for one person, where being alone
// settles it.
func aloneSays(p *parse.PipeNode) (yes, known bool) {
	if p == nil || len(p.Cmds) != 1 || len(p.Decl) > 0 {
		return false, false
	}
	var of func(args []parse.Node) (bool, bool)
	arg := func(n parse.Node) (bool, bool) {
		if q, ok := n.(*parse.PipeNode); ok {
			return aloneSays(q)
		}
		return of([]parse.Node{n})
	}
	of = func(args []parse.Node) (bool, bool) {
		id, ok := args[0].(*parse.IdentifierNode)
		if !ok {
			return false, false
		}
		switch id.Ident {
		case "alone":
			return true, true
		case "not":
			yes, known := arg(args[1])
			return !yes, known
		case "and", "or":
			settles := id.Ident == "or"
			all := true
			for _, a := range args[1:] {
				yes, known := arg(a)
				if known && yes == settles {
					return settles, true
				}
				all = all && known
			}
			return !settles, all
		}
		return false, false
	}
	return of(p.Cmds[0].Args)
}

// The screens one person has of their own are there, and each stands for one
// that a team has.
func TestOnePersonsOwnScreensAreThere(t *testing.T) {
	for team, own := range deskPages {
		for _, name := range []string{team, own} {
			if _, err := fs.Stat(assets, "assets/"+name); err != nil {
				t.Errorf("%s stands for %s, and %v", own, team, err)
			}
		}
	}
}

// What goes live is what the screen showed. A draft that changed while the
// page was open is shown again, and not published.
func TestOnePersonPublishesWhatTheyWereShown(t *testing.T) {
	srv, b := atTheDesk(t)
	shown := srv.Store.GetRef(site.RefDraft)
	w := b.do(http.MethodGet, "/review", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), fmt.Sprintf(`name="shown" value="%s"`, shown)) {
		t.Fatalf("the screen does not say which it shows: %d", w.Code)
	}
	for _, wrong := range []url.Values{{}, {"shown": {"something else"}}} {
		if w := b.do(http.MethodPost, "/publish", wrong); w.Code != http.StatusConflict || srv.Store.GetRef(site.RefLive) != "" {
			t.Errorf("%v is published: %d", wrong, w.Code)
		}
	}
	// Nothing says who wrote these two pages. That is asked in plain words,
	// and one tick answers it.
	w = b.do(http.MethodPost, "/publish", url.Values{"shown": {shown}})
	if page := w.Body.String(); w.Code != http.StatusUnprocessableEntity || strings.Contains(page, "EU AI Act") ||
		!strings.Contains(page, "Nothing says who wrote these pages") || !strings.Contains(page, `type="checkbox" name="reason"`) {
		t.Errorf("what was found is not said, or cannot be answered: %d", w.Code)
	}
	if w := b.do(http.MethodPost, "/publish", url.Values{"shown": {shown}, "reason": {"read"}}); w.Code != http.StatusSeeOther && w.Code != http.StatusOK {
		t.Fatalf("it is not published: %d %.300s", w.Code, w.Body)
	}
	if srv.Store.GetRef(site.RefLive) != shown {
		t.Error("something else is live")
	}
}

// Beside what a model wrote is the way to tell those who make Quilzo that it
// was bad, as the Microsoft Store asks of a program that writes with one. The
// address says nothing of the person or of the talk, for the page it opens is
// public, and that is said. A team has somebody of its own to tell.
func TestOnePersonCanReportWhatAModelWrote(t *testing.T) {
	const asked = "Write about my shop in Patan"
	ways := regexp.MustCompile(`<a href="([^"]*)"[^>]*rel="noopener noreferrer"[^>]*>Report something bad<`)
	talk := func(srv *Server, do func(method, path string, form url.Values) *httptest.ResponseRecorder) string {
		w := do(http.MethodPost, "/assist", url.Values{"asked": {asked}, "mode": {"discuss"}})
		at, _, _ := strings.Cut(w.Header().Get("Location"), "#")
		if w.Code != http.StatusSeeOther || !strings.HasPrefix(at, "/assist/") {
			t.Fatalf("no talk began: %d, %q %.300s", w.Code, at, w.Body)
		}
		page := do(http.MethodGet, at, nil).Body.String()
		if !strings.Contains(page, asked) {
			t.Fatalf("%s does not show the talk", at)
		}
		return page
	}

	srv, b := atTheDesk(t)
	bench(t, srv, "It is a shop.")
	page := talk(srv, b.do)
	if m := ways.FindAllStringSubmatch(page, -1); len(m) != 1 || m[0][1] != "https://github.com/Quilzo/Quilzo/issues/new" {
		t.Errorf("the ways to report it: %q", m)
	}
	if !strings.Contains(page, "Everybody can read a report, so write nothing private in it.") {
		t.Error("nothing says that a report is public")
	}

	team, tokens := admins(t, "dana@example.com")
	bench(t, team, "It is a shop.")
	page = talk(team, func(method, path string, form url.Values) *httptest.ResponseRecorder {
		if form != nil {
			return postForm(t, team, path, tokens["dana@example.com"], form.Encode())
		}
		return get(t, team, path, tokens["dana@example.com"])
	})
	if strings.Contains(page, "issues/new") {
		t.Error("a team is sent to the makers of Quilzo")
	}
}
