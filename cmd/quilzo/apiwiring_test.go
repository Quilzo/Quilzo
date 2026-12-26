// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"strings"
	"testing"
)

// The API mounted inside the admin is wired like the one that stands alone.
//
// It was not. `quilzo site` gave its API server a Throttle, a ReloadTokens and
// an OnAuthFailure; `quilzo serve` gave it none of the three, and every
// throttle call in internal/api is guarded by `if s.Throttle != nil`. So the
// bearer endpoint under `quilzo serve` had no failed-authentication limit at
// all — tokens spent against it at line rate, uncounted, undelayed, no alert —
// while the same guesses against the admin's own screens were refused after
// five. Measured against the running server: twelve bad bearer tokens, twelve
// 401s.
//
// With ReloadTokens nil a token revoked in another process also kept
// authenticating there until an admin request happened to reload the store.
//
// A source check rather than a request, because the wiring is the defect: the
// handler behaves correctly when it is given the parts, and the parts were not
// given.
func TestTheEmbeddedAPIIsWiredLikeTheStandaloneOne(t *testing.T) {
	body, err := os.ReadFile("serve.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(body)
	start := strings.Index(src, "apiSrv := &api.Server{")
	if start < 0 {
		t.Fatal("no API server is constructed in serve.go")
	}
	block := src[start:]
	if end := strings.Index(block, "\n\tsrv.API = "); end > 0 {
		block = block[:end]
	}

	for _, want := range []struct{ field, why string }{
		{"Throttle:", "so a failed bearer authentication is counted and " +
			"delayed, the way one against the admin's own screens is"},
		{"ReloadTokens:", "so a token revoked in another process stops " +
			"working here without waiting for something else to reload"},
		{"OnAuthFailure", "so crossing the failure threshold is recorded " +
			"rather than reached in silence"},
	} {
		if !strings.Contains(block, want.field) &&
			!strings.Contains(src[start:], "apiSrv."+strings.TrimSuffix(want.field, ":")) {
			t.Errorf("the API mounted in the admin has no %s — %s",
				want.field, want.why)
		}
	}

	// And the limiter is the admin's own, not a second one: an attacker who
	// finds one door throttled must not get a fresh allowance at the other.
	if !strings.Contains(block, "Throttle:     srv.Throttle") &&
		!strings.Contains(block, "Throttle: srv.Throttle") {
		t.Error("the API has a limiter of its own rather than sharing the " +
			"admin's, so failures against the two surfaces are counted apart")
	}
}

// Both content APIs re-read the access rules, as they re-read the tokens.
//
// Neither did. Each was given the policy loaded when the server started and
// evaluated it for as long as the server ran. Found on the reference stack:
// a reader granted while the admin ran was refused by /api/v1 ("no binding
// gives chk-f4 any role on /") while /mcp served it, and a revoked grant kept
// reading pages there 15 s after the command line refused it.
func TestBothContentAPIsRereadThePolicy(t *testing.T) {
	for _, file := range []string{"serve.go", "siteapi.go"} {
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		src := string(body)
		start := strings.Index(src, "apiSrv := &api.Server{")
		if start < 0 {
			t.Fatalf("no API server is constructed in %s", file)
		}
		block := src[start:]
		if end := strings.Index(block, "\n\t}\n"); end > 0 {
			block = block[:end]
		}
		if !strings.Contains(block, "ReloadPolicy:") {
			t.Errorf("the API in %s has no ReloadPolicy, so a grant or a revocation "+
				"made while it runs is not seen there until it restarts", file)
		}
	}
}

// The admin's doors that take a token without saving the store record its
// use.
//
// None did. Authenticating sets a token's last use in the memory of the
// process that checked it, and only the command line and the app-connection
// paths wrote the store back, so a token used every day at /api/v1 or /mcp
// was listed as used "never" by `token list`, and `token stale` offered it
// for revocation. Found on the reference stack: two tokens used three times
// each, one at each door, both "never".
//
// The admin's only: the public site's API runs confined and never writes
// the store's tokens (siteconfine.go).
func TestTheAdminsDoorsRecordATokensUse(t *testing.T) {
	body, err := os.ReadFile("serve.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(body)
	start := strings.Index(src, "apiSrv := &api.Server{")
	if start < 0 {
		t.Fatal("no API server is constructed in serve.go")
	}
	block := src[start:]
	if end := strings.Index(block, "\n\t}\n"); end > 0 {
		block = block[:end]
	}
	if !strings.Contains(block, "OnTokenUsed:") {
		t.Error("the admin's /api/v1 does not record a token's use")
	}
	if !strings.Contains(src, "srv.OnTokenUsed = ") {
		t.Error("the admin's /mcp does not record a token's use")
	}
}

// The admin's API, the one that writes records, records a deletion as one.
//
// It recorded it through OnWrite: api.write for the record, with no commit,
// which is what it recorded for the write that made the record, so nothing
// in the log said a record had been deleted. internal/api tells a deletion
// to OnDelete, and to OnWrite only where a host has no OnDelete.
func TestTheAdminsAPIRecordsADeletionAsOne(t *testing.T) {
	body, err := os.ReadFile("serve.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(body)
	start := strings.Index(src, "apiSrv := &api.Server{")
	if start < 0 {
		t.Fatal("no API server is constructed in serve.go")
	}
	block := src[start:]
	if end := strings.Index(block, "\n\t}\n"); end > 0 {
		block = block[:end]
	}
	if !strings.Contains(block, "OnDelete:") || !strings.Contains(block, `"api.delete"`) {
		t.Error("the admin's /api/v1 records a deleted record as a write, " +
			"with no word of the deletion")
	}
}
