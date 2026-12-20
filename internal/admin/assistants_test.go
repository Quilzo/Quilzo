// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/gaps"
)

type fakeAssistants struct {
	warnings []string
	set      *assistant.Set
	changes  []string
	model    assistant.Model
	// triedBy is who each model the test console asked for was for.
	triedBy []string
}

func (f *fakeAssistants) wire() *Assistants {
	return &Assistants{
		Load: func() (*assistant.Set, error) {
			// A copy, as a file would be.
			cp := &assistant.Set{Assistants: append([]assistant.Assistant(nil), f.set.Assistants...)}
			return cp, nil
		},
		Save: func(s *assistant.Set, by, change, name string) error {
			f.set = s
			f.changes = append(f.changes, by+" "+change+" "+name)
			return nil
		},
		Index: func(a assistant.Assistant, _ string) (*assistant.Index, []string, error) {
			return assistant.NewIndex(assistant.Chunk(map[string]any{
				"returns": map[string]any{"title": "Returns",
					"body": "Opened ink bottles cannot be returned. <b>bold</b>"},
			}, a.Reads)), f.warnings, nil
		},
		Documents: func() ([]DocumentChoice, error) {
			return []DocumentChoice{{ID: strings.Repeat("a", 64), Name: "care.pdf", Format: "pdf"}}, nil
		},
		Model: func(a assistant.Assistant, by string) (assistant.Model, string) {
			f.triedBy = append(f.triedBy, by)
			return f.model, ""
		},
		Forms: func() ([]string, error) { return []string{"returns_form"}, nil },
	}
}

func chatbots(t *testing.T) (*Server, string, *fakeAssistants) {
	t.Helper()
	srv, token := setup(t)
	fa := &fakeAssistants{set: &assistant.Set{}}
	srv.Assistants = fa.wire()
	return srv, token, fa
}

func TestAChatbotIsCreatedConfiguredAndRemoved(t *testing.T) {
	srv, token, fa := chatbots(t)
	w := decideForm(t, srv, "/assistants/save", token, url.Values{"name": {"help"}, "title": {"Ask the shop"}})
	if w.Code != http.StatusSeeOther || len(fa.set.Assistants) != 1 {
		t.Fatalf("create: %d %+v", w.Code, fa.set)
	}
	decideForm(t, srv, "/assistants/save", token, url.Values{"name": {"help"}, "full": {"1"},
		"title": {"Ask the shop"}, "exclude": {"internal, drafts"}, "public": {"1"}})
	a, _ := fa.set.Get("help")
	if !a.Public || len(a.Exclude) != 2 {
		t.Fatalf("settings were not saved: %+v", a)
	}
	decideForm(t, srv, "/assistants/action", token, url.Values{"assistant": {"help"},
		"action": {"start-return"}, "kind": {"form"}, "target": {"returns_form"},
		"description": {"start a return"}, "fields": {"order"}})
	if a, _ = fa.set.Get("help"); len(a.Actions) != 1 {
		t.Fatalf("the action was not added: %+v", a)
	}
	decideForm(t, srv, "/assistants/action", token, url.Values{"assistant": {"help"},
		"action": {"start-return"}, "remove": {"1"}})
	if a, _ = fa.set.Get("help"); len(a.Actions) != 0 {
		t.Fatal("the action was not removed")
	}
	decideForm(t, srv, "/assistants/remove", token, url.Values{"name": {"help"}})
	if len(fa.set.Assistants) != 0 {
		t.Fatal("the chatbot was not removed")
	}
	// Every change is attributed.
	for _, c := range fa.changes {
		if !strings.HasPrefix(c, "editor ") {
			t.Errorf("a change was not attributed: %q", c)
		}
	}
}

func TestAnInvalidChatbotIsRefusedWithTheReason(t *testing.T) {
	srv, token, fa := chatbots(t)
	w := decideForm(t, srv, "/assistants/save", token, url.Values{"name": {"Help Desk"}, "title": {"x"}})
	if len(fa.set.Assistants) != 0 || !strings.Contains(w.Header().Get("Location"), "e=") {
		t.Fatalf("an invalid name was stored: %+v", fa.set)
	}
	decideForm(t, srv, "/assistants/save", token, url.Values{"name": {"help"}, "title": {"Help"}})
	w = decideForm(t, srv, "/assistants/action", token, url.Values{"assistant": {"help"},
		"action": {"go"}, "kind": {"link"}, "target": {"javascript:alert(1)"}, "description": {"x"}})
	if a, _ := fa.set.Get("help"); len(a.Actions) != 0 {
		t.Fatal("an action pointing off the site was stored")
	}
}

// unfaithful writes one supported sentence and one invented one.
type unfaithful struct{}

func (unfaithful) Name() string { return "u" }
func (unfaithful) Complete(context.Context, string, string) (string, error) {
	return `{"answer": "Opened ink bottles cannot be returned [1]. Refunds take 3 days [1].", "action": null}`, nil
}

// TestTheConsoleShowsWhatWasRemovedAndWhy.
func TestTheConsoleShowsWhatWasRemovedAndWhy(t *testing.T) {
	srv, token, fa := chatbots(t)
	fa.set.Put(assistant.Assistant{Name: "help", Title: "Help", UseModel: true})
	fa.model = unfaithful{}
	body := get(t, srv, "/assistants/help?q="+url.QueryEscape("can I return opened ink"), token).Body.String()
	for _, want := range []string{"cannot be returned", "Removed before a visitor would see it",
		"Refunds take 3 days", "says 3", "Keyword rank"} {
		if !strings.Contains(body, want) {
			t.Errorf("the console does not show %q", want)
		}
	}
	// Page text is shown as text.
	if strings.Contains(body, "<b>bold</b>") {
		t.Fatal("passage text reached the page unescaped")
	}
}

func TestOnlyAPublisherChangesAChatbot(t *testing.T) {
	fa := &fakeAssistants{set: &assistant.Set{}}
	fa.set.Put(assistant.Assistant{Name: "help", Title: "Help"})
	author, atoken := asRole(t, auth.RoleAuthor)
	author.Assistants = fa.wire()
	if w := get(t, author, "/assistants/help", atoken); w.Code != http.StatusOK {
		t.Fatalf("an author could not try a chatbot: %d", w.Code)
	}
	decideForm(t, author, "/assistants/save", atoken, url.Values{"name": {"help"}, "full": {"1"},
		"title": {"Help"}, "public": {"1"}})
	if a, _ := fa.set.Get("help"); a.Public {
		t.Fatal("an author made a chatbot public")
	}
	// A reader lists and tries them, as on the command line, and changes
	// nothing.
	reader, rtoken := asRole(t, auth.RoleReader)
	reader.Assistants = fa.wire()
	if w := get(t, reader, "/assistants", rtoken); w.Code != http.StatusOK {
		t.Fatalf("a reader could not list the chatbots: %d", w.Code)
	}
	decideForm(t, reader, "/assistants/save", rtoken, url.Values{"name": {"help"}, "full": {"1"},
		"title": {"Mine now"}})
	if a, _ := fa.set.Get("help"); a.Title != "Help" {
		t.Fatal("a reader changed a chatbot")
	}
}

func TestDocumentsAndEmbeddingAreConfigured(t *testing.T) {
	srv, token, fa := chatbots(t)
	fa.set.Put(assistant.Assistant{Name: "help", Title: "Help"})
	doc := strings.Repeat("a", 64)
	decideForm(t, srv, "/assistants/save", token, url.Values{"name": {"help"}, "full": {"1"},
		"title": {"Help"}, "public": {"1"}, "documents": {doc},
		"embed": {"https://Shop.Example\nhttp://localhost:8080"}})
	a, _ := fa.set.Get("help")
	if len(a.Documents) != 1 || len(a.Embed) != 2 || a.Embed[0] != "https://shop.example" {
		t.Fatalf("%+v", a)
	}
	body := get(t, srv, "/assistants/help", token).Body.String()
	if !strings.Contains(body, "?embed=1") || !strings.Contains(body, `value="`+doc+`" checked`) {
		t.Fatal("the embed snippet or the document choice is not shown")
	}
	// A wildcard is refused with the reason, and nothing is saved.
	w := decideForm(t, srv, "/assistants/save", token, url.Values{"name": {"help"}, "full": {"1"},
		"title": {"Help"}, "embed": {"*"}})
	if !strings.Contains(w.Header().Get("Location"), "e=") {
		t.Fatal("a wildcard embed was not refused")
	}
	if a, _ := fa.set.Get("help"); len(a.Embed) != 2 {
		t.Fatal("a refused change was partly saved")
	}
}

func TestAChatbotCanBeToldToReadWhatAddressesAnAI(t *testing.T) {
	srv, token, fa := chatbots(t)
	fa.set.Put(assistant.Assistant{Name: "help", Title: "Help"})
	decideForm(t, srv, "/assistants/save", token, url.Values{"name": {"help"}, "full": {"1"},
		"title": {"Help"}, "keep_instructions": {"1"}})
	if a, _ := fa.set.Get("help"); !a.KeepInstructions {
		t.Fatal("the choice was not saved")
	}
	if body := get(t, srv, "/assistants/help", token).Body.String(); !strings.Contains(body, `name="keep_instructions" value="1" checked`) {
		t.Fatal("the choice is not shown")
	}
	decideForm(t, srv, "/assistants/save", token, url.Values{"name": {"help"}, "full": {"1"}, "title": {"Help"}})
	if a, _ := fa.set.Get("help"); a.KeepInstructions {
		t.Fatal("unticking it did not turn it off")
	}
}

func TestTheConsoleSaysWhichDocumentsCouldNotBeRead(t *testing.T) {
	srv, token, fa := chatbots(t)
	fa.set.Put(assistant.Assistant{Name: "help", Title: "Help"})
	fa.warnings = []string{"scan.pdf: no readable text: this PDF holds no text a program can read — it is probably scanned"}
	body := get(t, srv, "/assistants/help?q=returns", token).Body.String()
	if !strings.Contains(body, "probably scanned") {
		t.Fatal("a document that could not be read is not reported")
	}
}

// The model that answers a chatbot is chosen on its page, and the page
// says which: first, or only.
func TestAChatbotsModelIsChosenOnItsPage(t *testing.T) {
	srv, token, fa := chatbots(t)
	decideForm(t, srv, "/assistants/save", token, url.Values{"name": {"help"}, "title": {"Help"}})
	body := get(t, srv, "/assistants/help", token).Body.String()
	whole(t, body)
	if !strings.Contains(body, `name="route"`) || !strings.Contains(body, `name="route_only"`) {
		t.Fatal("the page offers no choice of model")
	}
	decideForm(t, srv, "/assistants/save", token, url.Values{"name": {"help"}, "full": {"1"}, "title": {"Help"},
		"use_model": {"1"}, "route": {"eu-model"}, "route_only": {"1"}})
	if a, _ := fa.set.Get("help"); a.Route != "eu-model" || !a.RouteOnly {
		t.Fatalf("%+v", a)
	}
	if body := get(t, srv, "/assistants/help", token).Body.String(); !strings.Contains(body, "only <code>eu-model</code>") {
		t.Error("the page does not say which model answers")
	}
	w := decideForm(t, srv, "/assistants/save", token, url.Values{"name": {"help"}, "full": {"1"}, "title": {"Help"},
		"route_only": {"1"}})
	if !strings.Contains(w.Header().Get("Location"), "e=") {
		t.Error("a chatbot kept to no route was saved")
	}
}

// The page offered to answer a gap is named for what the question is
// about, not for everything the visitor wrote: it had been the whole
// question, so accepting it would have put a visitor's name and street in
// a public address.
func TestAGapsPageIsNamedForItsTopicNotTheVisitor(t *testing.T) {
	srv, token, fa := chatbots(t)
	fa.set = &assistant.Set{Assistants: []assistant.Assistant{{Name: "help", Title: "Help"}}}
	srv.Assistants.Gaps = func(string) ([]gaps.Group, bool, error) {
		return []gaps.Group{{Key: "zqbarra", Count: 2, Questions: []string{
			"Do you ship to Zqbarra island? I am Janet Zqwood, 14 Rose Lane, Leeds"}}}, true, nil
	}
	body := get(t, srv, "/assistants/help", token).Body.String()
	if !strings.Contains(body, "/pages/new?name=do-you-ship-to-zqbarra-island") {
		t.Fatalf("no page is offered for the gap:\n%s", body)
	}
	for _, leak := range []string{"janet", "zqwood", "rose-lane", "leeds"} {
		if strings.Contains(body, "name=do-you-ship-to-zqbarra-island-"+leak) || strings.Contains(body, "island-i-am") {
			t.Fatalf("the page offered is named with the visitor's %s", leak)
		}
	}
}

// The console numbers what it retrieved as the answer cites it.
//
// The answer says [1] for the first passage, and the table numbered that
// row 0, so with more than one passage every citation pointed at the row
// below the one it meant: the console exists to show which passage a
// sentence came from, and it showed the wrong one.
func TestTheConsoleNumbersPassagesAsTheAnswerCitesThem(t *testing.T) {
	srv, token, fa := chatbots(t)
	fa.set.Put(assistant.Assistant{Name: "help", Title: "Help", UseModel: true})
	fa.model = unfaithful{}
	body := get(t, srv, "/assistants/help?q="+url.QueryEscape("can I return opened ink"), token).Body.String()
	if !strings.Contains(body, "<td>1</td>") || strings.Contains(body, "<td>0</td>") {
		t.Fatal("the first passage retrieved is not numbered 1, as the answer cites it")
	}
}

// Creating a chatbot under a name in use says so and changes nothing.
//
// The New chatbot form posts to the same save as an edit, so entering the
// name of an existing chatbot, a public one perhaps, retitled it and said
// "Saved." instead of saying the name was taken.
func TestANewChatbotUnderANameInUseIsRefused(t *testing.T) {
	srv, token, fa := chatbots(t)
	fa.set.Put(assistant.Assistant{Name: "help", Title: "Ask the shop", Public: true})
	w := decideForm(t, srv, "/assistants/save", token, url.Values{"name": {"help"}, "title": {"Something else"}})
	loc := w.Header().Get("Location")
	if a, _ := fa.set.Get("help"); a.Title != "Ask the shop" || !a.Public {
		t.Fatalf("a chatbot in use was changed by creating one under its name: %+v", a)
	}
	if !strings.Contains(loc, "e=") || !strings.Contains(loc, "/assistants/help") {
		t.Fatalf("the refusal does not say so or lead to the chatbot: %q", loc)
	}
	// Its own settings form still saves it.
	decideForm(t, srv, "/assistants/save", token, url.Values{"name": {"help"}, "full": {"1"}, "title": {"Ask us"}})
	if a, _ := fa.set.Get("help"); a.Title != "Ask us" {
		t.Fatalf("the settings form no longer saves: %+v", a)
	}
}

// A collection a chatbot is given that no public page lists is said
// plainly, on its page and in the list of chatbots: it answers nothing from
// it, which an owner would otherwise learn from a visitor's question.
func TestAChatbotsScreenSaysWhichCollectionsItAnswersNothingFrom(t *testing.T) {
	srv, token, fa := chatbots(t)
	fa.set.Put(assistant.Assistant{Name: "help", Title: "Help", Collections: []string{"products", "stock"}})
	const note = "stock is on no public page, so the chatbot answers nothing from it"
	srv.Assistants.Unshown = func(a assistant.Assistant) []string {
		if a.Name == "help" {
			return []string{note}
		}
		return nil
	}
	for _, path := range []string{"/assistants/help", "/assistants"} {
		if body := get(t, srv, path, token).Body.String(); !strings.Contains(body, note) {
			t.Errorf("%s does not say %q", path, note)
		}
	}
}
