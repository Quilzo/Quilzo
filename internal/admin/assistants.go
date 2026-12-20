// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/gaps"
	"github.com/quilzo/quilzo/internal/sheet"
)

// Building a site's chatbots, and seeing exactly why they answer as they do.
//
// The screen every chatbot builder has, and one part most of them do not: the
// test console shows the passages that were retrieved and how each ranker
// placed them, and every sentence verification removed with the reason. An
// owner whose assistant keeps saying "I could not find that" can see whether
// the page is missing, the words differ, or the model wrote something the
// page does not say — three different fixes that look identical from the
// outside.

// DocumentChoice is a media library file offered as knowledge.
type DocumentChoice struct {
	ID, Name, Format string
	On               bool
}

// Assistants is the site's chatbots, supplied by whatever wired this server.
type Assistants struct {
	Load func() (*assistant.Set, error)
	// Save writes the set, recording who changed which assistant and how.
	Save func(set *assistant.Set, by, change, name string) error
	// Index is what an assistant reads: the published site, filtered, and
	// its documents — with the reason any document could not be used. by
	// is the person trying it, whom ranking a question by meaning is
	// charged to, as Model's answer is.
	Index func(a assistant.Assistant, by string) (*assistant.Index, []string, error)
	// Unshown says which of a chatbot's collections give it nothing and
	// why: a collection no public page lists is not answered from. Nil
	// says nothing.
	Unshown func(a assistant.Assistant) []string
	// Documents lists the library files a chatbot could be given.
	Documents func() ([]DocumentChoice, error)
	// Model is the configured model, or nil with the reason there is none,
	// charged to by, the person trying it, against their own budget, and
	// not to the chatbot's, which is what its visitors are answered within.
	Model func(a assistant.Assistant, by string) (assistant.Model, string)
	// Forms names the site's forms, for the action picker.
	Forms func() ([]string, error)
	// Gaps are what visitors asked a chatbot that it could not answer,
	// grouped, and whether they are kept at all (chatbot.gaps). CheckGaps
	// asks them again and closes what it now answers; CloseGap closes one
	// group a person decided needs no page.
	Gaps func(name string) ([]gaps.Group, bool, error)
	// Ratings are how many answers visitors said helped, and did not, in
	// the days gaps are kept.
	Ratings   func(name string) (helped, didNot int)
	CheckGaps func(ctx context.Context, name, by string) (asked, closed int, err error)
	CloseGap  func(name, key, by string) error
	// Measured says when a chatbot was last evaluated and on which model,
	// "measured on MODEL, DATE", and "" for never. What an evaluation
	// found holds only for the model it measured, and the screen said
	// nothing of either. Nil says nothing.
	Measured func(name string) string
}

func (s *Server) assistantsReady(w http.ResponseWriter, r *http.Request) (principal, bool) {
	return s.assistantsGate(w, r, auth.ActEditDraft)
}

// chatbotsReady gates the list of chatbots and a chatbot's own screen,
// where it is tried: a reader's, as `assistant list` and `assistant ask`
// are on the command line and list_assistants and ask_assistant over the
// agent interface. They asked for edit-draft, so a reader was refused here
// every chatbot those two let them list and try. What visitors could not
// get answered stays an author's (gapsReadable), and changing a chatbot a
// publisher's (assistantWrite).
func (s *Server) chatbotsReady(w http.ResponseWriter, r *http.Request) (principal, bool) {
	return s.assistantsGate(w, r, auth.ActView)
}

// assistantsGate is a chatbot screen for somebody who may act.
func (s *Server) assistantsGate(w http.ResponseWriter, r *http.Request, act auth.Action) (principal, bool) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return principal{}, false
	}
	if !s.can(w, r, p, act, "/") {
		return principal{}, false
	}
	return p, true
}

// gapsReadable is whether p reads what a chatbot's visitors could not get
// answered, and how they rated its answers: visitors' words, masked, for
// whoever may read the Inbox, as `assistant gaps` and list_chatbot_gaps ask.
func (s *Server) gapsReadable(p principal) bool {
	return s.allows(p, auth.ActEditDraft, "/")
}

func (s *Server) handleAssistants(w http.ResponseWriter, r *http.Request) {
	p, ok := s.chatbotsReady(w, r)
	if !ok {
		return
	}
	data := map[string]any{
		"Nav": "assistants", "Title": "Chatbots", "Principal": p,
		"Message": r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e"),
		"CanSave":  s.allows(p, auth.ActPublish, "/") && !p.Limits.ReadOnly,
		"CanBuild": s.mayBuild(p),
	}
	if s.Assistants == nil || s.Assistants.Load == nil {
		data["Unavailable"] = "This build was started without assistant " +
			"declarations, so there is nothing to list or change here."
		s.render(w, r, "assistants.html", data)
		return
	}
	set, err := s.Assistants.Load()
	if err != nil {
		data["Unavailable"] = "The assistants could not be read: " + err.Error()
		s.render(w, r, "assistants.html", data)
		return
	}
	data["List"] = set.Assistants
	names := make([]string, 0, len(set.Assistants))
	for _, a := range set.Assistants {
		names = append(names, a.Name)
	}
	data["Measured"] = measuredBy(s.Assistants.Measured, names)
	unshown := map[string][]string{}
	if s.Assistants.Unshown != nil {
		for _, a := range set.Assistants {
			if notes := s.Assistants.Unshown(a); len(notes) > 0 {
				unshown[a.Name] = notes
			}
		}
	}
	data["Unshown"] = unshown
	s.render(w, r, "assistants.html", data)
}

// measuredBy is what measured says of each name, for a list.
func measuredBy(measured func(string) string, names []string) map[string]string {
	out := map[string]string{}
	if measured == nil {
		return out
	}
	for _, name := range names {
		if m := measured(name); m != "" {
			out[name] = m
		}
	}
	return out
}

// handleAssistant shows one assistant: its settings, its actions, and the
// test console.
func (s *Server) handleAssistant(w http.ResponseWriter, r *http.Request) {
	p, ok := s.chatbotsReady(w, r)
	if !ok {
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/assistants/")
	if s.Assistants == nil || s.Assistants.Load == nil || name == "" {
		http.Redirect(w, r, "/assistants", http.StatusSeeOther)
		return
	}
	set, err := s.Assistants.Load()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	a, found := set.Get(name)
	if !found {
		http.NotFound(w, r)
		return
	}
	data := map[string]any{
		"Nav": "assistants", "Title": a.Title, "Principal": p, "A": a,
		"Pages":       strings.Join(a.Pages, ", "),
		"Collections": strings.Join(a.Collections, ", "),
		"Exclude":     strings.Join(a.Exclude, ", "),
		"Message":     r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e"),
		"CanSave": s.allows(p, auth.ActPublish, "/") && !p.Limits.ReadOnly,
	}
	// An author builds one that is not public, and is shown the rest of
	// its settings switched off (Locked): they are a publisher's. Whether
	// somebody publishes is asked of their session (allows), as the save
	// asks it, so a publisher signed in with an author's credential is not
	// shown a setting the save would keep as it is.
	data["CanBuild"] = !a.Public && s.mayBuild(p)
	data["Locked"] = !data["CanSave"].(bool)
	if s.Assistants.Unshown != nil {
		data["Unshown"] = s.Assistants.Unshown(a)
	}
	if s.Assistants.Documents != nil {
		if docs, derr := s.Assistants.Documents(); derr == nil {
			on := map[string]bool{}
			for _, id := range a.Documents {
				on[id] = true
			}
			for i := range docs {
				docs[i].On = on[docs[i].ID]
			}
			data["Docs"] = docs
		}
	}
	data["EmbedList"] = strings.Join(a.Embed, "\n")
	// The launcher's settings with their defaults, so the form shows what
	// a new one would be as well as what an existing one is.
	l := assistant.Launcher{}
	if a.Launcher != nil {
		l = *a.Launcher
	}
	data["L"] = l.Normalised()
	data["LPages"] = strings.Join(l.Pages, ", ")
	data["LNudgePages"] = strings.Join(l.NudgePages, ", ")
	data["LSuggestions"] = strings.Join(l.Suggestions, "\n")
	if s.Assistants.Forms != nil {
		if names, ferr := s.Assistants.Forms(); ferr == nil {
			data["FormNames"] = names
		}
	}

	// What it could not answer, for whoever may read the Inbox.
	if s.Assistants.Gaps != nil && s.gapsReadable(p) {
		if groups, on, gerr := s.Assistants.Gaps(a.Name); gerr == nil {
			var rows []gapRow
			for _, g := range groups {
				// Named for what it is about, not for all the visitor wrote,
				// which may say who and where they are (gaps.Topic).
				rows = append(rows, gapRow{Group: g, Write: "/pages/new?name=" + url.QueryEscape(sheet.Slug(gaps.Topic(g.Questions[0])))})
			}
			data["Gaps"], data["GapsOn"] = rows, on
		}
	}
	if s.Assistants.Ratings != nil && s.gapsReadable(p) {
		if h, d := s.Assistants.Ratings(a.Name); h+d > 0 {
			data["Helped"], data["DidNot"] = h, d
			data["HelpedShare"] = (100*h + (h+d)/2) / (h + d)
		}
	}

	// The test console.
	if q := strings.TrimSpace(r.URL.Query().Get("q")); q != "" && s.Assistants.Index != nil {
		data["Q"] = q
		idx, warnings, ierr := s.Assistants.Index(a, p.Name)
		data["DocWarnings"] = warnings
		if ierr != nil {
			data["TestError"] = ierr.Error()
		} else {
			var m assistant.Model
			why := "extractive by declaration"
			if a.UseModel && s.Assistants.Model != nil {
				m, why = s.Assistants.Model(a, p.Name)
			}
			ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
			defer cancel()
			ans, aerr := assistant.RespondTo(ctx, a, idx, m, q,
				r.URL.Query().Get("prev"))
			if aerr != nil {
				data["TestError"] = aerr.Error()
			} else {
				data["Ans"] = ans
				if ans.Note == "" && m == nil {
					ans.Note = why
					data["Ans"] = ans
				}
				data["Passages"] = len(idx.Passages)
			}
		}
	}
	s.render(w, r, "assistant.html", data)
}

// handleAssistantSave creates or updates an assistant's settings.
// gapRow is a group of unanswered questions, with where to write the page
// that answers them.
type gapRow struct {
	gaps.Group
	Write string
}

// handleAssistantGaps checks a chatbot's unanswered questions again, or
// closes one group.
func (s *Server) handleAssistantGaps(w http.ResponseWriter, r *http.Request) {
	p, ok := s.assistantsReady(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	name := r.FormValue("name")
	back := "/assistants/" + url.PathEscape(name) + "#gaps"
	if s.Assistants == nil || s.Assistants.CheckGaps == nil || s.Assistants.CloseGap == nil {
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	switch r.FormValue("do") {
	case "check":
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		asked, closed, err := s.Assistants.CheckGaps(ctx, name, p.Name)
		if err != nil {
			http.Redirect(w, r, "/assistants/"+url.PathEscape(name)+"?e="+url.QueryEscape(err.Error())+"#gaps", http.StatusSeeOther)
			return
		}
		msg := fmt.Sprintf("Asked %d again. ", asked)
		if closed == 0 {
			msg += "It still cannot answer them."
		} else {
			msg += fmt.Sprintf("It answers %d %s now.", closed, map[bool]string{true: "group", false: "groups"}[closed == 1])
		}
		http.Redirect(w, r, "/assistants/"+url.PathEscape(name)+"?m="+url.QueryEscape(msg)+"#gaps", http.StatusSeeOther)
	case "close":
		if err := s.Assistants.CloseGap(name, r.FormValue("key"), p.Name); err != nil {
			http.Redirect(w, r, "/assistants/"+url.PathEscape(name)+"?e="+url.QueryEscape(err.Error())+"#gaps", http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, "/assistants/"+url.PathEscape(name)+"?m="+
			url.QueryEscape("Closed. It opens again if somebody asks it again.")+"#gaps", http.StatusSeeOther)
	default:
		http.Redirect(w, r, back, http.StatusSeeOther)
	}
}

func (s *Server) handleAssistantSave(w http.ResponseWriter, r *http.Request) {
	p, ok := s.assistantWriteAt(w, r, auth.ActEditDraft)
	if !ok {
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	back := "/assistants"
	full := r.FormValue("full") == "1"
	publisher := s.allows(p, auth.ActPublish, "/")
	err := s.changeAssistants(p, "declare", name, func(set *assistant.Set) error {
		a, existed := set.Get(name)
		if !publisher && existed && a.Public {
			back = "/assistants/" + url.PathEscape(name)
			return fmt.Errorf("%s is public: a publisher changes it", name)
		}
		if !publisher && full {
			// An author builds it (assistant.Building), and the rest is
			// kept as it is, whatever the form says of it.
			if !existed {
				a = assistant.Assistant{Name: name}
			}
			for _, k := range assistant.Building {
				if _, given := r.PostForm[k]; given {
					a.Build(k, r.PostForm.Get(k))
				}
			}
			return set.Put(a)
		}
		if existed && !full {
			// The New chatbot form posts here without full=1, as an edit
			// would; on a name in use it retitled that chatbot, a public
			// one perhaps, and said "Saved.". It is refused, and the owner
			// is taken to the chatbot that has the name.
			back = "/assistants/" + url.PathEscape(name)
			return fmt.Errorf("a chatbot called %s exists already; change it here, or choose another name for a new one", name)
		}
		if !existed {
			a = assistant.Assistant{Name: name}
		}
		if full {
			a.Title = strings.TrimSpace(r.FormValue("title"))
			a.Greeting = strings.TrimSpace(r.FormValue("greeting"))
			a.Instructions = strings.TrimSpace(r.FormValue("instructions"))
			a.Refusal = strings.TrimSpace(r.FormValue("refusal"))
			a.Pages = splitCSV(r.FormValue("pages"))
			a.Collections = splitCSV(r.FormValue("collections"))
			a.Exclude = splitCSV(r.FormValue("exclude"))
			a.Public = r.FormValue("public") == "1"
			a.Static = r.FormValue("static") == "1"
			a.UseModel = r.FormValue("use_model") == "1"
			a.Route = strings.TrimSpace(r.FormValue("route"))
			a.RouteOnly = r.FormValue("route_only") == "1"
			a.KeepInstructions = r.FormValue("keep_instructions") == "1"
			n, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("passages")))
			a.Passages = n
			a.Documents = r.Form["documents"]
			var origins []string
			for _, line := range strings.Split(r.FormValue("embed"), "\n") {
				if line = strings.TrimSpace(line); line != "" {
					o, oerr := assistant.Origin(line)
					if oerr != nil {
						return oerr
					}
					origins = append(origins, o)
				}
			}
			a.Embed = origins
			a.Handoff = r.FormValue("handoff") == "1"
			a.Voice = r.FormValue("voice") == "1"
			a.Translate = r.FormValue("translate") == "1"
			days, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("handoff_days")))
			a.HandoffDays = days
			a.Launcher = nil
			if r.FormValue("launcher") == "1" {
				var qs []string
				for _, line := range strings.Split(r.FormValue("suggestions"), "\n") {
					if line = strings.TrimSpace(line); line != "" {
						qs = append(qs, line)
					}
				}
				after, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("nudge_after")))
				a.Launcher = &assistant.Launcher{Style: r.FormValue("launcher_style"), Side: r.FormValue("launcher_side"),
					Label: strings.TrimSpace(r.FormValue("launcher_label")), Panel: r.FormValue("panel"),
					Pages: splitCSV(r.FormValue("launcher_pages")), Suggestions: qs,
					Nudge: strings.TrimSpace(r.FormValue("nudge")), NudgeAfter: after,
					NudgePages: splitCSV(r.FormValue("nudge_pages"))}
			}
		} else {
			a.Title = strings.TrimSpace(r.FormValue("title"))
		}
		return set.Put(a)
	})
	if err != nil {
		http.Redirect(w, r, back+"?e="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/assistants/"+url.PathEscape(name)+"?m="+
		url.QueryEscape("Saved."), http.StatusSeeOther)
}

// handleAssistantAction adds or removes one action.
func (s *Server) handleAssistantAction(w http.ResponseWriter, r *http.Request) {
	p, ok := s.assistantWrite(w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(r.FormValue("assistant"))
	action := strings.TrimSpace(r.FormValue("action"))
	back := "/assistants/" + url.PathEscape(name)
	remove := r.FormValue("remove") == "1"
	change := "action"
	if remove {
		change = "action.remove"
	}
	err := s.changeAssistants(p, change, name, func(set *assistant.Set) error {
		a, found := set.Get(name)
		if !found {
			return errNoSuchAssistant
		}
		kept := a.Actions[:0:0]
		for _, ac := range a.Actions {
			if ac.Name != action {
				kept = append(kept, ac)
			}
		}
		if !remove {
			kept = append(kept, assistant.Action{
				Name: action, Kind: assistant.ActionKind(r.FormValue("kind")),
				Target:      strings.TrimSpace(r.FormValue("target")),
				Description: strings.TrimSpace(r.FormValue("description")),
				Fields:      splitCSV(r.FormValue("fields")),
				Writes:      r.FormValue("writes") == "1",
				Identity:    r.FormValue("identity") == "1",
			})
		}
		a.Actions = kept
		return set.Put(a)
	})
	if err != nil {
		http.Redirect(w, r, back+"?e="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	msg := "Action added."
	if remove {
		msg = "Action removed."
	}
	http.Redirect(w, r, back+"?m="+url.QueryEscape(msg), http.StatusSeeOther)
}

// handleAssistantRemove deletes an assistant.
func (s *Server) handleAssistantRemove(w http.ResponseWriter, r *http.Request) {
	p, ok := s.assistantWrite(w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	err := s.changeAssistants(p, "remove", name, func(set *assistant.Set) error {
		if !set.Remove(name) {
			return errNoSuchAssistant
		}
		return nil
	})
	if err != nil {
		http.Redirect(w, r, "/assistants?e="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/assistants?m="+url.QueryEscape(name+" was removed."),
		http.StatusSeeOther)
}

type assistantError string

func (e assistantError) Error() string { return string(e) }

const errNoSuchAssistant = assistantError("there is no assistant by that name")

// assistantWrite gates every change: a POST, from somebody who may publish.
// A public assistant is a new way for anybody on the internet to reach what
// the site says and what it offers to do.
func (s *Server) assistantWrite(w http.ResponseWriter, r *http.Request) (principal, bool) {
	return s.assistantWriteAt(w, r, auth.ActPublish)
}

// mayBuild is whether p builds a chatbot that is not public here: what it
// is called and says and which pages it reads (assistant.Building), as
// `assistant add` and declare_assistant let an author. Only a publisher
// could save on this screen, while an author's agent changed the same
// settings over the agent interface.
func (s *Server) mayBuild(p principal) bool {
	return s.allows(p, auth.ActEditDraft, "/") && !p.Limits.ReadOnly
}

// assistantWriteAt is assistantWrite for somebody who may act: edit-draft
// for building a chatbot that is not public, which the save itself holds
// to assistant.Building for anybody who may not publish.
func (s *Server) assistantWriteAt(w http.ResponseWriter, r *http.Request, act auth.Action) (principal, bool) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "this changes an assistant and takes a POST",
			http.StatusMethodNotAllowed)
		return principal{}, false
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return principal{}, false
	}
	if !s.can(w, r, p, act, "/") {
		return principal{}, false
	}
	if s.Assistants == nil || s.Assistants.Load == nil || s.Assistants.Save == nil {
		http.Error(w, "this build cannot change assistants", http.StatusServiceUnavailable)
		return principal{}, false
	}
	return p, true
}

func (s *Server) changeAssistants(p principal, change, name string,
	edit func(*assistant.Set) error) error {

	set, err := s.Assistants.Load()
	if err != nil {
		return err
	}
	if err := edit(set); err != nil {
		return err
	}
	return s.Assistants.Save(set, p.Name, change, name)
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
