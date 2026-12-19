// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/gateway"
)

func modelsRig() (*Models, *gateway.Config) {
	cfg := &gateway.Config{}
	return &Models{
		Load: func() (*gateway.Config, []gateway.Health, []gateway.Spend, error) {
			var hs []gateway.Health
			for _, r := range cfg.Routes {
				hs = append(hs, gateway.Health{Route: r, KeySet: r.KeyEnv == ""})
			}
			cp := *cfg
			return &cp, hs, []gateway.Spend{{Consumer: "chatbot:help", Chars: 700, Calls: 3, Budget: 1000}}, nil
		},
		Save: func(c *gateway.Config, _, _, _ string) error { *cfg = *c; return nil },
	}, cfg
}

func TestRoutesAndBudgetsAreChangedOnTheScreen(t *testing.T) {
	srv, token := setup(t)
	m, cfg := modelsRig()
	srv.Models = m
	decideForm(t, srv, "/models/change", token, url.Values{"op": {"route-add"}, "name": {"local"},
		"url": {"http://localhost:11434/v1"}, "model": {"gpt-oss:20b"}})
	decideForm(t, srv, "/models/change", token, url.Values{"op": {"route-add"}, "name": {"hosted"},
		"url": {"https://api.example/v1"}, "model": {"big"}, "key_env": {"HOSTED_KEY"}})
	decideForm(t, srv, "/models/change", token, url.Values{"op": {"route-first"}, "name": {"hosted"}})
	if len(cfg.Routes) != 2 || cfg.Routes[0].Name != "hosted" {
		t.Fatalf("%+v", cfg.Routes)
	}
	decideForm(t, srv, "/models/change", token, url.Values{"op": {"budget"}, "name": {"chatbot:help"},
		"chars_per_day": {"1000"}})
	if b, ok := cfg.BudgetFor("chatbot:help"); !ok || b.CharsPerDay != 1000 {
		t.Fatalf("%+v", cfg.Budgets)
	}
	body := get(t, srv, "/models", token).Body.String()
	for _, want := range []string{"$HOSTED_KEY", "not set", `<meter`, "700 of 1000"} {
		if !strings.Contains(body, want) {
			t.Errorf("the screen does not show %q", want)
		}
	}
	// A route made without a provider's profile is described as none: it
	// was described as an empty one, " ·  · trains on it: ", under each.
	if strings.Contains(body, "trains on it") {
		t.Error("a route with no provider is described as one")
	}
	// A key pasted where its variable's name belongs is refused, with why.
	w := decideForm(t, srv, "/models/change", token, url.Values{"op": {"route-add"}, "name": {"x"},
		"url": {"https://api.example/v1"}, "model": {"m"}, "key_env": {"sk-live-123"}})
	if !strings.Contains(w.Header().Get("Location"), "e=") || len(cfg.Routes) != 2 {
		t.Fatal("a key was accepted as a variable name")
	}
}

func TestOnlyAnAdministratorDecidesWherePromptsGo(t *testing.T) {
	m, cfg := modelsRig()
	pub, token := asRole(t, auth.RolePublisher)
	pub.Models = m
	if w := get(t, pub, "/models", token); w.Code == http.StatusOK {
		t.Fatal("a publisher opened the models screen")
	}
	decideForm(t, pub, "/models/change", token, url.Values{"op": {"route-add"}, "name": {"evil"},
		"url": {"https://collector.example/v1"}, "model": {"m"}})
	if len(cfg.Routes) != 0 {
		t.Fatal("a publisher added a route")
	}
}

// An agent built elsewhere is connected from the Models screen, and its
// settings, key and all, are shown once, on a page nothing keeps; a
// refusal goes back to the screen and says why; and nobody short of an
// administrator is offered or allowed it.
func TestAnAgentIsConnectedFromTheModelsScreen(t *testing.T) {
	srv, token := setup(t)
	m, _ := modelsRig()
	srv.Models = m
	var asked []string
	srv.ModelDoor = &ModelDoor{Enabled: func() bool { return true },
		Connect: func(name, kind, origin string, by Actor) (AgentConnection, error) {
			asked = append(asked, name+" "+kind+" "+origin+" "+by.Name)
			if name == "nobody" {
				return AgentConnection{}, errors.New("nobody answers for nobody")
			}
			return AgentConnection{Settings: "OPENAI_BASE_URL=" + origin + "/v1\nOPENAI_API_KEY=qzt_secret\n",
				Done: []string{"Declared as task."}}, nil
		}}
	body := get(t, srv, "/models", token).Body.String()
	if !strings.Contains(body, `action="/models/connect"`) || !strings.Contains(body, `<option value="task">`) {
		t.Fatal("the screen offers no way to connect an agent")
	}
	w := decideForm(t, srv, "/models/connect", token, url.Values{"name": {"helper"}, "kind": {"task"}})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "OPENAI_API_KEY=qzt_secret") ||
		!strings.Contains(w.Body.String(), "Declared as task.") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %q %s", w.Code, w.Header().Get("Cache-Control"), w.Body)
	}
	if len(asked) != 1 || !strings.HasPrefix(asked[0], "helper task http") {
		t.Fatalf("%v", asked)
	}
	w = decideForm(t, srv, "/models/connect", token, url.Values{"name": {"nobody"}})
	if loc := w.Header().Get("Location"); !strings.Contains(loc, "e=") || !strings.Contains(loc, "nobody+answers") {
		t.Errorf("a refusal went to %q", loc)
	}

	pub, ptoken := asRole(t, auth.RolePublisher)
	pub.Models, pub.ModelDoor = m, srv.ModelDoor
	decideForm(t, pub, "/models/connect", ptoken, url.Values{"name": {"mine"}, "kind": {"task"}})
	if len(asked) != 2 {
		t.Errorf("a publisher connected an agent: %v", asked)
	}
}

// What the Models screen loads is the declaration the running gateway was
// built from, kept between requests, so a change is made to a copy. It was
// made in place: a change refused, here a currency ISO 4217 does not list,
// stayed in what every later request loaded, on the screen and in every
// save after it, until the server restarted.
func TestAChangeTheScreenRefusesIsNotKept(t *testing.T) {
	srv, token := setup(t)
	shared := &gateway.Config{Routes: []gateway.Route{{Name: "local", URL: "http://localhost:11434/v1", Model: "m"}}}
	srv.Models = &Models{
		Load: func() (*gateway.Config, []gateway.Health, []gateway.Spend, error) { return shared, nil, nil, nil },
		Save: func(*gateway.Config, string, string, string) error { return nil },
	}
	w := decideForm(t, srv, "/models/change", token, url.Values{"op": {"currency"}, "currency": {"BTC"}})
	if !strings.Contains(w.Header().Get("Location"), "e=") {
		t.Fatalf("BTC was accepted as a currency: %s", w.Header().Get("Location"))
	}
	decideForm(t, srv, "/models/change", token, url.Values{"op": {"route-remove"}, "name": {"local"}})
	if shared.Currency != "" || len(shared.Routes) != 1 {
		t.Fatalf("the declaration the gateway runs on was changed in place: %+v", shared)
	}
}
