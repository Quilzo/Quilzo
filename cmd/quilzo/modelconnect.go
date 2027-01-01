// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/gateway"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/provider"
	"github.com/quilzo/quilzo/internal/shield"
)

// A model connected from the admin in one go: who answers, and their key.
//
// It took a command on the server to seal the key, a form with thirty
// fields to name it from, and the model's exact name out of somebody's
// documentation. The provider's own list has the names, a call says
// whether the key and the model work, and everything else about a route
// has a default; so the form asks for a provider and a key, and a model
// already running on this computer is found and asked for neither.
//
// The key goes to that provider's own address and to the store's sealed
// credentials, and nowhere else. It is kept once the provider has taken it.

// hereWait is how long a model server on this computer has to answer. One
// that is not there refuses at once.
const hereWait = 900 * time.Millisecond

// hostNames are how a container names the computer it runs on, tried
// beside itself when this is one: a model there is still on this computer,
// and "localhost" inside a container is the container.
var hostNames = []string{"host.docker.internal", "host.containers.internal"}

func inContainer() bool {
	for _, f := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(f); err == nil {
			return true
		}
	}
	return os.Getenv("KUBERNETES_SERVICE_HOST") != ""
}

// keyIsEnough reports whether a key is all it takes to reach a provider:
// no resource or region to name, no cloud to sign in to.
func keyIsEnough(p provider.Provider) bool {
	return !p.Local && len(p.Params) == 0 && p.Identity == nil && p.Key != "" && p.Auth != provider.AuthIdentity &&
		(p.Wire == provider.WireOpenAI || p.Wire == provider.WireAnthropic)
}

// chosen is the provider a form names and the route a connection to it is.
// id is a provider's, or for one running on the computer this container is
// on, its own at one of hostNames.
func chosen(root, id string) (provider.Provider, gateway.Route, error) {
	var none gateway.Route
	cat, err := loadProviders(root)
	if err != nil {
		return provider.Provider{}, none, err
	}
	name, host, away := strings.Cut(id, "@")
	p, ok := cat.Get(name)
	if !ok || !p.Local && (away || !keyIsEnough(p)) {
		return p, none, errors.New("choose who answers from the list")
	}
	base, at, err := p.Endpoint(nil)
	if err != nil {
		return p, none, err
	}
	r := gateway.Route{Name: p.ID, URL: base, Provider: p.ID}
	if !away {
		return p, r, nil
	}
	for _, h := range hostNames {
		if h != host {
			continue
		}
		_, port, _ := net.SplitHostPort(at)
		u, err := url.Parse(base)
		if err != nil || port == "" {
			break
		}
		u.Host = net.JoinHostPort(h, port)
		// A provider's route reaches its provider's address and no other,
		// and this one is this computer's by another name.
		r.URL, r.Provider = u.String(), ""
		return p, r, nil
	}
	return p, none, errors.New("choose who answers from the list")
}

// tryRoute is the model a connection being tried reaches. A test's answers
// for a hosted provider on this machine, where none is ever reached.
var tryRoute = func(root string, r gateway.Route, key string) (*assist.HTTPModel, error) {
	m, _, err := routeModelKeyed(root, r, key)
	return m, err
}

// modelsAt lists what a route's endpoint serves, with a key.
func modelsAt(ctx context.Context, root string, p provider.Provider, r gateway.Route, key string) ([]assist.Served, error) {
	// Any name a route may have, since none is asked for.
	r.Model = "any"
	m, err := tryRoute(root, r, key)
	if err != nil {
		return nil, err
	}
	served, err := m.Serves(ctx)
	if err != nil || !p.Local {
		return served, err
	}
	// A server here may pass some of its models on to its maker's cloud,
	// which is not a model on this computer. Those come last.
	var here, away []assist.Served
	for _, s := range served {
		if strings.HasSuffix(strings.ToLower(s.ID), "cloud") {
			away = append(away, s)
		} else {
			here = append(here, s)
		}
	}
	return append(here, away...), nil
}

// lookHere looks for a model on this computer, and is nil on Cloudflare,
// where there is no computer of somebody's to look on.
func lookHere(root, own string) func(context.Context) []admin.ModelService {
	if runtime.GOOS == "js" {
		return nil
	}
	return func(ctx context.Context) []admin.ModelService { return modelsHere(ctx, root, own) }
}

// modelsHere finds the model servers answering on this computer. own is
// the address this admin listens on, whose port is one of theirs.
func modelsHere(ctx context.Context, root, own string) []admin.ModelService {
	cat, err := loadProviders(root)
	if err != nil {
		return nil
	}
	_, mine, _ := net.SplitHostPort(own)
	ctx, stop := context.WithTimeout(ctx, hereWait)
	defer stop()
	hosts := []string{""}
	if inContainer() {
		for _, h := range hostNames {
			if _, err := net.DefaultResolver.LookupHost(ctx, h); err == nil {
				hosts = append(hosts, h)
				break
			}
		}
	}
	type asked struct {
		id, name string
		p        provider.Provider
		r        gateway.Route
	}
	var all []asked
	at := map[string]bool{}
	for _, p := range cat.All() {
		if !p.Local {
			continue
		}
		for _, h := range hosts {
			id := p.ID
			if h != "" {
				id += "@" + h
			}
			_, r, err := chosen(root, id)
			u, uerr := url.Parse(r.URL)
			// Two kinds of server share a port, and whichever is there
			// answers for both.
			if err != nil || uerr != nil || at[u.Host] || h == "" && u.Port() == mine {
				continue
			}
			at[u.Host] = true
			all = append(all, asked{id, p.Name, p, r})
		}
	}
	found := make([]admin.ModelService, len(all))
	var wg sync.WaitGroup
	for i, a := range all {
		wg.Go(func() {
			if served, err := modelsAt(ctx, root, a.p, a.r, ""); err == nil && len(served) > 0 {
				found[i] = admin.ModelService{ID: a.id, Name: a.name, Models: served}
			}
		})
	}
	wg.Wait()
	var out []admin.ModelService
	for _, f := range found {
		if f.ID != "" {
			out = append(out, f)
		}
	}
	return out
}

// keyFor is the key a connection uses: the one pasted, or the one kept
// already when none was. pasted says which.
func keyFor(root string, p provider.Provider, given string) (key string, pasted bool, err error) {
	if p.Local {
		return "", false, nil
	}
	if given = strings.TrimSpace(given); given == "" {
		if kept, err := readSecret(root, p.Key); err == nil {
			return strings.TrimSpace(kept), false, nil
		}
		return "", false, fmt.Errorf("paste a key from your account at %s", p.Name)
	}
	if strings.ContainsFunc(given, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return "", false, errors.New("that is more than a key: paste the key alone")
	}
	key, err = checkSecretValue(given)
	return key, true, err
}

// modelOffers is what a key may use at a provider, for the form to choose
// from. Nothing is kept.
func modelOffers(ctx context.Context, root, id, given string) ([]assist.Served, error) {
	p, r, err := chosen(root, id)
	if err != nil {
		return nil, err
	}
	key, _, err := keyFor(root, p, given)
	if err != nil {
		return nil, err
	}
	ctx, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	served, err := modelsAt(ctx, root, p, r, key)
	if err != nil {
		return nil, saysNo(p, "", key, err)
	}
	if len(served) == 0 {
		return nil, fmt.Errorf("%s answered, and lists no model that can write", p.Name)
	}
	return served, nil
}

// keyTaken reports whether a refusal came after the key was accepted: the
// provider went on to the request, the account or its limits.
func keyTaken(err error) bool {
	var se *assist.StatusError
	return errors.As(err, &se) && (se.Code == http.StatusBadRequest || se.Code == http.StatusPaymentRequired ||
		se.Code == http.StatusNotFound || se.Code == http.StatusUnprocessableEntity || se.Code == http.StatusTooManyRequests)
}

// saysNo is a provider's refusal in a person's words, and in its own where
// those say more. The key is in neither.
func saysNo(p provider.Provider, model, key string, err error) error {
	if errors.Is(err, assist.ErrNoList) {
		return fmt.Errorf("%s does not say which models it serves. Add it by hand under Models, where you can type the model's name", p.Name)
	}
	var se *assist.StatusError
	if !errors.As(err, &se) {
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "dial" {
			if p.Local {
				return fmt.Errorf("%s does not answer. Look whether it is open on this computer, and try again", p.Name)
			}
			return fmt.Errorf("%s does not answer. Look whether this computer is on the internet, and try again", p.Name)
		}
		return fmt.Errorf("%s could not be reached: %s", p.Name, onOneLine(withoutKey(err.Error(), key)))
	}
	its := itsWords(withoutKey(se.Body, key))
	switch {
	case se.Code == http.StatusUnauthorized || se.Code == http.StatusForbidden:
		return fmt.Errorf("%s did not accept that key", p.Name)
	case se.Code == http.StatusPaymentRequired:
		return fmt.Errorf("%s accepts the key, and the account has nothing to pay a call with%s", p.Name, its)
	case se.Code == http.StatusTooManyRequests:
		return fmt.Errorf("%s accepts the key, and is busy or the account is over its limit%s", p.Name, its)
	case se.Code >= 500:
		return fmt.Errorf("%s is having trouble (%d). Try again in a minute", p.Name, se.Code)
	case model != "":
		return fmt.Errorf("%s would not answer with %s%s. Choose another model", p.Name, model, its)
	}
	return fmt.Errorf("%s refused (%d)%s", p.Name, se.Code, its)
}

func withoutKey(s, key string) string {
	if key == "" {
		return s
	}
	return strings.ReplaceAll(s, key, "…")
}

// itsWords is the sentence inside a refusal, after a colon, or nothing.
func itsWords(body string) string {
	var said struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	if json.Unmarshal([]byte(body), &said) != nil {
		return ""
	}
	msg := said.Message
	var in struct {
		Message string `json:"message"`
	}
	var plain string
	switch {
	case json.Unmarshal(said.Error, &in) == nil && in.Message != "":
		msg = in.Message
	case json.Unmarshal(said.Error, &plain) == nil && plain != "":
		msg = plain
	}
	if msg = strings.TrimRight(plaintext.Clip(onOneLine(msg), 160, "…"), "."); msg == "" {
		return ""
	}
	return ": " + msg
}

// addModel connects a model: the key and the model tried with one short
// question, and then the key sealed and the route written. What does not
// answer is not kept, but for a key its provider took.
func addModel(ctx context.Context, root string, in admin.ModelAdd) (admin.ModelAdded, error) {
	var out admin.ModelAdded
	p, r, err := chosen(root, in.Service)
	if err != nil {
		return out, err
	}
	key, pasted, err := keyFor(root, p, in.Key)
	if err != nil {
		return out, err
	}
	if !p.Local {
		r.KeySecret = p.Key
	}
	// The model named, or the first few of the provider's own when none
	// was: its newest may be one this key may not use, or one made for
	// something its list does not say.
	try := []string{strings.TrimSpace(in.Model)}
	if try[0] == "" {
		served, err := modelOffers(ctx, root, in.Service, key)
		if err != nil {
			return out, err
		}
		try = nil
		for _, s := range served[:min(len(served), 3)] {
			try = append(try, s.ID)
		}
	}
	for _, name := range try {
		r.Model = name
		if err := (gateway.Config{Routes: []gateway.Route{r}}).Validate(); err != nil {
			return out, err
		}
	}
	seal := func() error {
		if !pasted {
			return nil
		}
		if err := setAgentSecret(root, p.Key, key, in.By, time.Now()); err != nil {
			return err
		}
		record(root, audit.Record{Action: "secret.set", Resource: "/", Outcome: audit.Success,
			Principal: in.By, Kind: audit.KindHuman, Verified: true, Detail: map[string]string{"name": p.Key}})
		return nil
	}
	var start time.Time
	for _, name := range try {
		r.Model = name
		var m *assist.HTTPModel
		if m, err = tryRoute(root, r, key); err != nil {
			return out, err
		}
		start = time.Now()
		var se *assist.StatusError
		if _, err = askReady(ctx, root, r, m); !errors.As(err, &se) || se.Code != http.StatusBadRequest && se.Code != http.StatusNotFound {
			break
		}
	}
	if err != nil {
		if keyTaken(err) {
			if serr := seal(); serr != nil {
				return out, serr
			}
			out.KeyKept = pasted
		}
		return out, saysNo(p, r.Model, key, err)
	}
	if err := seal(); err != nil {
		return out, err
	}
	out.Name, out.Model, out.Route, out.Took = p.Name, r.Model, r.Name, time.Since(start)
	// Saving refuses a declaration somebody else changed meanwhile, and
	// this change is made again on what is there now.
	for range 10 {
		if out.After, err = placeRoute(root, r); !errors.Is(err, gateway.ErrChanged) {
			break
		}
	}
	if err != nil {
		return out, err
	}
	record(root, audit.Record{Action: "gateway.route-add", Resource: "/gateway/" + r.Name, Outcome: audit.Success,
		Principal: in.By, Kind: audit.KindHuman, Verified: true, Detail: map[string]string{"name": r.Name}})
	askedAgain(root, r.Name, in.By)
	return out, nil
}

// askedAgain ends what the shield put on a route by itself, when somebody has
// seen to it: connected it again, or tried it and had an answer. It was held
// back for hours after that, and the studio for one person has no screen to
// end it on. What a person put on it themselves stays.
func askedAgain(root, route, by string) {
	now := time.Now()
	p, on := shield.Find(root, shield.Route, route, now)
	if !on || !p.Auto {
		return
	}
	if _, err := shield.Lift(root, p.ID, by, now); err != nil {
		fmt.Fprintf(os.Stderr, "  %s is still held back: %v\n", route, err)
		return
	}
	record(root, audit.Record{Action: "shield.lifted", Resource: "/security/shield", Outcome: audit.Success,
		Principal: by, Kind: audit.KindHuman, Verified: true, Detail: map[string]string{"id": p.ID, "what": shield.Describe(p), "why": "connected or tried again"}})
}

// placeRoute puts a connection's route in the gateway, last or where one
// of its name was, and gives the route tried before it when it is not the
// first.
func placeRoute(root string, r gateway.Route) (after string, err error) {
	cfg, err := gateway.Load(gatewayPath(root))
	if err != nil {
		return "", err
	}
	if cfg == nil {
		cfg = gateway.First()
	}
	at := slices.IndexFunc(cfg.Routes, func(had gateway.Route) bool { return had.Name == r.Name })
	if at < 0 {
		at = len(cfg.Routes)
		cfg.Routes = append(cfg.Routes, r)
	} else {
		// Its address, key and model are this connection's. What somebody
		// has said about it since, a price or what it may be sent, stays.
		had := &cfg.Routes[at]
		had.URL, had.Provider, had.ProviderParams, had.Role = r.URL, r.Provider, nil, ""
		had.KeySecret, had.KeyEnv, had.Model = r.KeySecret, "", r.Model
	}
	if at > 0 {
		after = cfg.Routes[0].Name
	}
	return after, gateway.Save(gatewayPath(root), cfg)
}

// connectableModels are the providers a key alone reaches.
func connectableModels(root string) []provider.Provider {
	cat, err := loadProviders(root)
	if err != nil {
		return nil
	}
	var out []provider.Provider
	for _, p := range cat.All() {
		if keyIsEnough(p) {
			out = append(out, p)
		}
	}
	return out
}
