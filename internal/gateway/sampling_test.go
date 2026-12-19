// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/assist"
)

// A route sent a temperature of 0 gives one answer however often it is
// asked, so a decider's asks, whose agreement is how sure it is, go past
// it to a route that samples; with no other, they are refused, saying why.
// Every other call goes to it as before.
func TestTemperatureZeroRouteRefused(t *testing.T) {
	zero := 0.0
	cfg := Config{Routes: []Route{
		{Name: "steady", URL: "http://localhost:11434/v1", Model: "small", Params: RouteParams{Temperature: &zero}},
		{Name: "local", URL: "http://localhost:11435/v1", Model: "small"},
	}}
	steady, local := &fake{name: "steady"}, &fake{name: "local"}
	g, _, _ := rig(t, cfg, map[string]*fake{"steady": steady, "local": local})
	sampled := assist.WithSampling(context.Background())
	if out, err := g.For("decider:ticket").Complete(sampled, "s", "u"); err != nil || out != "answer from local" {
		t.Errorf("an ask went to %q, %v", out, err)
	}
	if steady.calls != 0 {
		t.Error("an ask went to a route sent temperature 0")
	}
	if out, err := g.For("chatbot:help").Complete(context.Background(), "s", "u"); err != nil || out != "answer from steady" {
		t.Errorf("a call that is not an ask went to %q, %v", out, err)
	}
	_, err := g.ForRoute("steady", "decider:ticket").Complete(sampled, "s", "u")
	if !errors.Is(err, ErrNoRoute) || !strings.Contains(err.Error(), "temperature of 0") {
		t.Errorf("an ask held to a route sent temperature 0: %v", err)
	}
	if steady.calls != 1 {
		t.Errorf("the steady route was called %d times", steady.calls)
	}
	// What an ask reaches is named the same way: a decider's evaluation
	// says it measured the route its asks went to, and what it earned is
	// compared with that, not with the route a single call would ask.
	type serves interface {
		Serves() (string, string)
		ServesSampled() (string, string)
	}
	b := g.For("decider:ticket").(serves)
	if route, _ := b.Serves(); route != "steady" {
		t.Errorf("a single call is said to go to %q", route)
	}
	if route, model := b.ServesSampled(); route != "local" || model != "small" {
		t.Errorf("an ask is said to go to %q (%q)", route, model)
	}
}
