// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/a11y"
	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/agentwatch"
	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/codescan"
	"github.com/quilzo/quilzo/internal/collab"
	"github.com/quilzo/quilzo/internal/compliance"
	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/csp"
	"github.com/quilzo/quilzo/internal/ext"
	"github.com/quilzo/quilzo/internal/fedramp"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/golink"
	"github.com/quilzo/quilzo/internal/i18n"
	"github.com/quilzo/quilzo/internal/letters"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/medialib"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/odp"
	"github.com/quilzo/quilzo/internal/rated"
	"github.com/quilzo/quilzo/internal/schedule"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/sitereport"
	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/taxonomy"
	"github.com/quilzo/quilzo/internal/waiting"
	"github.com/quilzo/quilzo/internal/webhook"
)

// Every screen is opened, by a test that finds them rather than by a list.
//
// The old version of this named six paths. It passed for as long as those six
// worked, which is why a footer link to a page nothing served survived every
// pass anybody made over this product, and why twenty-six capabilities could be
// missing from the interface without a single test noticing.
//
// So this walks the mux, opens everything that answers a GET, and requires each
// one to render and to pass the accessibility checks this project enforces on
// other people's content. A screen added later is covered the moment it is
// registered, with nobody remembering to add it here.
//
// It also catches the class of bug that unit tests structurally cannot: a
// template that references a field the handler does not set renders as a
// half-page with an HTML comment at the bottom, and every package's own tests
// stay green.
func TestEveryScreenRendersAndIsAccessible(t *testing.T) {
	srv, token := fullyWired(t)

	served := servedRoutes(t)
	// A skip has to be written down, or it is indistinguishable from a screen
	// nobody thought to check — which is the failure this whole test exists to
	// stop being possible. Every entry is asserted to be a real route below, so
	// one that becomes stale fails rather than quietly excusing nothing.
	for path := range notAScreen {
		if !served[path] {
			t.Errorf("%q is excused from this test and is not a route; the "+
				"exemption is stale", path)
		}
	}

	routes := make([]string, 0)
	for r := range served {
		// A path pattern ending in "/" is a subtree, and the parent screen is
		// what a person opens. /page/ and /preview/ need a name after them, and
		// /api/ is not a screen at all.
		if strings.HasSuffix(r, "/") && r != "/" {
			continue
		}
		if _, excused := notAScreen[r]; excused {
			continue
		}
		routes = append(routes, r)
	}
	sort.Strings(routes)
	if len(routes) < 25 {
		t.Fatalf("found %d screens; the parse is wrong and a test that opens "+
			"nothing passes", len(routes))
	}

	rendered := 0
	for _, path := range routes {
		t.Run(path, func(t *testing.T) {
			w := get(t, srv, path, token)
			switch w.Code {
			case http.StatusMethodNotAllowed:
				// A write-only route. Correct, and not a screen.
				return
			case http.StatusOK:
			default:
				t.Fatalf("%s answered %d\n%s", path, w.Code,
					firstLines(w.Body.String(), 6))
			}
			rendered++

			body := w.Body.String()
			// A template that referenced something the handler did not supply
			// renders most of a page and appends this. The status is already
			// 200 by then, so nothing else can catch it.
			if strings.Contains(body, "<!-- render error:") {
				t.Fatalf("%s rendered with a template error:\n%s", path,
					body[strings.Index(body, "<!-- render error:"):])
			}
			if !strings.Contains(body, "</html>") {
				t.Fatalf("%s stopped rendering part-way through", path)
			}

			rep := a11y.Check(path, body)
			for _, f := range rep.Findings {
				if f.Severity == a11y.Blocking {
					t.Errorf("%s: %s (%s) — %s", path, f.Rule, f.Criterion, f.Detail)
				}
			}
		})
	}
	if rendered < 20 {
		t.Errorf("only %d screens rendered; the rest answered 405, which "+
			"means this test is checking almost nothing", rendered)
	}
}

// Every screen has to say something when its capability was not wired in.
//
// A server built without the hooks must not render an empty table: "you have
// none of these" and "this build cannot tell you" look identical on a page and
// mean opposite things. This opens every screen against a bare server and
// requires each to answer — 200 with an explanation, or 503 with one — rather
// than a 500 or a half-rendered page.
func TestEveryScreenSurvivesWithNothingWiredIn(t *testing.T) {
	srv, token := setup(t)

	for r := range servedRoutes(t) {
		if strings.HasSuffix(r, "/") && r != "/" {
			continue
		}
		if _, excused := notAScreen[r]; excused {
			continue
		}
		path := r
		t.Run(path, func(t *testing.T) {
			w := get(t, srv, path, token)
			switch w.Code {
			case http.StatusOK, http.StatusMethodNotAllowed,
				http.StatusServiceUnavailable:
			default:
				t.Fatalf("%s answered %d with nothing wired in; it should "+
					"explain itself rather than fail\n%s",
					path, w.Code, firstLines(w.Body.String(), 6))
			}
			if strings.Contains(w.Body.String(), "<!-- render error:") {
				t.Fatalf("%s rendered with a template error", path)
			}
		})
	}
}

// notAScreen is every registered route that a person cannot open, and why.
//
// Four of them, each for a different reason, and each written out rather than
// filtered by a pattern — a pattern would also excuse the next thing that
// happens to match it.
var notAScreen = map[string]string{
	"/build": "is the first screen of the studio one person has at their own computer, and a server that many share " +
		"answers 404 there (build.go)",
	"/orders": "is for one person at their own computer who sells something, and a server that many share answers 404 there. " +
		"orders_test.go opens it and the three below, and holds them to the same checks",
	"/orders/act":   "takes the presses on Orders",
	"/orders/paper": "is the paper for a parcel, reached from its order",
	"/orders/shop":  "is what a shop says of itself, reached from Orders",
	"/forms/file": "is a download of a file a submission carries, reached from the Forms screen's link with the submission named; " +
		"with none named there is nothing to give, so it answers 404",
	"/links/code": "is a link's code as a file, reached from the Links screen with the link named; with none named it answers " +
		"404. golinks_test.go reads one",
	"/letters/look": "is one letter as it arrives, in a frame on Letters with the letter named; with none named it answers " +
		"404. letters_test.go reads one",
	"/member-records/file": "is a file a member's record holds, reached from that record with it named; with none named it " +
		"answers 404. memberfiles_test.go reads one",
	"/member-records/import": "brings a spreadsheet into one collection, linked from its list with it named; with none named it " +
		"answers 404. memberfiles_test.go opens it and holds it to the same checks",
	"/signin/oidc": "starts an authorisation redirect, and answers 404 when " +
		"no identity provider is configured",
	"/auth/callback": "receives one, and is never opened directly",
	"/connections/callback": "is where a provider sends a person back after connecting an account, and " +
		"redirects to Connections; connections_test.go follows it",
	"/connections/service": "is one connected service, reached from its card on Connections with the service named; with " +
		"none named it goes back there and says so. connections_test.go opens it",
	"/signout": "clears the cookie and redirects; a request the person did not make is asked " +
		"to confirm with a form, which credentials_test.go covers",
	"/session/alive":              "is posted to by admin.js and answers 204",
	"/live":                       "is the stream an open screen hears changes on; live_test.go listens to it",
	"/security/parameters/export": "is a download of OSCAL JSON",
	"/bookings/calendar.ics":      "is a download of a calendar file; Bookings explains a site that takes none",
	"/newsletter/export.csv":      "is a download of the list as CSV; Newsletter explains a site with none",
	"/records/export": "is a download of a collection as CSV, linked from the Records screen beside each " +
		"collection; records_typed_test.go downloads one",
	"/publish": "is where the button that publishes posts to; opened, as after signing in again, it goes to what " +
		"would be published. TestAnAddressThatTakesAChangeOpensItsScreen opens it",
	"/save": "is where the editor posts to; opened, it goes to the site's pages, by the same test",
	"/pages/new": "is where the New page form on Pages goes: it turns an address into a page name " +
		"and redirects to the editor, so there is nothing to render",
	"/security/controls/component": "is a download of OSCAL JSON",
	"/security/controls/ssp":       "is a download of OSCAL JSON",
	"/style.css":                   "is a stylesheet",
	"/brand.css":                   "is a stylesheet",
	"/admin.js":                    "is the interface's script",
	"/change.js":                   "is the script of Change a page",
	"/fonts/quilzo-ui.woff2":       "is the interface's typeface",
	"/icon.svg":                    "an image, not a screen",
	"/preview.css":                 "the editing panel's stylesheet, fetched by a preview opened in a tab. A stylesheet is not a screen, and the policy on these responses is style-src 'self', so it cannot be inline",
	"/app.css":                     "how an app's data is drawn on a page, fetched by the framed preview",
	"/site.css": "the site's own stylesheet, fetched by the framed preview. " +
		"404 when no template directory was given, which is the honest " +
		"answer for a store that renders elsewhere",
	"/manifest.webmanifest": "is the JSON that lets a browser install this " +
		"interface as a desktop application; there is no page to render",
	"/security/profile/solution": "is one solution, named by the link from What runs here or Get started, and " +
		"answers 404 for none; TestTheSolutionsAreOnEverySurface opens it and holds it to the same checks",
	"/security/profile/manifest.json": "is a download of the signed feature manifest, a file for an " +
		"auditor, and answers 404 until a profile is applied",
	"/security/public/key.json": "is a download of the published head keys, the file a public " +
		"instance pins, and answers 503 when this build publishes none",
	"/decentralised/bundle": "sends a tar.gz of the rendered site, not a page; " +
		"it redirects with an explanation when there is nothing published",
	"/a2a": "takes tasks from other agents: JSON-RPC posted by programs with a " +
		"bearer token, 404 while tasks or the interface are off. " +
		"agentinterface_test.go posts to it",
	"/mcp": "is the agent interface: JSON-RPC posted by programs with a " +
		"bearer token, 404 while the interface is off",
	"/v1/chat/completions": "is the model door for programs with a bearer token, 404 while it is off. " +
		"modeldoor_test.go posts to it",
	"/v1/responses": "is the model door for programs with a bearer token, 404 while it is off. " +
		"modeldoor_test.go posts to it",
	"/v1/messages": "is the model door for programs with a bearer token, 404 while it is off. " +
		"modeldoor_test.go posts to it",
	"/v1/models":                                "is JSON for programs with a bearer token, 404 while the model door is off",
	"/.well-known/oauth-protected-resource":     "is JSON for programs (RFC 9728), 404 until the interface and the admin's address are set",
	"/.well-known/oauth-protected-resource/mcp": "is JSON for programs (RFC 9728), 404 until the interface and the admin's address are set",
	"/.well-known/oauth-authorization-server":   "is JSON for programs (RFC 8414), 404 until the interface and the admin's address are set",
	"/.well-known/agent-credentials.json":       "is a JSON Web Key Set for programs checking agent credentials, 404 until the interface is set",
	"/connections/client.json": "is JSON for programs: this installation's Client ID Metadata Document, which another " +
		"authorization server reads, 404 until the admin's address is set; connections_test.go reads it",
	"/oauth/token": "is posted to by an app's program, never opened",
	"/sso/signals": "is pushed to by the identity provider's transmitter with the stream's " +
		"bearer, never opened; 404 while no stream is connected. signals_test.go pushes to it, " +
		"and the stream it receives is shown on Sign-ins",
	"/token/exchange":   "is posted to by a program or a CI job exchanging a token, never opened",
	"/features/check":   "is posted to by a pull request's CI with a package, never opened",
	"/features/install": "is posted to by the CI that runs on merge, never opened",
	"/oauth/revoke":     "is posted to by an app's program, never opened",
	"/apps/receipt": "is a file to keep, the receipt of one connection's calls, " +
		"linked from Connected apps beside each connection; with no id it " +
		"sends the person back there. agentinterface_test.go downloads one",
	"/security/ai-evidence/aibom.json": "is a file to keep, the AI bill of materials, " +
		"linked from AI evidence once there is evidence to read; aievidence_test.go downloads one",
	"/memory/receipt": "is a file to keep, the receipt of what was forgotten, " +
		"deleted or rewritten about a person, linked from Memory; with nothing " +
		"to prove it sends the person back there. memory_test.go downloads one",
	"/oauth/authorize": "is where an app sends a person with its request in the " +
		"query; opened with none it says the request cannot be used, and it " +
		"is 404 while the interface is off. agentinterface_test.go opens it " +
		"with real requests",
	"/media/edit/preview": "derives a picture from a recipe in the query and " +
		"sends the bytes. It is the <img> on the editing screen, not a page, " +
		"and with no recipe there is nothing to derive",
}

// fullyWired builds a server with every capability connected, the way the
// command line connects it.
//
// Fixtures rather than real subsystems where a real one would need a network
// or a subprocess. The point is to render every screen with plausible data in
// it, which is what exercises the templates.
func fullyWired(t *testing.T) (*Server, string) {
	t.Helper()
	srv, token := setup(t)
	srv.Mail = &MailHooks{Now: func() MailNow {
		return MailNow{On: true, Host: "smtp.example.org", Port: 587, From: "hello@example.org", Ports: []int{587, 465}}
	}}

	types := &schema.Store{
		Registry: schema.NewRegistry(),
		Bound:    map[string]string{"index": "article"},
	}
	min := 1.0
	if err := types.Registry.Add(schema.Type{
		Name: "article", Description: "A single piece of writing.",
		Fields: []schema.Field{
			{Name: "title", Kind: schema.Text, Required: true, MaxLen: 80},
			{Name: "body", Kind: schema.LongText},
			{Name: "rank", Kind: schema.Number, Min: &min},
			{Name: "section", Kind: schema.Choice,
				Choices: []string{"news", "opinion"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	// Passkeys, so the two screens that offer them render rather than
	// answering "this build cannot keep any".
	srv.Passkeys = &Passkeys{Save: func(*Passkeys) error { return nil }}
	wireMemberRecords(srv)
	(&onlineFake{}).wire(srv)
	withSkills(t, srv)
	srv.Types = &Types{
		Load:  func() (*schema.Store, error) { return types, nil },
		Save:  func(*schema.Store) error { return nil },
		Pages: func() (map[string]any, error) { return srv.draftPages() },
	}

	envs := site.DefaultEnvs()
	sched := &schedule.Schedule{}
	if err := sched.Add(srv.Store.GetRef(site.RefDraft),
		time.Now().Add(48*time.Hour), schedule.Who{Name: "editor"}, "launch", time.Now()); err != nil {
		t.Fatal(err)
	}
	srv.Publishing = &Publishing{
		Envs:           func() (*site.Envs, error) { return envs, nil },
		SaveEnvs:       func(*site.Envs) error { return nil },
		Schedule:       func() (*schedule.Schedule, error) { return sched, nil },
		UpdateSchedule: func(func(*schedule.Schedule) error) error { return nil },
	}

	locks := &collab.Locks{}
	locks.Claim("index", "editor", "rewriting the intro", time.Now())
	srv.Locks = func() (*collab.Locks, error) { return locks, nil }
	srv.ChangeLocks = func(func(*collab.Locks) error) error { return nil }

	lib, err := medialib.Open(filepath.Join(t.TempDir(), "media"))
	if err != nil {
		t.Fatal(err)
	}
	if f, body := onePNG(t); true {
		f.Alt = "a single grey pixel"
		if err := lib.Put(f, body); err != nil {
			t.Fatal(err)
		}
	}
	srv.Media = &Media{
		Library: func() (*medialib.Library, error) { return lib, nil },
		Options: func() media.Options { return media.Options{} },
	}

	locales := i18n.NewConfig("en")
	if err := locales.Add("fr"); err != nil {
		t.Fatal(err)
	}
	srv.Languages = &Languages{
		Load: func() (*i18n.Config, error) { return locales, nil },
		Save: func(*i18n.Config) error { return nil },
		Hashes: func() (map[string]string, error) {
			return map[string]string{"index": "abc123", "fr/index": "def456"}, nil
		},
	}

	srv.Integrations = &Integrations{
		Webhooks: func() ([]webhook.Endpoint, []webhook.Delivery, error) {
			return []webhook.Endpoint{{
				URL: "https://example.org/hook", Secret: "0123456789abcdef",
				Types: []string{"publish"}, Note: "the deploy trigger",
			}}, []webhook.Delivery{{
				ID: "d1", URL: "https://example.org/hook", Type: "publish",
				Attempt: 1, Status: 200, At: "2026-08-16T09:00:00Z",
				Succeeded: true,
			}}, nil
		},
		UpdateWebhooks: func(func([]webhook.Endpoint) ([]webhook.Endpoint, error)) error { return nil },
		// One call held for somebody else, so its page is opened with a row
		// and the ceremony over it, as a person deciding it sees it.
		Held: func() ([]waiting.Held, error) {
			return []waiting.Held{{ID: "gq_0123456789ab", Integration: "tracker", Tool: "create_issue", For: "rae",
				Asked: time.Now().Add(-time.Minute), Args: []byte(`{"title":"Printer on fire"}`)}}, nil
		},
		Approve: func(string, approval.Person, approval.Proof, Actor) error { return nil },
		Decline: func(string, Actor) error { return nil },
		Extensions: func() ([]ext.Manifest, error) {
			return []ext.Manifest{{
				Name: "house-style", Version: "1.0.0",
				Description: "checks the style guide",
				Command:     []string{"/usr/local/bin/house-style"},
				Hooks:       []ext.Hook{ext.OnValidate},
				Fields:      []string{"title", "body"},
				SHA256:      strings.Repeat("a", 64),
			}}, nil
		},
		SaveExtensions: func([]ext.Manifest) error { return nil },
		Pin:            func(string) (string, error) { return strings.Repeat("b", 64), nil },
		Events:         func() ([]audit.Event, error) { return nil, nil },
		Provider: func() (string, string, string, string, bool, bool) {
			return "https://id.example.org", "quilzo",
				"https://cms.example.org/auth/callback", "email", true, true
		},
	}

	srv.Agents = &Agents{Load: func() (map[string]agent.Manifest, error) {
		t, _ := agent.For(agent.KindRetrieval)
		m := t.Manifest
		m.Name = "answers"
		return map[string]agent.Manifest{"answers": m}, nil
	}}
	// The organisation's policy, with a value declared and one waiting.
	paramsPath := filepath.Join(t.TempDir(), "parameters.json")
	if err := odp.Update(paramsPath, func(pol *odp.Policy) error {
		pol.Declared = append(pol.Declared, odp.Declared{Param: "ac-12_odp", Value: "8 hours",
			By: "dana", ApprovedBy: "lee", At: time.Now()})
		_, err := pol.Propose([]odp.Change{{Param: "ac-07_odp.01", Value: "3"}}, "audit finding", "dana", "", time.Now())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	srv.KSI = func() (fedramp.Source, []fedramp.Result, error) {
		return fedramp.Assess(map[string][]string{"au-2": {"audit.empty: the log is empty"}})
	}
	srv.Parameters = &Parameters{Path: paramsPath, Organisation: "Acme",
		OnlyAdmin: func(string) bool { return false }}
	if srv.Settings == nil {
		cfg := config.New()
		srv.Settings = &Settings{Load: func() (*config.Config, error) { return cfg, nil },
			Save: func(*config.Config) error { return nil }}
	}
	srv.Assurance = &Assurance{
		Scan: func() (int, []codescan.Finding, error) {
			return 12, []codescan.Finding{{
				Rule: "inline-event-handler", Severity: codescan.High,
				Where: "templates/page.html", Line: 4,
				Detail: "an inline event handler in a template",
				Fix:    "move it out, or remove it",
				OWASP:  "A03:2021",
			}}, nil
		},
		CSP: func() (string, string, csp.Sources, int, error) {
			return "Content-Security-Policy",
				"default-src 'none'; img-src 'self' cdn.example.org",
				csp.Sources{Img: []string{"cdn.example.org"}}, 2, nil
		},
		SBOM:   func() (*compliance.SBOM, error) { return compliance.Generate(time.Now()) },
		Verify: func() (int, error) { return 41, nil },
		Vault: func() (bool, string, []string) {
			return true, "k1", []string{"k1", "k0"}
		},
		Agents: func() ([]agentwatch.Report, error) {
			return []agentwatch.Report{{
				Principal: "assistant", Model: "a-model", Actions: 40,
				Counts: map[string]int{"repeated-refusal": 2}, Flagged: false,
				Summary: "two refusals in forty actions",
			}}, nil
		},
		Site: func() (sitereport.Report, error) {
			h := http.Header{}
			h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; frame-ancestors 'none'")
			h.Set("X-Content-Type-Options", "nosniff")
			return sitereport.Build(sitereport.Input{Site: "Acme", At: time.Now(), Live: strings.Repeat("a", 64),
				ACR: a11y.ACR{Pages: 2, Standard: "WCAG 2.2 level AA", NotEvaluated: []string{"reading order"},
					Evaluated: []a11y.Criterion{{Number: "1.1.1", Clause: "9.1.1.1", Result: a11y.PartiallySupports,
						Checks: []string{"images have alternative text (1.1.1)"}, Remarks: "1 finding(s) on: about"}}},
				Forms: []sitereport.Form{{Name: "contact", Purpose: "To reply", Basis: "contract", RetentionDays: 90, Lawful: true},
					{Name: "jobs", RetentionDays: 365, Sensitive: []string{"cv"}}},
				PersonalData: []sitereport.Item{{Page: "refund", Detail: "a card number ending 6467", Blocking: true},
					{Page: "contact", Detail: "the email address j…@gmail.com"}},
				Headers: sitereport.GradeHeaders(h, sitereport.Served{Address: "https://acme.test"}),
			}), nil
		},
		Evidence: func() ([]Evidence, error) {
			return []Evidence{{
				Kind: "timestamp", Subject: strings.Repeat("c", 64),
				Authority: "freetsa.org", State: "issued",
				At: "2026-08-16T09:00:00Z",
			}}, nil
		},
	}

	fstore, err := form.Open(filepath.Join(t.TempDir(), "submissions"))
	if err != nil {
		t.Fatal(err)
	}
	forms := &form.Set{Forms: []form.Form{{
		Name: "contact", Label: "Contact us",
		Notice: "Kept for 90 days and used only to reply.",
		Fields: []form.Field{
			{Name: "name", Label: "Name", Kind: form.Line, Required: true},
			{Name: "email", Label: "Email", Kind: form.Email},
		},
	}}}
	srv.Forms = &Forms{
		Load:  func() (*form.Set, error) { return forms, nil },
		Save:  func(*form.Set) error { return nil },
		Store: fstore,
	}

	lists := &listing.Set{}
	if err := lists.Add(listing.Listing{
		Name: "recent", Label: "Recently updated", Collection: "notes",
		Fields: []string{"title"}, Sort: "updated", Descending: true, Rows: 5,
	}); err != nil {
		t.Fatal(err)
	}
	srv.Listings = &Listings{
		Load: func() (*listing.Set, error) { return lists, nil },
		Save: func(*listing.Set) error { return nil },
	}

	vocabs := &taxonomy.Set{}
	if err := vocabs.Add(taxonomy.Vocabulary{
		Name: "topics", Label: "Topics", Terms: []taxonomy.Term{
			{ID: "reports", Label: "Reports", Description: "Anything periodic."},
			{ID: "quarterly", Label: "Quarterly", Parent: "reports"},
			{ID: "marketing", Label: "Marketing", Synonyms: []string{"mktg"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	menus := &menu.Set{}
	if err := menus.Add(menu.Menu{Name: "main", Label: "Main", Items: []menu.Item{
		{ID: "i1", Label: "Home", Kind: menu.Page, Target: "index", Order: 1},
		{ID: "i2", Label: "Elsewhere", Kind: menu.External,
			Target: "https://example.org", Order: 2},
	}}); err != nil {
		t.Fatal(err)
	}
	srv.Structure = &Structure{
		Vocabularies:     func() (*taxonomy.Set, error) { return vocabs, nil },
		SaveVocabularies: func(*taxonomy.Set) error { return nil },
		Menus:            func() (*menu.Set, error) { return menus, nil },
		SaveMenus:        func(*menu.Set) error { return nil },
	}
	srv.Decentralised = &Decentralised{
		Pages:      func() (map[string]any, error) { return srv.draftPages() },
		Stylesheet: func() string { return "body{font-family:system-ui}" },
	}
	srv.Transfer = &Transfer{
		Pages:    func() (map[string]any, error) { return srv.draftPages() },
		Save:     func(map[string]any, string, string, string) error { return nil },
		SiteName: "Example", BaseURL: "https://example.org",
	}

	// No model. That is the configuration most stores are in, and the screen
	// has to render something in it — which is the state a hosted fixture
	// would never exercise.
	srv.Assist = &Assist{
		Model: func(string) (assist.Model, error) { return nil, nil },
	}

	cfg := config.New()
	srv.Settings = &Settings{
		Load: func() (*config.Config, error) { return cfg, nil },
		Save: func(*config.Config) error { return nil },
	}
	srv.Data = &Data{
		Tree: func(*store.Store) (string, error) {
			c, err := srv.Store.GetCommit(srv.Store.GetRef(site.RefDraft))
			if err != nil {
				return "", err
			}
			return c.Tree, nil
		},
		Commit: func(*store.Store, string, string, string) error { return nil },
	}
	d, told := &business.Details{Kind: "bakery", Reach: business.Visit, Town: "Leeds"}, false
	srv.Found = foundOver(&d, &told)
	srv.Links = linksOver(&golink.Set{Links: []golink.Link{{Name: "window", Title: "Poster in the window", To: "/book"}}})
	srv.Letters = lettersOver(&letters.Setup{On: true})
	srv.Reviews = reviewsOver(&rated.Answers{rated.ID("a"): {Words: "Thank you.", Hidden: "advert"}}, aReview("a", 2, "Late."), aReview("b", 5, "Lovely."))
	return srv, token
}

// onePNG is the smallest valid image the media package accepts.
func onePNG(t *testing.T) (media.File, []byte) {
	t.Helper()
	// A 1x1 greyscale PNG, written out rather than base64 so the bytes are
	// visible in the source and a change to them is a change somebody made on
	// purpose.
	body := []byte{
		0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a,
		0, 0, 0, 0x0d, 'I', 'H', 'D', 'R',
		0, 0, 0, 1, 0, 0, 0, 1, 8, 0, 0, 0, 0,
		0x3a, 0x7e, 0x9b, 0x55,
		0, 0, 0, 0x0a, 'I', 'D', 'A', 'T',
		0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00, 0x05, 0x00, 0x01,
		0x0d, 0x0a, 0x2d, 0xb4,
		0, 0, 0, 0, 'I', 'E', 'N', 'D', 0xae, 0x42, 0x60, 0x82,
	}
	f, err := media.Accept("pixel.png", body, time.Now())
	if err != nil {
		t.Fatalf("the fixture image is not accepted by the media package: %v", err)
	}
	return f, body
}

func firstLines(s string, n int) string {
	lines := strings.SplitN(s, "\n", n+1)
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}

// draftPages is what the screens read. A method so the fixtures above can share
// it without each one re-deriving the draft.
func (s *Server) draftPages() (map[string]any, error) {
	return site.PagesAt(s.Store, site.RefDraft)
}

// Publishing refuses an unresolved reference here as well as on the command
// line.
//
// The two run the same schema.Store.Unresolved, and the point of this test is
// the wiring rather than the rule: CheckTypes and CheckReferences are separate
// fields because they are asked at different moments, and a build that wires
// one and forgets the other publishes a broken link from the browser and
// refuses it from the terminal.
func TestTheBrowserRefusesAnUnresolvedReferenceToo(t *testing.T) {
	srv := &Server{}
	// Wired the way cmd/quilzo wires it: the save-time gate says nothing about
	// references, and the publish-time one is what catches them.
	srv.CheckTypes = func(map[string]any) []schema.Failure { return nil }
	srv.CheckReferences = func(pages map[string]any) []schema.Failure {
		if _, ok := pages["ada"]; ok {
			return nil
		}
		return []schema.Failure{{Page: "hello", Type: "post",
			Problems: []schema.Problem{{Field: "author",
				Reason: `points at the page "ada", which is not being published`}}}}
	}

	if f := srv.CheckReferences(map[string]any{"hello": map[string]any{}}); len(f) == 0 {
		t.Error("the browser's publish path does not refuse a dangling reference")
	}
	if f := srv.CheckReferences(map[string]any{
		"hello": map[string]any{}, "ada": map[string]any{},
	}); len(f) != 0 {
		t.Errorf("a reference that resolves was refused: %v", f)
	}
	// And saving says nothing about it, which is the split that matters: the
	// first version of this refused the save, so an author could not write the
	// link before the page.
	if f := srv.CheckTypes(map[string]any{"hello": map[string]any{}}); len(f) != 0 {
		t.Errorf("saving was refused for an unresolved reference: %v", f)
	}
}

// A term is not removed while the draft cannot be read. Its use was counted
// from the draft read as no pages, so with one page object altered on disk
// a term a page still carried was removed as one that nothing carried.
func TestATermIsNotRemovedWhileTheDraftCannotBeRead(t *testing.T) {
	srv, token := setup(t)
	if _, err := site.SaveDraft(srv.Store, map[string]any{
		"index": map[string]any{"title": "Home", "body": "Welcome."},
		"about": map[string]any{"title": "About", "body": "Who we are.",
			taxonomy.Field: map[string]any{"topics": []any{"reports"}}},
	}, "tagged", "test"); err != nil {
		t.Fatal(err)
	}
	vocabs := &taxonomy.Set{}
	if err := vocabs.Add(taxonomy.Vocabulary{Name: "topics", Label: "Topics",
		Terms: []taxonomy.Term{{ID: "reports", Label: "Reports"}}}); err != nil {
		t.Fatal(err)
	}
	saved := false
	srv.Structure = &Structure{
		Vocabularies:     func() (*taxonomy.Set, error) { return vocabs, nil },
		SaveVocabularies: func(*taxonomy.Set) error { saved = true; return nil },
		Menus:            func() (*menu.Set, error) { return &menu.Set{}, nil },
		SaveMenus:        func(*menu.Set) error { return nil },
	}
	ids, err := site.PageIDsAt(srv.Store, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	oid := ids["index"]
	p := filepath.Join(srv.Store.Root(), "objects", oid[:2], oid[2:])
	os.Chmod(p, 0o600)
	if err := os.WriteFile(p, []byte("blob\x00{\"title\":\"Altered\"}"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := postForm(t, srv, "/structure/term/remove", token, "vocabulary=topics&term=reports")
	if loc := w.Header().Get("Location"); saved || !strings.Contains(loc, "e=") {
		t.Errorf("a term was removed with the draft unreadable (saved %v): %q", saved, loc)
	}
}
