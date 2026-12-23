// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/waiting"
)

// heldCalls wires held calls to the screen and keeps what was decided.
type heldCalls struct {
	held               []waiting.Held
	approved, declined []string
	proofs             []approval.Proof
}

func wireHeld(srv *Server, held ...waiting.Held) *heldCalls {
	c := &heldCalls{held: held}
	srv.Integrations = &Integrations{
		Held: func() ([]waiting.Held, error) { return c.held, nil },
		Approve: func(id string, person approval.Person, proof approval.Proof, by Actor) error {
			c.approved = append(c.approved, id+" "+person.Name+" "+by.Name)
			c.proofs = append(c.proofs, proof)
			return nil
		},
		Decline: func(id string, by Actor) error {
			c.declined = append(c.declined, id+" "+by.Name)
			return nil
		},
	}
	return c
}

// A call held at the gateway is read whole on a page of its own, by whoever
// may approve, not only whoever may change the integrations, and approved
// with their passkey over the hash of exactly that call.
//
// It was a table on Integrations, which takes the grant permission, and
// Approvals linked it to an address that answered only a POST, so a person
// who held approve could not reach it; its arguments were cut at 4000
// characters, and a click approved whatever came back under its ID.
func TestAHeldCallIsReadWholeAndApprovedOverItsHash(t *testing.T) {
	srv, _ := setup(t)
	srv.Passkeys = &Passkeys{}
	long := strings.Repeat("a", 5000) + "-THE-END"
	args, _ := json.Marshal(map[string]any{"title": "Printer on fire", "body": long})
	call := waiting.Held{ID: "gq_0123456789ab", Integration: "tracker", Tool: "create_issue", For: "rae",
		App: "https://app.example.com/meta", Asked: time.Now().Add(-time.Minute), Args: args}
	theirs := waiting.Held{ID: "gq_ba9876543210", Integration: "tracker", Tool: "create_issue", For: "lee",
		Asked: time.Now(), Args: []byte(`{"title":"mine"}`)}
	c := wireHeld(srv, call, theirs)
	if err := srv.Policy.Grant(auth.Binding{Principal: "lee", Permission: auth.ActApprove, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	if err := srv.Policy.Grant(auth.Binding{Principal: "lee", Role: auth.RoleReader, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	lee, _, err := srv.Tokens.IssueSession("lee", "lee", auth.RoleReader, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	d, err := waiting.HeldDecision(call)
	if err != nil {
		t.Fatal(err)
	}
	hash := string(d.Digest())

	page := get(t, srv, "/integrations/held", lee)
	body := page.Body.String()
	if page.Code != http.StatusOK {
		t.Fatalf("the page of held calls answered %d to a person who may approve\n%s", page.Code, firstLines(body, 30))
	}
	whole(t, body)
	for _, want := range []string{"create_issue", "Printer on fire", "-THE-END", "through https://app.example.com/meta",
		`title="` + hash + `"`, "Let it through with my passkey"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page of held calls lacks %q", want)
		}
	}
	if strings.Contains(body, "gq_ba9876543210") {
		t.Error("a call held for lee was offered to lee to decide")
	}
	if csp := page.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'nonce-") {
		t.Errorf("the page's policy does not let its ceremony run: %s", csp)
	}
	if w := get(t, srv, "/integrations", lee); w.Code != http.StatusForbidden {
		t.Errorf("Integrations answered %d to somebody who may not grant", w.Code)
	}
	if ap := get(t, srv, "/approvals", lee).Body.String(); !strings.Contains(ap, `href="/integrations/held#gq_0123456789ab"`) {
		t.Error("Approvals does not link the held call to where it is decided")
	}

	// With the script off, no passkey signs anything: the console's way is
	// given, with the hash, and nothing is approved.
	off := postFormAuth(t, srv, lee, "/integrations/held", url.Values{"id": {call.ID}, "decision": {"approve"}})
	if off.Code != http.StatusUnprocessableEntity || !strings.Contains(off.Body.String(),
		"quilzo integrations approve gq_0123456789ab --surface "+hash) || len(c.approved) != 0 {
		t.Fatalf("approving with the script off answered %d, approved %v\n%s", off.Code, c.approved, firstLines(off.Body.String(), 20))
	}

	key := newFake(t, "lee-key")
	key.register(t, srv, lee)
	start := decodeBody(t, postJSON(t, srv, "/integrations/held/challenge?id="+call.ID, lee, nil))
	challenge, _ := start["challenge"].(string)
	purpose, of, err := approval.ChallengeFor(challenge)
	if err != nil || purpose != approval.ForDecision || string(of) != hash {
		t.Fatalf("the challenge is not over the call's hash: %v %v %v", purpose, of, err)
	}
	if w := postJSON(t, srv, "/integrations/held/challenge?id=gq_ba9876543210", lee, nil); w.Code == http.StatusOK {
		t.Error("lee was given a challenge for a call held for lee")
	}
	w := postJSON(t, srv, "/integrations/held/approve?id="+call.ID, lee, key.assert(t, challenge))
	if w.Code != http.StatusOK {
		t.Fatalf("the approval answered %d: %s", w.Code, w.Body.String())
	}
	done := decodeBody(t, w)
	if len(c.approved) != 1 || c.approved[0] != "gq_0123456789ab lee lee" || c.proofs[0].Passkey == nil ||
		c.proofs[0].Passkey.Challenge != challenge || done["surface"] != hash {
		t.Fatalf("approved %v with %+v, answered %v", c.approved, c.proofs, done)
	}
	if next, _ := done["next"].(string); !strings.HasPrefix(next, "/integrations/held?") {
		t.Errorf("after approving, the page goes to %q", next)
	}

	// Declining needs no hash.
	if code, loc := postFormLoc(t, srv, lee, "/integrations/held", url.Values{"id": {call.ID}, "decision": {"decline"}}); code != http.StatusSeeOther ||
		len(c.declined) != 1 || c.declined[0] != "gq_0123456789ab lee" || !strings.Contains(loc, "m=") {
		t.Fatalf("declining answered %d to %s, declined %v", code, loc, c.declined)
	}
	if code, _ := postFormLoc(t, srv, lee, "/integrations/held", url.Values{"id": {"../x"}, "decision": {"decline"}}); code != http.StatusSeeOther || len(c.declined) != 1 {
		t.Errorf("a malformed id was declined: %v", c.declined)
	}
}

// A call held for what it says is shown with what was found, beside its
// arguments, so the person deciding reads why it waits.
func TestAGatewayCallHeldForItsWordsShowsWhy(t *testing.T) {
	srv, token := setup(t)
	wireHeld(srv, waiting.Held{ID: "gq_0123456789ab", Integration: "social", Tool: "post_update", For: "rae",
		Args: []byte(`{"text":"Every order guaranteed"}`), Asked: time.Now(),
		Why: `the brand rules hold it: text: "guaranteed", a guarantee is a promise somebody has to honour`})
	for _, path := range []string{"/integrations", "/integrations/held"} {
		body := get(t, srv, path, token).Body.String()
		if !strings.Contains(body, "the brand rules hold it: text: &#34;guaranteed&#34;") || !strings.Contains(body, "Every order guaranteed") {
			t.Errorf("%s does not say what the brand rules found beside the call", path)
		}
	}
}

// A call kept from before its arguments were kept whole cannot be shown
// whole, so it is not offered to approve, only to decline.
func TestAHeldCallNotKeptWholeIsOnlyDeclined(t *testing.T) {
	srv, token := setup(t)
	srv.Passkeys = &Passkeys{}
	wireHeld(srv, waiting.Held{ID: "gq_0123456789ab", Integration: "tracker", Tool: "create_issue", For: "rae", Asked: time.Now()})
	body := get(t, srv, "/integrations/held", token).Body.String()
	if strings.Contains(body, "Let it through") || !strings.Contains(body, "was not kept whole") || !strings.Contains(body, "Decline") {
		t.Errorf("a call not kept whole was offered to approve\n%s", firstLines(body, 40))
	}
	if w := postJSON(t, srv, "/integrations/held/challenge?id=gq_0123456789ab", token, nil); w.Code == http.StatusOK {
		t.Error("a call not kept whole was given a challenge")
	}
}

// A call an AI system that runs elsewhere made is shown as that system's,
// with the rule that put it to a person, and approved like any other.
func TestAHeldCallOfASystemElsewhereIsShownWithItsRule(t *testing.T) {
	srv, token := setup(t)
	srv.Passkeys = &Passkeys{}
	wireHeld(srv, waiting.Held{ID: "gq_0123456789ab", System: "helpdesk", Tool: "refund", For: "rae", App: "hd-agent",
		Asked: time.Now(), Args: []byte(`{"amount":900}`), Rules: []string{"the rule cap (refund: amount is at most 500) does not hold: amount is 900"}})
	body := get(t, srv, "/integrations/held", token).Body.String()
	whole(t, body)
	for _, want := range []string{"<code>refund</code> by the AI system helpdesk</h2>", "through hd-agent",
		"</strong> the rule cap (refund: amount is at most 500) does not hold: amount is 900.", "Let it through with my passkey"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if body := get(t, srv, "/integrations", token).Body.String(); !strings.Contains(body, "</code> by the AI system helpdesk</a>") ||
		!strings.Contains(body, "amount is 900") {
		t.Error("Integrations does not say whose call it is and why it waits")
	}
}
