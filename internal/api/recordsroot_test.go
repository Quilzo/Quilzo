// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// A page named where the records are is refused as the caller's to fix, and
// the record it would have collided with is as it was.
//
// The store refuses it at the commit (store.CheckPageName), where it was a
// 500 "the write failed", which a client retries. Before that rule it was
// written: PUT /api/v1/pages/data/users/<shard>/<id> replaced what the
// record said, and PUT /api/v1/pages/data answered 500 on any store with a
// record in it.
func TestAPageWhereTheRecordsAreIsRefusedAs400(t *testing.T) {
	s, _, tok := setup(t)
	s.Writable = true

	draft, err := s.Store.GetCommit(s.Store.GetRef(site.RefDraft))
	if err != nil {
		t.Fatal(err)
	}
	tree, rec, err := collection.Put(s.Store, draft.Tree, "users",
		collection.Record{Fields: map[string]any{"email": "a@example.com"}}, time.Now(), nil)
	if err != nil {
		t.Fatal(err)
	}
	cid, err := s.Store.PutCommit(store.Commit{Tree: tree,
		Parents: []string{s.Store.GetRef(site.RefDraft)}, Message: "a record",
		Author: "test", At: time.Now().Unix()})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Store.SetRef(site.RefDraft, cid); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{collection.Path("users", rec.ID), "data/users/hello", "data"} {
		w := req(t, s, "PUT", "/api/v1/pages/"+name, tok,
			map[string]any{"title": "T", "email": "someone-else@example.com"},
			map[string]string{"If-None-Match": "*"})
		if w.Code != http.StatusBadRequest {
			t.Errorf("PUT %s answered %d, not 400: %s", name, w.Code, w.Body)
			continue
		}
		var e Error
		if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil ||
			!strings.Contains(e.Detail, "where the site's records are kept") ||
			!strings.Contains(e.Fix, "data/") {
			t.Errorf("PUT %s: the refusal does not say why or what to do: %s", name, w.Body)
		}
	}

	if s.Store.GetRef(site.RefDraft) != cid {
		t.Fatal("a refused page moved the draft")
	}
	got, err := collection.Get(s.Store, tree, "users", rec.ID)
	if err != nil || got.Fields["email"] != "a@example.com" {
		t.Errorf("the record is not as it was written: %+v, %v", got, err)
	}
}
