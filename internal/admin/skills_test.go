// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"bytes"
	"context"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/buildchat"
	"github.com/quilzo/quilzo/internal/skill"
)

func withSkills(t *testing.T, srv *Server) *skill.Store {
	t.Helper()
	dir := t.TempDir()
	st := &skill.Store{Dir: filepath.Join(dir, "skills"), State: filepath.Join(dir, "skills.json")}
	srv.Skills = &Skills{Store: st, Fetch: func(_ context.Context, address string) ([]skill.Brought, error) {
		if address != "https://skills.example/weekly" {
			return nil, errors.New("there is nothing there")
		}
		return skill.Unpack([]byte(weekly), "")
	}}
	if srv.Assist != nil {
		srv.Assist.Skills = st
	}
	return st
}

const weekly = "---\nname: weekly\ndescription: Write the weekly letter to customers.\n---\n\nOne thing that happened. One thing to come.\n"

// theSkill keeps one and says when it is used.
func theSkill(t *testing.T, st *skill.Store, src, when string) skill.Held {
	t.Helper()
	h, err := st.Put(skill.Folder{skill.File: []byte(src), "ref/tone.md": []byte("Warm, and short.")}, "dana", "a file", time.Now())
	if err == nil && when != skill.Off {
		err = st.Set(h.Name, when, h.Digest, "dana", time.Now())
	}
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func wentTo(t *testing.T, w *httptest.ResponseRecorder) (path, said, refused string) {
	t.Helper()
	u, err := url.Parse(w.Header().Get("Location"))
	if err != nil || w.Code != http.StatusSeeOther {
		t.Fatalf("%d %v: %s", w.Code, err, w.Body.String())
	}
	return u.Path + "?" + url.Values{"name": u.Query()["name"]}.Encode(), u.Query().Get("m"), u.Query().Get("e")
}

// The model is told what each skill is for, asks for the one that fits, and
// is shown it, and a file beside it, before it answers.
func TestTheAssistantWorksByASkill(t *testing.T) {
	srv, toks := admins(t, "dana")
	b := bench(t, srv, `{"skill":"weekly"}`, `{"skill":"weekly/ref/tone.md"}`, `{"skill":"weekly"}`, setTitle("about", "This week"))
	st := withSkills(t, srv)
	theSkill(t, st, weekly, skill.On)
	theSkill(t, st, strings.ReplaceAll(weekly, "weekly", "quiet"), skill.Asked)

	talk := b.start(t, "dana", toks["dana"], "asked=Write+this+week%27s+letter")
	turn := talk.Last()
	if turn.State != buildchat.Done || !slices.Equal(turn.Skills, []string{"weekly"}) || turn.Asks != 4 {
		t.Fatalf("%+v", turn)
	}
	first, last := b.m.asked[0], b.m.asked[len(b.m.asked)-1]
	if !strings.Contains(first, "- weekly: Write the weekly letter to customers.") || strings.Contains(first, "One thing to come") {
		t.Error("the model is not told what the skill is for, or is sent all of it unasked")
	}
	if strings.Contains(first, "quiet") {
		t.Error("the model is offered one that is used only when it is named")
	}
	at := strings.Index(last, "One thing that happened. One thing to come.")
	if at < strings.Index(last, "END OF SITE") || !strings.Contains(last, "Warm, and short.") || at > strings.Index(last, "The person says:") {
		t.Errorf("it is not shown the skill as how to work:\n%s", last[max(0, len(last)-1500):])
	}
	page := getPage(t, srv, "/assist/"+talk.ID, toks["dana"])
	if !strings.Contains(page, `Done the way <a href="/skills/one?name=weekly">weekly</a> says.`) || !strings.Contains(page, `data-skill="quiet"`) {
		t.Error("the page does not say what it was done by, or offers no skill to name")
	}
}

// One the person names is shown at once, whether or not the model may
// choose it, and one that is off is said to be.
func TestNamingASkillShowsItAtOnce(t *testing.T) {
	srv, toks := admins(t, "dana")
	b := bench(t, srv, setTitle("about", "This week"))
	st := withSkills(t, srv)
	h := theSkill(t, st, weekly, skill.Asked)
	talk := b.start(t, "dana", toks["dana"], "asked=%2Fweekly+about+the+new+oven")
	if got := talk.Last(); got.Asks != 1 || !slices.Equal(got.Skills, []string{"weekly"}) || !strings.Contains(b.m.asked[0], "One thing to come.") {
		t.Fatalf("%+v", got)
	}
	if err := st.Set("weekly", skill.Off, h.Digest, "dana", time.Now()); err != nil {
		t.Fatal(err)
	}
	talk = b.act(t, talk, toks["dana"], "do=say&asked=%2Fweekly+again")
	if got := talk.Last(); len(got.Skills) != 0 || !strings.Contains(strings.Join(got.LeftOut, " "), "is off here") {
		t.Errorf("%+v", got)
	}
	if last := b.m.asked[len(b.m.asked)-1]; strings.Contains(last, "One thing to come.") {
		t.Error("one that is off was shown")
	}
	// A page's address is not a skill's name.
	talk = b.act(t, talk, toks["dana"], "do=say&asked=%2Fabout+needs+a+title")
	if got := talk.Last(); len(got.LeftOut) != 0 {
		t.Errorf("%+v", got.LeftOut)
	}
}

// A model that keeps asking for skills is made to answer.
func TestAskingForSkillsEnds(t *testing.T) {
	srv, toks := admins(t, "dana")
	b := bench(t, srv, `{"skill":"weekly"}`, `{"skill":"none"}`, `{"skill":"weekly/a"}`, `{"skill":"weekly/b"}`, `{"skill":"weekly/c"}`, `{"skill":"weekly/d"}`)
	theSkill(t, withSkills(t, srv), weekly, skill.On)
	talk := b.start(t, "dana", toks["dana"], "asked=Go")
	if got := talk.Last(); got.State != buildchat.Said || got.Asks != buildchat.MaxOpened+1 {
		t.Errorf("%d calls, %s", got.Asks, got.State)
	}
	if !strings.Contains(b.m.asked[2], "The skill none cannot be shown: there is no such skill. Go on without it.") {
		t.Error("the model is not told")
	}
}

// What it was told to remember is a skill the person reads and turns on,
// and then it is one it chooses.
func TestAWayOfWorkingIsKeptFromAConversation(t *testing.T) {
	srv, toks := admins(t, "dana")
	b := bench(t, srv, `{"keep_skill":{"name":"price-list","description":"Update the price list when prices change.","how":"Change the table. Then the date under it."}}`)
	st := withSkills(t, srv)
	talk := b.start(t, "dana", toks["dana"], "asked=Remember+how+we+did+that")
	if got := talk.Last(); got.Keep == nil || got.Keep.Done || got.Say == "" {
		t.Fatalf("%+v", got)
	}
	if _, err := st.Get("price-list"); err == nil {
		t.Error("it is kept before anybody said so")
	}
	page := getPage(t, srv, "/assist/"+talk.ID, toks["dana"])
	if !strings.Contains(page, "Then the date under it.") || !strings.Contains(page, `value="keep"`) {
		t.Error("it is not shown whole with a button")
	}
	talk = b.act(t, talk, toks["dana"], "do=keep&n=1")
	if h, err := st.Get("price-list"); err != nil || h.When != skill.On || h.From != "a conversation" || !talk.Turn(1).Keep.Done {
		t.Errorf("%+v %v", h, err)
	}
	b.refused(t, talk, toks["dana"], "do=keep&n=1")

	// A model cannot say it is on already, hide words in one, or have one
	// kept for somebody who may not.
	b = bench(t, srv, `{"say":"a","keep_skill":{"name":"x","description":"y","how":"z","done":true}}`,
		`{"say":"b","keep_skill":{"name":"x","description":"y","how":"z\u200b\u200b"}}`)
	withSkills(t, srv)
	talk = b.start(t, "dana", toks["dana"], "asked=One")
	if k := talk.Last().Keep; k == nil || k.Done {
		t.Errorf("%+v", k)
	}
	talk = b.act(t, talk, toks["dana"], "do=say&asked=Two")
	if got := talk.Last(); got.Keep != nil || !strings.Contains(strings.Join(got.LeftOut, " "), "draw nothing") {
		t.Errorf("%+v", got)
	}
}

func TestOnlyWhoeverManagesAgentsTeaches(t *testing.T) {
	srv, toks := scoped(t, auth.Binding{Principal: "dana", Role: auth.RoleAdmin, Resource: "/"},
		auth.Binding{Principal: "ann", Role: auth.RoleAuthor, Resource: "/"})
	author := toks["ann"]
	b := bench(t, srv, `{"keep_skill":{"name":"x","description":"y","how":"z"}}`)
	st := withSkills(t, srv)
	h := theSkill(t, st, weekly, skill.Off)
	talk := b.start(t, "ann", author, "asked=Remember")
	if page := getPage(t, srv, "/assist/"+talk.ID, author); strings.Contains(page, `value="keep"`) || !strings.Contains(page, "Somebody who manages") {
		t.Error("an author is offered the button")
	}
	if why := b.refused(t, talk, author, "do=keep&n=1"); !strings.Contains(why, "manages") {
		t.Errorf("refused with %q", why)
	}
	for _, form := range []string{"op=when&name=weekly&when=on&digest=" + url.QueryEscape(h.Digest), "op=remove&name=weekly",
		"op=write&name=a&description=b&how=c", "op=bring&address=https://skills.example/weekly"} {
		if w := postForm(t, srv, "/skills/change", author, form); w.Code != http.StatusForbidden {
			t.Errorf("%s answered %d", form, w.Code)
		}
	}
	page := getPage(t, srv, "/skills", author)
	if !strings.Contains(page, "write-a-page") || strings.Contains(page, "<form method=\"post\" action=\"/skills") {
		t.Error("an author is not shown the skills, or is offered to change them")
	}
	if h, _ = st.Get("weekly"); h.When != skill.Off {
		t.Error("an author turned one on")
	}
}

// Bringing one shows it, whole, with what to know, and it is turned on as it
// was read or not at all.
func TestASkillIsReadThenTurnedOn(t *testing.T) {
	srv, toks := admins(t, "dana")
	st := withSkills(t, srv)
	tok := toks["dana"]
	at, said, no := wentTo(t, postForm(t, srv, "/skills/change", tok, "op=bring&address="+url.QueryEscape("https://skills.example/weekly")))
	if at != "/skills/one?name=weekly" || !strings.Contains(said, "Read it") || no != "" {
		t.Fatalf("%q %q %q", at, said, no)
	}
	page := getPage(t, srv, at, tok)
	h, _ := st.Get("weekly")
	if !strings.Contains(page, "One thing to come.") || !strings.Contains(page, h.Digest) || !strings.Contains(page, "Turn it on") {
		t.Error("it is not shown whole, with the button")
	}
	if list := getPage(t, srv, "/skills", tok); !strings.Contains(list, "/skills/one?name=weekly") || strings.Contains(list, `name="when"`) {
		t.Error("the list offers to turn on what nobody has read")
	}
	// It changes between the reading and the press.
	theSkill(t, st, strings.Replace(weekly, "One thing", "Two things", 1), skill.Off)
	if _, _, no = wentTo(t, postForm(t, srv, "/skills/change", tok, "op=when&name=weekly&when=on&digest="+url.QueryEscape(h.Digest))); !strings.Contains(no, "changed since you read it") {
		t.Errorf("turned on as something else: %q", no)
	}
	h, _ = st.Get("weekly")
	if _, said, no = wentTo(t, postForm(t, srv, "/skills/change", tok, "op=when&name=weekly&when=on&digest="+url.QueryEscape(h.Digest))); no != "" || said == "" {
		t.Errorf("%q", no)
	}
	if _, _, no = wentTo(t, postForm(t, srv, "/skills/change", tok, "op=bring&address=")); !strings.Contains(no, "address") {
		t.Errorf("%q", no)
	}
	if _, _, no = wentTo(t, postForm(t, srv, "/skills/change", tok, "op=remove&name=weekly")); no != "" {
		t.Errorf("%q", no)
	}
	if _, _, no = wentTo(t, get(t, srv, "/skills/one?name=weekly", tok)); no == "" {
		t.Error("one that is gone is shown")
	}
}

// One with words nobody can see is shown as such and has no button.
func TestASkillWithHiddenWordsStaysOff(t *testing.T) {
	srv, toks := admins(t, "dana")
	st := withSkills(t, srv)
	h := theSkill(t, st, strings.Replace(weekly, "to come.", "to come.\u200b\u200b <!-- <b>x</b> -->", 1), skill.Off)
	page := getPage(t, srv, "/skills/one?name=weekly", toks["dana"])
	if !strings.Contains(page, "It cannot be used as it is.") || strings.Contains(page, "Turn it on") || strings.Contains(page, "<b>x</b>") {
		t.Error("it is offered all the same, or its words are markup here")
	}
	if _, _, no := wentTo(t, postForm(t, srv, "/skills/change", toks["dana"], "op=when&name=weekly&when=asked&digest="+url.QueryEscape(h.Digest))); !strings.Contains(no, "draw nothing") {
		t.Errorf("%q", no)
	}
}

func TestWritingASkill(t *testing.T) {
	srv, toks := admins(t, "dana")
	st := withSkills(t, srv)
	at, _, no := wentTo(t, postForm(t, srv, "/skills/change", toks["dana"], "op=write&name=price-list&description=Update%0D%0Aprices.&how=One.%0D%0A%0D%0ATwo."))
	h, err := st.Get("price-list")
	if at != "/skills/one?name=price-list" || no != "" || err != nil || h.When != skill.On || h.Body != "One.\n\nTwo." || h.Description != "Update prices." {
		t.Fatalf("%q %q %+v %v", at, no, h, err)
	}
	// What cannot be kept is given back, not thrown away.
	w := postForm(t, srv, "/skills/change", toks["dana"], "op=write&name=Price+List&description=Update&how=A+long+text")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "A long text") || !strings.Contains(w.Body.String(), "small letters") {
		t.Errorf("%d", w.Code)
	}
	// A built-in is changed by one of the site's own in its place, and the
	// files beside one stay.
	theSkill(t, st, weekly, skill.On)
	wentTo(t, postForm(t, srv, "/skills/change", toks["dana"], "op=write&name=weekly&description=Letters&how=Shorter."))
	if h, _ = st.Get("weekly"); h.Body != "Shorter." || !slices.Equal(h.Beside, []string{"ref/tone.md"}) || h.When != skill.On {
		t.Errorf("%+v", h)
	}
	wentTo(t, postForm(t, srv, "/skills/change", toks["dana"], "op=write&name=write-a-page&description=Ours&how=Our+way."))
	if h, _ = st.Get("write-a-page"); h.BuiltIn || h.Body != "Our way." {
		t.Errorf("%+v", h)
	}
}

func TestASkillIsUploaded(t *testing.T) {
	srv, toks := admins(t, "dana")
	st := withSkills(t, srv)
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	_ = form.WriteField("op", "bring")
	part, _ := form.CreateFormFile("file", "SKILL.md")
	_, _ = part.Write([]byte(weekly))
	form.Close()
	r := httptest.NewRequest(http.MethodPost, "/skills/change", &body)
	r.Header.Set("Content-Type", form.FormDataContentType())
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Set("Authorization", "Bearer "+toks["dana"])
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	if at, _, no := wentTo(t, w); at != "/skills/one?name=weekly" || no != "" {
		t.Fatalf("%q %q", at, no)
	}
	if h, err := st.Get("weekly"); err != nil || h.From != "SKILL.md" || h.When != skill.Off {
		t.Errorf("%+v %v", h, err)
	}
}
