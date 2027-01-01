// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/buildchat"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/form"
)

// aJob is a package whose job reads the enquiries of the contact form.
const aJob = `{"say": "This answers them.", "package": {"name": "answers", "title": "Answers", "purpose": "Drafts replies.",
	"jobs": [{"name": "replies", "does": "Drafts a reply to each enquiry.", "when": {"on": "form", "of": "contact"},
	"goal": "Read the enquiry and draft a reply for a person to send."}]}}`

// withServices wires two services, one of them connected when on says.
func withServices(srv *Server, on *bool) *[]ConnectPress {
	var pressed []ConnectPress
	srv.Connections = &Connections{
		Services: func(person string) ([]Service, error) {
			out := []Service{{Name: "notes", Title: "Notes", What: "keeps pages", Address: "https://mcp.notes.example/mcp", Own: true},
				{Name: "tracker", Title: "Tracker", Here: true}}
			if *on {
				out[0].Here, out[0].Mine = true, &ConnectedAccount{Provider: "notes", Connected: time.Now()}
			}
			return out, nil
		},
		Connect: func(_ context.Context, p ConnectPress) (Connecting, error) {
			pressed = append(pressed, p)
			return Connecting{Name: p.Name, Title: "Notes", To: "https://auth.notes.example/authorize?state=s"}, nil
		},
	}
	return &pressed
}

// A change that needs a service shows a button for it; once it is connected
// the conversation goes on, once, with what was asked.
func TestWhatAChangeNeedsIsConnectedInTheConversation(t *testing.T) {
	srv, toks := admins(t, "ada")
	on := false
	pressed := withServices(srv, &on)
	b := bench(t, srv, `{"say": "Notes will hold them.", "connect": ["tracker", "notes", "https://evil.example/mcp"]}`, `{"say": "Done, it files them."}`)
	talk := b.start(t, "ada", toks["ada"], "asked=File+enquiries+in+Notes")
	turn := talk.Turns[0]
	if len(turn.Connect) != 1 || turn.Connect[0].Name != "notes" {
		t.Fatalf("asked for %+v; what is connected, unknown, or an address nobody here wrote is not a card", turn.Connect)
	}
	if got := strings.Join(turn.LeftOut, " "); !strings.Contains(got, "evil.example") {
		t.Errorf("what it could not ask for is not said: %q", got)
	}
	page := get(t, srv, "/assist/"+talk.ID, toks["ada"]).Body.String()
	whole(t, page)
	if !strings.Contains(page, `action="/connections/change" data-leaves`) || !strings.Contains(page, `value="/assist/`+talk.ID+`"`) ||
		strings.Contains(page, `value="carry"`) {
		t.Errorf("the card is not a button that comes back here:\n%s", page)
	}
	w := postForm(t, srv, "/connections/change", toks["ada"], "op=connect&service=notes&back="+url.QueryEscape("/assist/"+talk.ID))
	if w.Code != http.StatusOK || len(*pressed) != 1 || (*pressed)[0].Back != "/assist/"+talk.ID {
		t.Fatalf("%d, pressed %+v", w.Code, *pressed)
	}
	if why := b.refused(t, talk, toks["ada"], "do=carry&n=1"); !strings.Contains(why, "not everything") {
		t.Errorf("carried on before it was connected: %s", why)
	}

	on = true
	page = get(t, srv, "/assist/"+talk.ID, toks["ada"]).Body.String()
	if !strings.Contains(page, `value="carry"`) || strings.Contains(page, "data-carry") {
		t.Error("carrying on is not offered, or starts by itself with nothing just connected")
	}
	page = get(t, srv, signFlash(srv.flashKey, "/assist/"+talk.ID+"?m=Notes+is+connected+and+answered."), toks["ada"]).Body.String()
	if !strings.Contains(page, "data-carry") {
		t.Error("coming back from connecting does not carry on by itself")
	}
	if page = get(t, srv, "/assist/"+talk.ID+"?m=Notes+is+connected", toks["ada"]).Body.String(); strings.Contains(page, "data-carry") {
		t.Error("a link somebody made up carries on")
	}
	talk = b.act(t, talk, toks["ada"], "do=carry&n=1")
	if len(talk.Turns) != 2 || !talk.Turns[0].Went || !strings.HasPrefix(talk.Turns[1].Asked, "Notes is connected now.") || talk.Turns[1].Say != "Done, it files them." {
		t.Fatalf("%+v", talk.Turns)
	}
	if why := b.refused(t, talk, toks["ada"], "do=carry&n=1"); !strings.Contains(why, "nothing waiting") {
		t.Errorf("it went on twice: %s", why)
	}
}

// An address counts when the person wrote it here, and not when it only
// looks like one they did.
func TestOnlyAnAddressThePersonWroteIsConnected(t *testing.T) {
	r := &turnRun{t: buildchat.Turn{Asked: "Use the one at mcp.acme.example/mcp, please"},
		talk: &buildchat.Talk{Turns: []buildchat.Turn{{Asked: `earlier I said "https://tools.example.com/x".`}}}}
	for address, want := range map[string]bool{
		"https://mcp.acme.example/mcp": true, "https://MCP.ACME.example/other": true, "https://tools.example.com": true,
		"https://acme.example/mcp": false, "https://mcp.acme.example.evil.example/mcp": false, "https://evil.example/?mcp.acme.example": false,
		"please": false, "": false, "https://": false,
	} {
		if got := r.gave(address); got != want {
			t.Errorf("%q: %v, want %v", address, got, want)
		}
	}
}

// answersOffer is a conversation holding an offer of a job that reads what
// people send, which no model may be sent yet.
func answersOffer(t *testing.T, whole bool) (*talkBench, *featureCalls, map[string]string, *buildchat.Talk, *[]string) {
	t.Helper()
	srv, toks := scoped(t, auth.Binding{Principal: "ada", Role: auth.RoleAdmin, Resource: "/"},
		auth.Binding{Principal: "pat", Role: auth.RolePublisher, Resource: "/"})
	calls := wireFeatures(srv)
	var let []string
	srv.Features.Around = func() feature.Around {
		return feature.Around{Forms: []string{"contact"}}
	}
	srv.Features.Reader = func() (string, bool) {
		if len(let) > 0 {
			return "", false
		}
		return "large-one at api.provider.example", whole
	}
	srv.Features.LetRead = func(shown string, by Actor) error {
		let = append(let, by.Name+" lets "+shown)
		return nil
	}
	b := bench(t, srv, aJob)
	talk := b.start(t, "ada", toks["ada"], "asked=Answer+enquiries+for+me")
	if o := talk.Turns[0].Offer; o == nil || o.Invalid != "" {
		t.Fatalf("no offer: %+v", o)
	}
	return b, calls, toks, talk, &let
}

// A job that reads what people send is added with a yes to the model that
// will read it, by somebody who may give it, and to that model.
func TestAJobThatReadsPeopleNeedsAYesToTheModel(t *testing.T) {
	b, calls, toks, talk, let := answersOffer(t, false)
	o := talk.Turns[0].Offer
	page := get(t, b.Server, "/assist/"+talk.ID, toks["ada"]).Body.String()
	whole(t, page)
	for _, want := range []string{"By itself, ", "Drafts a reply to each enquiry", "What it is told to do", "large-one at api.provider.example",
		"are taken out first", "Reads what people send"} {
		if !strings.Contains(strings.ToLower(page), strings.ToLower(want)) {
			t.Errorf("the card does not say %q", want)
		}
	}
	add := "do=add&n=1&digest=" + o.Digest
	if why := b.refused(t, talk, toks["ada"], add); !strings.Contains(why, "may read what people send") {
		t.Errorf("added without a yes: %s", why)
	}
	if why := b.refused(t, talk, toks["ada"], add+"&let_read=1&reader=small-one+at+elsewhere"); !strings.Contains(why, "not the one you were shown") {
		t.Errorf("a yes to another model was taken: %s", why)
	}
	if len(calls.installed) != 0 || len(*let) != 0 {
		t.Fatalf("installed %v, let %v after two refusals", calls.installed, *let)
	}
	talk = b.act(t, talk, toks["ada"], add+"&let_read=1&reader="+url.QueryEscape(o.Reader))
	if !talk.Turns[0].Offer.Taken || !slices.Equal(calls.installed, []string{"ada"}) || !slices.Equal(*let, []string{"ada lets " + o.Reader}) {
		t.Errorf("taken %v, installed %v, let %v", talk.Turns[0].Offer.Taken, calls.installed, *let)
	}
}

func TestAModelSentEverythingSaysSo(t *testing.T) {
	b, _, toks, talk, _ := answersOffer(t, true)
	page := get(t, b.Server, "/assist/"+talk.ID, toks["ada"]).Body.String()
	if !strings.Contains(page, "email addresses and phone numbers included") || strings.Contains(page, "are taken out first") {
		t.Error("the person is told addresses are taken out, and they are not")
	}
}

// The Make screen asks the same, and only an administrator may say yes.
func TestMakeAsksTheSameYes(t *testing.T) {
	b, calls, toks, talk, let := answersOffer(t, false)
	o := talk.Turns[0].Offer
	install := func(more ...string) string {
		f := url.Values{"do": {"install"}, "body": {o.Body}, "digest": {o.Digest}}
		for i := 0; i < len(more); i += 2 {
			f.Set(more[i], more[i+1])
		}
		return f.Encode()
	}
	page := postForm(t, b.Server, "/make/check", toks["ada"], url.Values{"text": {o.Body}}.Encode()).Body.String()
	whole(t, page)
	if !strings.Contains(page, `name="let_read"`) || !strings.Contains(page, "What it does by itself") {
		t.Fatalf("the check does not ask:\n%s", firstLines(page, 80))
	}
	postForm(t, b.Server, "/make/act", toks["ada"], install())
	postForm(t, b.Server, "/make/act", toks["pat"], install("let_read", "1", "reader", o.Reader))
	if len(calls.installed) != 0 || len(*let) != 0 {
		t.Fatalf("without a yes, or with one from somebody who may not give it: installed %v, let %v", calls.installed, *let)
	}
	postForm(t, b.Server, "/make/act", toks["ada"], install("let_read", "1", "reader", o.Reader))
	if len(calls.installed) != 1 || len(*let) != 1 {
		t.Errorf("installed %v, let %v", calls.installed, *let)
	}
}

// A job that could not be let read is in, and that is said.
func TestAYesThatFailsIsSaid(t *testing.T) {
	b, calls, toks, talk, _ := answersOffer(t, false)
	b.Features.LetRead = func(string, Actor) error { return errors.New("the settings file is read only") }
	o := talk.Turns[0].Offer
	talk = b.act(t, talk, toks["ada"], "do=add&n=1&digest="+o.Digest+"&let_read=1&reader="+url.QueryEscape(o.Reader))
	if len(calls.installed) != 1 || !strings.Contains(strings.Join(talk.Turns[0].Offer.Notes, " "), "read only") {
		t.Errorf("installed %v, notes %v", calls.installed, talk.Turns[0].Offer.Notes)
	}
}

// Somebody with no mail set up answers from their own program, on a link no
// draft and no address can add to.
func TestAnAnswerOpensInTheirOwnMail(t *testing.T) {
	f := form.Form{Name: "contact", Label: "Contact us", Notice: "x", Fields: []form.Field{{Name: "email", Label: "Email", Kind: form.Email},
		{Name: "message", Label: "Message", Kind: form.Para}}}
	s := form.Submission{ID: strings.Repeat("a", 32), Form: "contact", At: time.Now().Unix(),
		Values: map[string]string{"email": "sam@example.com", "message": "Are you open?"},
		Notes:  []form.Note{{By: "replies", At: time.Now().Unix(), Label: "Draft reply", Text: "Yes & we are\nopen&bcc=all@example.com", Reply: true}}}
	to, err := url.Parse(mailLink(f.From(s), f.Label, s.Notes[0].Text))
	if err != nil || to.Scheme != "mailto" || to.Opaque != "sam@example.com" && to.Opaque != "sam%40example.com" ||
		strings.ReplaceAll(to.Query().Get("body"), "\r\n", "\n") != "Yes & we are\nopen&bcc=all@example.com" ||
		to.Query().Get("bcc") != "" {
		t.Errorf("Reply opens %q (%v)", to, err)
	}
	odd := s
	odd.Values = map[string]string{"email": "sam@example.com?bcc=all@example.com&subject=x"}
	if to, err := url.Parse(mailLink(f.From(odd), f.Label, s.Notes[0].Text)); err != nil || to.Query().Get("bcc") != "" {
		t.Errorf("an address adds its own headers: %q", to)
	}
	long := s
	long.Notes = []form.Note{{Label: "x", Text: strings.Repeat("é", 4000), Reply: true}}
	if got := mailLink(f.From(long), f.Label, long.Notes[0].Text); len(got) > 12000 {
		t.Errorf("a link of %d bytes", len(got))
	}
	hidden := f
	hidden.Fields = slices.Clone(f.Fields)
	hidden.Fields[0].Sensitive = true
	if got := mailLink(hidden.From(s), f.Label, ""); got != "" {
		t.Errorf("an address the form holds back is on the screen: %q", got)
	}
}

// A chatbot goes in for its owner to try, and no visitor meets it until they
// say so. "Added" alone read as if it were on the site.
func TestAnAddedChatbotIsSaidToBeUnseen(t *testing.T) {
	srv, toks := admins(t, "ada")
	wireFeatures(srv)
	b := bench(t, srv, `{"say":"Here is a chatbot.","package":{"format":1,"name":"help","version":"1.0.0","title":"Ask us","purpose":"Answers what people ask.",
		"chatbots":[{"name":"help","title":"Ask us"},{"name":"open-one","title":"Out already","public":true}]}}`)
	talk := b.start(t, "ada", toks["ada"], "asked=A+chatbot")
	o := talk.Turns[0].Offer
	if o == nil || o.Invalid != "" {
		t.Fatalf("no offer: %+v", o)
	}
	const says = "Visitors do not see the chatbot"
	if page := get(t, srv, "/assist/"+talk.ID, toks["ada"]).Body.String(); strings.Contains(page, says) {
		t.Error("it is said before it is added")
	}
	talk = b.act(t, talk, toks["ada"], "do=add&n=1&digest="+o.Digest)
	page := get(t, srv, "/assist/"+talk.ID, toks["ada"]).Body.String()
	whole(t, page)
	if strings.Count(page, says) != 1 || !strings.Contains(page, `href="/assistants/help"`) || strings.Contains(page, `href="/assistants/open-one"`) {
		t.Errorf("what is left to do for the chatbots is not said:\n%s", page)
	}
}

// What one person puts online takes forms and bookings and nothing else that
// needs an answer yet, so a chatbot a model offers them is refused with what
// does work, and a form is not.
func TestOnePersonIsNotOfferedWhatNobodyAnswers(t *testing.T) {
	srv, _ := admins(t, "ada")
	wireFeatures(srv)
	pages := `{"format":1,"name":"cakes","version":"1.0.0","title":"Cakes","purpose":"Shows the cakes.","pages":[{"name":"cakes","body":{"title":"Cakes"}}]}`
	bot := `{"format":1,"name":"help","version":"1.0.0","title":"Ask us","purpose":"Answers what people ask.","chatbots":[{"name":"help","title":"Ask us"}]}`
	form := `{"format":1,"name":"order","version":"1.0.0","title":"Order","purpose":"Takes orders.","forms":[{"name":"order","label":"Order a cake","notice":"We use it to answer you.",
		"purpose":"to answer you","basis":"legitimate-interests","retention_days":90,"fields":[{"name":"email","label":"Your email address","kind":"email","required":true}]}],
		"pages":[{"name":"order","body":{"title":"Order","form":"order"}}]}`
	p := principal{Name: "ada", Role: auth.RoleAdmin, Scope: "/"}
	if o := srv.describeOffer(p, []byte(bot)); o.Invalid != "" {
		t.Fatalf("a team is refused it: %s", o.Invalid)
	}
	srv.Desk = &Desk{owner: "ada"}
	if o := srv.describeOffer(p, []byte(bot)); !strings.Contains(o.Invalid, "does not work online yet") {
		t.Errorf("one person is offered a chatbot: %+v", o)
	}
	if o := srv.describeOffer(p, []byte(form)); o.Invalid != "" {
		t.Errorf("one person is refused a form, which works online: %s", o.Invalid)
	}
	o := srv.describeOffer(p, []byte(pages))
	if o.Invalid != "" || !slices.Contains(o.Lines, "A page, “Cakes”, for everybody") {
		t.Errorf("one person is not offered a page: %+v", o)
	}
}
