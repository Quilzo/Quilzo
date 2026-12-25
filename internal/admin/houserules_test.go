// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/buildchat"
	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/house"
	"github.com/quilzo/quilzo/internal/i18n"
)

func withRules(t *testing.T, srv *Server, rs ...house.Rule) *house.Store {
	t.Helper()
	srv.House = &house.Store{Path: filepath.Join(t.TempDir(), "house.json")}
	for _, r := range rs {
		if _, err := srv.House.Add(r, "dana", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	return srv.House
}

// What the person's rules say is told to the model first and held to where
// its answer is taken: the page, the look, the menus and the package.
func TestAConversationKeepsToTheRules(t *testing.T) {
	srv, toks := admins(t, "dana")
	b := bench(t, srv, `{"say":"Done.","edits":[{"do":"set","page":"about","field":"title","value":"New"},{"do":"set","page":"index","field":"title","value":"Home again"}],
		"look":{"colour":"#112233"},"menus":[{"menu":"main","do":"add","label":"X","page":"index"}],"package":{"name":"x"}}`)
	withRules(t, srv, house.Rule{Words: "Never touch the about page.", Leave: []string{"about"}},
		house.Rule{Words: "The look is finished", Never: []string{"look", "features"}}, house.Rule{Words: "Write warmly"})
	was := b.title(t, "about")
	turn := b.start(t, "dana", toks["dana"], "asked=Change+it+all").Last()
	if turn.State != buildchat.Done || b.title(t, "about") != was || b.title(t, "index") != "Home again" || turn.Look != nil || turn.Menus != nil || turn.Offer != nil {
		t.Fatalf("%+v, about is %q", turn, b.title(t, "about"))
	}
	left := strings.Join(turn.LeftOut, "\n")
	for _, want := range []string{"Never touch the about page", "a change to the look: a rule of this site says: The look is finished",
		"a change to the menus: a rule", "new building blocks for the site: a rule"} {
		if !strings.Contains(left, want) {
			t.Errorf("the person is not told %q:\n%s", want, left)
		}
	}
	asked := b.m.asked[0]
	at := strings.Index(asked, "- Never touch the about page.\n")
	if at < 0 || at > strings.Index(asked, " SITE ===") || !strings.Contains(asked, "- Write warmly\n") {
		t.Errorf("the model is not told the rules before the site:\n%s", asked[:min(len(asked), 600)])
	}
}

// A rule can hold a change for the person, and a change that waited is held
// to the rules there are when it is made.
func TestARuleHoldsAChangeForItsPerson(t *testing.T) {
	srv, toks := admins(t, "dana")
	b := bench(t, srv, setTitle("about", "Our story"))
	st := withRules(t, srv, house.Rule{Words: "Show me every change", Ask: []string{"pages"}})
	talk := b.start(t, "dana", toks["dana"], "asked=Rename+it")
	if got := talk.Last(); got.State != buildchat.Held || !slices.Equal(got.Why, []string{"a rule of this site says: Show me every change"}) {
		t.Fatalf("%+v", got)
	}
	if _, err := st.Add(house.Rule{Words: "Leave about alone", Leave: []string{"about"}}, "sam", time.Now()); err != nil {
		t.Fatal(err)
	}
	if why := b.refused(t, talk, toks["dana"], "do=yes&n=1"); !strings.Contains(why, "Leave about alone") {
		t.Errorf("%q", why)
	}
	rs, _ := st.Load()
	if _, err := st.Remove(rs[1].ID); err != nil {
		t.Fatal(err)
	}
	talk = b.act(t, talk, toks["dana"], "do=yes&n=1")
	if b.title(t, "about") != "Our story" {
		t.Fatalf("%+v", talk.Last())
	}
	// Taking it back is the person's own; putting it in again is not.
	if _, err := st.Add(house.Rule{Words: "Leave about alone", Leave: []string{"about"}}, "sam", time.Now()); err != nil {
		t.Fatal(err)
	}
	talk = b.act(t, talk, toks["dana"], "do=undo&n=1")
	if b.title(t, "about") == "Our story" {
		t.Error("it was not taken back")
	}
	if why := b.refused(t, talk, toks["dana"], "do=redo&n=1"); !strings.Contains(why, "Leave about alone") {
		t.Errorf("%q", why)
	}
	// Rules nobody can read stop a turn, and say so.
	if err := os.WriteFile(st.Path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	talk = b.act(t, talk, toks["dana"], "do=say&asked=Again")
	if got := talk.Last(); got.State != buildchat.Failed || !strings.Contains(got.Problem, "nothing goes ahead") {
		t.Errorf("%+v", got)
	}
	if page := getPage(t, srv, "/skills", toks["dana"]); !strings.Contains(page, "nothing goes ahead") {
		t.Error("the screen shows a place with no rules")
	}
}

// A look that waited with a page is not changed by a yes to both when a rule
// has been made since, and the page is.
func TestALookThatWaitedIsHeldToANewRule(t *testing.T) {
	srv, toks := admins(t, "dana")
	b := bench(t, srv, `{"say":"Done.","edits":[{"do":"set","page":"about","field":"title","value":"Our story"}],"look":{"colour":"#112233"}}`)
	look := map[string]string{}
	srv.DesignSet = &Design{Tokens: func() (map[string]string, error) { return look, nil },
		Save: func(next map[string]string) error { look = next; return nil }}
	st := withRules(t, srv, house.Rule{Words: "Show me every change", Ask: []string{"pages"}})
	talk := b.start(t, "dana", toks["dana"], "asked=Change+both")
	if got := talk.Last(); got.State != buildchat.Held || got.Look == nil {
		t.Fatalf("%+v", got)
	}
	if _, err := st.Add(house.Rule{Words: "The look is finished", Never: []string{"look"}}, "sam", time.Now()); err != nil {
		t.Fatal(err)
	}
	got := b.act(t, talk, toks["dana"], "do=yes&n=1").Turn(1)
	if b.title(t, "about") != "Our story" || got.Look != nil || len(look) > 0 || !strings.Contains(strings.Join(got.LeftOut, " "), "The look is finished") {
		t.Errorf("%+v", got)
	}
}

func TestAPageIsLeftAloneInEveryLanguage(t *testing.T) {
	srv, _ := admins(t, "dana")
	srv.Languages = &Languages{Load: func() (*i18n.Config, error) {
		return &i18n.Config{Default: "en", Locales: []i18n.Locale{"en", "fr"}}, nil
	}}
	rs := house.Rules{{Words: "x", Leave: []string{"about"}}}
	if srv.leftAlone(rs, "fr/about") == "" || srv.leftAlone(rs, "fr/index") != "" || srv.leftAlone(nil, "about") != "" {
		t.Error("a page left alone is not, in French")
	}
}

// Said in the conversation, a rule is shown with what holds it, and is one
// when the person says so.
func TestARuleIsKeptFromAConversation(t *testing.T) {
	srv, toks := admins(t, "dana")
	b := bench(t, srv, `{"rule":{"words":"Never touch the prices page","leave":["prices"],"most":[{"on":"mail_send","times":5,"every":"day"}]}}`,
		`{"say":"I am told that.","rule":{"words":"Write warmly"}}`, `{"say":"x","rule":{"words":"y","never":["everything"]}}`, `{"say":"x","rule":{"words":"y","done":true}}`)
	st := withRules(t, srv)
	b.Assist.Abilities = func(Actor, bool) []buildchat.Ability {
		return []buildchat.Ability{{Do: "tool:mail_send", What: "Mail: send a message"}}
	}
	talk := b.start(t, "dana", toks["dana"], "asked=Never+touch+the+prices+page")
	if got := talk.Last(); got.Rule == nil || got.Rule.Done || got.Say == "" || got.State != buildchat.Said {
		t.Fatalf("%+v", got)
	}
	if rs, _ := st.Load(); len(rs) != 0 {
		t.Error("it is a rule before anybody said so")
	}
	page := getPage(t, srv, "/assist/"+talk.ID, toks["dana"])
	for _, want := range []string{"Never touch the prices page", "No agent changes the page &#34;prices&#34;.", "At most 5 times a day, all agents together: mail_send.", `value="rule"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the card lacks %q", want)
		}
	}
	talk = b.act(t, talk, toks["dana"], "do=rule&n=1")
	rs, err := st.Load()
	if err != nil || len(rs) != 1 || rs[0].By != "dana" || rs[0].ID == "" || len(rs[0].Calls) != 1 || !talk.Turn(1).Rule.Done {
		t.Fatalf("%+v %v", rs, err)
	}
	if why := b.refused(t, talk, toks["dana"], "do=rule&n=1"); !strings.Contains(why, "no rule waiting") {
		t.Errorf("%q", why)
	}
	talk = b.act(t, talk, toks["dana"], "do=say&asked=And+write+warmly")
	if page := getPage(t, srv, "/assist/"+talk.ID, toks["dana"]); !strings.Contains(page, "nothing else holds me to it") {
		t.Error("advice is not said to be")
	}
	for range 2 {
		talk = b.act(t, talk, toks["dana"], "do=say&asked=More")
		if got := talk.Last(); got.Rule != nil || !strings.Contains(strings.Join(got.LeftOut, " "), "the rule it wrote") {
			t.Errorf("%+v", got)
		}
	}
}

func TestRulesAreMadeByWhoeverManagesAgents(t *testing.T) {
	srv, toks := scoped(t, auth.Binding{Principal: "dana", Role: auth.RoleAdmin, Resource: "/"},
		auth.Binding{Principal: "ann", Role: auth.RoleAuthor, Resource: "/"})
	b := bench(t, srv, `{"rule":{"words":"Never touch the prices page","leave":["prices"]}}`)
	st := withRules(t, srv, house.Rule{Words: "Write warmly"})
	rs, _ := st.Load()
	talk := b.start(t, "ann", toks["ann"], "asked=Never")
	if page := getPage(t, srv, "/assist/"+talk.ID, toks["ann"]); strings.Contains(page, `value="rule"`) {
		t.Error("an author is offered the button")
	}
	if why := b.refused(t, talk, toks["ann"], "do=rule&n=1"); !strings.Contains(why, "manages") {
		t.Errorf("%q", why)
	}
	for _, form := range []string{"words=x", "op=remove&id=" + rs[0].ID} {
		if w := postForm(t, srv, "/skills/rule/change", toks["ann"], form); w.Code != http.StatusForbidden {
			t.Errorf("%s answered %d", form, w.Code)
		}
	}
	if w := get(t, srv, "/skills/rule", toks["ann"]); w.Code != http.StatusForbidden {
		t.Errorf("the form answered %d", w.Code)
	}
	if page := getPage(t, srv, "/skills", toks["ann"]); !strings.Contains(page, "Write warmly") || strings.Contains(page, "/skills/rule") {
		t.Error("an author is not shown the rules, or is offered to change them")
	}
	if now, _ := st.Load(); len(now) != 1 {
		t.Errorf("%+v", now)
	}
}

func TestARuleIsWrittenChangedAndTakenAway(t *testing.T) {
	srv, toks := admins(t, "dana")
	b := bench(t, srv, `{}`)
	b.Assist.Abilities = func(Actor, bool) []buildchat.Ability {
		return []buildchat.Ability{{Do: "tool:mail_send", What: "Mail: send a message"}}
	}
	st := withRules(t, srv)
	tok := toks["dana"]
	whole(t, getPage(t, srv, "/skills", tok))
	whole(t, getPage(t, srv, "/skills/rule", tok))
	form := url.Values{"words": {"Be careful with customers"}, "kind-services": {"ask"}, "kind-web": {"never"}, "kind-pages": {""}, "leave": {"prices, legal*"},
		"say": {"cheapest"}, "on": {"mail_send"}, "times": {"5"}, "every": {"day"}}
	at, said, no := wentTo(t, postForm(t, srv, "/skills/rule/change", tok, form.Encode()))
	if no != "" || said == "" || !strings.HasPrefix(at, "/skills?") {
		t.Fatalf("%q %q %q", at, said, no)
	}
	rs, _ := st.Load()
	if len(rs) != 1 || !slices.Equal(rs[0].Ask, []string{"services"}) || !slices.Equal(rs[0].Never, []string{"web"}) || len(rs[0].Leave) != 2 || len(rs[0].Calls) != 1 {
		t.Fatalf("%+v", rs)
	}
	list := getPage(t, srv, "/skills", tok)
	for _, want := range []string{"Be careful with customers", ">Enforced<", "No agent opens the web.", "/skills/rule?id=" + rs[0].ID} {
		if !strings.Contains(list, want) {
			t.Errorf("the list lacks %q", want)
		}
	}
	// One of its limits is dropped, a name the form does not show stays, and
	// what is typed wrong is given back.
	one := rs[0]
	one.Never = append(one.Never, "browser_upload")
	one.Calls = append(one.Calls, func() callrule.Rule { c, _ := house.Most{On: "refund", Times: 1, Every: "week"}.Rule(); return c }())
	if _, err := st.Add(one, "dana", time.Now()); err != nil {
		t.Fatal(err)
	}
	page := getPage(t, srv, "/skills/rule?id="+one.ID, tok)
	whole(t, page)
	if !strings.Contains(page, `value="prices, legal*"`) || strings.Count(page, `name="hold"`) != 2 || !strings.Contains(page, `<option value="never" selected>`) {
		t.Error("the form does not show what the rule is")
	}
	form = url.Values{"id": {one.ID}, "words": {"Be careful"}, "kind-web": {"never"}, "hold": {"1", "9", "x"}}
	if _, _, no := wentTo(t, postForm(t, srv, "/skills/rule/change", tok, form.Encode())); no != "" {
		t.Fatal(no)
	}
	rs, _ = st.Load()
	if len(rs) != 1 || rs[0].Words != "Be careful" || len(rs[0].Calls) != 1 || rs[0].Calls[0].On != "refund" || !slices.Equal(rs[0].Never, []string{"browser_upload", "web"}) || len(rs[0].Leave) != 0 {
		t.Fatalf("%+v", rs)
	}
	for _, bad := range []url.Values{{"words": {"Kept words"}, "on": {"mail_send"}, "times": {"many"}, "every": {"day"}}, {"words": {"Kept words"}, "leave": {"a*b"}}} {
		w := postForm(t, srv, "/skills/rule/change", tok, bad.Encode())
		if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "Kept words") || !strings.Contains(w.Body.String(), `role="alert"`) {
			t.Errorf("%v answered %d", bad, w.Code)
		}
	}
	// What was typed beside the mistake is still there to be sent again, and
	// a limit that was taken off does not come back.
	w := postForm(t, srv, "/skills/rule/change", tok, url.Values{"id": {one.ID}, "words": {"Be careful"}, "leave": {"a*b"}, "on": {"mail_send"}, "times": {"7"}, "every": {"week"}}.Encode())
	if body := w.Body.String(); w.Code != http.StatusUnprocessableEntity || !strings.Contains(body, `<option value="mail_send" selected>`) || !strings.Contains(body, `value="7"`) ||
		!strings.Contains(body, `<option value="week" selected>`) || strings.Count(body, `name="hold"`) != 1 || strings.Contains(body, `value="0" checked`) {
		t.Errorf("the limit being typed is not given back: %d", w.Code)
	}
	if _, _, no := wentTo(t, postForm(t, srv, "/skills/rule/change", tok, "op=remove&id="+one.ID)); no != "" {
		t.Error(no)
	}
	for _, form := range []string{"op=remove&id=" + one.ID, "id=" + one.ID + "&words=x"} {
		if _, _, no := wentTo(t, postForm(t, srv, "/skills/rule/change", tok, form)); !strings.Contains(no, "no such rule") {
			t.Errorf("%s: %q", form, no)
		}
	}
	if _, _, no := wentTo(t, get(t, srv, "/skills/rule?id="+one.ID, tok)); no == "" {
		t.Error("one that is gone is shown")
	}
}
