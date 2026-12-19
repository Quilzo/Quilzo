// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// builtSite is a site an agent's build would make, installed: its pages
// in the draft, some with blanks, one with a contact form.
func builtSite(t *testing.T) (root, design string) {
	t.Helper()
	root, design = siteStore(t)
	builtAndInstalled(t, root, feature.SiteBrief{Description: "A plumber in Leeds: boilers, leaks and bathrooms",
		Name: "Leeds Plumbing"}, false)
	return root, design
}

// A page is seen as a visitor would get it once the draft is published:
// its outline, with what a visitor acts on given references, the blanks
// still on it, and the scripts it carries: a built site has a question
// box, so the assistant's launcher, admitted by its hash and no other.
func TestAPageIsSeenAsAVisitorWouldGetIt(t *testing.T) {
	root, design := builtSite(t)
	v, err := viewSite(root, design, "/", true)
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != 200 || !v.Draft || !strings.Contains(v.Outline, "Leeds Plumbing") || len(v.Elements) == 0 {
		t.Fatalf("%+v", v)
	}
	if len(v.Scripts) != 1 || v.Scripts[0].On != "an assistant's launcher" ||
		strings.Count(v.ScriptPolicy, "sha256-") != 1 || v.ChecksRun == 0 {
		t.Errorf("scripts %+v under %q, %d checks", v.Scripts, v.ScriptPolicy, v.ChecksRun)
	}
	if len(v.Blanks) == 0 {
		t.Error("the home page's blanks are not named")
	}
	for i, e := range v.Elements {
		if want := "e" + itoa(i+1); e.Ref != want || e.Role == "" {
			t.Errorf("element %d is %+v, not %s", i, e, want)
		}
	}

	// Each blank the build left is named on the pages it is on.
	pages, _ := draftPages(root)
	known, _ := builderBlanks(root)
	whats, on := siteBlanks(pages, known)
	if len(whats) == 0 {
		t.Fatal("the build left nothing to fill in")
	}
	page := on[whats[0]][0]
	path := "/" + page
	if page == "index" {
		path = "/"
	}
	if v, err = viewSite(root, design, path, true); err != nil || !slices.Contains(v.Blanks, whats[0]) {
		t.Fatalf("%s: blanks %v, want %q (%v)", path, v.Blanks, whats[0], err)
	}

	// The contact form: its fields, one that must be filled in, and the
	// button that sends it, which commits to something.
	var form *siteView
	for name := range pages {
		if pv, err := viewSite(root, design, "/"+name, true); err == nil {
			for _, e := range pv.Elements {
				if e.Role == "button" && e.Consequential != "" {
					form = pv
				}
			}
		}
	}
	if form == nil || !strings.Contains(form.Outline, "required") {
		t.Fatalf("no page shows a form that sends: %+v", form)
	}

	// Published, the page is the live one and has no blanks to name.
	if v, _ := viewSite(root, design, "/", false); v.Status == 200 {
		t.Fatalf("a site with nothing published shows %+v", v)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(s, ""); err != nil {
		t.Fatal(err)
	}
	if v, err := viewSite(root, design, "/", false); err != nil || v.Status != 200 || v.Draft || len(v.Blanks) != 0 ||
		!strings.Contains(v.Outline, "Leeds Plumbing") {
		t.Fatalf("published: %+v %v", v, err)
	}
}

// A page with no script on it is sent with a policy that lets none run,
// and says so.
func TestAPageWithNoScriptSaysNoneRuns(t *testing.T) {
	root, design := siteStore(t)
	if err := installFeatureFile(root, sitePackage(t, "bakery", "1.0.0", "#7a4a1d"), "", "", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	v, err := viewSite(root, design, "/", true)
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != 200 || len(v.Scripts) != 0 || v.ScriptPolicy != "'none'" ||
		!strings.Contains(v.Outline, "Fresh every morning") {
		t.Fatalf("%+v", v)
	}
}

// A link to a page the site does not have is named with what the site
// answers, and a link to one it has is not; links elsewhere are not asked.
func TestALinkToNoPageIsNamed(t *testing.T) {
	root, design := builtSite(t)
	putDraftPage(t, root, "offers", map[string]any{"title": "Offers", "sections": []any{
		map[string]any{"cta": map[string]any{"title": "Book", "cta_label": "See the old offer", "cta_href": "/old-offer#top"}},
		map[string]any{"cta": map[string]any{"title": "Home", "cta_label": "Back home", "cta_href": "/"}},
		map[string]any{"cta": map[string]any{"title": "Away", "cta_label": "A supplier", "cta_href": "https://example.org/x"}},
	}})
	v, err := viewSite(root, design, "/offers", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Nowhere) != 1 || v.Nowhere[0].Href != "/old-offer#top" || v.Nowhere[0].Status != 404 {
		t.Fatalf("links nowhere: %+v\n%s", v.Nowhere, v.Outline)
	}
}

// A script a feature turned on is named, with the setting that did; what
// the site sends that is not a page, and a path that is not the site's own,
// are said to be so.
func TestScriptsAndWhatIsNotAPageAreSaidSo(t *testing.T) {
	root, design := builtSite(t)
	setConfigs(t, root, map[string]string{"site.offline": "true"})
	v, err := viewSite(root, design, "/", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Scripts) != 2 || v.Scripts[0].On != "site.offline" || strings.Count(v.ScriptPolicy, "sha256-") != 2 {
		t.Errorf("scripts %+v under %q", v.Scripts, v.ScriptPolicy)
	}
	if v, err := viewSite(root, design, "/no-such-page", true); err != nil || v.Status != 404 || v.ChecksRun != 0 ||
		len(v.Access) != 0 {
		t.Errorf("a page that is not there was checked as one: %+v %v", v, err)
	}
	if v, err := viewSite(root, design, "/manifest.webmanifest", true); err != nil ||
		!strings.HasPrefix(v.Type, "application/manifest+json") || v.Outline != "" {
		t.Errorf("the manifest: %+v %v", v, err)
	}
	for _, p := range []string{"//evil.example/x", "/a b", `\x`, "/a\x00"} {
		if _, err := viewSite(root, design, p, true); err == nil {
			t.Errorf("%q was asked of the site", p)
		}
	}
	if err := siteViewCmd(root, []string{"//evil.example/"}); err == nil {
		t.Error("the command took another site's address")
	}
}

// Over MCP, the draft is shown to whoever may read all of it, since its
// menus name every page in it; the published site is anybody's.
func TestTheDraftIsShownOnlyToWhoeverMayReadAllOfIt(t *testing.T) {
	root, design := builtSite(t)
	pages, _ := draftPages(root)
	var denied string
	for name := range pages {
		if name != "index" {
			denied = name
			break
		}
	}
	if _, err := updatePolicy(root, func(p *auth.Policy) error {
		if err := p.Grant(auth.Binding{Principal: "rae", Role: auth.RoleReader, Resource: "/"}); err != nil {
			return err
		}
		return p.Grant(auth.Binding{Principal: "rae", Role: auth.RoleReader, Resource: "/" + denied, Deny: true})
	}); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	rae := human("rae")
	rae.Role = auth.RoleReader
	call := func(c *Caller, args map[string]any) (map[string]any, string) {
		srv := buildMCP(root, s, c, design)
		params, _ := json.Marshal(map[string]any{"name": "quilzo_read",
			"arguments": map[string]any{"operation": "site_view", "arguments": args}})
		resp := srv.Handle(mcp.Request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call", Params: params})
		b, _ := json.Marshal(resp.Result)
		var res struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		}
		_ = json.Unmarshal(b, &res)
		if resp.Error != nil || res.IsError || len(res.Content) == 0 {
			msg := ""
			if resp.Error != nil {
				msg = resp.Error.Message
			} else if len(res.Content) > 0 {
				msg = res.Content[0].Text
			}
			return nil, msg
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(res.Content[0].Text), &out); err != nil {
			return nil, res.Content[0].Text
		}
		return out, ""
	}
	if out, refused := call(asAdmin("dana"), map[string]any{"path": "/", "draft": true}); refused != "" ||
		out["status"] != float64(200) || !strings.Contains(out["outline"].(string), "Leeds Plumbing") {
		t.Fatalf("dana: %v %s", out, refused)
	}
	if out, refused := call(rae, map[string]any{"path": "/", "draft": true}); refused == "" ||
		strings.Contains(refused, denied) {
		t.Fatalf("rae was shown the draft, or told the page denied her: %v %q", out, refused)
	}
	if _, refused := call(rae, map[string]any{"path": "/"}); refused != "" {
		t.Fatalf("rae was refused the published site: %s", refused)
	}
	if _, refused := call(asAdmin("dana"), map[string]any{"path": "//evil.example/"}); refused == "" {
		t.Fatal("another site's address was asked")
	}
}

// A site built to serve the draft, or an environment, is sent with the
// content policy made for the pages it serves. Made from the live site's,
// a picture the draft added from another host was blocked in it, and the
// draft was not the page it would publish.
func TestASiteIsSentWithThePolicyOfThePagesItServes(t *testing.T) {
	root, design := siteStore(t)
	if err := installFeatureFile(root, sitePackage(t, "bakery", "1.0.0", "#7a4a1d"), "", "", asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(s, ""); err != nil {
		t.Fatal(err)
	}
	putDraftPage(t, root, "gallery", map[string]any{"title": "Gallery", "image": "https://img.example.org/loaf.jpg"})
	d, err := loadDesign(design)
	if err != nil {
		t.Fatal(err)
	}
	policy := func(ref string) string {
		st, err := siteFor(root, d, siteOpts{Ref: ref})
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		st.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		return directive(rec.Header().Get("Content-Security-Policy"), "img-src")
	}
	if p := policy(site.RefDraft); !strings.Contains(p, "img.example.org") {
		t.Errorf("the draft is sent with img-src %q", p)
	}
	if p := policy(""); strings.Contains(p, "img.example.org") {
		t.Errorf("the live site, which has no such picture, is sent with img-src %q", p)
	}
}

// A site built to serve the draft draws its listings from the draft's
// records, as the preview does: a product deleted in the draft is gone
// from the draft's shop and still in the live one until it is published.
func TestTheDraftIsDrawnWithItsOwnRecords(t *testing.T) {
	root, _ := shopStore(t)
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := draftTree(s)
	if err != nil {
		t.Fatal(err)
	}
	recs, _, err := collection.List(s, tree, "products", collection.Query{Limit: 50})
	if err != nil || len(recs) == 0 {
		t.Fatalf("%d products: %v", len(recs), err)
	}
	gone, _ := recs[0].Fields["slug"].(string)
	if err := recordsDelete(root, []string{"products", recs[0].ID}); err != nil {
		t.Fatal(err)
	}
	layout := render.OneLayout(`<!doctype html><html lang="en"><head><title>{{ page.title }}</title></head><body>` +
		`{% for row in listings.catalogue.rows %}<p>{{ row.slug }}</p>{% end %}</body></html>`)
	shop := func(ref string) string {
		st, err := siteFor(root, &Design{Layouts: layout}, siteOpts{Ref: ref})
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		st.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/shop", nil))
		return rec.Body.String()
	}
	if live := shop(""); gone == "" || !strings.Contains(live, "<p>"+gone+"</p>") {
		t.Fatalf("the live shop lacks %q:\n%s", gone, live)
	}
	if draft := shop(site.RefDraft); strings.Contains(draft, "<p>"+gone+"</p>") || !strings.Contains(draft, "<p>") {
		t.Fatalf("the draft's shop still shows %q, deleted in the draft:\n%s", gone, draft)
	}
}

// At the command line too, the draft is shown to whoever may read all of
// it, and the page comes with what is on it.
func TestTheCommandShowsTheDraftToWhoeverMayReadAllOfIt(t *testing.T) {
	root, design := builtSite(t)
	pages, _ := draftPages(root)
	var denied string
	for name := range pages {
		if name != "index" {
			denied = name
			break
		}
	}
	pol, err := loadPolicy(root)
	if err != nil {
		t.Fatal(err)
	}
	pol.Grant(auth.Binding{Principal: "rae", Role: auth.RoleReader, Resource: "/"})
	pol.Grant(auth.Binding{Principal: "rae", Role: auth.RoleReader, Resource: "/" + denied, Deny: true})
	saveJSON(policyPath(root), pol)
	toks := &auth.TokenStore{}
	issue := func(who string, role auth.Role) string {
		secret, _, err := toks.Issue(who, who, role, "/", time.Hour, auth.RoleAdmin)
		if err != nil {
			t.Fatal(err)
		}
		return secret
	}
	dana, rae := issue("dana", auth.RoleAdmin), issue("rae", auth.RoleReader)
	saveJSON(tokensPath(root), toks)
	defer func(old string) { flagToken = old }(flagToken)
	saved := w
	defer func() { w = saved }()
	var b bytes.Buffer
	w = out.New(false)
	w.Out = &b

	flagToken = rae
	if err := siteViewCmd(root, []string{"/", "--draft", "--templates", design}); err == nil ||
		strings.Contains(err.Error(), denied) {
		t.Fatalf("rae was shown the draft, or told the page denied her: %v", err)
	}
	flagToken = dana
	if err := siteViewCmd(root, []string{"/", "--draft", "--templates", design}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"draft · 200", "[e1]", "scripts", "an assistant's launcher", "links", "access", "blanks"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("the page shown lacks %q:\n%s", want, b.String())
		}
	}
}
