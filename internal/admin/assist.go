// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/buildchat"
	"github.com/quilzo/quilzo/internal/designer"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/house"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/skill"
)

// The assistant's screens: a person's conversations, and one of them
// beside the draft it is changing.
//
// What a turn does is in talk.go. Everything here works with the script
// off: each button is a form, and the page shows an answer when it is
// opened again. The script sends without leaving the page, shows an answer
// as it comes, and lets somebody point at the page beside it.

// model is the model a person writes with, nil when there is none.
func (s *Server) assistModelFor(p principal) (assist.Model, error) {
	if s.Assist == nil || s.Assist.Model == nil || s.Assist.Talks == nil {
		return nil, nil
	}
	return s.Assist.Model(p.Name)
}

// handleAssist lists a person's conversations, and starts one.
func (s *Server) handleAssist(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActUseModels, "/") {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	data := map[string]any{
		"Nav": "assist", "Title": "Assistant", "Principal": p,
		"Message": r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e"),
		// Another screen's suggestion, for the person to read, change and
		// send: nothing is asked by opening the address.
		"Asked": clip(r.URL.Query().Get("asked"), buildchat.MaxAsked),
	}
	data["Empty"], data["CanDesign"] = s.nothingMade(), s.canBringDesign()
	data["MayMake"] = s.Features != nil && s.Features.Site != nil && s.allows(p, auth.ActInstall, "/")
	if !talkForm(w, r) {
		return
	}
	m, err := s.assistModelFor(p)
	if err != nil {
		data["Unconfigured"], data["Error"] = true, err.Error()
		s.render(w, r, "assist.html", data)
		return
	}
	if m == nil {
		if s.noModelYet(w, r, p, data) {
			return
		}
		if m, err = s.assistModelFor(p); err != nil || m == nil {
			data["Unconfigured"], data["Error"] = true, "The model was connected, and the assistant could not read it back."
			s.render(w, r, "assist.html", data)
			return
		}
	}
	data["Model"] = assist.ServedBy(m)

	if r.Method != http.MethodPost {
		talks, err := s.Assist.Talks.List(p.Name)
		if err != nil {
			data["Error"] = err.Error()
		}
		data["Talks"] = talks
		s.render(w, r, "assist.html", data)
		return
	}
	talk, err := buildchat.NewTalk(p.Name, time.Now().UTC())
	var own *feature.OwnDesign
	if err == nil {
		own, err = s.broughtDesign(r)
	}
	if err == nil {
		talk.ShowFirst = r.PostFormValue("show_first") == "1"
		asked := r.PostFormValue("asked")
		if r.PostFormValue("write") == "yes" && strings.TrimSpace(asked) != "" {
			asked = strings.TrimSpace(asked) + "\n\n" + canWrite
		}
		var t *buildchat.Turn
		if t, err = talk.Say(buildchat.Mode(r.PostFormValue("mode")), asked, "", nil, 0, talk.Started); err == nil {
			talk.Bring(t, own)
		}
	}
	if err == nil {
		err = s.Assist.Talks.Create(talk)
	}
	if err != nil {
		data["Error"], data["Asked"] = err.Error(), r.PostFormValue("asked")
		s.render(w, r, "assist.html", data)
		return
	}
	if err := s.startTurn(p, talk, 1, m); err != nil {
		s.notStarted(p, talk.ID, 1, err)
	}
	http.Redirect(w, r, "/assist/"+talk.ID, http.StatusSeeOther)
}

// errRestarted is a turn nothing is working on, and errHalfDone one that
// may have done something first: it was writing the draft, or something it
// asked its person about was let go ahead. Asked for again without a look,
// that was done twice.
var (
	errRestarted = errors.New("Quilzo was restarted before this was answered, and no page was changed; ask again")
	errHalfDone  = errors.New("Quilzo was restarted before this was finished. Look at what it had done already, " +
		"in the draft and under Activity, before you ask again")
)

// notStarted says on the turn itself why it was never answered.
func (s *Server) notStarted(p principal, id string, n int, why error) {
	_, _ = s.Assist.Talks.Update(p.Name, id, func(k *buildchat.Talk) error {
		if t := k.Turn(n); t != nil && t.State == buildchat.Working {
			if why == errRestarted && (t.Run != "" || t.Step == writingDraft) {
				why = errHalfDone
			}
			t.State, t.Problem, t.Ended = buildchat.Failed, why.Error(), time.Now().UTC()
		}
		return nil
	})
}

// handleTalk is one conversation: the screen, its turns alone for the
// script, and everything that can be done in it.
func (s *Server) handleTalk(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActUseModels, "/") {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	id, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/assist/"), "/")
	if s.Assist == nil || s.Assist.Talks == nil || !buildchat.ValidID(id) || (rest != "" && rest != "turns") {
		http.NotFound(w, r)
		return
	}
	// Somebody else's is answered as one that is not there.
	talk, err := s.Assist.Talks.Get(p.Name, id)
	if errors.Is(err, buildchat.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if r.Method == http.MethodPost && rest == "" {
		s.talkAct(w, r, p, talk)
		return
	}
	// An answer nothing is working on: the program was stopped in the
	// middle of it. Said, or the conversation would wait for ever.
	if l := talk.Last(); l != nil && l.State == buildchat.Working && !s.Assist.talking(id) {
		// Asked again, since it may have ended between the two readings.
		if talk, err = s.Assist.Talks.Get(p.Name, id); err != nil {
			http.NotFound(w, r)
			return
		}
		if talk.Busy() {
			s.notStarted(p, id, len(talk.Turns), errRestarted)
			if talk, err = s.Assist.Talks.Get(p.Name, id); err != nil {
				http.NotFound(w, r)
				return
			}
		}
	}
	if rest == "turns" {
		s.talkTurns(w, r, p, talk)
		return
	}
	data := s.talkData(p, talk)
	data["Message"], data["Error"], data["Asked"] = r.URL.Query().Get("m"), r.URL.Query().Get("e"), r.URL.Query().Get("asked")
	if m, err := s.assistModelFor(p); err == nil && m != nil {
		data["Model"] = assist.ServedBy(m)
	}
	data["CanDesign"] = s.canBringDesign()
	if s.Assist.Skills != nil {
		on, asked, _ := s.Assist.Skills.Ready()
		data["Skills"] = slices.SortedFunc(slices.Values(append(on, asked...)), func(a, b skill.Skill) int { return strings.Compare(a.Name, b.Name) })
	}
	// Signed by this server (flash.go), so it is a press made here a moment
	// ago that somebody comes back from, and not a link they were sent.
	data["JustConnected"] = r.URL.Query().Get("m") != ""
	_, _, mine, err := s.draftFor(p)
	if err != nil {
		data["Error"] = err.Error()
	}
	data["Pages"] = slices.Sorted(maps.Keys(mine))
	data["Page"] = pageToShow(r.URL.Query().Get("page"), talk, mine)
	// Publishing from beside the draft, by whoever may: at once where nobody
	// else has to agree, and otherwise on Review, where that is done.
	if len(mine) > 0 && s.allows(p, auth.ActPublish, "/") {
		draft := s.Store.GetRef(site.RefDraft)
		staged, _ := s.stagedFirst(draft)
		data["MayPublish"], data["PublishNow"] = true, staged == "" && !s.approvalFor(p, draft).Configured
	}
	// What its work asks the person may take their passkey, and comes while
	// the page is open: each question names its own ceremony.
	if s.Agents != nil && s.Agents.Approve != nil {
		n, _ := nonce()
		data["Nonce"], data["Ceremony"] = n, map[string]any{"Nonce": n, "Challenge": "", "Approve": ""}
		// The admin's own policy, which frames the draft beside it.
		w.Header().Set("Content-Security-Policy", adminPolicy("'none'")+"; script-src 'nonce-"+n+"'")
	}
	s.render(w, r, "talk.html", data)
}

// pageToShow is the page beside the conversation: the one asked for, the
// last one changed, or the first page.
func pageToShow(asked string, talk *buildchat.Talk, pages map[string]any) string {
	if _, ok := pages[asked]; ok {
		return asked
	}
	for i := len(talk.Turns) - 1; i >= 0; i-- {
		for _, c := range talk.Turns[i].Changes {
			if _, ok := pages[c.Page]; ok {
				return c.Page
			}
		}
	}
	if _, ok := pages["index"]; ok {
		return "index"
	}
	return ""
}

// talkVersion changes whenever what the turns show does.
func talkVersion(talk *buildchat.Talk) string {
	l := talk.Last()
	if l == nil {
		return "0"
	}
	return fmt.Sprintf("%d-%s-%s-%d", l.N, l.State, url.QueryEscape(l.Step), talk.Changed.UnixNano())
}

// holdTurns is how long a request for the turns waits for them to change.
// Shorter than any proxy's patience.
const holdTurns = 20 * time.Second

// talkTurns answers with the turns alone. Asked with the version the page
// has, it answers when there is another, so an answer is shown the moment
// it comes and nothing is asked in between.
func (s *Server) talkTurns(w http.ResponseWriter, r *http.Request, p principal, talk *buildchat.Talk) {
	if has := r.URL.Query().Get("has"); has != "" && has == talkVersion(talk) && talk.Busy() {
		changed := s.Assist.changed(talk.ID)
		// Read again after asking to be told, so a change between the two
		// is not missed.
		now, err := s.Assist.Talks.Get(p.Name, talk.ID)
		if err == nil && talkVersion(now) == has {
			select {
			case <-changed:
			case <-time.After(holdTurns):
			case <-r.Context().Done():
				return
			}
			now, err = s.Assist.Talks.Get(p.Name, talk.ID)
		}
		if err != nil {
			http.NotFound(w, r)
			return
		}
		talk = now
	}
	s.renderTurns(w, r, p, talk, "")
}

func (s *Server) renderTurns(w http.ResponseWriter, r *http.Request, p principal, talk *buildchat.Talk, problem string) {
	data := s.talkData(p, talk)
	data["Error"] = problem
	// The pages there are now, once an answer that may have changed them is
	// in. Not while it is coming: nothing has been written yet.
	if !talk.Busy() {
		if _, _, mine, err := s.draftFor(p); err == nil {
			data["Pages"] = slices.Sorted(maps.Keys(mine))
		}
	}
	s.render(w, r, "talk_turns.html", data)
}

// turnView is a turn with what may be done about it.
type turnView struct {
	buildchat.Turn
	ID string
	// Undo and Redo say whether the change can be taken back or put back.
	Undo, Redo bool
	// Yes says a held change is waiting, Go a plan is.
	Yes, Go bool
	// Show is a page the turn changed that is there to look at.
	Show string
	// Made is what of the site stands changed by this turn, and "" when
	// nothing does. The page beside the conversation is drawn again when it
	// changes: a look and a menu touch no page, and show on every one.
	Made string
	// Wanted are the services it asked for as they stand now, and Carry
	// says all are connected and the conversation may go on from it.
	Wanted []wantedView
	Carry  bool
	// Ask is what its work waits for them to allow.
	Ask *waitView
	// Took is how long the answer was in coming, and Paid what it cost.
	Took, Paid string
}

func (s *Server) talkData(p principal, talk *buildchat.Talk) map[string]any {
	views := make([]turnView, 0, len(talk.Turns))
	var services []Service
	if slices.ContainsFunc(talk.Turns, func(t buildchat.Turn) bool { return len(t.Connect) > 0 }) {
		services = s.servicesOf(p.Name)
	}
	busy := talk.Busy()
	for i, t := range talk.Turns {
		v := turnView{Turn: t, ID: talk.ID, Ask: s.waitOf(p, t)}
		changed := t.After != "" || t.Look != nil || (t.Menus != nil && t.Menus.Done)
		v.Undo = !busy && t.State == buildchat.Done && changed
		v.Redo = !busy && t.State == buildchat.Undone
		v.Yes = !busy && t.State == buildchat.Held
		v.Go = !busy && t.State == buildchat.Planned && i == len(talk.Turns)-1
		if kept, _ := buildchat.Touched(t.Changes); len(kept) > 0 {
			v.Show = kept[0]
		}
		if t.State == buildchat.Done && changed {
			v.Made = "done " + t.After
		} else if t.State == buildchat.Undone {
			v.Made = "undone"
		}
		if t.Menus != nil && t.Menus.Done {
			v.Made += " menus"
		}
		if t.Offer != nil && t.Offer.Taken {
			v.Made += " added"
		}
		if len(t.Connect) > 0 {
			var ready bool
			v.Wanted, ready = s.wantedOf(p, &t, services, time.Now().UTC())
			v.Carry = ready && !busy && !t.Went && i == len(talk.Turns)-1
		}
		if !t.Ended.IsZero() && t.Asks > 0 {
			v.Took = t.Ended.Sub(t.At).Round(time.Second).String()
			if t.Cost > 0 {
				v.Paid = agent.MoneyText(t.Cost, s.agentCurrency())
			}
		}
		views = append(views, v)
	}
	return map[string]any{
		"Nav": "assist", "Title": talk.Title, "Principal": p, "Talk": talk, "Turns": views,
		"Busy": busy, "Version": talkVersion(talk), "MayInstall": s.allows(p, auth.ActInstall, "/"),
		"MayGrant": s.allows(p, auth.ActGrant, "/"), "MayTeach": s.Skills != nil && s.allows(p, auth.ActManageAgents, "/"),
		"MayRule": s.House != nil && s.allows(p, auth.ActManageAgents, "/"),
	}
}

// onTurn changes one turn while nothing else is changing the conversation.
func (s *Server) onTurn(p principal, id string, n int, change func(*buildchat.Turn) error) error {
	if err := s.Assist.begin(p.Name, id, func() {}); err != nil {
		return err
	}
	defer s.Assist.tell(id)
	defer s.Assist.end(p.Name, id)
	talk, err := s.Assist.Talks.Get(p.Name, id)
	if err != nil {
		return err
	}
	at := talk.Turn(n)
	if at == nil || at.State == buildchat.Working {
		return errors.New("there is nothing there to change")
	}
	t := *at
	if err := change(&t); err != nil {
		return err
	}
	_, err = s.Assist.Talks.Update(p.Name, id, func(k *buildchat.Talk) error {
		if at := k.Turn(n); at != nil {
			*at = t
			k.Changed = time.Now().UTC()
		}
		return nil
	})
	return err
}

// canBringDesign says whether a conversation may be shown a design to follow.
func (s *Server) canBringDesign() bool {
	return s.Features != nil && s.Features.Design != nil && s.DesignSet != nil
}

// talkForm reads what a conversation's form sent, with a design beside the
// words or without one, and answers for itself when it cannot.
func talkForm(w http.ResponseWriter, r *http.Request) bool {
	most, parse := int64(256<<10), r.ParseForm
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		most += designer.MaxFile
		parse = func() error { return r.ParseMultipartForm(1 << 20) }
	}
	r.Body = http.MaxBytesReader(w, r.Body, most)
	if err := parse(); err != nil {
		http.Error(w, "bad form, or a design larger than can be read", http.StatusBadRequest)
		return false
	}
	return true
}

// talkAct does what a button in the conversation asks.
func (s *Server) talkAct(w http.ResponseWriter, r *http.Request, p principal, talk *buildchat.Talk) {
	if !talkForm(w, r) {
		return
	}
	// Whoever may use a model and change nothing may still talk: a write is
	// asked about page by page where it is made.
	do, id := r.PostFormValue("do"), talk.ID
	n, _ := strconv.Atoi(r.PostFormValue("n"))
	var err error
	said := ""
	switch do {
	case "say":
		err = s.saySomething(r, p, talk)
	case "go":
		err = s.carryOut(p, talk, n)
	case "stop":
		if !s.Assist.stop(id) {
			said = "It had already finished."
		}
	case "yes":
		err = s.onTurn(p, id, n, func(t *buildchat.Turn) error {
			if t.State != buildchat.Held {
				return errors.New("that change is not waiting for you")
			}
			return s.writeTurn(p, id, t)
		})
	case "no":
		err = s.onTurn(p, id, n, func(t *buildchat.Turn) error {
			if t.State != buildchat.Held && t.State != buildchat.Planned {
				return errors.New("that change is not waiting for you")
			}
			t.State, t.Pages, t.Why = buildchat.Dropped, nil, nil
			return nil
		})
	case "allow", "deny":
		err = s.answerWait(p, talk, n, r.PostFormValue("shows"), do == "allow")
	case "undo":
		err = s.onTurn(p, id, n, func(t *buildchat.Turn) error { return s.undoTurn(p, id, t) })
	case "redo":
		err = s.onTurn(p, id, n, func(t *buildchat.Turn) error { return s.redoTurn(p, id, t) })
	case "menus":
		err = s.onTurn(p, id, n, func(t *buildchat.Turn) error {
			if t.State != buildchat.Done || t.Menus == nil || !t.Menus.Waits {
				return errors.New("no change to the menus is waiting")
			}
			return s.writeMenus(p, id, t)
		})
	case "add":
		err = s.onTurn(p, id, n, func(t *buildchat.Turn) error {
			return s.takeOffer(p, id, t, r.PostFormValue("digest"), r.PostFormValue("let_read") == "1", r.PostFormValue("reader"))
		})
	case "keep":
		err = s.onTurn(p, id, n, func(t *buildchat.Turn) error {
			if t.Keep == nil || t.Keep.Done {
				return errors.New("there is no skill waiting for you")
			}
			if err := s.keepSkill(p, skill.Skill{Name: t.Keep.Name, Description: t.Keep.Description, Body: t.Keep.How}); err != nil {
				return err
			}
			t.Keep.Done = true
			return nil
		})
	case "rule":
		err = s.onTurn(p, id, n, func(t *buildchat.Turn) error {
			if t.Rule == nil || t.Rule.Done {
				return errors.New("there is no rule waiting for you")
			}
			if err := s.keepRule(p, t.Rule.Rule, house.Rule{}); err != nil {
				return err
			}
			t.Rule.Done = true
			return nil
		})
	case "carry":
		err = s.carryOn(p, talk, n)
	case "settings":
		_, err = s.Assist.Talks.Update(p.Name, id, func(k *buildchat.Talk) error {
			k.ShowFirst = r.PostFormValue("show_first") == "1"
			if title := strings.Join(strings.Fields(r.PostFormValue("title")), " "); title != "" {
				k.Title = clipTitle(title)
			}
			return nil
		})
	case "delete":
		s.Assist.stop(id)
		if err = s.Assist.Talks.Delete(p.Name, id); err == nil {
			s.assistRedirect(w, r, "The conversation is deleted. What it changed is still in the draft.", "")
			return
		}
	default:
		http.Error(w, "nothing by that name can be done here", http.StatusBadRequest)
		return
	}

	// The script asks for the turns and nothing else; the page asks to be
	// shown again, where a mistake is said beside what was typed.
	problem := ""
	if err != nil {
		problem = s.fault(err)
	}
	if r.Header.Get("X-Quilzo-Turns") == "1" {
		now, gerr := s.Assist.Talks.Get(p.Name, id)
		if gerr != nil {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			w.Header().Set("X-Quilzo-Refused", "1")
		}
		s.renderTurns(w, r, p, now, problem)
		return
	}
	q := url.Values{}
	if page := r.PostFormValue("page"); page != "" {
		q.Set("page", page)
	}
	if problem != "" {
		q.Set("e", problem)
	} else if said != "" {
		q.Set("m", said)
	}
	to := "/assist/" + id
	if len(q) > 0 {
		to += "?" + q.Encode()
	}
	http.Redirect(w, r, to+"#latest", http.StatusSeeOther)
}

func clipTitle(s string) string {
	if r := []rune(s); len(r) > 80 {
		return strings.TrimSpace(string(r[:80])) + "…"
	}
	return s
}

// saySomething adds a turn for what was typed, and starts answering it.
// Typed while an answer is coming, it is added to what is being answered.
func (s *Server) saySomething(r *http.Request, p principal, talk *buildchat.Talk) error {
	if talk.Busy() && !s.Assist.talking(talk.ID) {
		// Nothing is working on it any more: the program was stopped.
		s.notStarted(p, talk.ID, len(talk.Turns), errRestarted)
	} else if talk.Busy() {
		_, err := s.Assist.Talks.Update(p.Name, talk.ID, func(k *buildchat.Talk) error {
			err := k.Add(r.PostFormValue("asked"))
			if err == nil {
				k.Changed = time.Now().UTC()
			}
			return err
		})
		if !errors.Is(err, buildchat.ErrNotBusy) {
			s.Assist.tell(talk.ID)
			return err
		}
	}
	marks, err := buildchat.ReadMarks(r.PostFormValue("marks"))
	if err != nil {
		return err
	}
	own, err := s.broughtDesign(r)
	if err != nil {
		return err
	}
	return s.newTurn(p, talk.ID, func(k *buildchat.Talk) (*buildchat.Turn, error) {
		t, err := k.Say(buildchat.Mode(r.PostFormValue("mode")), r.PostFormValue("asked"), r.PostFormValue("page"), marks, 0, time.Now().UTC())
		if err == nil {
			t.Anywhere = r.PostFormValue("anywhere") == "1"
			k.Bring(t, own)
		}
		return t, err
	})
}

// carryOut starts on a plan somebody agreed to.
func (s *Server) carryOut(p principal, talk *buildchat.Talk, n int) error {
	return s.newTurn(p, talk.ID, func(k *buildchat.Talk) (*buildchat.Turn, error) {
		plan := k.Turn(n)
		if plan == nil || plan.State != buildchat.Planned {
			return nil, errors.New("that is not a plan waiting for you")
		}
		plan.State = buildchat.Said
		return k.Say(buildchat.Change, "Go ahead with that plan.", plan.Page, nil, n, time.Now().UTC())
	})
}

func (s *Server) newTurn(p principal, id string, add func(*buildchat.Talk) (*buildchat.Turn, error)) error {
	m, err := s.assistModelFor(p)
	if err != nil {
		return err
	}
	if m == nil {
		return errors.New("no model is set up any more, so there is nothing to ask")
	}
	if s.Assist.talking(id) {
		return buildchat.ErrBusy
	}
	n := 0
	talk, err := s.Assist.Talks.Update(p.Name, id, func(k *buildchat.Talk) error {
		t, err := add(k)
		if err == nil {
			n = t.N
		}
		return err
	})
	if err != nil {
		return err
	}
	if err := s.startTurn(p, talk, n, m); err != nil {
		s.notStarted(p, id, n, err)
		return err
	}
	return nil
}

// takeOffer installs what a turn offered, as the Make screen installs a
// package: under the same permission, and waiting for a second person when
// it needs one.
func (s *Server) takeOffer(p principal, id string, t *buildchat.Turn, digest string, ticked bool, reader string) error {
	o := t.Offer
	switch {
	case o == nil || o.Taken || o.Waiting != "" || o.Invalid != "" || s.Features == nil || s.Features.Install == nil:
		return errors.New("there is nothing there to add")
	case !s.allows(p, auth.ActInstall, "/"):
		return errors.New("you may not add building blocks to the site; ask somebody who may install features")
	case digest != o.Digest:
		return errors.New("that is not the one you were shown; read it again")
	}
	pkg, err := feature.Decode(strings.NewReader(o.Body))
	if err != nil {
		return err
	}
	if d, err := pkg.Digest(); err != nil || d != o.Digest {
		return errors.New("it changed after it was checked, so it was not added")
	}
	let, err := s.letRead(p, pkg, ticked, reader)
	if err != nil {
		return err
	}
	s.keepFirst(p)
	waiting, _, err := s.Features.Install([]byte(o.Body), "", false, p.actor())
	if err != nil {
		return err
	}
	next := *o
	next.Taken, next.Waiting, next.Reader = waiting == "", waiting, ""
	if err := let(); err != nil {
		// It is in, and its job cannot read yet: said, and not undone.
		next.Notes = append(slices.Clone(o.Notes), "the job that reads what people send cannot yet: "+err.Error())
	}
	t.Offer = &next
	s.auditPub(p, "assist.add", "/", map[string]string{"conversation": id, "turn": fmt.Sprint(t.N), "package": pkg.Name, "model": t.Model})
	return nil
}

// AssistProvenance is the record a page written by a model carries.
//
// trainedAlgorithmicMedia, which is the IPTC value for something a model
// produced rather than something a person wrote with help. Exported so the
// host can build the same record without this package needing to know where
// provenance is kept.
func AssistProvenance(model, author, contentHash string) provenance.Record {
	return provenance.Record{
		ContentHash: contentHash,
		SourceType:  provenance.TrainedAlgorithmicMedia,
		Model:       model,
		Author:      author,
	}
}

func (s *Server) assistRedirect(w http.ResponseWriter, r *http.Request, msg, errMsg string) {
	u := "/assist"
	switch {
	case errMsg != "":
		u += "?e=" + url.QueryEscape(errMsg)
	case msg != "":
		u += "?m=" + url.QueryEscape(msg)
	}
	http.Redirect(w, r, u, http.StatusSeeOther)
}
