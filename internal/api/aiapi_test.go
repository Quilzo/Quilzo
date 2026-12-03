// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

// aiListed is what the command line hands the server: here, one agent
// nobody has decided on, as `quilzo ai list --json` gives it.
func aiListed() (map[string]any, error) {
	return map[string]any{"enforced": false, "systems": []any{map[string]any{
		"id": "ai-system-helper", "undecided": true,
		"gate": "nobody has decided that it may go live"}}}, nil
}

func init() {
	moduleExamples["/api/v1/ai/systems"] = func(t *testing.T, s *Server) (string, string) {
		s.AISystems = aiListed
		return "/api/v1/ai/systems", officer(t, s)
	}
}

// The AI systems are what the command line lists, for whoever may read the
// register; a server started without them says so rather than answering
// with none.
func TestTheAISystemsAreTheCommandLinesListing(t *testing.T) {
	s, _, _ := setup(t)
	tok := officer(t, s)
	if got := req(t, s, "GET", "/api/v1/ai/systems", tok, nil, nil); got.Code != http.StatusNotFound {
		t.Fatalf("without the AI systems: %d %s", got.Code, got.Body)
	}
	s.AISystems = aiListed
	got := req(t, s, "GET", "/api/v1/ai/systems", tok, nil, nil)
	if got.Code != http.StatusOK {
		t.Fatalf("%d %s", got.Code, got.Body)
	}
	var body struct {
		Enforced bool `json:"enforced"`
		Systems  []struct {
			ID        string `json:"id"`
			Undecided bool   `json:"undecided"`
			Gate      string `json:"gate"`
		} `json:"systems"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Enforced || len(body.Systems) != 1 || !body.Systems[0].Undecided || body.Systems[0].Gate == "" {
		t.Fatalf("%s", got.Body)
	}
}
