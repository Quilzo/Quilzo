// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/gateway"
)

// aProvider stands in for a model provider: it takes one key, lists its
// models, and answers with those it has.
type aProvider struct {
	srv *httptest.Server
	mu  sync.Mutex
	// asked is every path it was asked, with the key it was sent.
	asked []string
	// refuses is what it answers a call with one of its models, by model.
	refuses map[string]string
	models  string
}

const goodKey = "sk-good-0123456789"

func newProvider(t *testing.T, tls bool, models string) *aProvider {
	t.Helper()
	p := &aProvider{models: models, refuses: map[string]string{}}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		p.mu.Lock()
		p.asked = append(p.asked, r.URL.Path+" "+key)
		p.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if tls && key != goodKey {
			w.WriteHeader(http.StatusUnauthorized)
			// As some do, it says the key back.
			fmt.Fprintf(w, `{"error":{"message":"Incorrect API key provided: %s"}}`, key)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/models") {
			io.WriteString(w, p.models)
			return
		}
		var in struct{ Model string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		p.mu.Lock()
		no := p.refuses[in.Model]
		p.mu.Unlock()
		if no != "" {
			code, msg, _ := strings.Cut(no, " ")
			w.WriteHeader(map[string]int{"402": 402, "404": 404, "429": 429, "500": 500}[code])
			fmt.Fprintf(w, `{"error":{"message":%q}}`, msg)
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ready"}}]}`)
	})
	if tls {
		p.srv = httptest.NewTLSServer(h)
	} else {
		p.srv = httptest.NewServer(h)
	}
	t.Cleanup(p.srv.Close)
	return p
}

// connectable is a store with two providers in its list: one hosted, whose
// calls this machine answers for the test, and one running here.
func connectable(t *testing.T) (root string, far, near *aProvider) {
	t.Helper()
	root = filepath.Join(t.TempDir(), "store")
	if _, err := makeStore(root); err != nil {
		t.Fatal(err)
	}
	far = newProvider(t, true, `{"data":[{"id":"newest","created":300},{"id":"steady","created":200},{"id":"old","created":100}]}`)
	near = newProvider(t, false, `{"data":[{"id":"big:cloud","created":300},{"id":"small","created":100}]}`)
	writeProviders(t, root, `{"providers":[
	 {"id":"far","name":"Far AI","group":"host","where":"elsewhere","wire":"openai-chat","base":"`+far.srv.URL+`/v1",
	  "auth":"bearer","key":"far","verified":"unverified","data":{"trains":"no","retention":"none","residency":"there"}},
	 {"id":"near","name":"Near","group":"local","where":"this machine","wire":"openai-chat","base":"`+near.srv.URL+`/v1",
	  "auth":"none","local":true,"verified":"unverified","data":{"trains":"no","retention":"none","residency":"here"}}]}`)
	// A hosted provider is never reached at this machine's addresses, which
	// is where the one in this test is.
	was := tryRoute
	tryRoute = func(root string, r gateway.Route, key string) (*assist.HTTPModel, error) {
		m, err := was(root, r, key)
		if err == nil && r.Provider == "far" {
			m.Client = far.srv.Client()
		}
		return m, err
	}
	t.Cleanup(func() { tryRoute = was })
	return root, far, near
}

func routesAt(t *testing.T, root string) []gateway.Route {
	t.Helper()
	cfg, err := gateway.Load(gatewayPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if cfg == nil {
		return nil
	}
	return cfg.Routes
}

// A provider and a key are all it takes. The key is sealed, on no record,
// and the newest model that answers is the one used.
func TestAProviderAndAKeyConnectAModel(t *testing.T) {
	root, far, _ := connectable(t)
	far.refuses["newest"] = "404 The model does not exist or you do not have access to it."
	got, err := addModel(t.Context(), root, admin.ModelAdd{Service: "far", Key: " " + goodKey + "\n", By: "dana"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Far AI" || got.Model != "steady" || got.After != "" {
		t.Errorf("connected %+v", got)
	}
	rs := routesAt(t, root)
	if len(rs) != 1 || rs[0].Provider != "far" || rs[0].Model != "steady" || rs[0].KeySecret != "far" || rs[0].KeyEnv != "" {
		t.Fatalf("the route: %+v", rs)
	}
	if kept, err := readSecret(root, "far"); err != nil || kept != goodKey {
		t.Fatalf("the key kept is not the one given: %v", err)
	}
	// In no file of the store, the log included, and not in the clear.
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if raw, _ := os.ReadFile(p); strings.Contains(string(raw), goodKey) {
				t.Errorf("%s holds the key as it is", p)
			}
		}
		return nil
	})
	did := map[string]string{}
	events, err := audit.Read(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		did[e.Action] = e.Principal
	}
	if did["secret.set"] == "" || did["gateway.route-add"] == "" {
		t.Errorf("the log does not say it: %v", did)
	}
	// Used the way anything else here uses a model.
	m, err := tryRoute(root, rs[0], goodKey)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := m.Complete(t.Context(), "", "hi"); err != nil || out != "ready" {
		t.Errorf("%q %v", out, err)
	}
}

// What does not work is not kept, what the provider says is passed on, and
// the key is in nothing that is said.
func TestAKeyThatDoesNotWorkIsNotKept(t *testing.T) {
	root, far, _ := connectable(t)
	for name, c := range map[string]struct {
		key, model, refuses, says string
		kept                      bool
	}{
		"refused":            {key: "sk-wrong-987654", says: "Far AI did not accept that key"},
		"more than a key":    {key: "my key is sk-1", says: "paste the key alone"},
		"none given":         {says: "paste a key from your account at Far AI"},
		"nothing to pay":     {key: goodKey, model: "steady", refuses: "402 Your credit balance is too low", says: "nothing to pay a call with: Your credit balance is too low", kept: true},
		"over its limit":     {key: goodKey, model: "steady", refuses: "429 Rate limit reached", says: "over its limit: Rate limit reached", kept: true},
		"the key said back":  {key: goodKey, model: "steady", refuses: "402 No credit for " + goodKey, says: "No credit for …", kept: true},
		"not that model":     {key: goodKey, model: "steady", refuses: "404 No such model", says: "would not answer with steady: No such model. Choose another model", kept: true},
		"trouble over there": {key: goodKey, model: "steady", refuses: "500 oops", says: "is having trouble (500)"},
	} {
		t.Run(name, func(t *testing.T) {
			_ = os.Remove(agentSecretsPath(root))
			far.refuses = map[string]string{"steady": c.refuses}
			got, err := addModel(t.Context(), root, admin.ModelAdd{Service: "far", Key: c.key, Model: c.model, By: "dana"})
			if err == nil || !strings.Contains(err.Error(), c.says) {
				t.Fatalf("it says %v", err)
			}
			if c.key != "" && strings.Contains(err.Error(), c.key) {
				t.Errorf("it says the key: %v", err)
			}
			_, held := readSecret(root, "far")
			if got.KeyKept != c.kept || (held == nil) != c.kept {
				t.Errorf("kept %v, and said so %v", held == nil, got.KeyKept)
			}
			if rs := routesAt(t, root); len(rs) != 0 {
				t.Errorf("a route that does not answer was made: %+v", rs)
			}
		})
	}
	// A key that was good is used again without being pasted again.
	far.refuses = nil
	if err := setAgentSecret(root, "far", goodKey, "dana", time.Now()); err != nil {
		t.Fatal(err)
	}
	if got, err := addModel(t.Context(), root, admin.ModelAdd{Service: "far", Model: "old", By: "dana"}); err != nil || got.Model != "old" {
		t.Errorf("%+v %v", got, err)
	}
}

// A provider is one in the list, and a key goes to no address a form made up.
func TestAKeyGoesToTheProviderAndNowhereElse(t *testing.T) {
	root, far, near := connectable(t)
	for _, id := range []string{"", "nobody", "far@host.docker.internal", "near@evil.example", "near@169.254.169.254", "azure-openai", "bedrock"} {
		if _, err := addModel(t.Context(), root, admin.ModelAdd{Service: id, Key: goodKey, By: "dana"}); err == nil {
			t.Errorf("%q was connected", id)
		}
		if _, err := modelOffers(t.Context(), root, id, goodKey); err == nil {
			t.Errorf("%q was asked for its models", id)
		}
	}
	// Refused before anybody is looked up, and not for want of an answer.
	for _, id := range []string{"near@evil.example", "near@169.254.169.254", "far@host.docker.internal"} {
		if _, r, err := chosen(root, id); err == nil {
			t.Errorf("%q would be reached at %s", id, r.URL)
		}
	}
	if _, r, err := chosen(root, "near@host.docker.internal"); err != nil || !strings.HasPrefix(r.URL, "http://host.docker.internal:") {
		t.Errorf("the computer a container is on: %q %v", r.URL, err)
	}
	if len(far.asked)+len(near.asked) != 0 {
		t.Errorf("somebody was asked: %v %v", far.asked, near.asked)
	}
	// One on this computer needs no key, and is sent none.
	if _, err := addModel(t.Context(), root, admin.ModelAdd{Service: "near", Key: goodKey, By: "dana"}); err != nil {
		t.Fatal(err)
	}
	for _, a := range near.asked {
		if strings.Contains(a, goodKey) {
			t.Errorf("a server here was sent the key: %s", a)
		}
	}
	if _, err := readSecret(root, "far"); err == nil {
		t.Error("a key given with a model on this computer was kept")
	}
}

// A model already running here is found, and offered before any its server
// passes on to somebody's cloud.
func TestAModelRunningHereIsFound(t *testing.T) {
	root, _, near := connectable(t)
	find := func(own string) *admin.ModelService {
		for _, s := range modelsHere(t.Context(), root, own) {
			if s.ID == "near" {
				return &s
			}
		}
		return nil
	}
	s := find("127.0.0.1:8080")
	if s == nil || s.Name != "Near" || len(s.Models) != 2 || s.Models[0].ID != "small" {
		t.Fatalf("found %+v", s)
	}
	// This admin's own port is not a model server's.
	if find(strings.TrimPrefix(near.srv.URL, "http://")) != nil {
		t.Error("it asked itself")
	}
	near.srv.Close()
	if find("127.0.0.1:8080") != nil {
		t.Error("one that has stopped is still offered")
	}
}

// Connected again, a route keeps what somebody has since said of it, and a
// second provider comes after the first.
func TestConnectingAgainKeepsWhatWasSaid(t *testing.T) {
	root, _, _ := connectable(t)
	add := func(id string) admin.ModelAdded {
		t.Helper()
		got, err := addModel(t.Context(), root, admin.ModelAdd{Service: id, Key: goodKey, By: "dana"})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	add("near")
	cfg, err := gateway.Load(gatewayPath(root))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Currency, cfg.Routes[0].PriceIn = "EUR", "1.50"
	if err := gateway.Save(gatewayPath(root), cfg); err != nil {
		t.Fatal(err)
	}
	if got := add("far"); got.After != "near" || !strings.Contains(got.Said(), "when near cannot answer") {
		t.Errorf("%+v", got)
	}
	add("near")
	rs := routesAt(t, root)
	if len(rs) != 2 || rs[0].Name != "near" || rs[0].PriceIn != "1.50" || rs[1].Name != "far" {
		t.Errorf("the routes: %+v", rs)
	}
}

// People connecting at once all are: a save that lost to another is made
// again on what the other left.
func TestEverybodyConnectingAtOnceIs(t *testing.T) {
	root, _, near := connectable(t)
	ids := []string{"one", "two", "three", "four", "five", "six"}
	var list []string
	for _, id := range ids {
		list = append(list, `{"id":"`+id+`","name":"`+id+`","group":"local","where":"this machine","wire":"openai-chat","base":"`+near.srv.URL+`/v1",
		  "auth":"none","local":true,"verified":"unverified","data":{"trains":"no","retention":"none","residency":"here"}}`)
	}
	writeProviders(t, root, `{"providers":[`+strings.Join(list, ",")+`]}`)
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() {
			if _, err := addModel(context.Background(), root, admin.ModelAdd{Service: id, Key: goodKey, By: "dana"}); err != nil {
				t.Errorf("%s: %v", id, err)
			}
		})
	}
	wg.Wait()
	if rs := routesAt(t, root); len(rs) != len(ids) {
		t.Errorf("%d of %d routes are there: %+v", len(rs), len(ids), rs)
	}
}

// The list the form offers is of providers a key alone reaches.
func TestTheListIsOfProvidersAKeyReaches(t *testing.T) {
	root, _, _ := connectable(t)
	ps := connectableModels(root)
	if len(ps) < 10 {
		t.Fatalf("only %d providers", len(ps))
	}
	for _, p := range ps {
		if p.Local || p.Key == "" || len(p.Params) > 0 || p.Identity != nil {
			t.Errorf("%s needs more than a key", p.ID)
		}
		if _, _, err := chosen(root, p.ID); err != nil {
			t.Errorf("%s is offered and refused: %v", p.ID, err)
		}
	}
}
