// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collab"
	publishgate "github.com/quilzo/quilzo/internal/gate"
	"github.com/quilzo/quilzo/internal/site"
)

// blanked is a draft that says [[your address]] and [[your hours]] until
// they are written in, checked as a publish checks it.
func blanked(t *testing.T) (srv *Server, token string, wrote *[]map[string]string) {
	t.Helper()
	srv, token = setup(t)
	wireFeatures(srv)
	left := map[string]bool{"your address": true, "your hours": true}
	wrote = &[]map[string]string{}
	srv.Features.Blanks = func() ([]string, map[string][]string, error) {
		var whats []string
		on := map[string][]string{}
		for _, w := range []string{"your address", "your hours"} {
			if left[w] {
				whats, on[w] = append(whats, w), []string{"index"}
			}
		}
		return whats, on, nil
	}
	srv.Features.Fill = func(v map[string]string, by Actor) (int, []string, error) {
		if by.Name == "" {
			t.Error("nobody is said to have written it")
		}
		*wrote = append(*wrote, v)
		for w, value := range v {
			if strings.Contains(value, "[[") {
				return 0, nil, errors.New("that is how a blank is written")
			}
			delete(left, w)
		}
		return len(v), []string{"index"}, nil
	}
	srv.ContentGates = func(string) (*publishgate.Report, []publishgate.Finding, error) {
		if len(left) == 0 {
			return nil, nil, nil
		}
		return &publishgate.Report{Check: publishgate.Check{Name: publishgate.Blanks, Refusal: func(int) string { return "blanks" }},
			Findings: []publishgate.Finding{{Page: "index", Detail: "sections.0 still says something"}}}, nil, nil
	}
	return srv, token, wrote
}

// What a page needs from its owner is asked for beside the button that
// publishes it, and one press writes it in and publishes.
func TestPublishAsksForWhatOnlyTheyKnow(t *testing.T) {
	srv, token, wrote := blanked(t)
	srv.SiteAddress = func() string { return "http://localhost:8081" }
	page := get(t, srv, "/review", token).Body.String()
	whole(t, page)
	if !strings.Contains(page, "Your address") || !strings.Contains(page, "Your hours") || strings.Count(page, `action="/publish"`) != 1 {
		t.Fatal("Review does not ask for them in the form that publishes")
	}
	press := func(v url.Values) (int, string) {
		v.Set("reason", "a test")
		w := postForm(t, srv, "/publish", token, v.Encode())
		whole(t, w.Body.String())
		return w.Code, w.Body.String()
	}
	both := []string{"your address", "your hours"}
	// Pressed with nothing written, it asks again, on the same screen and in
	// words, and nothing is live.
	code, body := press(url.Values{"what": both})
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, "2 things only you know") || strings.Contains(body, "sections.0") ||
		!strings.Contains(body, `name="value1"`) || len(*wrote) != 0 {
		t.Errorf("nothing written: %d, wrote %v", code, *wrote)
	}
	if srv.Store.GetRef(site.RefLive) != "" {
		t.Fatal("it was published")
	}
	// One written: it is kept, and only the other is asked for.
	code, body = press(url.Values{"what": both, "value0": {"4 Mill Lane"}})
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, "One thing only you know") || strings.Contains(body, "Your address") || !strings.Contains(body, "Your hours") {
		t.Errorf("one written: %d", code)
	}
	// What cannot stand there is said there.
	if code, body := press(url.Values{"what": {"your hours"}, "value0": {"[[later]]"}}); code != http.StatusUnprocessableEntity || !strings.Contains(body, "how a blank is written") {
		t.Errorf("a value that cannot stand: %d", code)
	}
	// The last left out, and it is live, with the way to go and look.
	code, body = press(url.Values{"what": {"your hours"}, "leave0": {"1"}})
	if code != http.StatusOK || srv.Store.GetRef(site.RefLive) == "" || !strings.Contains(body, `href="http://localhost:8081"`) {
		t.Errorf("filled in: %d", code)
	}
	if last := (*wrote)[len(*wrote)-1]; len(last) != 1 || last["your hours"] != "" {
		t.Errorf("wrote %v", last)
	}
}

// Somebody who may not edit is not asked, and writes nothing in by asking.
func TestPublishWritesInOnlyForAnEditor(t *testing.T) {
	srv, _, wrote := blanked(t)
	if err := srv.Policy.Grant(auth.Binding{Principal: "rae", Role: auth.RoleReader, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	rae, _, err := srv.Tokens.IssueSession("rae", "rae", auth.RoleReader, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	if page := get(t, srv, "/review", rae).Body.String(); strings.Contains(page, "Your address") {
		t.Error("a reader is asked for it")
	}
	w := postForm(t, srv, "/publish", rae, url.Values{"what": {"your address"}, "value0": {"x"}, "reason": {"r"}}.Encode())
	if w.Code != http.StatusForbidden || len(*wrote) != 0 || srv.Store.GetRef(site.RefLive) != "" {
		t.Errorf("%d, wrote %v", w.Code, *wrote)
	}
}

// Where a change is approved before it goes out, it is written in before
// that, since an approval is of exactly what is there.
func TestWhatIsMissingIsWrittenInBeforeAnApproval(t *testing.T) {
	srv, token, wrote := blanked(t)
	srv.Approvals = &Approvals{
		Policy:  func() (collab.Policy, error) { return collab.Policy{Required: 1}, nil },
		Current: func() (*collab.Proposal, error) { return nil, nil },
		Save:    func(*collab.Proposal) error { return nil },
		KindOf:  func(string) string { return "human" },
	}
	page := get(t, srv, "/review", token).Body.String()
	whole(t, page)
	at, form := strings.Index(page, `name="value0"`), strings.Index(page, `action="/make/fill"`)
	if form < 0 || at < form || strings.Count(page, `name="value0"`) != 1 {
		t.Fatal("it is not asked for in a form of its own")
	}
	if pub := strings.Index(page, `action="/publish"`); pub >= 0 && pub < at {
		t.Error("it is asked for in the form that publishes")
	}
	code, to := postFormLoc(t, srv, token, "/make/fill", url.Values{"from": {"review"}, "what": {"your address"}, "value0": {"4 Mill Lane"}})
	if code != http.StatusSeeOther || !strings.HasPrefix(to, "/review?") || !strings.Contains(to, "m=Filled") || len(*wrote) != 1 {
		t.Errorf("%d to %q", code, to)
	}
}
