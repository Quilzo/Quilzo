// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package oauthas

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
)

// approved is a code the person has just agreed to, ready to redeem.
func (r *rig) approved(t *testing.T) url.Values {
	t.Helper()
	verifier, challenge := pkce()
	req, err := r.Parse(context.Background(), authQuery(challenge))
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.Hold(req, "dana")
	if err != nil {
		t.Fatal(err)
	}
	taken, err := r.Take(p.ID, "dana")
	if err != nil {
		t.Fatal(err)
	}
	to, err := r.Approve(taken, req.Scopes, true)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(to)
	return url.Values{"grant_type": {"authorization_code"}, "code": {u.Query().Get("code")}, "client_id": {appID},
		"redirect_uri": {"https://app.example.com/callback"}, "code_verifier": {verifier}}
}

// A code that comes twice ends what it was given for (RFC 6749 section
// 4.1.2), and that holds when the second comes while the first is still
// being answered, when there is no connection yet to end.
func TestACodeThatComesTwiceAtOnceConnectsNothing(t *testing.T) {
	r := newRig(t)
	form := r.approved(t)
	second := 0
	r.Admit = func(Grant, time.Time) error {
		if second == 0 {
			second, _ = r.post(t, r.Token, form)
		}
		return nil
	}
	first, out := r.post(t, r.Token, form)
	if second != 400 {
		t.Fatalf("the second use of the code was answered %d", second)
	}
	grants, err := r.Store.Grants()
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range grants {
		if g.Live(r.clock) {
			t.Errorf("a code used twice left connection %s in force; the first use got %d %v", g.ID, first, out)
		}
	}
}

// endingTokens ends the connection while its access token is being made.
type endingTokens struct {
	*fakeTokens
	before func(Grant)
}

func (e endingTokens) Issue(g Grant, role auth.Role, ttl time.Duration, now time.Time) (string, error) {
	e.before(g)
	return e.fakeTokens.Issue(g, role, ttl, now)
}

// A connection ended at the moment it is made leaves no token behind. The
// token was issued once the connection was kept, so an administrator who
// ended it in between took back the tokens it had, which were none, and the
// app's worked for an hour.
func TestAConnectionEndedAsItIsMadeLeavesNoToken(t *testing.T) {
	r := newRig(t)
	r.Record = func(string, string, map[string]string) {}
	ended := make(chan error, 1)
	r.Tokens = endingTokens{r.toks, func(g Grant) {
		go func() {
			err := r.End(g.ID, "sam", "removed")
			for range 2000 {
				if err == nil {
					break
				}
				time.Sleep(time.Millisecond)
				err = r.End(g.ID, "sam", "removed")
			}
			ended <- err
		}()
		// Long enough for an end that waits for nothing to be done.
		select {
		case err := <-ended:
			ended <- err
		case <-time.After(300 * time.Millisecond):
		}
		if r.toks.revoked[g.ID] {
			t.Errorf("connection %s was ended before the token it is about to be given was made", g.ID)
		}
	}}
	if code, out := r.post(t, r.Token, r.approved(t)); code != 200 {
		t.Fatalf("redeem: %d %v", code, out)
	}
	if err := <-ended; err != nil {
		t.Fatal(err)
	}
}
