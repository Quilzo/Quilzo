// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/idempotency"
)

var onceField = regexp.MustCompile(`name="once" value="([^"]+)"`)

// A new record's form names itself, so sent twice (a second click, a
// reload that sends it again) it saves one record and says so; refused, it
// may be sent again put right; and a record opened for changing is not
// named, since saving it twice writes the same record.
func TestANewRecordsFormSentTwiceSavesOne(t *testing.T) {
	srv, token, tree := stockists(t)
	srv.Once = &idempotency.Store{Dir: t.TempDir()}
	count := func() int {
		recs, _, _ := collection.List(srv.Store, *tree, "stockists", collection.Query{})
		return len(recs)
	}
	m := onceField.FindStringSubmatch(get(t, srv, "/records?c=stockists", token).Body.String())
	if m == nil {
		t.Fatal("the new record's form is not named")
	}
	form := url.Values{"collection": {"stockists"}, "id": {""}, "__typed": {"1"}, "once": {m[1]},
		"name": {"Rye"}, "slug": {"rye"}}
	if w := postForm(t, srv, "/records/save", token, form.Encode()); redirectQuery(w).Get("m") != "saved" {
		t.Fatalf("first: %d %s %s", w.Code, w.Header().Get("Location"), regexp.MustCompile(`notice bad[^<]*<[^<]*`).FindString(w.Body.String()))
	}
	q := redirectQuery(postForm(t, srv, "/records/save", token, form.Encode()))
	if !strings.Contains(q.Get("m"), "nothing was saved twice") || count() != 1 {
		t.Fatalf("sent again: %v, %d records", q, count())
	}

	// Refused, then put right and sent with the same name.
	m = onceField.FindStringSubmatch(get(t, srv, "/records?c=stockists", token).Body.String())
	bad := url.Values{"collection": {"stockists"}, "id": {""}, "__typed": {"1"}, "once": {m[1]},
		"name": {"Kiln"}, "slug": {"Not A Slug!!"}}
	if w := postForm(t, srv, "/records/save", token, bad.Encode()); w.Code < 400 {
		t.Fatalf("a bad slug answered %d", w.Code)
	}
	bad.Set("slug", "kiln")
	if q := redirectQuery(postForm(t, srv, "/records/save", token, bad.Encode())); q.Get("m") != "saved" || count() != 2 {
		t.Fatalf("put right: %v, %d records", q, count())
	}

	recs, _, _ := collection.List(srv.Store, *tree, "stockists", collection.Query{})
	if body := get(t, srv, "/records?c=stockists&edit="+recs[0].ID, token).Body.String(); onceField.MatchString(body) {
		t.Fatal("a record opened for changing is named as a new one")
	}
}
