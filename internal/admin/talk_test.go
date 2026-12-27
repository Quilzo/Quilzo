// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/buildchat"
	"github.com/quilzo/quilzo/internal/collab"
	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/site"
)

// scriptedModel answers with each reply in turn, then with the last.
type scriptedModel struct {
	mu      sync.Mutex
	name    string
	asked   []string
	replies []string
	hold    chan struct{}
	// floors are the classes of data the questions were asked under.
	floors []dataclass.Class
}

func (m *scriptedModel) Name() string { return m.name }

func (m *scriptedModel) Complete(ctx context.Context, _, user string) (string, error) {
	m.mu.Lock()
	m.asked = append(m.asked, user)
	m.floors = append(m.floors, dataclass.Floor(ctx))
	r := m.replies[min(len(m.asked), len(m.replies))-1]
	hold := m.hold
	m.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return r, nil
}

func (m *scriptedModel) times() int { m.mu.Lock(); defer m.mu.Unlock(); return len(m.asked) }

// talkBench is an assistant over a real store, with its records of who
// wrote what kept in a map.
type talkBench struct {
	*Server
	m       *scriptedModel
	records map[string]provenance.Record
	tried   []map[string]any
	found   func(pages map[string]any) []Trouble
	tryErr  error
}

func bench(t *testing.T, srv *Server, replies ...string) *talkBench {
	t.Helper()
	b := &talkBench{Server: srv, m: &scriptedModel{name: "small-model", replies: replies}, records: map[string]provenance.Record{}}
	srv.MFAFrom = time.Now().Add(time.Hour)
	var mu sync.Mutex // Two people's turns are answered side by side.
	srv.Assist = &Assist{
		Model: func(string) (assist.Model, error) { return b.m, nil },
		Talks: &buildchat.Store{Dir: filepath.Join(t.TempDir(), "talks")},
		Save: func(pages map[string]any, msg, by, read string) (string, error) {
			c, _, err := site.SaveDraftOver(srv.Store, pages, msg, by, read)
			return c, err
		},
		Record: func(pages []string, model, by string) (map[string]provenance.Record, error) {
			mu.Lock()
			defer mu.Unlock()
			was := map[string]provenance.Record{}
			for _, p := range pages {
				was[p] = b.records[p]
				b.records[p] = AssistProvenance(model, by, "hash")
			}
			return was, nil
		},
		Unrecord: func(was map[string]provenance.Record) error {
			mu.Lock()
			defer mu.Unlock()
			for p, r := range was {
				if r.ContentHash == "" {
					delete(b.records, p)
				} else {
					b.records[p] = r
				}
			}
			return nil
		},
		Check: func(pages map[string]any, open []string) (Tried, error) {
			mu.Lock()
			defer mu.Unlock()
			b.tried = append(b.tried, pages)
			if b.tryErr != nil {
				return Tried{}, b.tryErr
			}
			out := Tried{Opened: len(open)}
			if b.found != nil {
				out.Found = b.found(pages)
			}
			return out, nil
		},
	}
	// A turn is answered after the page that asked for it was, and writes
	// into the test's folders until it has been.
	asst := srv.Assist
	t.Cleanup(func() {
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
			asst.mu.Lock()
			busy := len(asst.running)
			for _, cancel := range asst.running {
				cancel()
			}
			asst.mu.Unlock()
			if busy == 0 {
				return
			}
			if time.Now().After(end) {
				t.Errorf("%d turns were still being answered when the test ended", busy)
				return
			}
		}
	})
	return b
}

func admins(t *testing.T, names ...string) (*Server, map[string]string) {
	t.Helper()
	var bs []auth.Binding
	for _, n := range names {
		bs = append(bs, auth.Binding{Principal: n, Role: auth.RoleAdmin, Resource: "/"})
	}
	return scoped(t, bs...)
}

// start begins a conversation and waits for its first answer.
func (b *talkBench) start(t *testing.T, who, tok, form string) *buildchat.Talk {
	t.Helper()
	w := postForm(t, b.Server, "/assist", tok, form)
	at := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(at, "/assist/") {
		t.Fatalf("starting answered %d to %q: %s", w.Code, at, w.Body.String())
	}
	return b.wait(t, who, strings.TrimPrefix(at, "/assist/"))
}

func (b *talkBench) wait(t *testing.T, who, id string) *buildchat.Talk {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		talk, err := b.Assist.Talks.Get(who, id)
		if err != nil {
			t.Fatal(err)
		}
		if !talk.Busy() && !b.Assist.talking(id) {
			return talk
		}
	}
	t.Fatal("the assistant never finished answering")
	return nil
}

func (b *talkBench) act(t *testing.T, talk *buildchat.Talk, tok, form string) *buildchat.Talk {
	t.Helper()
	w := postForm(t, b.Server, "/assist/"+talk.ID, tok, form)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("%s answered %d: %s", form, w.Code, w.Body.String())
	}
	if u, _ := url.Parse(w.Header().Get("Location")); u != nil && u.Query().Get("e") != "" {
		t.Fatalf("%s was refused: %s", form, u.Query().Get("e"))
	}
	return b.wait(t, talk.Owner, talk.ID)
}

// refused is act for something that must not work, and answers why.
func (b *talkBench) refused(t *testing.T, talk *buildchat.Talk, tok, form string) string {
	t.Helper()
	w := postForm(t, b.Server, "/assist/"+talk.ID, tok, form)
	u, _ := url.Parse(w.Header().Get("Location"))
	if w.Code != http.StatusSeeOther || u.Query().Get("e") == "" {
		t.Fatalf("%s was not refused: %d %s", form, w.Code, w.Header().Get("Location"))
	}
	return u.Query().Get("e")
}

func (b *talkBench) title(t *testing.T, page string) string {
	t.Helper()
	pages, err := site.PagesAt(b.Store, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := pages[page].(map[string]any)
	title, _ := body["title"].(string)
	return title
}

func setTitle(page, title string) string {
	return `{"say":"I renamed it.","edits":[{"do":"set","page":"` + page + `","field":"title","value":"` + title + `"}]}`
}

// A change asked for is in the draft when the answer comes, recorded as a
// model's; taking it back restores the page and its record, and putting it
// back does both again.
func TestAChangeAskedForIsMadeAndCanBeTakenBack(t *testing.T) {
	srv, tok := admins(t, "ann")
	b := bench(t, srv, setTitle("about", "Our story"))
	b.records["about"] = provenance.Record{ContentHash: "before", Author: "bob"}

	talk := b.start(t, "ann", tok["ann"], "asked=Call+it+our+story")
	turn := talk.Last()
	if turn.State != buildchat.Done || b.title(t, "about") != "Our story" {
		t.Fatalf("the turn is %s (%s) and the page is called %q", turn.State, turn.Problem, b.title(t, "about"))
	}
	if r := b.records["about"]; r.Model != "small-model" || r.Author != "ann" {
		t.Errorf("the page is recorded as %+v", r)
	}
	if turn.Checked != 1 || len(b.tried) != 1 {
		t.Errorf("%d pages were opened in %d tries", turn.Checked, len(b.tried))
	}
	html := get(t, srv, "/assist/"+talk.ID, tok["ann"]).Body.String()
	for _, want := range []string{"Call it our story", "I renamed it.", "Our story", `value="undo"`, `src="/preview/about?plain=1&amp;points=1"`} {
		if !strings.Contains(html, want) {
			t.Errorf("the conversation does not show %q", want)
		}
	}

	if made := regexp.MustCompile(`data-made="[^"]+"`).FindString(html); made == "" || !strings.Contains(html, "<li>legal/terms</li>") {
		t.Errorf("the page is not told what was made (%q) or which pages there are", made)
	}

	talk = b.act(t, talk, tok["ann"], "do=undo&n=1")
	if talk.Last().State != buildchat.Undone || b.title(t, "about") != "About" || b.records["about"].Author != "bob" {
		t.Fatalf("after undo: %s, %q, recorded as %+v", talk.Last().State, b.title(t, "about"), b.records["about"])
	}
	talk = b.act(t, talk, tok["ann"], "do=redo&n=1")
	if talk.Last().State != buildchat.Done || b.title(t, "about") != "Our story" || b.records["about"].Model != "small-model" {
		t.Fatalf("after redo: %s, %q, recorded as %+v", talk.Last().State, b.title(t, "about"), b.records["about"])
	}
	// And again, from the commits the second writing made.
	b.act(t, talk, tok["ann"], "do=undo&n=1")
	if b.title(t, "about") != "About" {
		t.Errorf("the second undo left %q", b.title(t, "about"))
	}
}

// Somebody who points at a place has that place changed and no other,
// unless they say other parts may change too.
func TestPointingKeepsAChangeToThatPlace(t *testing.T) {
	const at = "&marks=%5B%7B%22page%22%3A%22index%22%2C%22at%22%3A0%2C%22what%22%3A%22heading%22%2C%22quote%22%3A%22Home%22%7D%5D"
	for _, tc := range []struct{ form, want string }{{at, "About"}, {at + "&anywhere=1", "Our story"}} {
		srv, tok := admins(t, "ann")
		b := bench(t, srv, `{"say":"Done.","edits":[{"do":"set","page":"index","field":"title","value":"Welcome"},
			{"do":"set","page":"about","field":"title","value":"Our story"}]}`)
		talk := b.start(t, "ann", tok["ann"], "asked=hello&mode=discuss")
		talk = b.act(t, talk, tok["ann"], "do=say&asked=x"+tc.form)
		if b.title(t, "index") != "Welcome" || b.title(t, "about") != tc.want {
			t.Errorf("%q left %q and %q: %+v", tc.form, b.title(t, "index"), b.title(t, "about"), talk.Last())
		}
	}
}

// Taking a change back keeps what happened since, and refuses when the same
// words were changed again rather than guessing which to keep.
func TestTakingAChangeBackKeepsLaterWork(t *testing.T) {
	srv, tok := admins(t, "ann")
	b := bench(t, srv, setTitle("about", "Our story"))
	talk := b.start(t, "ann", tok["ann"], "asked=x")

	write := func(page, field, value string) {
		pages, err := site.PagesAt(srv.Store, site.RefDraft)
		if err != nil {
			t.Fatal(err)
		}
		pages[page].(map[string]any)[field] = value
		if _, err := site.SaveDraft(srv.Store, pages, "typed", "bob"); err != nil {
			t.Fatal(err)
		}
	}
	write("about", "body", "Typed since.")
	b.act(t, talk, tok["ann"], "do=undo&n=1")
	pages, _ := site.PagesAt(srv.Store, site.RefDraft)
	if about := pages["about"].(map[string]any); about["title"] != "About" || about["body"] != "Typed since." {
		t.Errorf("after undo the page is %v", about)
	}

	talk = b.act(t, talk, tok["ann"], "do=redo&n=1")
	write("about", "title", "Bob's title")
	if why := b.refused(t, talk, tok["ann"], "do=undo&n=1"); !strings.Contains(why, "changed again") {
		t.Errorf("refused with %q", why)
	}
	if b.title(t, "about") != "Bob's title" {
		t.Errorf("the later title became %q", b.title(t, "about"))
	}
}

// A page taken away waits for the person, and nothing is written until they
// say so.
func TestAPageIsNotTakenAwayUntilThePersonAgrees(t *testing.T) {
	srv, tok := admins(t, "ann")
	b := bench(t, srv, `{"edits":[{"do":"remove_page","page":"about"}]}`)
	before := srv.Store.GetRef(site.RefDraft)
	talk := b.start(t, "ann", tok["ann"], "asked=remove+it")
	if talk.Last().State != buildchat.Held || srv.Store.GetRef(site.RefDraft) != before {
		t.Fatalf("the turn is %s and the draft moved: %v", talk.Last().State, srv.Store.GetRef(site.RefDraft) != before)
	}
	dropped := b.act(t, talk, tok["ann"], "do=no&n=1")
	if dropped.Last().State != buildchat.Dropped || srv.Store.GetRef(site.RefDraft) != before {
		t.Fatal("saying no changed the draft")
	}
	b.refused(t, dropped, tok["ann"], "do=yes&n=1")

	talk = b.start(t, "ann", tok["ann"], "asked=remove+it")
	talk = b.act(t, talk, tok["ann"], "do=yes&n=1")
	if pages, _ := site.PagesAt(srv.Store, site.RefDraft); talk.Last().State != buildchat.Done || pages["about"] != nil {
		t.Errorf("after yes the turn is %s and the page is %v", talk.Last().State, pages["about"])
	}
}

// Asked to show each change first, it writes none until told.
func TestEachChangeIsShownFirstWhenAsked(t *testing.T) {
	srv, tok := admins(t, "ann")
	b := bench(t, srv, setTitle("about", "Our story"))
	talk := b.start(t, "ann", tok["ann"], "asked=x&show_first=1")
	if talk.Last().State != buildchat.Held || b.title(t, "about") != "About" {
		t.Fatalf("the turn is %s and the page is %q", talk.Last().State, b.title(t, "about"))
	}
	b.act(t, talk, tok["ann"], "do=yes&n=1")
	if b.title(t, "about") != "Our story" {
		t.Error("the change agreed to was not made")
	}
}

// Only talking, and planning, change nothing whatever the answer holds.
func TestTalkingAndPlanningChangeNothing(t *testing.T) {
	for mode, want := range map[string]buildchat.State{"discuss": buildchat.Said, "plan": buildchat.Planned} {
		srv, tok := admins(t, "ann")
		b := bench(t, srv, `{"say":"Here.","plan":["Rename it"],"edits":[{"do":"set","page":"about","field":"title","value":"X"}]}`,
			setTitle("about", "Carried out"))
		talk := b.start(t, "ann", tok["ann"], "asked=x&mode="+mode)
		if talk.Last().State != want || b.title(t, "about") != "About" {
			t.Errorf("%s: the turn is %s and the page is %q", mode, talk.Last().State, b.title(t, "about"))
		}
		if mode == "plan" {
			talk = b.act(t, talk, tok["ann"], "do=go&n=1")
			if b.title(t, "about") != "Carried out" || len(talk.Turns) != 2 || talk.Last().Agreed != 1 {
				t.Errorf("the plan agreed to was not carried out: %+v", talk.Last())
			}
		}
	}
}

// Somebody else's conversation is answered as one that is not there, on
// every address and for every act, administrator or not.
func TestAConversationIsItsOwnersAlone(t *testing.T) {
	srv, tok := admins(t, "ann", "bob")
	b := bench(t, srv, setTitle("about", "Our story"))
	talk := b.start(t, "ann", tok["ann"], "asked=a+private+thought")
	for _, path := range []string{"/assist/" + talk.ID, "/assist/" + talk.ID + "/turns"} {
		if w := get(t, srv, path, tok["bob"]); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "private") {
			t.Errorf("GET %s as somebody else answered %d", path, w.Code)
		}
	}
	for _, do := range []string{"say&asked=hi", "undo&n=1", "delete", "settings&title=mine", "stop"} {
		if w := postForm(t, srv, "/assist/"+talk.ID, tok["bob"], "do="+do); w.Code != http.StatusNotFound {
			t.Errorf("%s as somebody else answered %d", do, w.Code)
		}
	}
	if b.title(t, "about") != "Our story" {
		t.Error("somebody else took the change back")
	}
	if strings.Contains(get(t, srv, "/assist", tok["bob"]).Body.String(), "private") {
		t.Error("the list shows somebody else's conversation")
	}
}

// Publishing is beside the draft, in one press where it is one person's to
// do, on Review where somebody else has to agree, and nowhere for somebody
// who may not.
func TestTheDraftIsPublishedFromBesideIt(t *testing.T) {
	srv, tok := admins(t, "ann")
	if err := srv.Policy.Grant(auth.Binding{Principal: "wil", Role: auth.RoleAuthor, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	wil, _, err := srv.Tokens.Issue("test", "wil", auth.RoleAuthor, "/", time.Hour, auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	b := bench(t, srv, setTitle("about", "Our story"))
	talk := b.start(t, "ann", tok["ann"], "asked=a+better+title")
	at := "/assist/" + talk.ID
	const now, later = `<form method="post" action="/publish"`, `<a class="btn" href="/review">Review and publish</a>`
	body := get(t, srv, at, tok["ann"]).Body.String()
	if !strings.Contains(body, now) || strings.Contains(body, later) || !strings.Contains(body, `name="back" value="`+at+`"`) {
		t.Error("the draft has no Publish beside it")
	}
	w := postForm(t, srv, "/publish", tok["ann"], "reason=go&back="+url.QueryEscape(at))
	if body := w.Body.String(); w.Code != http.StatusOK || !strings.Contains(body, "now live") || !strings.Contains(body, `<a href="`+at+`">Back to where you were</a>`) {
		t.Errorf("publishing answered %d\n%s", w.Code, body)
	}
	if body := postForm(t, srv, "/publish", tok["ann"], "reason=go").Body.String(); !strings.Contains(body, "Everything was live already") {
		t.Error("publishing nothing says something is live")
	}

	// Somebody who may not publish has neither, and is refused.
	theirs := b.start(t, "wil", wil, "asked=a+better+title")
	body = get(t, srv, "/assist/"+theirs.ID, wil).Body.String()
	if strings.Contains(body, now) || strings.Contains(body, later) {
		t.Error("an author is offered Publish")
	}

	srv.Approvals = &Approvals{
		Policy:  func() (collab.Policy, error) { return collab.Policy{Required: 1}, nil },
		Current: func() (*collab.Proposal, error) { return nil, nil },
	}
	body = get(t, srv, at, tok["ann"]).Body.String()
	if strings.Contains(body, now) || !strings.Contains(body, later) {
		t.Error("two people have to agree, and one is offered Publish")
	}
}

// A page the person may not read is not sent to the model, and one they may
// not edit is not written, whatever the model asks for.
func TestTheAssistantReachesNoFurtherThanThePerson(t *testing.T) {
	srv, tok := scoped(t,
		auth.Binding{Principal: "ann", Role: auth.RoleAdmin, Resource: "/"},
		auth.Binding{Principal: "ann", Role: auth.RoleReader, Resource: "/legal/terms", Deny: true},
		auth.Binding{Principal: "ann", Role: auth.RoleAuthor, Resource: "/about", Deny: true},
	)
	b := bench(t, srv, `{"say":"Done.","edits":[{"do":"set","page":"about","field":"title","value":"X"},
		{"do":"write_page","page":"legal/terms","body":{"title":"No terms"}},
		{"do":"set","page":"index","field":"title","value":"Welcome"}]}`)
	talk := b.start(t, "ann", tok["ann"], "asked=x")
	if b.title(t, "about") != "About" || b.title(t, "legal/terms") != "Terms" {
		t.Errorf("pages out of reach became %q and %q", b.title(t, "about"), b.title(t, "legal/terms"))
	}
	if b.title(t, "index") != "Welcome" {
		t.Errorf("the page within reach is %q", b.title(t, "index"))
	}
	if len(talk.Last().LeftOut) < 2 {
		t.Errorf("what was left out is %q", talk.Last().LeftOut)
	}
	if strings.Contains(b.m.asked[0], "The terms.") || strings.Contains(b.m.asked[0], "legal/terms") {
		t.Error("the model was sent a page the person may not read")
	}
	// Tried whole, the pages out of reach among them: a check that left one
	// out would call a link to it dead.
	if _, ok := b.tried[0]["legal/terms"]; !ok {
		t.Error("the site was tried without the page this person cannot see")
	}
}

// Access is asked again when a held change is agreed to.
func TestAHeldChangeNeedsAccessWhenItIsWritten(t *testing.T) {
	srv, tok := admins(t, "ann", "bob")
	b := bench(t, srv, setTitle("about", "Our story"))
	talk := b.start(t, "ann", tok["ann"], "asked=x&show_first=1")
	if err := srv.Policy.Grant(auth.Binding{Principal: "ann", Role: auth.RoleAuthor, Resource: "/about", Deny: true}); err != nil {
		t.Fatal(err)
	}
	if why := b.refused(t, talk, tok["ann"], "do=yes&n=1"); !strings.Contains(why, "about") {
		t.Errorf("refused with %q", why)
	}
	if b.title(t, "about") != "About" {
		t.Error("a change was written by somebody who may no longer make it")
	}
}

// A credential limited to a language is asked about the page as the answer
// leaves it: a token for French neither turns the French page English nor
// starts an English one.
func TestATokenLimitedToALanguageWritesNoOtherThroughTheAssistant(t *testing.T) {
	for _, tc := range []struct {
		reply string
		may   bool
	}{
		{`{"edits":[{"do":"set","page":"returns","field":"locale","value":"en"}]}`, false},
		{`{"edits":[{"do":"write_page","page":"fresh","body":{"title":"Fresh","body":"In English.","locale":"en"}}]}`, false},
		{`{"edits":[{"do":"set","page":"returns","field":"title","value":"Vos retours"}]}`, true},
	} {
		srv, _ := admins(t, "editor")
		if _, err := site.SaveDraft(srv.Store, map[string]any{
			"index":   map[string]any{"title": "Home"},
			"returns": map[string]any{"title": "Retours", "locale": "fr"},
		}, "typed", "test"); err != nil {
			t.Fatal(err)
		}
		b := bench(t, srv, tc.reply)
		secret, _, err := srv.Tokens.IssueScoped("fr", "editor", auth.RoleAdmin, "/", time.Hour, auth.RoleAdmin,
			auth.Scope{Locales: []string{"fr"}})
		if err != nil {
			t.Fatal(err)
		}
		before := srv.Store.GetRef(site.RefDraft)
		b.start(t, "editor", secret, "asked=x")
		if wrote := srv.Store.GetRef(site.RefDraft) != before; wrote != tc.may {
			t.Errorf("%s: written is %v, want %v", tc.reply, wrote, tc.may)
		}
	}
}

// What trying the change finds goes back to the model once, and never twice.
func TestAMistakeIsSentBackOnce(t *testing.T) {
	broken := func(pages map[string]any) []Trouble {
		if b, _ := pages["about"].(map[string]any); b["title"] == "Broken" {
			return []Trouble{{Finding: buildchat.Finding{Page: "about", Detail: "has a link to /nowhere"}, Fix: true}}
		}
		return nil
	}
	srv, tok := admins(t, "ann")
	b := bench(t, srv, setTitle("about", "Broken"), setTitle("about", "Mended"))
	b.found = broken
	talk := b.start(t, "ann", tok["ann"], "asked=x")
	if b.title(t, "about") != "Mended" || !talk.Last().Mended || b.m.times() != 2 || talk.Last().Say != "I renamed it." {
		t.Errorf("the page is %q after %d asks: %+v", b.title(t, "about"), b.m.times(), talk.Last())
	}
	if !strings.Contains(b.m.asked[1], "/nowhere") {
		t.Error("the model was not told what was found")
	}

	// A second answer that is no better is not used, and there is no third.
	srv, tok = admins(t, "ann")
	b = bench(t, srv, setTitle("about", "Broken"), `{"edits":[{"do":"set","page":"index","field":"title","value":"Spoiled"}]}`)
	b.found = broken
	talk = b.start(t, "ann", tok["ann"], "asked=x")
	if b.m.times() != 2 || b.title(t, "index") != "Home" || b.title(t, "about") != "Broken" {
		t.Errorf("%d asks left %q and %q", b.m.times(), b.title(t, "index"), b.title(t, "about"))
	}
	if len(talk.Last().Found) != 1 || talk.Last().Asks != 2 {
		t.Errorf("what is still wrong is not said: %+v", talk.Last())
	}
}

// What the first answer could not do and the second did not either is said,
// and never passed off as put right; and what the model claims is not
// repeated when nothing was changed.
func TestWhatWasNotDoneIsSaid(t *testing.T) {
	const add = `{"say":"I added delivery.","edits":[{"do":"add_section","page":"index","after":"end","value":{"%s":{"title":"Delivery"}}}]}`
	wrong := strings.Replace(add, "%s", "no_such_kind", 1)
	other := `{"edits":[{"do":"set","page":"index","field":"title","value":"Something else"}]}`

	srv, tok := admins(t, "ann")
	b := bench(t, srv, wrong, other)
	last := b.start(t, "ann", tok["ann"], "asked=x").Last()
	if last.Mended || b.title(t, "index") != "Home" {
		t.Errorf("an answer that put nothing right was used: %+v", last)
	}
	if len(last.LeftOut) != 1 || !strings.Contains(last.LeftOut[0], "no_such_kind") || strings.Contains(last.Say, "I added") {
		t.Errorf("it says %q and that %q was not done", last.Say, last.LeftOut)
	}

	srv, tok = admins(t, "ann")
	b = bench(t, srv, wrong, strings.Replace(add, "%s", "prose", 1))
	last = b.start(t, "ann", tok["ann"], "asked=x").Last()
	if !last.Mended || len(last.LeftOut) != 0 || last.Say != "I added delivery." || last.State != buildchat.Done {
		t.Errorf("a mistake put right reads as %+v", last)
	}
}

// What was wrong before the change is not blamed on it, and not sent back.
func TestAnOldFindingIsNotTheChangesDoing(t *testing.T) {
	srv, tok := admins(t, "ann")
	b := bench(t, srv, setTitle("about", "Our story"))
	b.found = func(map[string]any) []Trouble {
		return []Trouble{{Finding: buildchat.Finding{Page: "index", Detail: "old trouble", Blocks: true}, Fix: true}}
	}
	talk := b.start(t, "ann", tok["ann"], "asked=x")
	if b.m.times() != 1 || len(talk.Last().Found) != 0 {
		t.Errorf("asked %d times, found %v", b.m.times(), talk.Last().Found)
	}
}

// What is wrong with every page is not the doing of a new one: it is in what
// they share. What is wrong with the new page alone is.
func TestWhatEveryPageHasIsNotANewPagesDoing(t *testing.T) {
	srv, tok := admins(t, "ann")
	b := bench(t, srv, `{"say":"A page.","edits":[{"do":"write_page","page":"classes","body":{"title":"Classes","body":"Saturdays."}}]}`)
	b.found = func(pages map[string]any) []Trouble {
		var out []Trouble
		for name := range pages {
			out = append(out, Trouble{Finding: buildchat.Finding{Page: name, Detail: "has a menu too faint to read"}, Fix: true})
		}
		if pages["classes"] != nil {
			out = append(out, Trouble{Finding: buildchat.Finding{Page: "classes", Detail: "has a dead link"}, Fix: true})
		}
		return out
	}
	talk := b.start(t, "ann", tok["ann"], "asked=x")
	found := talk.Last().Found
	if len(found) != 1 || found[0].Page != "classes" || found[0].Detail != "has a dead link" {
		t.Errorf("found %v", found)
	}
}

// A change that could not be tried is not made: a check that cannot run is
// not a check that passed.
func TestAChangeThatCannotBeTriedIsNotMade(t *testing.T) {
	srv, tok := admins(t, "ann")
	b := bench(t, srv, setTitle("about", "Our story"))
	b.tryErr = errors.New("the claims file cannot be read")
	talk := b.start(t, "ann", tok["ann"], "asked=x")
	if talk.Last().State != buildchat.Failed || !strings.Contains(talk.Last().Problem, "claims file") || b.title(t, "about") != "About" {
		t.Errorf("the turn is %s, %q, and the page %q", talk.Last().State, talk.Last().Problem, b.title(t, "about"))
	}
}

// The page showing a conversation is told the moment the answer comes.
func TestAnAnswerIsShownWhenItComes(t *testing.T) {
	srv, tok := admins(t, "ann")
	b := bench(t, srv, setTitle("about", "Our story"))
	b.m.hold = make(chan struct{})
	at := postForm(t, srv, "/assist", tok["ann"], "asked=x").Header().Get("Location")
	var version string
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		html := get(t, srv, at+"/turns", tok["ann"]).Body.String()
		if strings.Contains(html, "Asking the model") {
			version = regexp.MustCompile(`data-version="([^"]+)"`).FindStringSubmatch(html)[1]
			break
		}
		if time.Now().After(end) {
			t.Fatal("the turn never said it was asking the model")
		}
	}
	got := make(chan string)
	go func() {
		has := version
		for {
			html := get(t, srv, at+"/turns?has="+url.QueryEscape(has), tok["ann"]).Body.String()
			if !strings.Contains(html, "data-busy") {
				got <- html
				return
			}
			has = regexp.MustCompile(`data-version="([^"]+)"`).FindStringSubmatch(html)[1]
		}
	}()
	select {
	case <-got:
		t.Fatal("it answered before anything had changed")
	case <-time.After(100 * time.Millisecond):
	}
	close(b.m.hold)
	select {
	case html := <-got:
		if !strings.Contains(html, "I renamed it.") {
			t.Error("the answer is not in what was sent")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the page was never told")
	}
}

// Stopping ends the answer with nothing changed. What is said meanwhile is
// added to what is being answered, and is no turn of its own.
func TestAnAnswerCanBeStopped(t *testing.T) {
	srv, tok := admins(t, "ann")
	b := bench(t, srv, setTitle("about", "Our story"))
	b.m.hold = make(chan struct{})
	id := strings.TrimPrefix(postForm(t, srv, "/assist", tok["ann"], "asked=x").Header().Get("Location"), "/assist/")
	for b.m.times() == 0 {
		time.Sleep(time.Millisecond)
	}
	talk, err := b.Assist.Talks.Get("ann", id)
	if err != nil {
		t.Fatal(err)
	}
	if w := postForm(t, srv, "/assist/"+talk.ID, tok["ann"], "do=say&asked=and+this"); w.Code != http.StatusSeeOther {
		t.Fatalf("adding to it answered %d", w.Code)
	}
	if w := postForm(t, srv, "/assist/"+id, tok["ann"], "do=stop"); w.Code != http.StatusSeeOther {
		t.Fatalf("stop answered %d", w.Code)
	}
	if talk = b.wait(t, "ann", id); talk.Last().State != buildchat.Stopped || b.title(t, "about") != "About" || len(talk.Turns) != 1 {
		t.Errorf("the turn is %s of %d and the page %q", talk.Last().State, len(talk.Turns), b.title(t, "about"))
	}
	if l := talk.Last().Later; len(l) != 1 || l[0].Words != "and this" {
		t.Errorf("what was added while it worked: %+v", l)
	}
}

// An answer that was cut off by a restart is said to be, and the
// conversation goes on.
func TestAnAnswerCutOffByARestartIsSaid(t *testing.T) {
	srv, tok := admins(t, "ann")
	b := bench(t, srv, setTitle("about", "Our story"))
	talk, err := buildchat.NewTalk("ann", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := talk.Say(buildchat.Change, "x", "", nil, 0, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := b.Assist.Talks.Create(talk); err != nil {
		t.Fatal(err)
	}
	if html := get(t, srv, "/assist/"+talk.ID, tok["ann"]).Body.String(); !strings.Contains(html, "restarted before this was answered") {
		t.Error("the page does not say what became of the message")
	}
	b.act(t, talk, tok["ann"], "do=say&asked=again")
	if b.title(t, "about") != "Our story" {
		t.Error("the conversation did not go on")
	}
	// One that may have done something already does not say that it did not,
	// since asked for again it is done again.
	for name, was := range map[string]func(*buildchat.Turn){
		"writing the draft":         func(t *buildchat.Turn) { t.Step = writingDraft },
		"something was let through": func(t *buildchat.Turn) { t.Run = "run-1" },
	} {
		talk, _ := buildchat.NewTalk("ann", time.Now())
		if _, err := talk.Say(buildchat.Change, "x", "", nil, 0, time.Now()); err != nil {
			t.Fatal(err)
		}
		was(talk.Turn(1))
		if err := b.Assist.Talks.Create(talk); err != nil {
			t.Fatal(err)
		}
		html := get(t, srv, "/assist/"+talk.ID, tok["ann"]).Body.String()
		if strings.Contains(html, "no page was changed") || !strings.Contains(html, "Look at what it had done already") {
			t.Errorf("%s: the page does not say to look first", name)
		}
	}
}

// Who may do what is read again for each request, by all of them at once
// (run with the race detector).
func TestRequestsAtOnceReadTheRulesAgain(t *testing.T) {
	srv, tok := admins(t, "ann", "ben")
	pol, toks := srv.Policy, srv.Tokens
	srv.Reload = func() (*auth.Policy, *auth.TokenStore, error) { return pol, toks, nil }
	h := srv.Handler()
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			r := httptest.NewRequest("GET", "/assist", nil)
			r.Header.Set("Authorization", "Bearer "+tok[[]string{"ann", "ben"}[i%2]])
			w := httptest.NewRecorder()
			if h.ServeHTTP(w, r); w.Code != http.StatusOK {
				t.Errorf("answered %d", w.Code)
			}
		})
	}
	wg.Wait()
}

// The sections are marked for the assistant's own preview and for nobody
// else's, and a page cannot write a mark of its own.
func TestOnlyTheAssistantsPreviewMarksSections(t *testing.T) {
	srv, tok := admins(t, "ann")
	srv.SetDesign(sectionLayouts(), "")
	if _, err := site.SaveDraft(srv.Store, map[string]any{"index": map[string]any{"title": "Home", "sections": []any{
		map[string]any{"text": map[string]any{"title": "<!--qz-section 9-->"}},
		map[string]any{"text": map[string]any{"title": "Two"}},
	}}}, "typed", "test"); err != nil {
		t.Fatal(err)
	}
	marks := regexp.MustCompile(`<!--qz-section \d+-->`)
	got := marks.FindAllString(get(t, srv, "/preview/index?plain=1&points=1", tok["ann"]).Body.String(), -1)
	if !slices.Equal(got, []string{"<!--qz-section 1-->", "<!--qz-section 2-->"}) {
		t.Errorf("the assistant's preview is marked %q", got)
	}
	if html := get(t, srv, "/preview/index?plain=1", tok["ann"]).Body.String(); marks.MatchString(html) {
		t.Error("the ordinary preview is marked")
	}
}

// The screen's buttons say what they do and not which model answers, which
// is said in a line of its own: it decides where the site's content goes.
func TestTheAssistantsButtonsDoNotNameTheModel(t *testing.T) {
	srv, tok := admins(t, "ann")
	b := bench(t, srv, setTitle("about", "Our story"))
	b.m.name = "gateway:assist"
	talk := b.start(t, "ann", tok["ann"], "asked=x")
	for _, path := range []string{"/assist", "/assist/" + talk.ID} {
		page := get(t, srv, path, tok["ann"]).Body.String()
		for _, btn := range regexp.MustCompile(`(?s)<button[^>]*>(.*?)</button>`).FindAllStringSubmatch(page, -1) {
			if strings.Contains(btn[1], "gateway") {
				t.Errorf("%s: a button is labelled %q", path, strings.TrimSpace(btn[1]))
			}
		}
		if !strings.Contains(page, "<code>gateway:assist</code>") {
			t.Errorf("%s does not say where the words are sent", path)
		}
	}
}

func sectionLayouts() render.Layouts {
	return render.OneLayout(`<!doctype html><html lang="en"><head><title>{{ page.title }}</title></head><body><main>` +
		`{% for s in page.sections %}<section><h2>{{ s.text.title }}</h2></section>{% end %}</main></body></html>`)
}
