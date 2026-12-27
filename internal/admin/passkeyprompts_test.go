// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/webauthn"
)

// Starting a sign-in needs no credential, so how many may wait is bounded,
// from one address and from all of them: a loop of starts filled the
// memory and slowed every sign-in after it.
func TestSignInsWaitingAreBounded(t *testing.T) {
	srv := &Server{Passkeys: &Passkeys{}}
	start := func(from string) int {
		r := httptest.NewRequest(http.MethodPost, "https://"+testHost+"/signin/passkey/challenge", nil)
		r.RemoteAddr = from
		w := httptest.NewRecorder()
		srv.handlePasskeySignInChallenge(w, r)
		return w.Code
	}
	for i := 0; i < 3*maxPromptsFrom; i++ {
		start("192.0.2.1:4000")
	}
	if held := len(srv.Passkeys.challenges); held > maxPromptsFrom {
		t.Errorf("one address holds %d sign-ins, past the bound of %d", held, maxPromptsFrom)
	}
	if code := start("192.0.2.1:4000"); code != http.StatusTooManyRequests {
		t.Errorf("an address past its bound was answered %d", code)
	}
	if code := start("192.0.2.2:4000"); code != http.StatusOK {
		t.Errorf("somebody at another address could not start: %d", code)
	}
	for i := 0; len(srv.Passkeys.challenges) < maxPrompts && i < maxPrompts; i++ {
		start(fmt.Sprintf("10.%d.%d.%d:1", i>>16&255, i>>8&255, i&255))
	}
	if code := start("198.51.100.9:1"); code != http.StatusTooManyRequests {
		t.Errorf("a start past the bound for everybody was answered %d", code)
	}
	// Somebody already known is not shut out by strangers.
	if _, err := srv.Passkeys.issueChallenge("dana", "", time.Now()); err != nil {
		t.Errorf("adding a passkey: %v", err)
	}
	// Used and ended ones are let go of, with the count of them.
	later := time.Now().Add(webauthn.ChallengeLifetime + time.Second)
	v, err := srv.Passkeys.issueChallenge("", "192.0.2.1", later)
	if err != nil {
		t.Fatalf("after the others ended: %v", err)
	}
	if _, ok := srv.Passkeys.takeChallenge(v, later); !ok {
		t.Fatal("a fresh one was refused")
	}
	if len(srv.Passkeys.challenges) != 0 || len(srv.Passkeys.waiting) != 0 {
		t.Errorf("%d sign-ins and %d counts are left", len(srv.Passkeys.challenges), len(srv.Passkeys.waiting))
	}
}
