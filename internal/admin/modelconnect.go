// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/provider"
	"github.com/quilzo/quilzo/internal/site"
)

// Connecting a model, wherever it is first missed: who answers, their key,
// and which of their models. One form, in the assistant's first question
// and on the Models screen.

// ModelService is a model server found answering on this computer.
type ModelService struct {
	ID, Name string
	Models   []assist.Served
}

// ModelAdd is a model to connect: a provider or a server found here, the
// key for it, and the model, or none for the provider's own first.
type ModelAdd struct{ Service, Key, Model, By string }

// ModelAdded is what was connected.
type ModelAdded struct {
	Name, Model, Route string
	Took               time.Duration
	// After is the route tried before this one, when it is not the first.
	After string
	// KeyKept is set with an error when the key was good, and is kept,
	// and the model was the trouble.
	KeyKept bool
}

// Said is that in a sentence.
func (m ModelAdded) Said() string {
	s := m.Name + " is connected and answered with " + m.Model + "."
	if m.After != "" {
		s += " It is used when " + m.After + " cannot answer."
	}
	return s
}

// connectForm is what the form is drawn from.
type connectForm struct {
	Here    []ModelService
	Choices []providerChoice
	// Service is the one chosen, KeyKept that a key for it is kept, and
	// Offers what it serves, once that is known.
	Service string
	KeyKept bool
	Offers  []assist.Served
}

// modelForm is the form for somebody who may connect a model, nil for
// anybody else. look has it look for one on this computer.
func (s *Server) modelForm(r *http.Request, p principal, look bool) *connectForm {
	m := s.Models
	if m == nil || m.Add == nil || m.Services == nil || p.Limits.ReadOnly || !s.allows(p, auth.ActGrant, "/") {
		return nil
	}
	f := &connectForm{Choices: grouped(m.Services())}
	if look && m.Here != nil {
		f.Here = m.Here(r.Context())
	}
	if len(f.Here) > 0 {
		f.Service, f.Offers = f.Here[0].ID, f.Here[0].Models
	}
	return f
}

func grouped(ps []provider.Provider) []providerChoice {
	var out []providerChoice
	for _, p := range ps {
		name := provider.GroupName(p.Group)
		if len(out) == 0 || out[len(out)-1].Group != name {
			out = append(out, providerChoice{Group: name})
		}
		out[len(out)-1].Providers = append(out[len(out)-1].Providers, p)
	}
	return out
}

// again is the form as somebody left it, but for the key, which no page
// holds: when that was good it is kept, and what it may use is listed.
func (f *connectForm) again(s *Server, r *http.Request, added ModelAdded) *connectForm {
	if f == nil {
		return nil
	}
	f.Service, f.Offers, f.KeyKept = r.PostFormValue("service"), nil, added.KeyKept
	for _, h := range f.Here {
		if h.ID == f.Service {
			f.Offers = h.Models
		}
	}
	if f.KeyKept && s.Models.Offers != nil {
		f.Offers, _ = s.Models.Offers(r.Context(), f.Service, "")
	}
	return f
}

// addModelFrom connects the model a form names, for somebody who may.
func (s *Server) addModelFrom(r *http.Request, p principal) (ModelAdded, error) {
	return s.Models.Add(r.Context(), ModelAdd{Service: r.PostFormValue("service"),
		Key: r.PostFormValue("key"), Model: r.PostFormValue("model"), By: p.Name})
}

// mayAddModel lets somebody who may grant past, and nobody whose session
// is for reading: a key is kept.
func (s *Server) mayAddModel(w http.ResponseWriter, r *http.Request) (principal, bool) {
	p, ok := s.postFrom(w, r, auth.ActGrant)
	switch {
	case !ok:
		return p, false
	case p.Limits.ReadOnly:
		http.Error(w, "this session was issued read-only, and connecting a model keeps a key", http.StatusForbidden)
		return p, false
	case s.Models == nil || s.Models.Add == nil || s.Models.Offers == nil:
		http.Error(w, "this server was started without the model gateway", http.StatusServiceUnavailable)
		return p, false
	}
	return p, true
}

func (s *Server) handleModelsAdd(w http.ResponseWriter, r *http.Request) {
	p, ok := s.mayAddModel(w, r)
	if !ok {
		return
	}
	to := "/models?"
	if added, err := s.addModelFrom(r, p); err != nil {
		q := url.Values{"e": {asNotice(err.Error())}, "service": {r.PostFormValue("service")}}
		if added.KeyKept {
			q.Set("kept", "1")
		}
		to += q.Encode()
	} else {
		to += url.Values{"m": {added.Said()}}.Encode()
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// handleModelsOffers says which models a key may use, for the form to list
// as soon as one is pasted.
func (s *Server) handleModelsOffers(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.mayAddModel(w, r); !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	served, err := s.Models.Offers(r.Context(), r.PostFormValue("service"), r.PostFormValue("key"))
	if err != nil {
		writeJSON(w, map[string]any{"problem": asNotice(err.Error())})
		return
	}
	writeJSON(w, map[string]any{"models": served})
}

// nothingMade reports a store nothing has been made in: no draft and
// nothing published.
func (s *Server) nothingMade() bool {
	return s.Store.GetRef(site.RefDraft) == "" && s.Store.GetRef(site.RefLive) == ""
}

// landsOn is where somebody who has just signed in goes: their start, or,
// while nothing has been made here, the question that makes the first
// thing, for whoever may answer it.
func (s *Server) landsOn(r *http.Request, name string) string {
	if s.Assist != nil && s.Policy != nil && s.nothingMade() &&
		s.Policy.Evaluate(name, auth.ActUseModels, "/").Allowed && s.Policy.Evaluate(name, auth.ActEditDraft, "/").Allowed {
		return "/assist"
	}
	return startPath(r)
}

// noModelYet answers for the assistant while there is no model to ask. It
// reports false when the form it is answering connected one, and what was
// asked can go on.
func (s *Server) noModelYet(w http.ResponseWriter, r *http.Request, p principal, data map[string]any) bool {
	data["Unconfigured"] = true
	form := s.modelForm(r, p, true)
	if form != nil {
		data["Connect"] = form
	}
	if r.Method == http.MethodPost && form != nil && strings.TrimSpace(r.PostFormValue("service")) != "" {
		added, err := s.addModelFrom(r, p)
		if err == nil {
			return false
		}
		data["Error"], data["Connect"] = asNotice(err.Error()), form.again(s, r, added)
	} else if r.Method == http.MethodPost {
		data["Error"] = "Choose who answers first."
	}
	data["Asked"], data["ShowFirst"] = r.PostFormValue("asked"), r.PostFormValue("show_first") == "1"
	s.render(w, r, "assist.html", data)
	return true
}
