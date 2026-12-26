// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strings"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/profile"
)

// The routes the program answers: what this installation runs, and what
// its public instance is sent.
//
// Both are files beside the store and a write path of the program's, which
// this package knows nothing of. The routes are still the API's: each is
// registered and described here with every other module's, behind the same
// token, rate limit, throttle, shield and refusal of cross-origin requests,
// and the program that holds the store gives the function that answers it
// (Server.Hosted). A read is asked of the compliance area here, where the
// screens for the same things are; a write is asked of the policy, and
// recorded, by the program's one write path.

// HostedRoute answers a request the API has authenticated with tok.
type HostedRoute func(w http.ResponseWriter, r *http.Request, tok *auth.Token)

// Basis is what a PUT says of the thing it replaces: nil when the write may
// go ahead, and otherwise the refusal. exists is whether there is one now
// and current its ETag, which the GET of the same address answers
// (SetETag). The program asks it inside the lock it writes under, so two
// people who read the same thing do not overwrite each other.
func Basis(r *http.Request, what string, exists bool, current string) *Refusal {
	ifMatch, ifNone := r.Header.Get("If-Match"), r.Header.Get("If-None-Match")
	if exists && strings.TrimSpace(ifMatch) == "" && strings.TrimSpace(ifNone) != "*" {
		return &Refusal{http.StatusPreconditionRequired, Error{Error: "If-Match is required",
			Detail: "a write without a validator overwrites whatever is there now, including somebody else's edit made since you read it",
			Fix:    "GET it, then PUT with If-Match set to its ETag"}}
	}
	if e := precondition(ifMatch, ifNone, exists, current, what, "GET it again, re-apply your change, and PUT with its new ETag"); e != nil {
		return &Refusal{http.StatusPreconditionFailed, *e}
	}
	return nil
}

// Refusal is an answer in the API's shape, as an error the program can carry
// back to where it answers.
type Refusal struct {
	Status int
	Said   Error
}

func (e *Refusal) Error() string { return e.Said.Error }

// Write answers with it.
func (e *Refusal) Write(w http.ResponseWriter) { writeError(w, e.Status, e.Said) }

// SetETag says what is being answered, for the PUT that replaces it.
func SetETag(w http.ResponseWriter, current string) { w.Header().Set("ETag", quote(current)) }

// hosted is the handler that has the program answer an address.
func hosted(method, path string) func(*Server, http.ResponseWriter, *http.Request) {
	return func(s *Server, w http.ResponseWriter, r *http.Request) {
		if method == http.MethodGet {
			if err := s.may(r, auth.ActView, auth.AreaCompliance); err != nil {
				writeError(w, http.StatusForbidden, Error{Error: "not permitted", Detail: err.Error(),
					Fix: "this is read in the compliance area: ask for a role there"})
				return
			}
		}
		answer := s.Hosted[method+" "+path]
		if answer == nil {
			writeError(w, http.StatusNotFound, Error{Error: "not served here",
				Detail: "this server was started without what answers this address", Fix: "quilzo serve serves it"})
			return
		}
		answer(w, r, tokenFrom(r))
	}
}

func declareHosted() {
	object := map[string]any{"type": "object"}
	basis := []any{
		param("If-Match", "header", "the ETag the write is based on, to replace what is there. Required unless If-None-Match is *", false, str),
		param("If-None-Match", "header", "*: write only where there is nothing yet", false, str)}
	words := func(names ...string) map[string]any {
		props := map[string]any{}
		for _, n := range names {
			props[n] = str
		}
		return map[string]any{"type": "object", "properties": props}
	}
	route := func(path, tmpl string, described map[string]any) apiRoute {
		r := apiRoute{path: path, describe: map[string]map[string]any{tmpl: described}}
		if _, ok := described["get"]; ok {
			r.handle = hosted(http.MethodGet, path)
		}
		if _, ok := described["post"]; ok {
			r.post = hosted(http.MethodPost, path)
		}
		if _, ok := described["put"]; ok {
			r.put = hosted(http.MethodPut, path)
		}
		return r
	}
	registerRoutes(apiModule{module: "profile", routes: []apiRoute{
		route("/api/v1/profile", "/api/v1/profile", map[string]any{"get": op(
			"What this installation is for, which features it runs, and the signed manifest that says so", "profileShow", nil, nil,
			map[string]any{"200": answer("Every solution with whether it runs, what switching it would change and the packages "+
				"that suit it, each feature with whether it is on and the change that set it, and the signed feature manifest.", object)})}),
		route("/api/v1/profile/solutions", "/api/v1/profile/solutions", map[string]any{"post": op(
			"Say what this installation is for: switch solutions on or off, as one decision", "profileSolutions", nil,
			jsonBody(map[string]any{"type": "object", "required": []string{"solutions", "on"}, "properties": map[string]any{
				"solutions": map[string]any{"type": "array", "items": map[string]any{"type": "string",
					"enum": profile.SolutionNames()}},
				"on": map[string]any{"type": "boolean"}, "reason": str,
				"packages": map[string]any{"type": "array", "items": str,
					"description": "the ready-made packages to ask for with them; left out, the ones they come with, and empty, none"}}}),
			map[string]any{"200": answer("What runs now, which features changed, what became of each package, and the new "+
				"manifest's digest.", object)}, "400", "404")}),
		route("/api/v1/profile/apply", "/api/v1/profile/apply", map[string]any{"post": op(
			"Start again from security, standard, or the solutions chosen", "profileApply", nil, jsonBody(words("profile", "reason")),
			map[string]any{"200": answer("The profile in force and the new manifest's digest.", object)}, "400")}),
		route("/api/v1/profile/features/", "/api/v1/profile/features/{name}", map[string]any{"post": op(
			"Switch one feature on or off", "profileFeature",
			[]any{param("name", "path", "the feature, as the profile names it", true, str)},
			jsonBody(map[string]any{"type": "object", "properties": map[string]any{
				"on": map[string]any{"type": "boolean"}, "reason": str}}),
			map[string]any{"200": answer("How the feature stands and the new manifest's digest.", object)}, "400")}),
	}})
	registerRoutes(apiModule{module: "public", routes: []apiRoute{
		route("/api/v1/attestations", "/api/v1/attestations", map[string]any{
			"get": op("The public instance as this one sees it, with the draft of attestations", "attestationsShow", nil, nil,
				map[string]any{"200": answer("Where it is, the draft and whether it can be published, what was last sent, "+
					"and the publication waiting, if one is.", object)}),
			"put": op("Keep a file of attestations as the draft", "attestationsSet", basis, jsonBody(object),
				map[string]any{"200": answer("The draft's digest.", object)}, "400", "412", "428")}),
		route("/api/v1/attestations/publish", "/api/v1/attestations/publish", map[string]any{"post": op(
			"Propose the draft for publication", "attestationsPublish", nil, jsonBody(words("reason")),
			map[string]any{"200": answer("Whether it was published or waits for a second administrator.", object)}, "400", "404")}),
		route("/api/v1/public/target", "/api/v1/public/target", map[string]any{
			"get": op("Where signed transfers to the public instance go", "publicTarget", nil, nil,
				map[string]any{"200": answer("The address or the directory, empty when none is set.", object)}),
			"put": op("Say where signed transfers go", "publicTargetSet", basis, jsonBody(words("to")),
				map[string]any{"200": answer("Where they go now.", object)}, "400", "412", "428")}),
		route("/api/v1/public/send", "/api/v1/public/send", map[string]any{"post": op(
			"Send what was published again, with a fresh head of the record", "publicSend", nil, jsonBody(words("reason")),
			map[string]any{"200": answer("What was sent, and when.", object)}, "400", "404")}),
	}})
}
