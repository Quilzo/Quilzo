// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/dataclass"
)

func carrying(c dataclass.Class) context.Context {
	return dataclass.WithFloor(context.Background(), dataclass.Fixed(c))
}

var classed = Config{Routes: []Route{
	{Name: "hosted", URL: "https://api.example/v1", Model: "big", KeyEnv: "HOSTED_KEY"},
	{Name: "agreed", URL: "https://eu.example/v1", Model: "big", KeyEnv: "HOSTED_KEY", Accepts: dataclass.Confidential},
	{Name: "local", URL: "http://localhost:11434/v1", Model: "small", Accepts: dataclass.Restricted},
}}

// A call goes to the first route that accepts what it carries, and a call
// nobody labelled goes where it always went.
func TestACallGoesOnlyToARouteThatAcceptsWhatItCarries(t *testing.T) {
	hosted, agreed, local := &fake{name: "hosted"}, &fake{name: "agreed"}, &fake{name: "local"}
	g, _, _ := rig(t, classed, map[string]*fake{"hosted": hosted, "agreed": agreed, "local": local})
	m := g.For("agent:clerk")
	for _, c := range []struct {
		ctx  context.Context
		want string
	}{
		{context.Background(), "answer from hosted"},
		{carrying(dataclass.Internal), "answer from hosted"},
		{carrying(dataclass.Confidential), "answer from agreed"},
		{carrying(dataclass.Restricted), "answer from local"},
	} {
		if out, err := m.Complete(c.ctx, "s", "u"); err != nil || out != c.want {
			t.Errorf("carrying %q: %q %v, want %q", dataclass.Floor(c.ctx), out, err, c.want)
		}
	}
	// A binding pinned to one route is answered by it or not at all.
	_, err := g.ForRoute("hosted", "reviewer:clerk").Complete(carrying(dataclass.Restricted), "s", "u")
	if !errors.Is(err, ErrNoRoute) || !strings.Contains(err.Error(), "accepts data up to internal, and this call carries restricted") {
		t.Fatalf("a pinned route not accepting the call: %v", err)
	}
	// None accepting is an error that says what to declare.
	local.fail, agreed.fail = true, true
	_, err = m.Complete(carrying(dataclass.Restricted), "s", "u")
	if !errors.Is(err, ErrNoRoute) || !strings.Contains(err.Error(), "--accepts restricted") {
		t.Fatalf("err = %v", err)
	}
	if hosted.calls != 2 {
		t.Fatalf("the route accepting internal was called %d times, want the two calls carrying no more", hosted.calls)
	}
}

// The other ways a call reaches a model hold to it too: a conversation,
// an embedding, a picture, speech, video.
func TestEveryKindOfCallHoldsToTheClass(t *testing.T) {
	ctx := carrying(dataclass.Restricted)
	words, sure := &chatty{name: "words"}, &chatty{name: "sure"}
	cg := chatGateway([]Route{{Name: "words", URL: "https://api.example/v1", Model: "m"},
		{Name: "sure", URL: "http://localhost:1/v1", Model: "m", Accepts: dataclass.Restricted}},
		map[string]*chatty{"words": words, "sure": sure})
	if _, err := cg.For("agent:clerk").(assist.Chatter).Chat(ctx, talk("hello", 0)); err != nil {
		t.Fatal(err)
	}
	if len(words.got) != 0 || len(sure.got) != 1 {
		t.Fatalf("a conversation went to %d routes accepting internal and %d accepting restricted", len(words.got), len(sure.got))
	}

	vec := &embedding{name: "vectors"}
	eg := embedRig(t, map[string]Model{"vectors": vec})
	if _, err := eg.Embed(ctx, "vectors", []string{"the incident"}, nil); err == nil {
		t.Fatal("no error")
	}
	if _, err := eg.Embed(ctx, "vectors", []string{"agent:clerk"}, []string{"the incident"}); !errors.Is(err, ErrNoRoute) ||
		!strings.Contains(err.Error(), "carries restricted") || vec.calls != 0 {
		t.Fatalf("an embedding of restricted data: %v, %d calls", err, vec.calls)
	}

	for name, call := range map[string]func(g *Gateway) error{
		"picture": func(g *Gateway) error { _, _, err := g.Paint(ctx, []string{"media"}, "a cat", ""); return err },
		"speech":  func(g *Gateway) error { _, _, _, err := g.Speak(ctx, []string{"media"}, "hello", ""); return err },
		"video":   func(g *Gateway) error { _, _, _, err := g.Film(ctx, []string{"media"}, "a cat", ""); return err },
	} {
		g := New(Config{Routes: []Route{{Name: "one", URL: "https://api.example/v1", Model: "m",
			Draws: name == "picture", Speaks: name == "speech", Films: name == "video"}}},
			func(Route) (Model, error) {
				t.Fatalf("%s: a model was built for a route that does not accept the call", name)
				return nil, nil
			}, nil)
		if err := call(g); err == nil || !strings.Contains(err.Error(), "carries restricted") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestARouteDeclaresAClassItCanAccept(t *testing.T) {
	for _, bad := range []dataclass.Class{"public", "secret", "Restricted"} {
		cfg := Config{Routes: []Route{{Name: "one", URL: "https://api.example/v1", Model: "m", Accepts: bad}}}
		if err := cfg.Validate(); err == nil {
			t.Errorf("a route accepting %q was taken", bad)
		}
	}
	if err := classed.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := (Route{}).AcceptsClass(); got != dataclass.Internal {
		t.Fatalf("a route declaring nothing accepts %q", got)
	}
}

// The one configured model, without the gateway, holds to its class too.
func TestTheConfiguredModelHoldsToItsClass(t *testing.T) {
	f := &fake{name: "direct"}
	g := Guarded{Model: f}
	if _, err := g.Complete(carrying(dataclass.Confidential), "s", "u"); !errors.Is(err, ErrNoRoute) || f.calls != 0 {
		t.Fatalf("a model accepting internal was sent confidential data: %v, %d calls", err, f.calls)
	}
	g.Accepts = dataclass.Restricted
	if out, err := g.Complete(carrying(dataclass.Restricted), "s", "u"); err != nil || out != "answer from direct" {
		t.Fatalf("%q %v", out, err)
	}
}

// And in a conversation, which is how the assistant asks since it was given
// tools: what it looked up is in the messages, and they hold to the same
// class.
func TestTheConfiguredModelHoldsToItsClassInAConversation(t *testing.T) {
	m := &chatty{name: "direct"}
	g := Guarded{Model: m}
	if _, err := g.Chat(carrying(dataclass.Confidential), talk("the answers people sent", 0)); !errors.Is(err, ErrNoRoute) || len(m.got) != 0 {
		t.Fatalf("a model accepting internal was sent confidential data: %v, %d calls", err, len(m.got))
	}
	g.Accepts = dataclass.Restricted
	if _, err := g.Chat(carrying(dataclass.Restricted), talk("the answers people sent", 0)); err != nil || len(m.got) != 1 {
		t.Fatalf("%v, %d calls", err, len(m.got))
	}
}

// What a run may read is what a model it may use accepts: the most any
// route that answers conversations accepts, and never less than internal.
// A route that draws or listens is never sent a run's conversation.
func TestAGatewayAcceptsWhatItsMostTrustedConversationRouteDoes(t *testing.T) {
	g, _, _ := rig(t, classed, map[string]*fake{})
	if got := g.Accepts(); got != dataclass.Restricted {
		t.Fatalf("with a route accepting restricted, %q", got)
	}
	g, _, _ = rig(t, Config{Routes: []Route{
		{Name: "hosted", URL: "https://api.example/v1", Model: "big", KeyEnv: "HOSTED_KEY"},
		{Name: "pictures", URL: "http://localhost:1/v1", Model: "draw", Draws: true, Accepts: dataclass.Restricted},
	}}, map[string]*fake{})
	if got := g.Accepts(); got != dataclass.Internal {
		t.Fatalf("with only a drawing route accepting restricted, %q", got)
	}
	g, _, _ = rig(t, Config{}, map[string]*fake{})
	if got := g.Accepts(); got != dataclass.Internal {
		t.Fatalf("with no routes, %q", got)
	}
}
