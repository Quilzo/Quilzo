// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/connect"
	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/mcpclient"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Connecting a service in one press.
//
// Everything this does could be done before, by a person who knew how:
// quilzo connect provider discover, connect start, an integration declared
// in a file, its tools read and pinned, and a manifest that named them. The
// one step that is a decision, the service's own page asking whether this
// may have access, is the only one left to the person. The rest is worked
// out from what the service publishes, and none of what kept it safe is
// left out to make it short: each tool is pinned by its definition, a
// token goes to its own service alone, a call that changes something waits
// for a person until they say it need not, and all of it is in the log.

// discoverAsk makes the first request of MCP, for a server that says who
// signs people in only when asked something (connect.Discover).
var discoverAsk connect.Getter = func(ctx context.Context, u string) (int, http.Header, []byte, error) {
	c := fetch.For("accounts")
	c.Limits = fetch.Limits{MaxBytes: 64 << 10, Timeout: 15 * time.Second, MaxRedirects: -1}
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": mcpclient.Legacy, "capabilities": map[string]any{},
			"clientInfo": map[string]any{"name": "quilzo", "version": "1"}}})
	res, err := c.Do(ctx, http.MethodPost, u, body, map[string]string{"Content-Type": "application/json",
		"Accept": "application/json, text/event-stream"})
	if err != nil {
		return 0, nil, nil, err
	}
	return res.Status, res.Header, res.Body, nil
}

// updateIntegrations changes the declared services under their lock, and
// keeps them only when the whole set is one this install would take.
func updateIntegrations(root string, change func(*agent.Integrations) error) error {
	unlock, err := atomicfile.Lock(integrationsPath(root) + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	set, err := loadIntegrations(root)
	if err != nil {
		return err
	}
	if err := change(set); err != nil {
		return err
	}
	if err := set.Validate(); err != nil {
		return err
	}
	return saveJSON(integrationsPath(root), set)
}

// changeIntegration changes one of them.
func changeIntegration(root, name string, change func(*agent.Integration) error) error {
	return updateIntegrations(root, func(set *agent.Integrations) error {
		for i := range set.Declared {
			if set.Declared[i].Name == name {
				return change(&set.Declared[i])
			}
		}
		return errNotFound{fmt.Errorf("no integration called %q; `quilzo integrations list`", name)}
	})
}

// declareIntegration adds one, whose name nothing has: instead says what to
// do about one that is taken.
func declareIntegration(root string, in agent.Integration, instead string) error {
	return updateIntegrations(root, func(set *agent.Integrations) error {
		for _, d := range set.Declared {
			if d.Name == in.Name {
				return fmt.Errorf("an integration called %s is already declared; %s", in.Name, instead)
			}
		}
		set.Declared = append(set.Declared, in)
		return nil
	})
}

// introduced says how a provider came to know this install, for the log.
type introduced struct{ registered, byDocument bool }

// introduce finds who signs people in at a service, and has this install
// known there: registered, or by its own document. base is the admin's
// address, which the service sends people back to; clientID one the service
// issued by hand, when there is one; scopes what to ask for, or nil for
// what the service says it wants.
func introduce(ctx context.Context, root, base string, svc connect.Service, clientID string, scopes []string, by string) (connect.Provider, introduced, error) {
	var how introduced
	d, err := connect.Discover(ctx, discoverGet, discoverAsk, svc.Address)
	if err != nil {
		return connect.Provider{}, how, err
	}
	if len(scopes) > 0 {
		d.Scopes = scopes
	}
	p, err := connect.FromDiscovered(svc.Name, svc.Title, "pending", d)
	if err != nil {
		return p, how, err
	}
	p.OwnCallback = clientID == ""
	p.IntroducedAt, p.Address = base, svc.Address
	// A server that takes documents and no registrations, as another
	// Quilzo's is, reads this install's own from the admin's address. Only
	// where nothing else would do: one that also takes registrations is
	// registered with, which works for an admin it cannot reach.
	document := func() (string, error) {
		id := connect.Document(base, svc.Name)
		if _, err := connect.ClientDocument(id, connectClientName(root), p.Callback(base)); err != nil {
			return "", fmt.Errorf("%s learns who is asking by reading a page of this admin, and %s is not an address it "+
				"can read one from. Serve the admin at an https address of its own, or give a client id it issued: %w",
				svc.Title, base, err)
		}
		how.byDocument = true
		return id, nil
	}
	switch {
	case clientID != "":
		p.ClientID = clientID
	case d.RegisterURL == "" && d.MetadataDocs:
		if p.ClientID, err = document(); err != nil {
			return p, how, err
		}
	default:
		r, rerr := connect.Register(ctx, discoverPost, d, connectClientName(root), p.Callback(base))
		switch {
		case rerr != nil && d.MetadataDocs:
			// It lists a registration it will not take from this install,
			// and a document as well.
			if p.ClientID, err = document(); err != nil {
				return p, how, rerr
			}
		case rerr != nil:
			return p, how, rerr
		default:
			p.ClientID, how.registered = r.ClientID, true
			if r.Secret != "" {
				p.Secret = "connect-" + svc.Name
				if err := setAgentSecret(root, p.Secret, r.Secret, by, time.Now()); err != nil {
					return p, how, err
				}
			}
		}
	}
	return p, how, p.Check()
}

// saveProvider keeps a provider, in place of one of the same name.
func saveProvider(root string, p connect.Provider) error {
	unlock, err := atomicfile.Lock(connectProvidersPath(root) + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	set, err := loadConnectProviders(root)
	if err != nil {
		return err
	}
	kept := []connect.Provider{p}
	for _, x := range set.Providers {
		if x.Name != p.Name {
			kept = append(kept, x)
		}
	}
	set.Providers = kept
	return saveJSON(connectProvidersPath(root), set)
}

// pressed is one press: what to connect, for whom, and where they were.
type pressed struct {
	// Name is a service with a button or one declared already; Address any
	// other's. Key is what it is reached with, for one that takes a key.
	Name, Address, Key string
	// Base is the admin's address as the person reached it, used when
	// admin.base_url names none.
	Base string
	// Back is the page of the admin to return to.
	Back string
	// Manage says the person may add a service, and not only connect their
	// own account at one that is here.
	Manage bool
	Person string
}

// landed is what a press came to: To is where to send the browser next, or
// empty when there was nothing for the person to allow, and Added what the
// service offers.
type landed struct {
	Service connect.Service
	To      string
	Added   *agreedTo
}

// errNeedsKey is a service that wants a key of its own.
type errNeedsKey struct{ svc connect.Service }

func (e errNeedsKey) Error() string {
	return e.svc.Title + " takes a key rather than a sign-in. Make one in its settings and paste it here"
}

// errKeyRefused is a key the service did not take.
type errKeyRefused struct{ svc connect.Service }

func (e errKeyRefused) Error() string {
	return e.svc.Title + " did not take that key. Check it was copied whole, and that it may use this"
}

// adminBase is the admin's address people are sent back to: admin.base_url,
// or, where nobody set that, the address the person's browser is using.
// Theirs and not any request's: they are signed in there, with a cookie
// only that address is sent.
func adminBase(root, reached string) string {
	if b := strings.TrimRight(mustConfig(root).Raw("admin.base_url"), "/"); b != "" {
		return b
	}
	return strings.TrimRight(reached, "/")
}

// connectService is the press.
func connectService(ctx context.Context, root string, in pressed) (landed, error) {
	svc, declared, err := serviceAsked(root, in)
	if err != nil {
		return landed{}, err
	}
	if declared == nil && !in.Manage {
		return landed{}, fmt.Errorf("%s is not connected to this site yet, and adding a service is an administrator's", svc.Title)
	}
	base := adminBase(root, in.Base)
	set, err := loadConnectProviders(root)
	if err != nil {
		return landed{}, err
	}
	p, known := set.get(svc.Name)
	// Known, and at the address people come back to now. An admin tried on
	// this machine and then moved to a domain of its own was registered
	// with the address it had, and each service would have refused it.
	if !known || p.OwnCallback && p.IntroducedAt != base {
		if known && !in.Manage {
			return landed{}, fmt.Errorf("this site has moved since %s was connected, and an administrator has to connect it again first", svc.Title)
		}
		if strings.TrimSpace(in.Key) != "" {
			added, err := agreeToService(ctx, root, svc, "", in.Key, in.Person)
			return landed{Service: svc, Added: added}, err
		}
		var how introduced
		p, how, err = introduce(ctx, root, base, svc, "", nil, in.Person)
		switch {
		case errors.Is(err, connect.ErrOpen):
			added, err := agreeToService(ctx, root, svc, "", "", in.Person)
			return landed{Service: svc, Added: added}, err
		case errors.Is(err, connect.ErrKey):
			return landed{}, errNeedsKey{svc}
		case err != nil:
			return landed{}, fmt.Errorf("%s could not be connected: %w", svc.Title, err)
		}
		if err := saveProvider(root, p); err != nil {
			return landed{}, err
		}
		recordE(root, audit.Record{Action: "connect.provider.discovered", Resource: "/connections", Outcome: audit.Success,
			Principal: in.Person, Kind: audit.KindHuman, Verified: true, Detail: map[string]string{"provider": svc.Name,
				"resource": p.Resource, "issuer": p.Issuer, "registered": strconv.FormatBool(how.registered),
				"metadata_document": strconv.FormatBool(how.byDocument)}})
	}
	if declared == nil {
		// Allowed already, and the service not added: it did not answer
		// then, or somebody removed it since. Asked again before the person
		// is, who has nothing more to say.
		if _, _, err := readAccount(root, accountKey(p.Name, in.Person)); err == nil {
			if added, err := agreeToService(ctx, root, svc, p.Name, "", in.Person); err == nil {
				return landed{Service: svc, Added: added}, nil
			}
		}
	}
	to, err := beginConnectAt(root, p, p.Callback(base), in.Person, declared == nil, in.Back)
	return landed{Service: svc, To: to}, err
}

// serviceOf is the service a provider signs people in for.
func serviceOf(p connect.Provider) connect.Service {
	if svc, ok := connect.ServiceNamed(p.Name); ok && (p.Address == "" || p.Address == svc.Address) {
		return svc
	}
	address := p.Address
	if address == "" {
		address = p.Resource
	}
	return connect.Service{Name: p.Name, Title: p.Title, Address: address}
}

// serviceAsked is the service a press is for, and its declaration when it
// has one.
func serviceAsked(root string, in pressed) (connect.Service, *agent.Integration, error) {
	set, err := loadIntegrations(root)
	if err != nil {
		return connect.Service{}, nil, err
	}
	declaredAs := func(name string) *agent.Integration {
		for i := range set.Declared {
			if set.Declared[i].Name == name {
				return &set.Declared[i]
			}
		}
		return nil
	}
	providers, err := loadConnectProviders(root)
	if err != nil {
		return connect.Service{}, nil, err
	}
	if in.Address == "" {
		// One declared by hand may call itself something else than the
		// provider people connect at.
		if d := declaredAs(in.Name); d != nil && d.Connection != "" {
			if p, known := providers.get(d.Connection); known {
				return serviceOf(p), d, nil
			}
		}
		if p, known := providers.get(in.Name); known {
			svc := serviceOf(p)
			d := declaredAs(in.Name)
			if d == nil && svc.Address == "" {
				// A provider declared by hand for a service with no address
				// to add here: what is connected is the person's account
				// alone, as it was before.
				d = &agent.Integration{Connection: p.Name}
			}
			return svc, connects(d), nil
		}
		svc, ok := connect.ServiceNamed(in.Name)
		if !ok {
			return svc, nil, errNotFound{fmt.Errorf("%q is not a service this can connect", clip(in.Name, 60))}
		}
		in.Address = svc.Address
	}
	svc, err := connect.ServiceAt(in.Address)
	if err != nil {
		return svc, nil, err
	}
	for i, d := range set.Declared {
		if d.Kind == agent.IntegrationMCP && strings.TrimRight(d.URL(), "/") == strings.TrimRight(svc.Address, "/") &&
			(pressedHere(d) || d.Connection != "") {
			svc.Name = d.Name
			return svc, connects(&set.Declared[i]), nil
		}
	}
	if declaredAs(svc.Name) != nil {
		svc.Name = freeName(set, svc.Name)
	}
	return svc, nil, nil
}

// connects is a declaration that already goes with the account each person
// connects, or nil for one that has to be agreed to again to do so.
func connects(d *agent.Integration) *agent.Integration {
	if d == nil || d.Connection == "" {
		return nil
	}
	return d
}

// pressedHere reports whether a declaration was made by a press, and not
// written by somebody, whose choices are not replaced.
func pressedHere(d agent.Integration) bool { return d.Prefix == d.Name+"_" && d.Asks }

func freeName(set *agent.Integrations, name string) string {
	taken := map[string]bool{}
	for _, d := range set.Declared {
		taken[d.Name] = true
	}
	for i := 2; ; i++ {
		if n := name + "-" + strconv.Itoa(i); !taken[n] {
			return n
		}
	}
}

// agreedTo is what a service was found to offer, and what was agreed to.
type agreedTo struct {
	Name, Title    string
	Reads, Changes int
	// Left are tools not taken: their names are none a call could carry.
	Left int
}

// Said is that in a sentence.
func (a agreedTo) Said() string {
	s := a.Title + " is connected and answered. "
	switch {
	case a.Changes == 0:
		s += fmt.Sprintf("It offers %s, and %s.", things(a.Reads), one(a.Reads, "it only reads", "all of them only read"))
	case a.Reads == 0:
		s += fmt.Sprintf("It offers %s that may change something there, and %s.", things(a.Changes),
			one(a.Changes, "it asks you first", "each asks you first"))
	default:
		s += fmt.Sprintf("It offers %s that only %s, and %d that may change something there: %s first.",
			things(a.Reads), one(a.Reads, "reads", "read"), a.Changes, one(a.Changes, "that asks you", "those ask you"))
	}
	return s
}

func one(n int, single, many string) string {
	if n == 1 {
		return single
	}
	return many
}

func things(n int) string {
	if n == 1 {
		return "one thing"
	}
	return strconv.Itoa(n) + " things"
}

// reRemoteTool is a tool's name a call here can carry, with its prefix.
var reRemoteTool = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// agreeToService asks a service what it offers, as the person who connected
// it, and declares it: every tool it has, each pinned as it is defined now,
// the ones it says only read marked so, and every other one waiting for a
// person before it is called. The asking is also the proof that the
// connection works.
//
// With a key, that is what it is reached with, kept sealed; with neither a
// provider nor a key, it is one that asks nobody who they are.
func agreeToService(ctx context.Context, root string, svc connect.Service, provider, key, person string) (*agreedTo, error) {
	in, err := integrationFor(svc)
	if err != nil {
		return nil, err
	}
	in.Connection = provider
	client := newMCPClientFor(root, person)
	if key = strings.TrimSpace(key); key != "" {
		if len(key) > MaxSecretBytes || strings.ContainsAny(key, " \t\r\n") {
			return nil, errors.New("that is not a key: it is one word, with no spaces in it")
		}
		in.Secret = svc.Name + "-key"
		// Tried before it is kept, so a mistyped one replaces nothing.
		client.Secrets = func(string) (string, error) { return key, nil }
	}
	tools, err := offered(ctx, client, in)
	if err != nil && in.Secret != "" && strings.Contains(err.Error(), "answered 40") {
		return nil, errKeyRefused{svc}
	}
	if err != nil {
		return nil, fmt.Errorf("%s would not say what it offers: %w", svc.Title, err)
	}
	said := &agreedTo{Name: in.Name, Title: svc.Title}
	in.Uses, in.Pins = nil, map[string]string{}
	for _, t := range tools {
		if !reRemoteTool.MatchString(t.Name) || in.Pins[t.Name] != "" {
			said.Left++
			continue
		}
		in.Uses = append(in.Uses, t.Name)
		in.Pins[t.Name] = t.Definition
		if t.Annotations.SaysReadOnly() {
			in.Reads = append(in.Reads, t.Name)
			said.Reads++
		} else {
			in.Writes = true
			said.Changes++
		}
	}
	if len(in.Uses) == 0 {
		return nil, fmt.Errorf("%s answered, and offers nothing an app could use", svc.Title)
	}
	if in.Secret != "" {
		if err := setAgentSecret(root, in.Secret, key, person, time.Now()); err != nil {
			return nil, err
		}
	}
	if err := updateIntegrations(root, func(set *agent.Integrations) error {
		for i, d := range set.Declared {
			if d.Name == in.Name {
				if d.URL() != in.URL() || !pressedHere(d) {
					return fmt.Errorf("something else called %s is declared here already", in.Name)
				}
				in.Let = stillLet(d.Let, d.Pins, in.Pins)
				set.Declared[i] = in
				return nil
			}
		}
		set.Declared = append(set.Declared, in)
		return nil
	}); err != nil {
		return nil, err
	}
	if err := forgetToolChanges(root, in.Name, in.Uses); err != nil {
		return nil, err
	}
	return said, recordE(root, audit.Record{Action: "connect.service.added", Resource: "/integrations/" + in.Name,
		Outcome: audit.Success, Principal: person, Kind: audit.KindHuman, Verified: true,
		Detail: map[string]string{"integration": in.Name, "endpoint": in.Where(), "connection": in.Connection,
			"reads": strconv.Itoa(said.Reads), "changes": strconv.Itoa(said.Changes), "asks": "true"}})
}

// stillLet are the tools somebody let go ahead that are still what they were
// when they did.
func stillLet(let []string, was, now map[string]string) []string {
	var out []string
	for _, t := range let {
		if was[t] != "" && was[t] == now[t] {
			out = append(out, t)
		}
	}
	return out
}

// offered is what a service says it offers.
func offered(ctx context.Context, c *mcpclient.Client, in agent.Integration) ([]mcpclient.Tool, error) {
	// Nothing used and nothing pinned: every tool is listed as it is now,
	// and a tool's own prefix is on its name.
	in.Uses, in.Pins, in.Reads, in.Let = nil, nil, nil, nil
	return c.Tools(ctx, in)
}

// integrationFor is a service's declaration, without its tools.
func integrationFor(svc connect.Service) (agent.Integration, error) {
	u, err := url.Parse(svc.Address)
	if err != nil {
		return agent.Integration{}, err
	}
	in := agent.Integration{Name: svc.Name, Kind: agent.IntegrationMCP, Enabled: true, Asks: true,
		Purpose: plaintext.Clip(strings.TrimSpace(svc.Title+": "+svc.What), 200, ""), Prefix: svc.Name + "_",
		Endpoint: strings.ToLower(u.Hostname()), Path: strings.TrimRight(u.Path, "/")}
	if svc.What == "" {
		in.Purpose = "what " + svc.Title + " offers"
	}
	if port := u.Port(); port != "" {
		if in.Port, err = strconv.Atoi(port); err != nil {
			return in, err
		}
	}
	return in, nil
}

// toolSeen is one tool of a service as it is now, beside what was agreed.
type toolSeen struct {
	Name, What, Definition string
	Reads, Let             bool
	// State is "same", "new", "changed" or "gone".
	State string
}

// lookAgain asks a declared service what it offers now.
func lookAgain(ctx context.Context, root, name, person string) (agent.Integration, []toolSeen, error) {
	in, err := oneIntegration(root, name)
	if err != nil {
		return in, nil, err
	}
	tools, err := offered(ctx, newMCPClientFor(root, person), in)
	if err != nil {
		return in, nil, err
	}
	var out []toolSeen
	there := map[string]bool{}
	for _, t := range tools {
		if !reRemoteTool.MatchString(t.Name) || there[t.Name] {
			continue
		}
		there[t.Name] = true
		s := toolSeen{Name: t.Name, What: plaintext.Clip(plaintext.Clean(t.Description), 600, "…"), Definition: t.Definition,
			Reads: t.Annotations.SaysReadOnly(), Let: slices.Contains(in.Let, t.Name), State: "same"}
		switch was := in.Pins[t.Name]; {
		case !slices.Contains(in.Uses, t.Name):
			s.State = "new"
		case was != t.Definition, in.OnlyReads(t.Name) && !s.Reads:
			s.State = "changed"
		}
		out = append(out, s)
	}
	for _, u := range in.Uses {
		if !there[u] {
			out = append(out, toolSeen{Name: u, State: "gone"})
		}
	}
	return in, out, nil
}

// agreeAgain takes what a service offers now, as the person was shown it,
// seen being the definition on their screen by the service's own name: a
// tool whose definition is not the one on their screen is left as it was,
// and so refused until somebody looks once more.
func agreeAgain(ctx context.Context, root, name, person string, seen map[string]string) (int, error) {
	was, tools, err := lookAgain(ctx, root, name, person)
	if err != nil {
		return 0, err
	}
	n, moved := 0, 0
	var looked []string
	err = updateIntegrations(root, func(set *agent.Integrations) error {
		for i := range set.Declared {
			if set.Declared[i].Name != was.Name {
				continue
			}
			in := &set.Declared[i]
			drop := func(list []string, t string) []string {
				return slices.DeleteFunc(slices.Clone(list), func(x string) bool { return x == t })
			}
			for _, t := range tools {
				if t.State == "same" {
					continue
				}
				if t.State == "gone" {
					in.Uses, in.Reads, in.Let = drop(in.Uses, t.Name), drop(in.Reads, t.Name), drop(in.Let, t.Name)
					delete(in.Pins, t.Name)
					looked = append(looked, t.Name)
					n++
					continue
				}
				if seen[strings.TrimPrefix(t.Name, was.Prefix)] != t.Definition {
					moved++
					continue
				}
				if !slices.Contains(in.Uses, t.Name) {
					in.Uses = append(in.Uses, t.Name)
				}
				if in.Pins == nil {
					in.Pins = map[string]string{}
				}
				in.Pins[t.Name] = t.Definition
				// What somebody let go ahead was the tool as it was.
				in.Let, in.Reads = drop(in.Let, t.Name), drop(in.Reads, t.Name)
				if t.Reads {
					in.Reads = append(in.Reads, t.Name)
				} else {
					in.Writes = true
				}
				looked = append(looked, t.Name)
				n++
			}
			return nil
		}
		return errNotFound{fmt.Errorf("%s is not connected here", name)}
	})
	if err != nil {
		return 0, err
	}
	if err := forgetToolChanges(root, name, looked); err != nil {
		return n, err
	}
	if n > 0 {
		if err := recordE(root, audit.Record{Action: "connect.service.agreed", Resource: "/integrations/" + name,
			Outcome: audit.Success, Principal: person, Kind: audit.KindHuman, Verified: true,
			Detail: map[string]string{"integration": name, "tools": clip(strings.Join(looked, " "), 500)}}); err != nil {
			return n, err
		}
	}
	if moved > 0 {
		return n, errors.New("something it offers changed again while you were reading. Look once more")
	}
	return n, nil
}

// letTool says whether one tool of a service, by the service's own name for
// it, goes ahead without a person.
func letTool(root, name, tool, person string, on bool) error {
	if err := changeIntegration(root, name, func(in *agent.Integration) error {
		if !slices.Contains(in.Uses, in.Prefix+tool) || !in.Changes(in.Prefix+tool) {
			return errNotFound{fmt.Errorf("%s has no %q that asks", name, clip(tool, 60))}
		}
		tool = in.Prefix + tool
		in.Let = slices.DeleteFunc(slices.Clone(in.Let), func(x string) bool { return x == tool })
		if on {
			in.Let = append(in.Let, tool)
		}
		return nil
	}); err != nil {
		return err
	}
	return recordE(root, audit.Record{Action: "connect.service.let", Resource: "/integrations/" + name,
		Outcome: audit.Success, Principal: person, Kind: audit.KindHuman, Verified: true,
		Detail: map[string]string{"integration": name, "tool": tool, "asks": strconv.FormatBool(!on)}})
}
