// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/agentexec"
	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/ext"
	"github.com/quilzo/quilzo/internal/siem"
	"github.com/quilzo/quilzo/internal/waiting"
	"github.com/quilzo/quilzo/internal/webhook"
)

// Everything this store talks to, on one screen.
//
// Webhooks, log forwarding, the identity provider and extensions were four
// terminal-only capabilities, and they belong together because they answer one
// question an auditor and an operator both ask: what leaves this system, and
// what runs inside it that we did not write.
//
// Secrets are shown once, at creation, and never again. A webhook secret is a
// shared key — the receiver needs the same bytes, so it cannot be stored
// hashed — and a screen that redisplays it turns every glance at the page into
// an exposure.

var (
	errAlreadyRegistered = errors.New("already registered")
	errNoEndpoint        = errors.New("no such endpoint")
)

// Integrations gives the admin what this store connects to.
type Integrations struct {
	// Webhooks and their delivery history.
	Webhooks func() ([]webhook.Endpoint, []webhook.Delivery, error)
	// UpdateWebhooks changes the endpoints as they are stored now, under the
	// file's lock: a change worked out from a list read earlier would put
	// back an endpoint removed in between, and keep sending it signed events.
	UpdateWebhooks func(change func([]webhook.Endpoint) ([]webhook.Endpoint, error)) error
	// Extensions are the sandboxed processes this store will run.
	Extensions     func() ([]ext.Manifest, error)
	SaveExtensions func([]ext.Manifest) error
	// Pin computes the hash of an extension's executable, so the binary that
	// runs is the binary that was reviewed.
	Pin func(path string) (string, error)
	// Provider describes the identity provider, if one is configured. It never
	// returns the client secret: that lives in the environment and this
	// process has no reason to put it on a page.
	Provider func() (issuer, clientID, redirect, claim string, verified bool, ok bool)
	// Events reads the audit log, for a SIEM export.
	Events func() ([]audit.Event, error)
	// Declared are the outside systems this install may reach — MCP servers,
	// described endpoints, local processes.
	//
	// Read-only on this screen, deliberately. Enabling one is granting this
	// process the right to send somebody's data to a third party, and it is a
	// decision that should be made in a file somebody reviews and deploys
	// rather than by a button next to a list. The screen exists so that what
	// was granted is visible without reading JSON over somebody's shoulder,
	// which is a different job from granting it.
	Declared func() (agent.Integrations, error)
	// Held are calls through the MCP gateway waiting for a person, each
	// with its whole arguments; nil when nothing is held here. Approve
	// approves one as a person, with their passkey's signature over the
	// hash of the call (waiting.HeldDecision), and Decline declines one
	// (gatewayheld.go).
	Held    func() ([]waiting.Held, error)
	Approve func(id string, person approval.Person, proof approval.Proof, by Actor) error
	Decline func(id string, by Actor) error
	// Undelivered are writes agents made that did not get through, oldest
	// first, and Dismiss takes one off the list (by its place, from 1) or,
	// given 0, all of them; nil when this build keeps none.
	Undelivered func() ([]agentexec.Undelivered, error)
	Dismiss     func(n int, by string) error
	// Resend sends one again with the key it was first sent with, as a
	// person, and returns what the far side answered; checked says the
	// person looked there and it was not done, which a far side that keeps
	// no keys needs before a write is sent to it again.
	Resend func(key string, checked bool, by Actor) (string, error)
}

// undeliveredRow is one undelivered write and its place in the list.
type undeliveredRow struct {
	agentexec.Undelivered
	N int
}

// handleUndeliveredDismiss takes undelivered writes off the list, once
// somebody settled them at the far side.
func (s *Server) handleUndeliveredDismiss(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActGrant, "/") {
		return
	}
	back := func(key, msg string) {
		http.Redirect(w, r, "/integrations?"+key+"="+url.QueryEscape(msg)+"#undelivered", http.StatusSeeOther)
	}
	if s.Integrations == nil || s.Integrations.Dismiss == nil {
		back("e", "this build keeps no undelivered writes")
		return
	}
	n, err := strconv.Atoi(r.FormValue("n"))
	if err != nil || n < 0 {
		back("e", "which one?")
		return
	}
	if err := s.Integrations.Dismiss(n, p.Name); err != nil {
		back("e", err.Error())
		return
	}
	back("m", "Taken off the list.")
}

// handleUndeliveredResend sends an undelivered write again, with its key.
func (s *Server) handleUndeliveredResend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActGrant, "/") {
		return
	}
	back := func(key, msg string) {
		http.Redirect(w, r, "/integrations?"+key+"="+url.QueryEscape(msg)+"#undelivered", http.StatusSeeOther)
	}
	if s.Integrations == nil || s.Integrations.Resend == nil {
		back("e", "this build does not send writes again")
		return
	}
	key := strings.TrimSpace(r.FormValue("key"))
	if key == "" {
		back("e", "which one?")
		return
	}
	if _, err := s.Integrations.Resend(key, r.FormValue("checked") == "1", p.actor()); err != nil {
		back("e", err.Error())
		return
	}
	back("m", "Sent again with its key, and answered. Taken off the list.")
}

func (s *Server) handleIntegrations(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	// Administrator information: a list of every endpoint this system posts to
	// and every process it runs is a map of the blast radius. Gated on the same
	// permission as the posture dashboard, for the same reason.
	if !s.can(w, r, p, auth.ActGrant, "/") {
		return
	}
	if s.Integrations == nil {
		s.unwired(w, r, p, "Integrations", "webhooks, extensions and log forwarding")
		return
	}

	data := map[string]any{
		"Nav": "integrations", "Title": "Integrations", "Principal": p,
		"Message": r.URL.Query().Get("m"), "Error": r.URL.Query().Get("e"),
		"Formats": siem.Formats(),
		"Hooks":   []ext.Hook{ext.OnValidate, ext.OnTransform, ext.OnPublish},
	}
	data["EventTypes"] = webhook.EventTypes

	if s.Integrations.Webhooks != nil {
		endpoints, deliveries, err := s.Integrations.Webhooks()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		// Redacted before it reaches a template. The secret never leaves this
		// function, so no future change to the page can accidentally print it.
		safe := make([]webhook.Endpoint, 0, len(endpoints))
		for _, e := range endpoints {
			safe = append(safe, webhook.Redact(e))
		}
		data["Endpoints"] = safe
		data["Hints"] = secretHints(endpoints)
		if len(deliveries) > 20 {
			deliveries = deliveries[len(deliveries)-20:]
		}
		data["Deliveries"] = deliveries
	}
	if s.Integrations.Extensions != nil {
		exts, err := s.Integrations.Extensions()
		if err != nil {
			// A manifest that does not validate is reported rather than
			// swallowed: an unusable extension discovered at publish time is
			// discovered in the middle of somebody's work.
			data["ExtError"] = err.Error()
		} else {
			data["Extensions"] = exts
		}
	}
	if s.Integrations.Undelivered != nil {
		list, err := s.Integrations.Undelivered()
		if err != nil {
			data["UndeliveredError"] = err.Error()
		}
		rows := make([]undeliveredRow, 0, len(list))
		for i, u := range list {
			rows = append(rows, undeliveredRow{Undelivered: u, N: i + 1})
		}
		data["Undelivered"] = rows
	}
	if s.Integrations.Held != nil {
		held, err := s.Integrations.Held()
		if err != nil {
			data["HeldError"] = err.Error()
		}
		data["Held"] = gatewayRows(held, p.Name)
	}
	if s.Interface != nil && s.Interface.Gateway != nil {
		data["GatewayBase"] = s.ownOrigin(r) + "/mcp/gateway/"
	}
	if s.Integrations.Declared != nil {
		set, err := s.Integrations.Declared()
		if err != nil {
			// Reported rather than swallowed. A declarations file that does
			// not parse means this install does not know what it may reach,
			// and showing an empty list would say the opposite.
			data["DeclaredError"] = err.Error()
		} else {
			data["Declared"] = set.Declared
			data["AllowProcess"] = set.AllowProcess
			data["Reachable"] = len(set.Enabled())
		}
	}
	if s.Integrations.Provider != nil {
		issuer, clientID, redirect, claim, verified, configured := s.Integrations.Provider()
		data["OIDC"] = configured
		data["Issuer"], data["ClientID"] = issuer, clientID
		data["Redirect"], data["Claim"] = redirect, claim
		data["RequireVerified"] = verified
	}
	s.render(w, r, "integrations.html", data)
}

// secretHints gives each endpoint a few characters of its key.
//
// Enough to tell two endpoints apart when rotating one of them, and not enough
// to be the key. The alternative is showing nothing, which makes "did I update
// the right one" unanswerable, or showing everything, which makes the page a
// credential store.
func secretHints(endpoints []webhook.Endpoint) map[string]string {
	out := map[string]string{}
	for _, e := range endpoints {
		out[e.URL] = webhook.SecretHint(e.Secret)
	}
	return out
}

// handleWebhookSave adds an endpoint and mints its secret.
func (s *Server) handleWebhookSave(w http.ResponseWriter, r *http.Request) {
	p, ok := s.integrationWriter(w, r)
	if !ok {
		return
	}
	if s.Integrations.Webhooks == nil || s.Integrations.UpdateWebhooks == nil {
		s.intRedirect(w, r, "", "webhooks are not wired up in this build")
		return
	}
	target := strings.TrimSpace(r.FormValue("url"))
	e := webhook.Endpoint{URL: target, Note: strings.TrimSpace(r.FormValue("note"))}
	for _, t := range strings.Split(r.FormValue("types"), ",") {
		if t = strings.TrimSpace(t); t != "" {
			e.Types = append(e.Types, t)
		}
	}
	// The rule `quilzo webhook add` holds an endpoint to (webhook.Check),
	// http refused among the rest. This screen checked only that the
	// address began with https://, so it stored an address with a password
	// in it, an address inside the network and a subscription to an event
	// that is never sent, and showed each as added with a key, though
	// nothing could ever be delivered to it.
	if err := webhook.Check(target, e.Types); err != nil {
		s.intRedirect(w, r, "", err.Error())
		return
	}
	secret, err := webhook.NewSecret()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	e.Secret = secret
	if err := s.Integrations.UpdateWebhooks(func(endpoints []webhook.Endpoint) ([]webhook.Endpoint, error) {
		for _, x := range endpoints {
			if x.URL == target {
				return nil, errAlreadyRegistered
			}
		}
		return append(endpoints, e), nil
	}); err != nil {
		if errors.Is(err, errAlreadyRegistered) {
			s.intRedirect(w, r, "", webhook.LogForm(target)+" is already registered")
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// The host and a reference, never the address (webhook.LogForm): its
	// path or query can be a credential, and the log is read by people who
	// may not see this screen and forwarded to systems that are not this
	// one.
	s.auditPub(p, "webhook.add", "/", map[string]string{"url": webhook.LogForm(target),
		"endpoint_ref": webhook.Ref(e), "types": strings.Join(e.Types, ",")})

	// Rendered, not redirected. Every other write on this screen ends in a
	// redirect so a refresh does not repeat it, and this one deliberately does
	// not: the secret would have to travel in the query string, which is the
	// same mistake the sign-in form used to make. A credential in a URL is a
	// credential in the browser's history, the server's access log and the
	// Referer of every outbound link, and none of those are places anybody
	// thinks to clear.
	s.render(w, r, "secret.html", map[string]any{
		"Title": "Endpoint added", "Principal": p,
		"URL": target, "Secret": secret,
	})
}

// handleWebhookRemove deletes an endpoint, or turns one off.
func (s *Server) handleWebhookRemove(w http.ResponseWriter, r *http.Request) {
	p, ok := s.integrationWriter(w, r)
	if !ok {
		return
	}
	if s.Integrations.Webhooks == nil || s.Integrations.UpdateWebhooks == nil {
		s.intRedirect(w, r, "", "webhooks are not wired up in this build")
		return
	}
	target := r.FormValue("url")
	// Disabling keeps the configuration. Turning an endpoint off during an
	// incident should not mean retyping the URL and rotating the secret
	// afterwards, which is what makes people leave it on instead.
	disable := r.FormValue("disable") != ""

	var changed webhook.Endpoint
	err := s.Integrations.UpdateWebhooks(func(endpoints []webhook.Endpoint) ([]webhook.Endpoint, error) {
		kept := make([]webhook.Endpoint, 0, len(endpoints))
		found := false
		for _, e := range endpoints {
			if e.URL != target {
				kept = append(kept, e)
				continue
			}
			found, changed = true, e
			if disable {
				e.Disabled = !e.Disabled
				kept = append(kept, e)
			}
		}
		if !found {
			return nil, errNoEndpoint
		}
		return kept, nil
	})
	// The messages name the endpoint by its host, as the log does. They
	// travel in a redirect, into the browser's history and the access log,
	// and carried the whole address there, path and query and all.
	where := webhook.LogForm(target)
	if errors.Is(err, errNoEndpoint) {
		s.intRedirect(w, r, "", "there is no endpoint "+where)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	action, msg := "webhook.remove", "removed "+where
	if disable {
		action, msg = "webhook.toggle", "toggled "+where
	}
	// As webhook.add records it, so the endpoint's records line up by
	// endpoint_ref.
	s.auditPub(p, action, "/", map[string]string{"url": where, "endpoint_ref": webhook.Ref(changed)})
	s.intRedirect(w, r, msg, "")
}

// handleExtensionSave registers a sandboxed process.
func (s *Server) handleExtensionSave(w http.ResponseWriter, r *http.Request) {
	p, ok := s.integrationWriter(w, r)
	if !ok {
		return
	}
	if s.Integrations.Extensions == nil || s.Integrations.SaveExtensions == nil {
		s.intRedirect(w, r, "", "extensions are not wired up in this build")
		return
	}
	m := ext.Manifest{
		Name:        strings.TrimSpace(r.FormValue("name")),
		Version:     strings.TrimSpace(r.FormValue("version")),
		Description: strings.TrimSpace(r.FormValue("description")),
		// Optional is a decision with consequences, so it is a box somebody
		// ticks rather than a default. An extension registered to validate
		// content exists to refuse some of it: if it crashes, nothing
		// validated that page, and continuing anyway records a check that did
		// not happen.
		Optional: r.FormValue("optional") != "",
	}
	for _, part := range strings.Fields(r.FormValue("command")) {
		m.Command = append(m.Command, part)
	}
	for _, h := range r.Form["hooks"] {
		m.Hooks = append(m.Hooks, ext.Hook(h))
	}
	// Fields are what it is sent, and empty means none rather than all. An
	// extension that gets everything by default is one that sees the
	// unpublished legal review because somebody added a field last Tuesday.
	for _, f := range strings.Split(r.FormValue("fields"), ",") {
		if f = strings.TrimSpace(f); f != "" {
			m.Fields = append(m.Fields, f)
		}
	}

	// Pinned at registration. The binary that runs is the binary that was
	// reviewed; without a pin, replacing the file on disk replaces the code
	// with no record and no signal.
	if len(m.Command) > 0 && s.Integrations.Pin != nil {
		if sum, err := s.Integrations.Pin(m.Command[0]); err == nil {
			m.SHA256 = sum
		} else {
			s.intRedirect(w, r, "", fmt.Sprintf(
				"cannot hash %s, so it cannot be pinned: %v", m.Command[0], err))
			return
		}
	}
	if err := m.Validate(); err != nil {
		s.intRedirect(w, r, "", err.Error())
		return
	}

	exts, err := s.Integrations.Extensions()
	if err != nil {
		s.intRedirect(w, r, "", err.Error())
		return
	}
	replaced := false
	for i := range exts {
		if exts[i].Name == m.Name {
			exts[i], replaced = m, true
			break
		}
	}
	if !replaced {
		exts = append(exts, m)
	}
	if err := s.Integrations.SaveExtensions(exts); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.auditPub(p, "ext.add", "/", map[string]string{"extension": m.Name,
		"sha256": shortHash(m.SHA256), "optional": fmt.Sprint(m.Optional)})
	s.intRedirect(w, r, "registered "+m.Name+", pinned to "+shortHash(m.SHA256), "")
}

func (s *Server) handleExtensionRemove(w http.ResponseWriter, r *http.Request) {
	p, ok := s.integrationWriter(w, r)
	if !ok {
		return
	}
	if s.Integrations.Extensions == nil || s.Integrations.SaveExtensions == nil {
		s.intRedirect(w, r, "", "extensions are not wired up in this build")
		return
	}
	exts, err := s.Integrations.Extensions()
	if err != nil {
		s.intRedirect(w, r, "", err.Error())
		return
	}
	name := r.FormValue("name")
	kept := make([]ext.Manifest, 0, len(exts))
	for _, m := range exts {
		if m.Name != name {
			kept = append(kept, m)
		}
	}
	if len(kept) == len(exts) {
		s.intRedirect(w, r, "", "there is no extension "+name)
		return
	}
	if err := s.Integrations.SaveExtensions(kept); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.auditPub(p, "ext.remove", "/", map[string]string{"extension": name})
	s.intRedirect(w, r, "removed "+name, "")
}

// handleSIEMExport writes the audit log in a format a SIEM ingests.
//
// It answers as a download rather than rendering into the page. The export
// carries an integrity envelope over the events it contains, and a copy that
// went through a browser's rendering is a copy whose bytes nobody can verify.
//
// It did not carry it. The envelope was computed and thrown away, and the
// download held the events alone, while the page promised the receiver could
// check nothing was added or dropped. Asked for, as the form asks by default,
// the download is a zip of the export and envelope.json, the same envelope
// `quilzo siem --envelope` writes; not asked for, it is the export alone, as
// it always was.
func (s *Server) handleSIEMExport(w http.ResponseWriter, r *http.Request) {
	p, ok := s.integrationWriter(w, r)
	if !ok {
		return
	}
	if s.Integrations.Events == nil {
		s.intRedirect(w, r, "", "this build has no access to the audit log")
		return
	}
	events, err := s.Integrations.Events()
	if err != nil {
		s.intRedirect(w, r, "", err.Error())
		return
	}
	format := siem.Format(r.FormValue("format"))
	// Asking for identifiers is recorded, as asked. It cannot recover what the
	// log never stored in the clear: a log kept with a key, which is every
	// log this program keeps, exports the same pseudonyms either way.
	reveal := r.FormValue("reveal") != ""
	withEnvelope := r.FormValue("envelope") != ""

	// Through the one export of the log, and recorded as every export of
	// it is, as auditlog.export with the detail the command line records
	// (siem.ExportRecorded). It was siem.export with the format, the count
	// and revealed, so a rule or a filter for auditlog.export missed every
	// export made here, and the range it covered was not recorded at all.
	// The record is written once the download is made, below.
	now := time.Now()
	var detail map[string]string
	res, err := siem.ExportRecorded(format, events, siem.Options{Reveal: reveal}, now,
		func(d map[string]string) { detail = d })
	if err != nil {
		s.intRedirect(w, r, "", err.Error())
		return
	}
	name := fmt.Sprintf("audit-%s.log", format)
	body, kind := []byte(res.Body), "application/octet-stream"
	if withEnvelope {
		if body, err = envelopeZip(name, res, now); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		name, kind = fmt.Sprintf("audit-%s.zip", format), "application/zip"
	}
	// What happened, as the command line records it, and what the screen
	// adds to it. "revealed" said true for every export the box was ticked
	// for, of a log holding nothing but pseudonyms: it is kept, and is now
	// whether identifiers left in the clear; the request is
	// identifiers_requested.
	detail["revealed"] = fmt.Sprint(!res.Chain.Pseudonymous)
	detail["envelope"] = fmt.Sprint(withEnvelope)
	s.auditPub(p, "auditlog.export", "/", detail)

	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(body)
}

// envelopeZip is an export and its envelope in one download: the export as it
// was rendered, and envelope.json as `quilzo siem --envelope` writes it.
func envelopeZip(name string, res *siem.Result, now time.Time) ([]byte, error) {
	env, err := json.MarshalIndent(res.Chain, "", "  ")
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, f := range []struct {
		name string
		body []byte
	}{{name, []byte(res.Body)}, {"envelope.json", append(env, '\n')}} {
		fw, err := z.CreateHeader(&zip.FileHeader{Name: f.name, Method: zip.Deflate, Modified: now})
		if err != nil {
			return nil, err
		}
		if _, err := fw.Write(f.body); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *Server) integrationWriter(w http.ResponseWriter, r *http.Request) (principal, bool) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return principal{}, false
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return principal{}, false
	}
	if !s.can(w, r, p, auth.ActGrant, "/") {
		return principal{}, false
	}
	if s.Integrations == nil {
		s.unwired(w, r, p, "Integrations",
			"webhooks, extensions and log forwarding")
		return principal{}, false
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return principal{}, false
	}
	return p, true
}

func (s *Server) intRedirect(w http.ResponseWriter, r *http.Request, msg, errMsg string) {
	u := "/integrations"
	switch {
	case errMsg != "":
		u += "?e=" + url.QueryEscape(errMsg)
	case msg != "":
		u += "?m=" + url.QueryEscape(msg)
	}
	http.Redirect(w, r, u, http.StatusSeeOther)
}
