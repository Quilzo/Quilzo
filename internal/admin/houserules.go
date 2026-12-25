// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/buildchat"
	"github.com/quilzo/quilzo/internal/house"
	"github.com/quilzo/quilzo/internal/seckit"
)

// Rules: what every agent here always or never does (internal/house), on the
// screen of the skills, because the two together are how the agent is told
// to work. Each is shown with what holds it, or as advice.

// houseRules is the rules of the site. Ones that cannot be read are an
// error, and whatever asked does not go ahead.
func (s *Server) houseRules() (house.Rules, error) {
	if s.House == nil {
		return nil, nil
	}
	return s.House.Load()
}

// leftAlone is why no agent changes a page, or "".
func (s *Server) leftAlone(rules house.Rules, page string) string {
	if len(rules) == 0 || s.Languages == nil || s.Languages.Load == nil {
		return rules.LeavesAlone(page, nil)
	}
	langs, err := s.Languages.Load()
	if err != nil {
		return err.Error()
	}
	return rules.LeavesAlone(page, langs)
}

// ruleKind is a kind of work on the form, with what is chosen for it.
type ruleKind struct{ Key, Name, When string }

// ruleForm is a rule as its form shows it.
type ruleForm struct {
	house.Rule
	Kinds []ruleKind
	// Pages and Said are the lists as they are typed.
	Pages, Said string
	// Holding is the limits it has, each kept while it is ticked, and On
	// what a new one can be about.
	Holding []ruleHeld
	On      []ruleOn
	Everies []string
	// About, Times and Per are a new limit as it was typed.
	About, Times, Per string
}

// ruleHeld is a limit a rule has, and whether it is to stay.
type ruleHeld struct {
	Words string
	Stays bool
}

// Limits reports whether there is a limit to look at.
func (f ruleForm) Limits() bool { return len(f.Holding) > 0 || f.About != "" }

type ruleOn struct{ Name, What string }

func (s *Server) ruleForm(p principal, r house.Rule) ruleForm {
	f := ruleForm{Rule: r, Pages: strings.Join(r.Leave, ", "), Said: strings.Join(r.Say, ", "), Everies: house.Everies}
	for _, k := range house.Kinds {
		one := ruleKind{Key: k.Key, Name: k.Name}
		if slices.Contains(r.Never, k.Key) {
			one.When = "never"
		} else if slices.Contains(r.Ask, k.Key) {
			one.When = "ask"
		}
		f.Kinds = append(f.Kinds, one)
	}
	for _, c := range r.Calls {
		f.Holding = append(f.Holding, ruleHeld{house.Limit(c), true})
	}
	if s.Assist != nil && s.Assist.Abilities != nil {
		for _, a := range s.Assist.Abilities(p.actor(), false) {
			f.On = append(f.On, ruleOn{strings.TrimPrefix(a.Do, "tool:"), a.What})
		}
	}
	return f
}

// typedRule is the rule a form was filled in with. A name the form does not
// show, of a single operation or tool, is kept as the rule had it.
func typedRule(r *http.Request, was house.Rule) (house.Rule, error) {
	out := house.Rule{ID: was.ID, Words: r.PostFormValue("words"), Leave: typedList(r.PostFormValue("leave")), Say: typedList(r.PostFormValue("say"))}
	for _, list := range []struct {
		was []string
		to  *[]string
	}{{was.Never, &out.Never}, {was.Ask, &out.Ask}} {
		for _, x := range list.was {
			if _, kind := house.KindOf(x); !kind {
				*list.to = append(*list.to, x)
			}
		}
	}
	for _, k := range house.Kinds {
		switch r.PostFormValue("kind-" + k.Key) {
		case "never":
			out.Never = append(out.Never, k.Key)
		case "ask":
			out.Ask = append(out.Ask, k.Key)
		}
	}
	for _, at := range r.PostForm["hold"] {
		if i, err := strconv.Atoi(at); err == nil && i >= 0 && i < len(was.Calls) {
			out.Calls = append(out.Calls, was.Calls[i])
		}
	}
	if on := r.PostFormValue("on"); on != "" {
		n, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("times")))
		if err != nil {
			return out, errors.New("say how many times at most, as a number")
		}
		c, err := house.Most{On: on, Times: n, Every: r.PostFormValue("every")}.Rule()
		if err != nil {
			return out, err
		}
		out.Calls = append(out.Calls, c)
	}
	return out, out.Check()
}

func typedList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' })
}

// handleHouseRule is the form to write a rule, or to change one.
func (s *Server) handleHouseRule(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok || !s.can(w, r, p, auth.ActManageAgents, "/") {
		return
	}
	data := map[string]any{"Nav": "skills", "Title": "A new rule", "Principal": p}
	if s.House == nil {
		data["Error"] = "This build was started without rules."
		s.render(w, r, "rule.html", data)
		return
	}
	var one house.Rule
	if id := r.URL.Query().Get("id"); id != "" {
		all, err := s.House.Load()
		i := slices.IndexFunc(all, func(x house.Rule) bool { return x.ID == id })
		if err == nil && i < 0 {
			err = house.ErrNone
		}
		if err != nil {
			skillsBack(w, r, "", "", err)
			return
		}
		one, data["Title"] = all[i], "A rule"
	}
	data["Rule"] = s.ruleForm(p, one)
	s.render(w, r, "rule.html", data)
}

func (s *Server) handleHouseRuleChange(w http.ResponseWriter, r *http.Request) {
	p, ok := s.postFrom(w, r, auth.ActManageAgents)
	if !ok {
		return
	}
	if s.House == nil {
		skillsBack(w, r, "", "", errors.New("this build was started without rules"))
		return
	}
	id := r.PostFormValue("id")
	if r.PostFormValue("op") == "remove" {
		gone, err := s.House.Remove(id)
		if err == nil {
			s.auditPub(p, "rule.remove", "/", map[string]string{"rule": id, "digest": seckit.Short(gone.Digest())})
		}
		skillsBack(w, r, "", "That rule is gone, from the next thing an agent does.", err)
		return
	}
	var was house.Rule
	if id != "" {
		all, err := s.House.Load()
		i := slices.IndexFunc(all, func(x house.Rule) bool { return x.ID == id })
		if err == nil && i < 0 {
			err = house.ErrNone
		}
		if err != nil {
			skillsBack(w, r, "", "", err)
			return
		}
		was = all[i]
	}
	rule, err := typedRule(r, was)
	if err == nil {
		err = s.keepRule(p, rule, was)
	}
	if err != nil {
		// What they wrote is given back to them, as they wrote it: the limits
		// it had, ticked as they were, and the new one still being typed.
		rule.Calls = was.Calls
		form := s.ruleForm(p, rule)
		for i := range form.Holding {
			form.Holding[i].Stays = slices.Contains(r.PostForm["hold"], strconv.Itoa(i))
		}
		form.About, form.Times, form.Per = r.PostFormValue("on"), r.PostFormValue("times"), r.PostFormValue("every")
		s.render(w, r, "rule.html", map[string]any{"Nav": "skills", "Title": "A rule", "Principal": p,
			"Error": err.Error(), "Rule": form, "Status": http.StatusUnprocessableEntity})
		return
	}
	skillsBack(w, r, "", "Kept. It holds from the next thing an agent does.", nil)
}

// ruleKnown refuses a rule on an operation or a tool there is not.
func (s *Server) ruleKnown(p principal, r, was house.Rule) error {
	return r.Known(was, func(name string) bool {
		return s.Assist != nil && s.Assist.Abilities != nil && slices.ContainsFunc(s.Assist.Abilities(p.actor(), false),
			func(a buildchat.Ability) bool { return strings.TrimPrefix(a.Do, "tool:") == name })
	})
}

// keepRule makes a rule, or changes the one it was.
func (s *Server) keepRule(p principal, r, was house.Rule) error {
	if !s.allows(p, auth.ActManageAgents, "/") {
		return errors.New("somebody who manages what agents do keeps a rule")
	}
	if s.House == nil {
		return errors.New("this build was started without rules")
	}
	if err := s.ruleKnown(p, r, was); err != nil {
		return err
	}
	kept, err := s.House.Add(r, p.Name, time.Now())
	if err != nil {
		return err
	}
	s.auditPub(p, "rule.keep", "/", map[string]string{"rule": kept.ID, "digest": seckit.Short(kept.Digest())})
	return nil
}
