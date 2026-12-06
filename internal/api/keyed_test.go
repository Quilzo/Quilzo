// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/idempotency"
)

// samplesCount is how many records samples holds.
func samplesCount(t *testing.T, srv *Server, tok string) int {
	t.Helper()
	w := req(t, srv, "GET", "/api/v1/records/samples", tok, nil, nil)
	var out struct {
		Total int `json:"total"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	return out.Total
}

// A record POSTed with an Idempotency-Key, and POSTed again because the
// first answer was lost, is made once: the second is the first answer,
// saying so. Without a key, each POST makes one.
func TestARecordPostedAgainWithItsKeyIsMadeOnce(t *testing.T) {
	srv, tok := recordStore(t)
	srv.Once = &idempotency.Store{Dir: t.TempDir()}
	key := map[string]string{"Idempotency-Key": "8e03978e-40d5-43e8-bc93-6894a57f9324"}
	first := req(t, srv, "POST", "/api/v1/records/samples", tok, map[string]any{"name": "order 1"}, key)
	if first.Code != http.StatusCreated || first.Header().Get(ReplayedHeader) != "" {
		t.Fatalf("%d %s", first.Code, first.Body)
	}
	again := req(t, srv, "POST", "/api/v1/records/samples", tok, map[string]any{"name": "order 1"}, key)
	if again.Code != http.StatusCreated || again.Body.String() != first.Body.String() ||
		again.Header().Get(ReplayedHeader) != "true" || again.Header().Get("Content-Type") != first.Header().Get("Content-Type") {
		t.Fatalf("sent again: %d %s %v", again.Code, again.Body, again.Header())
	}
	if n := samplesCount(t, srv, tok); n != 1 {
		t.Fatalf("%d records", n)
	}
	// The same key with another request is refused, and makes nothing.
	other := req(t, srv, "POST", "/api/v1/records/samples", tok, map[string]any{"name": "order 2"}, key)
	if other.Code != http.StatusUnprocessableEntity || !strings.Contains(other.Body.String(), "new key") {
		t.Fatalf("another request under the key: %d %s", other.Code, other.Body)
	}
	// Without a key, as before.
	req(t, srv, "POST", "/api/v1/records/samples", tok, map[string]any{"name": "order 3"}, nil)
	req(t, srv, "POST", "/api/v1/records/samples", tok, map[string]any{"name": "order 3"}, nil)
	if n := samplesCount(t, srv, tok); n != 3 {
		t.Fatalf("%d records", n)
	}
}

// A key is its caller's; what was refused is not kept, so the key may be
// sent again once the request is put right; one whose first request did
// not finish is answered 409; and a server that keeps no keys says so
// rather than do the request again each time.
func TestAKeyIsTheCallersAndARefusalIsNotKept(t *testing.T) {
	srv, tok := recordStore(t)
	srv.Once = &idempotency.Store{Dir: t.TempDir()}
	if err := srv.Policy.Grant(auth.Binding{Principal: "second", Role: auth.RoleAuthor,
		Resource: auth.DataResource("samples")}); err != nil {
		t.Fatal(err)
	}
	tok2, _, err := srv.Tokens.Issue("s", "second", auth.RoleAuthor, "/", time.Hour, auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	key := map[string]string{"Idempotency-Key": `"k-1"`}
	req(t, srv, "POST", "/api/v1/records/samples", tok, map[string]any{"name": "a"}, key)
	if w := req(t, srv, "POST", "/api/v1/records/samples", tok2, map[string]any{"name": "a"}, key); w.Code != http.StatusCreated ||
		w.Header().Get(ReplayedHeader) != "" {
		t.Fatalf("another caller's key answered %d %v", w.Code, w.Header())
	}

	refusedKey := map[string]string{"Idempotency-Key": "k-2"}
	if w := req(t, srv, "POST", "/api/v1/records/samples", tok, []any{"not", "a", "record"}, refusedKey); w.Code < 400 {
		t.Fatalf("a list as a record answered %d", w.Code)
	}
	if w := req(t, srv, "POST", "/api/v1/records/samples", tok, map[string]any{"name": "b"}, refusedKey); w.Code != http.StatusCreated {
		t.Fatalf("the key of a refused request, put right: %d %s", w.Code, w.Body)
	}

	// The server stopped while the first was being done.
	body, _ := json.Marshal(map[string]any{"name": "c"})
	digest := idempotency.Digest([]byte("POST"), []byte("/api/v1/records/samples"), nil, nil, body)
	func() {
		defer func() { recover() }()
		srv.Once.Do("rest:keeper", "k-3", digest, func() (idempotency.Answer, bool, error) { panic("stopped") })
	}()
	w := req(t, srv, "POST", "/api/v1/records/samples", tok, map[string]any{"name": "c"}, map[string]string{"Idempotency-Key": "k-3"})
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "may have been done") {
		t.Fatalf("a key whose request did not finish: %d %s", w.Code, w.Body)
	}
	if w := req(t, srv, "POST", "/api/v1/records/samples", tok, map[string]any{"name": "d"}, map[string]string{"Idempotency-Key": "a b"}); w.Code != http.StatusBadRequest {
		t.Fatalf("a key with a space answered %d", w.Code)
	}

	srv.Once = nil
	if w := req(t, srv, "POST", "/api/v1/records/samples", tok, map[string]any{"name": "e"}, map[string]string{"Idempotency-Key": "k-4"}); w.Code != http.StatusBadRequest ||
		!strings.Contains(w.Body.String(), "keeps no idempotency keys") {
		t.Fatalf("a server keeping no keys: %d %s", w.Code, w.Body)
	}
	// A PUT needs no key, and is not held to one.
	if !keyedMethods["POST"] || !keyedMethods["PATCH"] || keyedMethods["PUT"] || keyedMethods["DELETE"] {
		t.Fatal(errors.New("the keyed methods changed"))
	}
}

// The API's description says every POST and PATCH takes the key.
func TestTheDescriptionSaysWhatTakesAKey(t *testing.T) {
	paths := OpenAPI()["paths"].(map[string]any)
	o := paths["/api/v1/records/{collection}"].(map[string]any)["post"].(map[string]any)
	found := false
	for _, p := range o["parameters"].([]any) {
		if p.(map[string]any)["name"] == "Idempotency-Key" {
			found = true
		}
	}
	if !found {
		t.Fatal("POST to a collection does not say it takes an Idempotency-Key")
	}
	if g, ok := paths["/api/v1/records/{collection}/{id}"].(map[string]any)["get"].(map[string]any); ok {
		for _, p := range g["parameters"].([]any) {
			if p.(map[string]any)["name"] == "Idempotency-Key" {
				t.Fatal("a GET says it takes a key")
			}
		}
	}
}
