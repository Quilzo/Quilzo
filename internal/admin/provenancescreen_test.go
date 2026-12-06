// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// The Provenance screen lists pages, and records are not pages.
//
// It read the draft's tree as it stands, and a store holding records carries
// a "data" entry there beside the pages. So the screen listed "data" as an
// unrecorded page, one more than the Pages screen counts, and offered it in
// the form for marking: a record of who wrote a tree of records, which is a
// record about no page. The publish gate had been fixed for the same entry;
// this screen and its form had not.
func TestTheProvenanceScreenListsPagesAndNotRecords(t *testing.T) {
	srv, token := setup(t)
	idx := provenance.NewIndex()
	srv.LoadProvenance = func() (*provenance.Index, error) { return idx, nil }
	srv.ChangeProvenance = func(change func(*provenance.Index) error) error { return change(idx) }

	// Records beside the pages, as `quilzo records add` leaves them.
	draft := srv.Store.GetRef(site.RefDraft)
	c, err := srv.Store.GetCommit(draft)
	if err != nil {
		t.Fatal(err)
	}
	tree, _, err := collection.PutMany(srv.Store, c.Tree, "products",
		[]collection.Record{{Fields: map[string]any{"name": "A brass pen"}}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cid, err := srv.Store.PutCommit(store.Commit{Tree: tree, Parents: []string{draft},
		Message: "a record", Author: "test", At: time.Now().Unix()})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Store.SetRef(site.RefDraft, cid); err != nil {
		t.Fatal(err)
	}

	body := getPage(t, srv, "/provenance", token)
	if strings.Contains(body, `<th scope="row">data</th>`) || strings.Contains(body, `<option value="data">`) {
		t.Error("the records tree is listed as a page that needs provenance")
	}
	for _, page := range []string{"index", "about"} {
		if !strings.Contains(body, `<th scope="row">`+page+`</th>`) {
			t.Errorf("the page %q is not listed, so this passed by listing nothing", page)
		}
	}

	w := postForm(t, srv, "/provenance/set", token,
		url.Values{"page": {"data"}, "source": {"humanEdits"}}.Encode())
	if w.Code != http.StatusNotFound {
		t.Errorf("marking the records tree answered %d, want 404", w.Code)
	}
	if _, ok := idx.Get("data"); ok {
		t.Error("a provenance record was written for the records tree")
	}
	w = postForm(t, srv, "/provenance/set", token,
		url.Values{"page": {"about"}, "source": {"humanEdits"}}.Encode())
	if w.Code != http.StatusSeeOther {
		t.Errorf("marking a page answered %d, want a redirect back", w.Code)
	}
}
