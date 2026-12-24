// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/api"
	"github.com/quilzo/quilzo/internal/attest"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/profile"
)

// What this installation runs and what its public instance is sent, on the
// HTTP API: the answers to the routes the API registers for them
// (internal/api/hosted.go). Each read is asked of the compliance area
// there, and each write here is the command line's: asked of the policy,
// recorded, with a reason.

// hostedRoute answers one route, as the caller its token makes.
type hostedRoute func(root string, c *Caller, w http.ResponseWriter, r *http.Request)

// hostedRoutes is each route the program answers, by its method and its
// address.
var hostedRoutes = map[string]hostedRoute{
	"GET /api/v1/profile":               apiProfile,
	"POST /api/v1/profile/solutions":    apiProfileSolutions,
	"POST /api/v1/profile/apply":        apiProfileApply,
	"POST /api/v1/profile/features/":    apiProfileFeature,
	"GET /api/v1/attestations":          apiAttestations,
	"PUT /api/v1/attestations":          apiAttestationsSet,
	"POST /api/v1/attestations/publish": apiAttestationsPublish,
	"GET /api/v1/public/target":         apiPublicTarget,
	"PUT /api/v1/public/target":         apiPublicTargetSet,
	"POST /api/v1/public/send":          apiPublicSend,
}

// hostRoutes gives the API what answers them for the store at root.
func hostRoutes(root string, srv *api.Server) *api.Server {
	srv.Hosted = map[string]api.HostedRoute{}
	for key, answer := range hostedRoutes {
		srv.Hosted[key] = func(w http.ResponseWriter, r *http.Request, tok *auth.Token) { answer(root, tokenCaller(tok), w, r) }
	}
	return srv
}

// tokenCaller is the caller a token the API authenticated makes, as
// resolveCaller makes one on the command line.
func tokenCaller(tok *auth.Token) *Caller {
	kind := audit.KindService
	if tok.Person() {
		kind = audit.KindHuman
	}
	return withActor(&Caller{Name: tok.Principal, Role: tok.Role, Scope: tok.Resource,
		Limits: tok.Scope, Kind: kind, Verified: true, Credential: tok.Name}, *tok)
}

// apiFail answers with the content API's error shape and the status the
// error is: a refusal by a gate is 403, a request that does not make sense
// is 400, something missing 404.
func apiFail(w http.ResponseWriter, status int, err error) {
	var refused *api.Refusal
	if errors.As(err, &refused) {
		refused.Write(w)
		return
	}
	if status == 0 {
		var blocked errBlocked
		var misused errMisused
		var missing errNotFound
		switch {
		case errors.As(err, &blocked):
			status = http.StatusForbidden
		case errors.As(err, &misused):
			status = http.StatusBadRequest
		case errors.As(err, &missing):
			status = http.StatusNotFound
		default:
			status = http.StatusInternalServerError
		}
	}
	apiJSON(w, status, map[string]string{"error": err.Error()})
}

// basedOn is whether a PUT may replace what is there now, as the API asks
// of every write: it names what it is based on, and that is what is there.
func basedOn(r *http.Request, what string) basis {
	return func(current string) error {
		if refused := api.Basis(r, what, current != "", current); refused != nil {
			return refused
		}
		return nil
	}
}

// basis says whether a write may replace what is there now, by its ETag, ""
// for nothing. A nil one lets it: the command line and the admin write what
// the person in front of them asked for.
type basis func(current string) error

func (b basis) allows(current string) error {
	if b == nil {
		return nil
	}
	return b(current)
}

func apiJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

// readBody is a small JSON body, refused when it is not one.
func readBody(r *http.Request, into any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return errMisused{errors.New("the body is not what this route takes: " + err.Error())}
	}
	return nil
}

// apiProfile is GET /api/v1/profile: the profile and the signed manifest.
func apiProfile(root string, c *Caller, w http.ResponseWriter, r *http.Request) {
	v, err := viewProfile(root)
	if err != nil {
		apiFail(w, 0, err)
		return
	}
	sm, _, _ := storedManifest(root)
	apiJSON(w, http.StatusOK, map[string]any{"profile": v, "signed_manifest": sm})
}

// apiProfileApply is POST /api/v1/profile/apply with {"profile":
// "security", "reason": "..."}: an administrator applying a profile, which
// starts from it again, as quilzo profile apply does.
func apiProfileApply(root string, c *Caller, w http.ResponseWriter, r *http.Request) {
	var body struct {
		Profile string `json:"profile"`
		Reason  string `json:"reason"`
	}
	if err := readBody(r, &body); err != nil {
		apiFail(w, 0, err)
		return
	}
	sm, err := changeProfile(root, c, "profile.applied", map[string]string{"reason": body.Reason, "surface": "api"},
		func(st *profile.State, now time.Time) error { return st.Apply(body.Profile, body.Reason, c.Name, now) })
	if err != nil {
		apiFail(w, 0, err)
		return
	}
	apiJSON(w, http.StatusOK, map[string]string{"profile": body.Profile, "manifest": sm.Digest})
}

// apiProfileSolutions is POST /api/v1/profile/solutions with {"solutions":
// ["websites"], "on": true, "packages": ["blog"], "reason": "..."}: an
// administrator saying what the installation is for, as quilzo solution on
// and off do. Without "packages" it asks for the ones they come with, and
// an empty list asks for none.
func apiProfileSolutions(root string, c *Caller, w http.ResponseWriter, r *http.Request) {
	var body struct {
		Solutions []string `json:"solutions"`
		On        *bool    `json:"on"`
		Packages  []string `json:"packages"`
		Reason    string   `json:"reason"`
	}
	if err := readBody(r, &body); err != nil {
		apiFail(w, 0, err)
		return
	}
	if body.On == nil {
		apiFail(w, 0, errMisused{errors.New(`"on" says which way: true to switch the solutions on, false to switch them off`)})
		return
	}
	did, err := switchSolutions(root, c, solutionSwitch{Names: body.Solutions, On: *body.On, Packages: body.Packages,
		Reason: body.Reason, Surface: "api"})
	if err != nil {
		apiFail(w, 0, err)
		return
	}
	apiJSON(w, http.StatusOK, did)
}

// apiProfileFeature is POST /api/v1/profile/features/NAME with
// {"on": true, "reason": "..."}: an administrator switching one feature.
func apiProfileFeature(root string, c *Caller, w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/api/v1/profile/features/")
	var body struct {
		On     bool   `json:"on"`
		Reason string `json:"reason"`
	}
	if err := readBody(r, &body); err != nil {
		apiFail(w, 0, err)
		return
	}
	action := "profile.feature.off"
	if body.On {
		action = "profile.feature.on"
	}
	sm, err := changeProfile(root, c, action, map[string]string{"feature": name, "reason": body.Reason,
		"surface": "api"}, func(st *profile.State, now time.Time) error {
		_, err := st.Switch(name, body.On, body.Reason, c.Name, now)
		return err
	})
	if err != nil {
		apiFail(w, 0, err)
		return
	}
	apiJSON(w, http.StatusOK, map[string]string{"feature": name, "state": onOff(body.On), "manifest": sm.Digest})
}

// apiAttestations is GET /api/v1/attestations: the public instance as the
// internal one sees it.
func apiAttestations(root string, c *Caller, w http.ResponseWriter, r *http.Request) {
	v, err := viewPublic(root)
	if err != nil {
		apiFail(w, 0, err)
		return
	}
	if v.Digest != "" {
		api.SetETag(w, v.Digest)
	}
	apiJSON(w, http.StatusOK, v)
}

// apiAttestationsSet is PUT /api/v1/attestations with a file of
// attestations, which keeps it as the draft.
func apiAttestationsSet(root string, c *Caller, w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, attest.MaxBytes+1))
	if err != nil {
		apiFail(w, http.StatusBadRequest, err)
		return
	}
	f, err := setDraft(root, c, body, "api", basedOn(r, "draft of attestations"))
	if err != nil {
		apiFail(w, 0, err)
		return
	}
	api.SetETag(w, f.Digest())
	apiJSON(w, http.StatusOK, map[string]string{"draft_digest": f.Digest()})
}

// apiAttestationsPublish is POST /api/v1/attestations/publish with
// {"reason": "..."}: a proposal, which a second administrator approves
// before anything is sent.
func apiAttestationsPublish(root string, c *Caller, w http.ResponseWriter, r *http.Request) {
	var body struct {
		Reason string `json:"reason"`
	}
	if err := readBody(r, &body); err != nil {
		apiFail(w, 0, err)
		return
	}
	sent, err := proposePublication(root, c, body.Reason)
	if err != nil {
		apiFail(w, 0, err)
		return
	}
	state := "waiting for a second administrator"
	if sent {
		state = "published, approved alone"
	}
	v, _ := viewPublic(root)
	apiJSON(w, http.StatusOK, map[string]string{"state": state, "request": v.Waiting})
}

// apiPublicTarget is GET /api/v1/public/target: where transfers go.
func apiPublicTarget(root string, c *Caller, w http.ResponseWriter, r *http.Request) {
	to, err := loadTarget(root)
	if err != nil {
		apiFail(w, 0, err)
		return
	}
	if to != "" {
		api.SetETag(w, targetETag(to))
	}
	apiJSON(w, http.StatusOK, map[string]string{"to": to})
}

// apiPublicTargetSet is PUT /api/v1/public/target with {"to": "..."}: the
// public instance's address or a directory to carry transfers from, as
// quilzo public target says it.
func apiPublicTargetSet(root string, c *Caller, w http.ResponseWriter, r *http.Request) {
	var body struct {
		To string `json:"to"`
	}
	if err := readBody(r, &body); err != nil {
		apiFail(w, 0, err)
		return
	}
	to, err := setTarget(root, c, body.To, basedOn(r, "address"))
	if err != nil {
		apiFail(w, 0, err)
		return
	}
	api.SetETag(w, targetETag(to))
	apiJSON(w, http.StatusOK, map[string]string{"to": to})
}

// apiPublicSend is POST /api/v1/public/send with {"reason": "..."}: what
// was published, sent again with a fresh head of the record, as quilzo
// public send sends it. It carries what two administrators published and
// nothing changed since, so it is one administrator's.
func apiPublicSend(root string, c *Caller, w http.ResponseWriter, r *http.Request) {
	var body struct {
		Reason string `json:"reason"`
	}
	if err := readBody(r, &body); err != nil {
		apiFail(w, 0, err)
		return
	}
	if strings.TrimSpace(body.Reason) == "" {
		body.Reason = "a fresh head of the record"
	}
	sent, err := resendPublished(root, c, body.Reason)
	if err != nil {
		apiFail(w, 0, err)
		return
	}
	apiJSON(w, http.StatusOK, sent)
}
