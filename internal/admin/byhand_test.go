// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/site"
)

// TestWhatIsChangedByHandCanBePublished: a page somebody corrects in the
// browser is recorded as changed by them, so Publish does not ask why it
// should go out all the same; what a model wrote stays marked as a model's.
func TestWhatIsChangedByHandCanBePublished(t *testing.T) {
	srv, token := setup(t)
	draft := srv.Store.GetRef(site.RefDraft)
	ids, err := site.PageIDsAt(srv.Store, draft)
	if err != nil {
		t.Fatal(err)
	}
	record := func(source provenance.SourceType, model string) {
		t.Helper()
		if err := srv.ChangeProvenance(func(idx *provenance.Index) error {
			for page, id := range ids {
				if err := idx.Set(page, provenance.Record{ContentHash: id, SourceType: source, Model: model, Author: "ann"}); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	index := func() provenance.Record {
		t.Helper()
		idx, err := srv.LoadProvenance()
		if err != nil {
			t.Fatal(err)
		}
		r, _ := idx.Get("index")
		return r
	}
	arrange := func() string {
		t.Helper()
		was := srv.Store.GetRef(site.RefDraft)
		if w := postForm(t, srv, "/sections/edit", token, url.Values{"page": {"index"}, "do": {"add"}, "kind": {"quote"},
			"base": {was}}.Encode()); w.Code != http.StatusSeeOther {
			t.Fatalf("adding a part answered %d", w.Code)
		}
		now := srv.Store.GetRef(site.RefDraft)
		if now == was {
			t.Fatal("nothing was added")
		}
		ids, err = site.PageIDsAt(srv.Store, now)
		if err != nil {
			t.Fatal(err)
		}
		return now
	}

	record(provenance.AlgorithmicMedia, "")
	now := arrange()
	if un, err := srv.unmarkedPages(now); err != nil || len(un) != 0 {
		t.Errorf("after a change by hand, %v would be refused at Publish (%v)", un, err)
	}
	if r := index(); r.SourceType != provenance.HumanEdits || r.ContentHash != ids["index"] || r.Author == "ann" {
		t.Errorf("a template somebody changed is recorded as %+v", r)
	}

	record(provenance.TrainedAlgorithmicMedia, "some-model")
	now = arrange()
	if r := index(); r.SourceType != provenance.CompositeWithTrainedAlgorithmicMedia || r.Model != "some-model" || r.ContentHash != ids["index"] {
		t.Errorf("a model's page somebody changed is recorded as %+v", r)
	}
	if un, err := srv.unmarkedPages(now); err != nil || len(un) != 0 {
		t.Errorf("%v would be refused at Publish (%v)", un, err)
	}

	// The page's own form too, for a page there and a new one.
	for name, body := range map[string]url.Values{
		"index": {"__name": {"index"}, "title": {"Another title"}, "__base": {now}},
		"fresh": {"__name": {"fresh"}, "title": {"New"}, "body": {"Words."}},
	} {
		if name == "fresh" {
			body.Set("__base", srv.Store.GetRef(site.RefDraft))
		}
		if w := postForm(t, srv, "/save", token, body.Encode()); w.Code != http.StatusSeeOther {
			t.Fatalf("saving %s answered %d: %s", name, w.Code, w.Body.String())
		}
	}
	if un, err := srv.unmarkedPages(srv.Store.GetRef(site.RefDraft)); err != nil || len(un) != 0 {
		t.Errorf("after two pages were saved, %v would be refused at Publish (%v)", un, err)
	}
}

// TestAMenuEntryIsPutWhereSomebodyMeans: a page is found however its name is
// written, and a new entry goes last unless a place is asked for.
func TestAMenuEntryIsPutWhereSomebodyMeans(t *testing.T) {
	srv, token := fullyWired(t)
	var saved *menu.Set
	set := &menu.Set{}
	srv.Structure.Menus = func() (*menu.Set, error) { return set, nil }
	srv.Structure.SaveMenus = func(s *menu.Set) error { saved = s; return nil }
	add := func(v url.Values) menu.Item {
		t.Helper()
		v.Set("menu", "main")
		v.Set("kind", "page")
		if code, loc := postFormLoc(t, srv, token, "/structure/menu", v); code != http.StatusSeeOther || saved == nil {
			t.Fatalf("answered %d, to %q", code, loc)
		}
		m, _ := saved.Get("main")
		saved = nil
		return m.Items[len(m.Items)-1]
	}
	first := add(url.Values{"item_label": {"Start"}, "target": {"index"}, "order": {"4"}})
	next := add(url.Values{"item_label": {"Home"}, "target": {" /Index "}})
	if next.Target != "index" || next.Order <= first.Order {
		t.Errorf("a second entry is %+v, after %+v", next, first)
	}
	if front := add(url.Values{"item_label": {"Front"}, "target": {"index"}, "order": {"0"}}); front.Order != 0 {
		t.Errorf("an entry asked for at 0 is at %d", front.Order)
	}
	if got := pageNamed(map[string]any{"our-prices": 1}, "Our Prices"); got != "our-prices" {
		t.Errorf("Our Prices is %q", got)
	}
	if got := pageNamed(map[string]any{"our-prices": 1}, "https://example.com/a"); got != "https://example.com/a" {
		t.Errorf("an address became %q", got)
	}
}
