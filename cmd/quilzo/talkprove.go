// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/a11y"
	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/browser"
	"github.com/quilzo/quilzo/internal/buildchat"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// The last check of a change, made when the model that made it says it is
// done and decided by none (admin.Assist.Prove). trySite, after each
// change, reads the pages; this uses them: every form on them is filled in
// and sent to a copy that is thrown away, a page for members is asked for by
// somebody who is not one, and each page is drawn as wide as a computer's
// screen and a phone's and measured.

// proveSite is what a visitor would find wrong with the named pages of a
// site made of pages.
func proveSite(ctx context.Context, root string, s *store.Store, tplDir string, pages map[string]any, open []string, by admin.Actor, model string) (admin.Tried, error) {
	var out admin.Tried
	add := func(page, detail string, fix bool) {
		t := admin.Trouble{Finding: buildchat.Finding{Page: page, Detail: detail}, Fix: fix}
		if !slices.Contains(out.Found, t) {
			out.Found = append(out.Found, t)
		}
	}
	open = open[:min(len(open), maxTried)]
	commit, err := asCommit(s, pages)
	if err != nil {
		return out, err
	}
	served, why, err := siteToProve(root, tplDir, commit)
	if err != nil {
		return out, err
	}

	// A page for members is asked for as it is, and then looked at as a
	// member has it: in a copy that is open to everybody, served nowhere.
	unlocked, locked, asked := map[string]any{}, false, commit
	for name, body := range pages {
		unlocked[name] = body
	}
	for _, name := range open {
		page, _ := pages[name].(map[string]any)
		if !site.MembersOnly(page) {
			continue
		}
		locked = true
		bare := map[string]any{}
		for k, v := range page {
			if k != site.MembersOnlyField {
				bare[k] = v
			}
		}
		unlocked[name] = bare
		switch code := askSite(served.Handler(), addressOf(name)).Code; {
		case code/100 == 2:
			add(name, "is for people with an account, and shows without one", true)
		case code == http.StatusNotFound:
			add(name, "is for people with an account, and accounts are off, so nobody can open it. They are turned on in Settings, at “accounts for the site's visitors”", false)
		default:
			said, err := usedByMember(root, tplDir, addressOf(name), asked, by, model)
			if err != nil {
				return out, err
			}
			for _, what := range said {
				add(name, what, true)
			}
		}
	}
	if locked {
		if commit, err = asCommit(s, unlocked); err != nil {
			return out, err
		}
		if served, why, err = siteToProve(root, tplDir, commit); err != nil {
			return out, err
		}
	}

	visit := tryDoor(served.Handler())
	var drawn []string
	for _, name := range open {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		at := &url.URL{Path: addressOf(name)}
		rec := askSite(visit, at.Path)
		if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
			if rec.Code/100 == 5 && locked {
				add(name, "does not open: "+whyNot(rec, *why), true)
			}
			continue // Said by trySite.
		}
		drawn = append(drawn, name)
		page := rec.Body.String()
		doc := browser.ParseDocument(page, at)
		for _, what := range doc.Idle(len(public.ScriptsIn(page)) > 0) {
			add(name, "has “"+clip(what, 80)+"” to press, and pressing it does nothing", true)
		}
		for _, src := range picturesOn(page, at) {
			if code := askSite(visit, src).Code; code >= 400 {
				add(name, "shows a picture that is not there: "+clip(src, 120), true)
			}
		}
		body, _ := pages[name].(map[string]any)
		if form, _ := body["form"].(string); strings.TrimSpace(form) != "" && !strings.Contains(page, `"/form/`+form+`"`) {
			add(name, "is to have the form “"+clip(form, 60)+"”, and it is not on the page: there is no such form, or the page's layout shows none", true)
		}
		for _, a := range doc.Answers(time.Now()) {
			if !strings.HasPrefix(a.Action, "/form/") && !strings.HasPrefix(a.Action, "/newsletter/subscribe") || a.Not != "" {
				continue // What only a person can give, or an account can send.
			}
			said, err := formTaken(root, tplDir, at.Path, commit, "", a, by, model)
			if err != nil {
				return out, err
			}
			if said != "" {
				add(name, "has a form that does not take an answer: "+said, true)
			}
		}
	}
	if len(drawn) == 0 || !canSee(root) {
		return out, nil
	}
	flaws, err := measureDrawn(ctx, root, served, commit, drawn)
	for _, f := range flaws {
		add(f.Page, f.Detail, true)
	}
	out.Drawn = err == nil
	return out, err
}

// siteToProve is the site at a commit, to ask pages of, and what it says
// when it cannot make one.
func siteToProve(root, tplDir, commit string) (*public.Site, *string, error) {
	design, err := loadDesign(tplDir)
	if err != nil {
		return nil, nil, fmt.Errorf("nothing to render against: %w", err)
	}
	st, err := siteFor(root, design, siteOpts{Commit: commit})
	if err != nil {
		return nil, nil, err
	}
	why := new(string)
	st.OnTrouble = func(err error) { *why = err.Error() }
	return st, why, nil
}

// askSite is what a site answers a visitor who is signed in to nothing.
func askSite(h http.Handler, at string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, at, nil)
	req.Header.Set("User-Agent", "quilzo-site-try")
	h.ServeHTTP(rec, req)
	return rec
}

// maxPictures bounds the pictures of one page that are asked for.
const maxPictures = 60

// picturesOn are the site's own pictures on a page, each once.
func picturesOn(page string, from *url.URL) []string {
	var out []string
	for _, t := range a11y.Tags(page) {
		if t.Closing || t.Name != "img" {
			continue
		}
		ref, err := url.Parse(strings.TrimSpace(html.UnescapeString(t.Attrs["src"])))
		if err != nil || ref.Path == "" || ref.Scheme != "" || ref.Host != "" {
			continue
		}
		if at := from.ResolveReference(ref).RequestURI(); !slices.Contains(out, at) && len(out) < maxPictures {
			out = append(out, at)
		}
	}
	return out
}

// usedByMember is what somebody signed in finds wrong with a page: that it
// does not open for them, or that what they write in the app is not taken.
func usedByMember(root, tplDir, path, commit string, by admin.Actor, model string) ([]string, error) {
	res, err := trySiteAt(root, tplDir, path, siteOpts{Commit: commit}, []tryStep{{As: asMember}}, tryBy{Principal: by.Name, Kind: audit.KindAI, Model: model})
	if err != nil || res.Start.doc == nil {
		return nil, err
	}
	if res.Start.Status/100 == 5 {
		return []string{"does not open for somebody signed in: " + res.Start.Why}, nil
	}
	var out []string
	for _, a := range res.Start.doc.Answers(time.Now()) {
		if !strings.HasPrefix(a.Action, "/app/") && !strings.HasPrefix(a.Action, "/my/") || a.Not != "" {
			continue // The account's own, or what only a person can give.
		}
		said, err := formTaken(root, tplDir, path, commit, asMember, a, by, model)
		if err != nil {
			return nil, err
		}
		if said != "" {
			out = append(out, "has a form that does not take a member's answer: "+said)
		}
	}
	return out, nil
}

// formTaken fills in a form of a page and sends it, as a visitor or as
// whoever as is, and says why it was not taken, or "" when it was.
func formTaken(root, tplDir, path, commit, as string, a browser.Answer, by admin.Actor, model string) (string, error) {
	if a.Press == "" {
		return "it has no button to send it", nil
	}
	var steps []tryStep
	if as != "" {
		steps = append(steps, tryStep{As: as})
	}
	for _, f := range a.Fill {
		steps = append(steps, tryStep{Fill: f.Name, Value: f.Value})
	}
	steps = append(steps, tryStep{Press: a.Press})
	res, err := trySiteAt(root, tplDir, path, siteOpts{Commit: commit}, steps, tryBy{Principal: by.Name, Kind: audit.KindAI, Model: model})
	if err != nil {
		return "", err
	}
	last := res.Steps[len(res.Steps)-1]
	switch {
	case last.Refused != "":
		return last.Refused, nil
	case last.Page != nil && last.Page.Status >= 400:
		said, words := fmt.Sprintf("sending it answers %d", last.Page.Status), last.Page.Said
		if words == "" {
			words = strings.Join(strings.Fields(last.Page.Outline), " ")
		}
		if words != "" {
			said += ", " + clip(words, 200)
		}
		return said, nil
	}
	return "", nil
}

// measureDrawn draws pages of a site at both widths in one browser, which
// can reach nothing but that site, and gives what is wrong with each. What
// was found before it had to stop is given with the error.
func measureDrawn(ctx context.Context, root string, st *public.Site, commit string, open []string) ([]buildchat.Finding, error) {
	ctx, cancel := context.WithTimeout(ctx, seeWait)
	defer cancel()
	release, err := takeBrowserSlot(ctx, root, "prove-"+commit, browserSessions(root), func() {})
	if err != nil {
		return nil, err
	}
	defer release()
	b, end, err := sealedBrowser(ctx, root)
	if err != nil {
		return nil, err
	}
	defer end()
	var out []buildchat.Finding
	h, base := tryDoor(st.Handler()), ownAddress(st)
	for _, name := range open {
		for _, phone := range []bool{false, true} {
			flaws, err := browser.Measure(ctx, b, h, base, addressOf(name), phone)
			if err != nil {
				return out, err
			}
			for _, f := range flaws {
				out = append(out, buildchat.Finding{Page: name, Detail: f})
			}
		}
	}
	return out, nil
}
