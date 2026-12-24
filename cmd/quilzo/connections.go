// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/connect"
)

// connectionsCapability is the admin's Connections screen.
func connectionsCapability(root string) *admin.Connections {
	return &admin.Connections{
		Services: func(person string) ([]admin.Service, error) { return servicesFor(root, person) },
		Mine: func(person string) ([]admin.ConnectedAccount, error) {
			mine, err := myConnections(root, person)
			out := make([]admin.ConnectedAccount, 0, len(mine))
			for _, a := range mine {
				out = append(out, accountShown(a))
			}
			return out, err
		},
		Connect: func(ctx context.Context, p admin.ConnectPress) (admin.Connecting, error) {
			got, err := connectService(ctx, root, pressed{Name: p.Name, Address: p.Address, Key: p.Key, Base: p.Origin,
				Back: p.Back, Manage: p.Manage, Person: p.Person})
			var key errNeedsKey
			if errors.As(err, &key) {
				return admin.Connecting{Name: key.svc.Address, Title: key.svc.Title, Key: true}, nil
			}
			var not errKeyRefused
			if errors.As(err, &not) {
				return admin.Connecting{Name: not.svc.Address, Title: not.svc.Title, Key: true, Trouble: not.Error()}, nil
			}
			if err != nil {
				return admin.Connecting{}, err
			}
			out := admin.Connecting{Name: got.Service.Name, Title: got.Service.Title, To: got.To, Back: p.Back}
			if got.Added != nil {
				out.Said = got.Added.Said()
			}
			return out, nil
		},
		Finish: func(ctx context.Context, a admin.ConnectAnswer) (admin.Connecting, error) {
			got, err := finishConnect(ctx, root, answered{State: a.State, Code: a.Code, Callback: a.Service, Issuer: a.Issuer},
				a.Person, a.Manage)
			out := admin.Connecting{Title: got.Title, Back: got.Back}
			if err != nil {
				return out, err
			}
			out.Said = got.Title + " is connected. What acts for you here reaches it as you."
			if got.Added != nil {
				out.Said = got.Added.Said()
			}
			if got.Trouble != nil {
				out.Trouble = fmt.Sprintf("Your %s account is connected, and nothing here can use it yet: %v. "+
					"Press Connect again to try once more.", got.Title, got.Trouble)
			}
			return out, nil
		},
		Revoke: func(ctx context.Context, provider, person string) error {
			// Named as the service is here, which one declared by hand may
			// call something else than its provider.
			if in, err := oneIntegration(root, provider); err == nil && in.Connection != "" {
				provider = in.Connection
			}
			return revokeConnection(ctx, root, provider, person)
		},
		Look: func(ctx context.Context, name, person string) (admin.Service, []admin.Offered, error) {
			all, err := servicesFor(root, person)
			if err != nil {
				return admin.Service{}, nil, err
			}
			i := slices.IndexFunc(all, func(s admin.Service) bool { return s.Here && s.Name == name && len(s.Agreed) > 0 })
			if i < 0 {
				return admin.Service{}, nil, nil
			}
			in, tools, err := lookAgain(ctx, root, name, person)
			var out []admin.Offered
			for _, t := range tools {
				out = append(out, admin.Offered{Name: strings.TrimPrefix(t.Name, in.Prefix), What: t.What, Definition: t.Definition, Reads: t.Reads, Let: t.Let, State: t.State})
			}
			return all[i], out, err
		},
		Agree: func(ctx context.Context, name, person string, seen map[string]string) (int, error) {
			return agreeAgain(ctx, root, name, person, seen)
		},
		Let: func(name, tool, person string, on bool) error { return letTool(root, name, tool, person, on) },
		Remove: func(ctx context.Context, name, person string) error {
			return removeService(ctx, root, name, person)
		},
		Document: func(name string) ([]byte, error) { return connectClientDocument(root, name) },
	}
}

func accountShown(a account) admin.ConnectedAccount {
	return admin.ConnectedAccount{Provider: a.Provider, Scope: a.Scope, Connected: a.Connected, Expires: a.Ends, Trouble: a.Trouble}
}

// servicesFor is what the screen lists for one person: the services on this
// site, then the ones with a button.
func servicesFor(root, person string) ([]admin.Service, error) {
	set, err := loadIntegrations(root)
	if err != nil {
		return nil, err
	}
	providers, err := loadConnectProviders(root)
	if err != nil {
		return nil, err
	}
	accounts, err := loadAccounts(root)
	if err != nil {
		return nil, err
	}
	people := map[string]int{}
	for _, a := range accounts.Accounts {
		people[a.Provider]++
	}
	mine, err := myConnections(root, person)
	if err != nil {
		return nil, err
	}
	account := map[string]*admin.ConnectedAccount{}
	for _, a := range mine {
		shown := accountShown(a)
		account[a.Provider] = &shown
	}
	changes := loadToolChanges(root)
	var out []admin.Service
	here := map[string]bool{}
	for _, in := range set.Declared {
		// Only the ones people connect here. One written by hand with a
		// sealed credential is on the Integrations screen, with what else
		// this install reaches.
		if !in.Enabled || in.Kind != agent.IntegrationMCP || in.Connection == "" && !pressedHere(in) {
			continue
		}
		s := admin.Service{Name: in.Name, Title: in.Name, Address: in.URL(), Here: true, Own: in.Connection != "",
			Mine: account[in.Connection], People: people[in.Connection], Hosts: []string{in.Endpoint}}
		if svc, err := connect.ServiceAt(in.URL()); err == nil {
			s.Title, s.What = svc.Title, svc.What
		}
		if p, ok := providers.get(in.Connection); ok {
			s.Title, s.Scopes, s.Hosts = p.Title, p.Scopes, p.Hosts
		}
		for _, t := range in.Uses {
			s.Agreed = append(s.Agreed, admin.Offered{Name: strings.TrimPrefix(t, in.Prefix), Reads: in.OnlyReads(t),
				Let: slices.Contains(in.Let, t), State: "same"})
			if c, ok := changes[in.Name+"/"+t]; ok && c.Pinned == in.Pins[t] {
				s.Changed = append(s.Changed, t)
			}
		}
		here[in.Connection], here[s.Name], here[strings.TrimRight(s.Address, "/")] = true, true, true
		out = append(out, s)
	}
	for _, p := range providers.Providers {
		if here[p.Name] {
			continue
		}
		svc := serviceOf(p)
		here[p.Name] = true
		if svc.Address != "" {
			here[strings.TrimRight(svc.Address, "/")] = true
		}
		out = append(out, admin.Service{Name: p.Name, Title: p.Title, What: svc.What, Address: svc.Address, Here: true, Own: true,
			Mine: account[p.Name], People: people[p.Name], Scopes: p.Scopes, Hosts: p.Hosts})
	}
	for _, svc := range connect.Services() {
		if !here[strings.TrimRight(svc.Address, "/")] {
			out = append(out, admin.Service{Name: svc.Name, Title: svc.Title, What: svc.What, Group: svc.Group, Address: svc.Address})
		}
	}
	return out, nil
}

// removeService takes a service off the site: nothing reaches it from here
// on, every account connected to it is disconnected there where it offers
// that, and what it was reached with is removed.
func removeService(ctx context.Context, root, name, person string) error {
	in, err := oneIntegration(root, name)
	if err != nil {
		return err
	}
	if in.Connection == "" && !pressedHere(in) {
		return fmt.Errorf("%s was declared by hand, in %s, and is taken out there", name, integrationsPath(root))
	}
	// First what lets anything here reach it, so a disconnection that waits
	// for the service keeps nothing open.
	if err := updateIntegrations(root, func(set *agent.Integrations) error {
		set.Declared = slices.DeleteFunc(set.Declared, func(d agent.Integration) bool { return d.Name == name })
		return nil
	}); err != nil {
		return err
	}
	var left []string
	if in.Connection != "" {
		f, err := loadAccounts(root)
		if err != nil {
			return err
		}
		for key, a := range f.Accounts {
			if a.Provider != in.Connection {
				continue
			}
			if err := revokeAccount(ctx, root, in.Connection, key); err != nil && !errors.Is(err, errNotConnected) {
				left = append(left, err.Error())
			}
		}
		if err := removeProvider(root, in.Connection); err != nil {
			return err
		}
	}
	if in.Secret != "" && in.Secret == in.Name+"-key" {
		if err := removeAgentSecret(root, in.Secret); err != nil {
			left = append(left, err.Error())
		}
	}
	if err := forgetToolChanges(root, in.Name, in.Uses); err != nil {
		return err
	}
	if err := recordE(root, audit.Record{Action: "connect.service.removed", Resource: "/integrations/" + name,
		Outcome: audit.Success, Principal: person, Kind: audit.KindHuman, Verified: true,
		Detail: map[string]string{"integration": name, "endpoint": in.Where()}}); err != nil {
		return err
	}
	if len(left) > 0 {
		return fmt.Errorf("it is off this site, and not everything was cleared: %s", clip(strings.Join(left, "; "), 300))
	}
	return nil
}

// removeProvider forgets a provider, and the secret it was registered with.
func removeProvider(root, name string) error {
	unlock, err := atomicfile.Lock(connectProvidersPath(root) + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	set, err := loadConnectProviders(root)
	if err != nil {
		return err
	}
	p, ok := set.get(name)
	if !ok {
		return nil
	}
	set.Providers = slices.DeleteFunc(set.Providers, func(x connect.Provider) bool { return x.Name == name })
	if err := saveJSON(connectProvidersPath(root), set); err != nil {
		return err
	}
	if p.OwnCallback && p.Secret == "connect-"+p.Name {
		return removeAgentSecret(root, p.Secret)
	}
	return nil
}

// connectClientDocument is a Client ID Metadata Document this install is
// known by at a service: the one it introduced itself to that service with,
// or, for no name, the one of an install whose providers share a return
// address, as those introduced before each had its own do.
func connectClientDocument(root, name string) ([]byte, error) {
	set, err := loadConnectProviders(root)
	if err != nil {
		return nil, err
	}
	if name == "" {
		base, err := connectBase(root)
		if err != nil {
			return nil, err
		}
		id := base + admin.ConnectionsDocumentPath
		if !slices.ContainsFunc(set.Providers, func(p connect.Provider) bool { return p.ClientID == id }) {
			return nil, errNotFound{errors.New("nothing here is known by it")}
		}
		return connect.ClientDocument(id, connectClientName(root), connect.Provider{}.Callback(base))
	}
	p, ok := set.get(name)
	if !ok || !p.OwnCallback || p.ClientID != connect.Document(p.IntroducedAt, name) {
		return nil, errNotFound{errors.New("nothing here is known by it")}
	}
	return connect.ClientDocument(p.ClientID, connectClientName(root), p.Callback(p.IntroducedAt))
}

// connectClientName is what a service's own page calls this installation.
func connectClientName(root string) string {
	if n := strings.TrimSpace(siteName(root)); n != "" {
		return "Quilzo at " + n
	}
	return "Quilzo"
}
