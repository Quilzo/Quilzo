// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/gateway"
	"github.com/quilzo/quilzo/internal/provider"
)

// The model gateway, on a screen: where prompts go, what happens when a
// provider is down, and what each chatbot and agent has spent today.
//
// Administrative, and so behind grant: a route decides who receives what
// visitors typed and what the site holds. Keys are never shown and never
// entered here — a route names the environment variable its key lives in,
// and the screen says whether that variable is set.

// Models is the gateway, supplied by whatever wired this server.
type Models struct {
	// Load returns the declaration, each route's health and today's
	// spending. A nil declaration means no gateway is configured.
	Load func() (*gateway.Config, []gateway.Health, []gateway.Spend, error)
	Save func(cfg *gateway.Config, by, change, name string) error
	// Providers are the providers a route can name (internal/provider),
	// in the order a person reads them; nil offers only an address.
	Providers func() []provider.Provider
	// HasSecret says whether a sealed credential is kept: a cloud's route
	// names the key its provider suggests only when it is, and otherwise
	// signs with the machine's identity.
	HasSecret func(name string) bool
	// Fill completes a cloud's route from what the machine's cloud tools
	// say (an AWS region, a Google Cloud project), saying where each came
	// from; nil fills nothing.
	Fill func(p provider.Provider, values map[string]string, keySecret string) (map[string]string, []string)
	// Services are the providers a key alone connects, and Here the model
	// servers found answering on this computer. Offers is what one of
	// either serves, and Add connects it (modelconnect.go).
	Services func() []provider.Provider
	Here     func(ctx context.Context) []ModelService
	Offers   func(ctx context.Context, service, key string) ([]assist.Served, error)
	Add      func(ctx context.Context, in ModelAdd) (ModelAdded, error)
	// Check tries a route for a person: who it signs in as, and whether
	// its model answers. Nil offers no check.
	Check func(ctx context.Context, route, by string) RouteCheck
}

// RouteCheck is what trying a route found.
type RouteCheck struct {
	Route   string `json:"route"`
	Signs   string `json:"signs_as,omitempty"`
	Key     string `json:"key,omitempty"`
	Asked   bool   `json:"asked"`
	Answer  string `json:"answer,omitempty"`
	Seconds string `json:"seconds,omitempty"`
	Error   string `json:"error,omitempty"`
	Hint    string `json:"hint,omitempty"`
	// Why is the error itself, for saying it in other words.
	Why error `json:"-"`
}

// Summary is the check in a sentence or two.
func (c RouteCheck) Summary() string {
	var parts []string
	switch {
	case c.Signs != "":
		parts = append(parts, "Signs in as "+c.Signs+".")
	case c.Key != "":
		parts = append(parts, "Sends "+c.Key+".")
	}
	switch {
	case c.Error != "":
		parts = append(parts, "Failed: "+c.Error+".")
		if c.Hint != "" {
			parts = append(parts, "What usually fixes it: "+c.Hint+".")
		}
	case !c.Asked:
		parts = append(parts, "Not asked anything: one call to it is charged as a whole picture, recording or video.")
	case c.Answer != "":
		parts = append(parts, "Answered in "+c.Seconds+" s: "+c.Answer)
	default:
		parts = append(parts, "Answered in "+c.Seconds+" s.")
	}
	return strings.Join(parts, " ")
}

// paramField is a field for a parameter some provider takes, and which
// providers take it, for the form.
type paramField struct {
	Name      string
	Label     string
	Providers string
	For       string
	Hint      string
}

// paramFields are the parameters the catalogue's providers take, each
// once, in the order first met.
func (m *Models) paramFields() []paramField {
	if m == nil || m.Providers == nil {
		return nil
	}
	var out []paramField
	at := map[string]int{}
	for _, p := range m.Providers() {
		for _, prm := range p.Params {
			i, ok := at[prm.Name]
			if !ok {
				i = len(out)
				at[prm.Name] = i
				first, size := utf8.DecodeRuneInString(prm.Name)
				out = append(out, paramField{Name: prm.Name, Hint: prm.Hint,
					Label: string(unicode.ToUpper(first)) + prm.Name[size:]})
			}
			f := &out[i]
			f.Providers = strings.TrimSpace(f.Providers + " " + p.ID)
			if f.For != "" {
				f.For += ", "
			}
			f.For += p.Name
		}
	}
	return out
}

// identityWords is how a route to p with these keys signs in, when it
// signs with its cloud's identity; empty when it sends a key.
func identityWords(p provider.Provider, r gateway.Route) string {
	if p.Identity == nil {
		return ""
	}
	if p.Auth == provider.AuthIdentity && r.KeySecret != "" {
		return "a service account key sealed as " + r.KeySecret
	}
	if r.KeySecret != "" || r.KeyEnv != "" {
		return ""
	}
	words := map[string]string{provider.CloudAWS: "this machine's AWS identity",
		provider.CloudGoogle: "this machine's Google Cloud identity", provider.CloudAzure: "this machine's Entra identity"}[p.Identity.Cloud]
	if r.Role != "" {
		words += ", as " + r.Role
	}
	return words
}

// providerChoice is a group of providers, for the form's list.
type providerChoice struct {
	Group     string
	Providers []provider.Provider
}

func (m *Models) choices() []providerChoice {
	if m == nil || m.Providers == nil {
		return nil
	}
	return grouped(m.Providers())
}

// providerOf is a provider by id, from the list the form offered.
func (m *Models) providerOf(id string) (provider.Provider, bool) {
	if m == nil || m.Providers == nil {
		return provider.Provider{}, false
	}
	for _, p := range m.Providers() {
		if p.ID == id {
			return p, true
		}
	}
	return provider.Provider{}, false
}

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActGrant, "/") {
		return
	}
	data := map[string]any{
		"Nav": "models", "Title": "Models", "Principal": p,
		"Message": r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e"),
	}
	if s.Models == nil || s.Models.Load == nil {
		data["Unavailable"] = "This build was started without the model gateway."
		s.render(w, r, "models.html", data)
		return
	}
	cfg, health, spend, err := s.Models.Load()
	if err != nil {
		data["Unavailable"] = "The gateway declaration could not be read: " + err.Error()
		s.render(w, r, "models.html", data)
		return
	}
	data["Cfg"], data["Health"], data["Spend"] = cfg, health, spend
	// Looked for on this computer while there is no model yet, which is
	// when finding one saves somebody the rest of the screen.
	if form := s.modelForm(r, p, len(health) == 0); form != nil {
		data["Connect"] = form
		if id := r.URL.Query().Get("service"); id != "" {
			form.Service, form.KeyKept, form.Offers = id, r.URL.Query().Get("kept") == "1", nil
		}
	}
	data["Choices"] = s.Models.choices()
	// What each route's provider says it does with what it is sent, by id.
	known := map[string]provider.Provider{}
	if s.Models.Providers != nil {
		for _, pv := range s.Models.Providers() {
			known[pv.ID] = pv
		}
	}
	data["Known"] = known
	signs := map[string]string{}
	for _, h := range health {
		if pv, ok := known[h.Route.Provider]; ok {
			if words := identityWords(pv, h.Route); words != "" {
				signs[h.Route.Name] = words
			}
		}
	}
	data["Signs"], data["ParamFields"], data["Checks"] = signs, s.Models.paramFields(), s.Models.Check != nil
	if d := s.ModelDoor; d != nil && d.Enabled != nil {
		data["Door"], data["DoorOn"], data["Origin"] = true, d.Enabled(), s.ownOrigin(r)
		data["Connects"] = d.Connect != nil && !p.Limits.ReadOnly
		data["Kinds"] = agent.Catalogue()
		if s.Agents != nil && s.Agents.Load != nil {
			if set, err := s.Agents.Load(); err == nil {
				names := make([]string, 0, len(set))
				for n := range set {
					names = append(names, n)
				}
				sort.Strings(names)
				data["Declared"] = names
			}
		}
	}
	data["Currency"] = ""
	if cfg != nil {
		data["Currency"] = cfg.Currency
	}
	s.render(w, r, "models.html", data)
}

func (s *Server) handleModelsChange(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "takes a POST", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActGrant, "/") {
		return
	}
	if s.Models == nil || s.Models.Load == nil || s.Models.Save == nil {
		http.Error(w, "this build cannot change the gateway", http.StatusServiceUnavailable)
		return
	}
	cfg, _, _, err := s.Models.Load()
	back := func(key, msg string) {
		http.Redirect(w, r, "/models?"+key+"="+url.QueryEscape(msg), http.StatusSeeOther)
	}
	if err != nil {
		back("e", err.Error())
		return
	}
	// A copy to change: what Load gives is the declaration the running
	// gateway was built from, kept between requests, and changed in place a
	// change this refused below stayed on the screen, and in every save
	// after it, until the server restarted.
	if cfg == nil {
		cfg = gateway.First()
	} else {
		c := *cfg
		cfg = &c
	}
	op := r.FormValue("op")
	name := strings.TrimSpace(r.FormValue("name"))
	// What a change found out that a person should know, said with
	// "Saved.": where a route's region came from, how it signs in.
	var notes []string
	switch op {
	case "route-add", "route-remove", "route-first":
		var kept []gateway.Route
		var found *gateway.Route
		for _, rt := range cfg.Routes {
			if rt.Name == name {
				rt := rt
				found = &rt
				continue
			}
			kept = append(kept, rt)
		}
		switch op {
		case "route-add":
			params := gateway.RouteParams{MaxTokens: strings.TrimSpace(r.FormValue("max_tokens_field")),
				Timeout: strings.TrimSpace(r.FormValue("timeout")), AutoToolChoice: r.FormValue("auto_tool_choice") == "yes",
				Effort: strings.TrimSpace(r.FormValue("effort")), Geo: strings.TrimSpace(r.FormValue("geo")),
				Fallback: r.FormValue("server_fallback") == "yes", AskBase64: r.FormValue("ask_base64") == "yes"}
			for _, f := range []struct {
				field string
				into  **float64
			}{{"temperature", &params.Temperature}, {"top_p", &params.TopP}} {
				if raw := strings.TrimSpace(r.FormValue(f.field)); raw != "" {
					v, err := strconv.ParseFloat(raw, 64)
					if err != nil {
						back("e", f.field+" is a number")
						return
					}
					*f.into = &v
				}
			}
			route := gateway.Route{Name: name,
				URL:          strings.TrimSpace(r.FormValue("url")),
				Model:        strings.TrimSpace(r.FormValue("model")),
				KeyEnv:       strings.TrimSpace(r.FormValue("key_env")),
				KeySecret:    strings.TrimSpace(r.FormValue("key_secret")),
				PriceIn:      strings.TrimSpace(r.FormValue("price_in")),
				PriceOut:     strings.TrimSpace(r.FormValue("price_out")),
				Personal:     r.FormValue("personal") == "yes",
				Accepts:      dataclass.Class(strings.TrimSpace(r.FormValue("accepts"))),
				Params:       params,
				Draws:        r.FormValue("draws") == "yes",
				Embeds:       r.FormValue("embeds") == "yes",
				Transcribes:  r.FormValue("transcribes") == "yes",
				Speaks:       r.FormValue("speaks") == "yes",
				PriceMinute:  strings.TrimSpace(r.FormValue("price_minute")),
				PricePicture: strings.TrimSpace(r.FormValue("price_picture"))}
			// A provider chosen: its address from its profile, its
			// parameter checked before it goes into a host name, and its
			// key's credential named the way it suggests.
			if id := strings.TrimSpace(r.FormValue("provider")); id != "" {
				pv, ok := s.Models.providerOf(id)
				if !ok {
					back("e", id+" is not a provider here")
					return
				}
				route.Role = strings.TrimSpace(r.FormValue("role"))
				if route.Role != "" && (pv.Identity == nil || pv.Identity.Cloud != provider.CloudAWS) {
					back("e", "a role is for a provider that signs with AWS, and "+pv.Name+" does not")
					return
				}
				if route.KeySecret == "" && route.KeyEnv == "" && route.Role == "" && pv.Auth != "none" &&
					(pv.Identity == nil || s.Models.HasSecret != nil && s.Models.HasSecret(pv.Key)) {
					route.KeySecret = pv.Key
				}
				if route.Role != "" && (route.KeySecret != "" || route.KeyEnv != "") {
					back("e", "a role is assumed with this machine's AWS identity, so a route with one names no key")
					return
				}
				values := map[string]string{}
				for _, prm := range pv.Params {
					values[prm.Name] = strings.TrimSpace(r.FormValue("param_" + prm.Name))
				}
				if s.Models.Fill != nil {
					values, notes = s.Models.Fill(pv, values, route.KeySecret)
				}
				base, _, perr := pv.Endpoint(values)
				if perr != nil {
					back("e", perr.Error())
					return
				}
				resolved, _ := pv.Resolve(values)
				route.Provider = pv.ID
				if err := route.CheckWire(pv.Wire, pv.Lacks...); err != nil {
					back("e", err.Error())
					return
				}
				if len(resolved) > 0 {
					route.ProviderParams = resolved
				}
				if route.URL == "" {
					route.URL = base
				}
				if words := identityWords(pv, route); words != "" {
					notes = append(notes, "it signs in as "+words)
				}
			} else if route.URL == "" {
				back("e", "choose a provider, or give the address of one")
				return
			} else if err := route.CheckWire(""); err != nil {
				back("e", err.Error())
				return
			}
			kept = append(kept, route)
		case "route-first":
			if found == nil {
				back("e", "there is no route called "+name)
				return
			}
			kept = append([]gateway.Route{*found}, kept...)
		case "route-remove":
			if found == nil {
				back("e", "there is no route called "+name)
				return
			}
		}
		cfg.Routes = kept
	case "budget", "budget-remove":
		var kept []gateway.Budget
		b := gateway.Budget{Consumer: name}
		for _, old := range cfg.Budgets {
			if old.Consumer == name {
				b = old
				continue
			}
			kept = append(kept, old)
		}
		if op == "budget" {
			// A field left empty keeps the limit the caller has, and 0 is
			// unlimited, as `gateway budget` changes only the limits it is
			// given. The form started at zero and a save replaced the
			// whole budget, so slowing a public chatbot to thirty calls a
			// minute lifted its money and character caps without a word.
			for _, f := range []struct {
				field string
				into  *int
			}{{"per_minute", &b.PerMinute}, {"chars_per_day", &b.CharsPerDay}, {"tokens_per_day", &b.TokensPerDay}} {
				if raw := strings.TrimSpace(r.FormValue(f.field)); raw != "" {
					n, err := strconv.Atoi(raw)
					if err != nil || n < 0 {
						back("e", f.field+" is a whole number, 0 for unlimited")
						return
					}
					*f.into = n
				}
			}
			for _, f := range []struct {
				field string
				into  *string
			}{{"money_per_day", &b.MoneyPerDay}, {"money_per_month", &b.MoneyPerMonth}} {
				if raw := strings.TrimSpace(r.FormValue(f.field)); raw != "" {
					*f.into = raw
					if m, err := gateway.ParseMoney(raw); err == nil && m == 0 {
						*f.into = ""
					}
				}
			}
			kept = append(kept, b)
		}
		cfg.Budgets = kept
	case "currency":
		cfg.Currency = strings.ToUpper(strings.TrimSpace(r.FormValue("currency")))
	default:
		back("e", "that is not a change this screen makes")
		return
	}
	if err := cfg.Validate(); err != nil {
		back("e", err.Error())
		return
	}
	if err := s.Models.Save(cfg, p.Name, op, name); err != nil {
		back("e", err.Error())
		return
	}
	msg := "Saved."
	if len(notes) > 0 {
		msg = "Saved: " + strings.Join(notes, "; ") + "."
		if op == "route-add" && s.Models.Check != nil {
			msg += " Check it to see whether it works."
		}
	}
	back("m", msg)
}

// handleModelsCheck tries one route, and says what it found.
func (s *Server) handleModelsCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "takes a POST", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActGrant, "/") {
		return
	}
	if s.Models == nil || s.Models.Check == nil {
		http.Error(w, "this build cannot check a route", http.StatusServiceUnavailable)
		return
	}
	c := s.Models.Check(r.Context(), strings.TrimSpace(r.FormValue("name")), p.Name)
	key := "m"
	if c.Error != "" {
		key = "e"
	}
	said := c.Route + ": " + c.Summary()
	if s.Desk != nil {
		said = deskChecked(c)
	}
	http.Redirect(w, r, "/models?"+key+"="+url.QueryEscape(said), http.StatusSeeOther)
}
