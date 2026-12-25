// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/connect"
	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/gateway"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/skill"
)

// What a drafted job may name of the site it is for (internal/feature,
// jobs.go), and the one thing it may need that a package cannot carry: a
// model that may be sent what people write about themselves.

// jobsAround is the site as a draft's jobs see it.
func jobsAround(root string) feature.Around {
	var a feature.Around
	if forms, err := loadForms(root); err == nil && forms != nil {
		for _, f := range forms.Forms {
			a.Forms = append(a.Forms, f.Name)
		}
	}
	if types, err := schema.Load(root); err == nil && types != nil {
		for c := range types.Collections {
			a.Collections = append(a.Collections, c)
		}
		sort.Strings(a.Collections)
	}
	if set, err := memberdata.Load(root); err == nil {
		a.AppData = set.Collections
	}
	if cfg, err := loadConfig(root); err == nil {
		a.Zone = cfg.Raw("site.timezone")
	}
	a.Skill = func(name string) bool {
		_, err := skillStore(root).Open(name)
		return err == nil && skill.ValidName(name)
	}
	set, err := loadIntegrations(root)
	if err != nil {
		return a
	}
	a.Tool = func(name string) (agent.Tool, bool, bool) {
		in, err := set.Resolve(name)
		if err != nil || !usableByJob(in, name) {
			return agent.Tool{}, false, false
		}
		purpose := "to work with " + in.Name
		if svc, err := connect.ServiceAt(in.URL()); err == nil && svc.Title != "" {
			purpose = "to work with " + svc.Title
		}
		return agent.Tool{Name: name, Host: in.Endpoint, Purpose: purpose, Writes: in.Changes(name)},
			slices.Contains(in.Let, name), true
	}
	return a
}

// usableByJob says whether a tool is one somebody agreed to and a model may
// choose: pinned, of a service reached over the network.
func usableByJob(in agent.Integration, tool string) bool {
	if in.Kind != agent.IntegrationMCP && in.Kind != agent.IntegrationHTTP {
		return false
	}
	return in.Pins[tool] != ""
}

// connectedForChat is what a model in the conversation is told of the
// services this site is connected to: their names, their tools' names and
// whether each changes something. Not what a service says of its own tools:
// that is a stranger's text, and it would be read as if it were ours.
func connectedForChat(root string) (connected, services []string) {
	set, err := loadIntegrations(root)
	if err != nil {
		return nil, nil
	}
	here := map[string]bool{}
	for _, in := range set.Enabled() {
		here[strings.TrimRight(in.URL(), "/")] = true
		title := in.Name
		if svc, err := connect.ServiceAt(in.URL()); err == nil && svc.Title != "" {
			title = svc.Title
		}
		var reads, changes []string
		for _, t := range in.Uses {
			switch {
			case !usableByJob(in, t):
			case in.Changes(t):
				changes = append(changes, t)
			default:
				reads = append(reads, t)
			}
		}
		if len(reads) > 0 {
			connected = append(connected, fmt.Sprintf("%s, tools that only look: %s", title, strings.Join(reads, " ")))
		}
		if len(changes) > 0 {
			connected = append(connected, fmt.Sprintf("%s, tools that change something: %s", title, strings.Join(changes, " ")))
		}
	}
	for _, svc := range connect.Services() {
		if !here[strings.TrimRight(svc.Address, "/")] {
			services = append(services, svc.Name+": "+svc.Title+", "+svc.What)
		}
	}
	return connected, services
}

// jobsForChat are the jobs the site has, by name and what each does.
func jobsForChat(root string) []string {
	set, err := loadAgents(root)
	if err != nil {
		return nil
	}
	var out []string
	for name, m := range set.Agents {
		out = append(out, name+": "+m.Purpose)
	}
	sort.Strings(out)
	return out
}

// readerOfPeople is the model an administrator would have to let read what
// people send before a job could, and "" when one already may, or when
// there is none to let. whole says it would be sent it as it was written:
// its route in the gateway may receive personal data, so nothing is taken
// out on the way.
//
// With the gateway it is the route a job's calls go to first; without, the
// one configured model.
func readerOfPeople(root string) (name string, whole bool) {
	if dataclass.Accepts(runAccepts(root), dataclass.Restricted) {
		return "", false
	}
	gw, cfg, err := modelGateway(root)
	if err != nil {
		return "", false
	}
	if gw != nil && cfg != nil {
		if i := textRoute(cfg); i >= 0 {
			return cfg.Routes[i].Model + " at " + modelHost(cfg.Routes[i].URL), cfg.Routes[i].Personal
		}
		return "", false
	}
	m, err := assist.NewHTTPModel()
	if err != nil {
		return "", false
	}
	return m.Name() + " at " + modelHost(m.BaseURL), false
}

func modelHost(address string) string {
	if u, err := url.Parse(address); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return "an address that cannot be read"
}

// textRoute is the first route that answers in words, or -1.
func textRoute(cfg *gateway.Config) int {
	return slices.IndexFunc(cfg.Routes, func(r gateway.Route) bool {
		return !r.Draws && !r.Embeds && !r.Transcribes && !r.Speaks && !r.Films
	})
}

// letReadPeople is an administrator letting that model be sent what people
// write about themselves. shown is who they were shown it would be: were it
// somebody else by now, their yes was to something else.
//
// It says what the model may be sent and nothing about masking, which stays
// as it is: email addresses, telephone numbers and account numbers are still
// taken out before a prompt leaves, and put back in the answer, unless the
// route says it may receive them.
func letReadPeople(root, shown string, by *Caller) error {
	if err := authorise(root, by, auth.ActGrant, "/"); err != nil {
		return err
	}
	now, _ := readerOfPeople(root)
	switch {
	case now == "":
		return nil
	case now != shown:
		return fmt.Errorf("the model that would read it is %s now, not the one you were shown; look again", now)
	}
	gw, cfg, err := modelGateway(root)
	if err != nil {
		return err
	}
	detail := map[string]string{"model": now, "accepts": string(dataclass.Restricted)}
	if gw != nil && cfg != nil {
		next := *cfg
		next.Routes = slices.Clone(cfg.Routes)
		i := textRoute(&next)
		next.Routes[i].Accepts = dataclass.Restricted
		if err := gateway.Save(gatewayPath(root), &next); err != nil {
			return err
		}
		return recordE(root, by.auditRecord("gateway.accepts", "/gateway/"+next.Routes[i].Name, audit.Success, detail))
	}
	m, err := assist.NewHTTPModel()
	if err != nil {
		return err
	}
	set, err := loadConfig(root)
	if err != nil {
		return err
	}
	if err := set.Set("model.reads_people", strings.ToLower(modelHost(m.BaseURL)), "a job reads what people send", by.Name); err != nil {
		return err
	}
	if err := saveConfig(root, set); err != nil {
		return err
	}
	return recordE(root, by.auditRecord("model.reads_people", "/", audit.Success, detail))
}
