// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package listing

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/store"
)

func index(t *testing.T) *collection.Index {
	t.Helper()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	recs := []collection.Record{
		{Fields: map[string]any{"title": "Access control", "status": "met",
			"owner": "kit", "score": 9.0, "secret": "internal only"}},
		{Fields: map[string]any{"title": "Change management", "status": "unmet",
			"owner": "sam", "score": 4.0, "secret": "internal only"}},
		{Fields: map[string]any{"title": "Access review", "status": "unmet",
			"owner": "kit", "score": 6.0, "secret": "internal only"}},
	}
	tree, _, err := collection.PutMany(s, "", "controls", recs, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	idx, err := collection.Build(s, tree, "controls", nil)
	if err != nil {
		t.Fatal(err)
	}
	return idx
}

// A listing filters, and returns what it declared.
func TestAListingFiltersAndProjects(t *testing.T) {
	l := &Listing{
		Name: "unmet", Collection: "controls",
		Where:  []Condition{{Field: "status", Match: Is, Value: "unmet"}},
		Fields: []string{"title", "owner"},
		Sort:   "title",
	}
	got, err := Resolve(l, index(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Total != 2 {
		t.Fatalf("matched %d, expected 2", got.Total)
	}
	if got.Rows[0]["title"] != "Access review" {
		t.Errorf("not sorted by title: %v", got.Rows[0])
	}
}

// The allowlist is the point: a field the listing did not name never leaves.
//
// Views hands a template the whole entity and relies on the template not to
// print the wrong field, which works until somebody adds a field to a type and
// it appears on a public page nobody re-reviewed.
func TestAFieldTheListingDidNotNameIsNotReturned(t *testing.T) {
	l := &Listing{Name: "public", Collection: "controls",
		Fields: []string{"title", "status"}}
	got, err := Resolve(l, index(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range got.Rows {
		if _, leaked := row["secret"]; leaked {
			t.Fatal("a field outside the allowlist reached the template; " +
				"adding a field to a content type must not change what a " +
				"public page shows")
		}
		if _, ok := row["title"]; !ok {
			t.Error("a declared field is missing")
		}
		// The identifier always travels: a row nobody can address is a row
		// nobody can link to.
		if _, ok := row["id"]; !ok {
			t.Error("the identifier was projected away")
		}
	}
}

// A declared field the record does not carry is absent from the row.
//
// This asserted the opposite — present and nil — so that a template could tell
// "no value" from "the listing did not include the field". It cannot: tmpl's
// truthy() answers false for a nil and a lookup of a missing key alike, so the
// distinction was never visible to a template and the nil was visible
// everywhere else. In /catalogue.json it became "guarantee_terms": null, which
// is a statement about the product rather than about the listing, and it
// disagreed with the structured data on the page, which omits what it does not
// know.
//
// Present-and-empty is untouched, and that is the distinction that does matter:
// the claim gate refuses to let a blank box substantiate a claim.
func TestADeclaredFieldWithNoValueIsAbsent(t *testing.T) {
	l := &Listing{Name: "x", Collection: "controls",
		Fields: []string{"title", "nonexistent"}}
	got, err := Resolve(l, index(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	if v, present := got.Rows[0]["nonexistent"]; present {
		t.Errorf("a field no record carries is in the row as %#v, which "+
			"serialises as a null in the catalogue feed", v)
	}
	if _, present := got.Rows[0]["title"]; !present {
		t.Error("a field the record does carry went missing")
	}
}

// A parameter's value is checked against its kind before it reaches a filter.
func TestAParameterIsCheckedAgainstItsKind(t *testing.T) {
	l := &Listing{
		Name: "by_owner", Collection: "controls",
		Params: []Param{{Name: "who", Kind: Slug}},
		Where:  []Condition{{Field: "owner", Match: Is, Param: "who"}},
	}
	idx := index(t)

	got, err := Resolve(l, idx, map[string]string{"who": "kit"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Total != 2 {
		t.Errorf("matched %d for kit, expected 2", got.Total)
	}

	for _, bad := range []string{
		"kit OR 1=1", "../../etc/passwd", "kit\x00", "Kit", "kit;drop",
		strings.Repeat("x", 300),
	} {
		if _, err := Resolve(l, idx, map[string]string{"who": bad}); err == nil {
			t.Errorf("accepted %q as a slug parameter", bad)
		}
	}
}

// A number parameter refuses anything that is not one.
func TestANumberParameterRefusesText(t *testing.T) {
	l := &Listing{
		Name: "by_score", Collection: "controls",
		Params: []Param{{Name: "score", Kind: Number}},
		Where:  []Condition{{Field: "score", Match: Is, Param: "score"}},
	}
	idx := index(t)
	got, err := Resolve(l, idx, map[string]string{"score": "9"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Total != 1 {
		t.Errorf("matched %d for score 9, expected 1 — a number typed as a "+
			"string must still compare equal to a stored number", got.Total)
	}
	for _, text := range []string{"nine", "NaN", "Inf"} {
		if got, err := Resolve(l, idx, map[string]string{"score": text}); err == nil {
			t.Errorf("accepted %s for a number parameter, and matched %d", text, got.Total)
		}
	}
}

// A missing argument returns nothing, not everything.
//
// The Drupal default is to widen to the whole collection when a contextual
// filter has no argument, which turns a filtered page into an unfiltered one —
// the way a listing meant to show one person's records shows everybody's.
func TestAMissingArgumentReturnsNothingRatherThanEverything(t *testing.T) {
	l := &Listing{
		Name: "mine", Collection: "controls",
		Params: []Param{{Name: "who", Kind: Slug}},
		Where:  []Condition{{Field: "owner", Match: Is, Param: "who"}},
	}
	got, err := Resolve(l, index(t), nil)
	if err != nil {
		t.Fatalf("a missing argument should be empty, not an error: %v", err)
	}
	if got.Total != 0 || len(got.Rows) != 0 {
		t.Errorf("a filter with no argument returned %d rows; it must not "+
			"widen to the whole collection", got.Total)
	}
}

// A default is used when nothing is supplied.
func TestADefaultFillsInAMissingArgument(t *testing.T) {
	l := &Listing{
		Name: "mine", Collection: "controls",
		Params: []Param{{Name: "who", Kind: Slug, Default: "kit"}},
		Where:  []Condition{{Field: "owner", Match: Is, Param: "who"}},
	}
	got, err := Resolve(l, index(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Total != 2 {
		t.Errorf("the default was not applied: %d rows", got.Total)
	}
}

// Unrelated arguments are ignored rather than refused.
func TestAnUnrelatedArgumentIsIgnored(t *testing.T) {
	l := &Listing{Name: "all", Collection: "controls"}
	if _, err := Resolve(l, index(t),
		map[string]string{"utm_source": "newsletter"}); err != nil {
		t.Errorf("a tracking parameter broke the render: %v", err)
	}
}

// A condition cannot take its value from two places.
func TestAConditionCannotHaveBothALiteralAndAParameter(t *testing.T) {
	l := &Listing{
		Name: "x", Collection: "controls",
		Params: []Param{{Name: "who", Kind: Slug}},
		Where: []Condition{{Field: "owner", Match: Is,
			Value: "sam", Param: "who"}},
	}
	if err := l.Validate(); err == nil {
		t.Error("accepted a condition with a literal and a parameter; which " +
			"one wins becomes a question nobody can answer from the config")
	}
}

// A condition cannot use a parameter the listing did not declare.
func TestAConditionCannotUseAnUndeclaredParameter(t *testing.T) {
	l := &Listing{Name: "x", Collection: "controls",
		Where: []Condition{{Field: "owner", Match: Is, Param: "ghost"}}}
	if err := l.Validate(); err == nil {
		t.Error("accepted a filter on a parameter that does not exist")
	}
}

// The row ceiling is a refusal, not a truncation.
func TestTheRowCeilingIsEnforced(t *testing.T) {
	l := &Listing{Name: "x", Collection: "controls", Rows: MaxRows + 1}
	if err := l.Validate(); err == nil {
		t.Error("accepted a listing asking for more rows than the ceiling")
	}
}

// A page cannot embed an unbounded number of listings.
func TestAPageCannotEmbedTooManyListings(t *testing.T) {
	set := &Set{}
	var names []string
	for i := 0; i < MaxPerPage+1; i++ {
		n := "l" + string(rune('a'+i))
		if err := set.Add(Listing{Name: n, Collection: "controls"}); err != nil {
			t.Fatal(err)
		}
		names = append(names, n)
	}
	if _, err := Check(names, set); err == nil {
		t.Error("accepted a page embedding more listings than the budget " +
			"allows; a page assembled from a dozen queries is how this " +
			"feature becomes the reason a site is slow")
	}
	if _, err := Check(names[:MaxPerPage], set); err != nil {
		t.Errorf("refused a page inside the budget: %v", err)
	}
}

// A page naming a listing that does not exist fails to build.
func TestAPageNamingAMissingListingIsRefused(t *testing.T) {
	if _, err := Check([]string{"nope"}, &Set{}); err == nil {
		t.Error("accepted a page embedding a listing that does not exist")
	}
}

// A listing given the wrong collection's index is refused.
func TestAnIndexOfTheWrongCollectionIsRefused(t *testing.T) {
	l := &Listing{Name: "x", Collection: "somewhere_else"}
	if _, err := Resolve(l, index(t), nil); err == nil {
		t.Error("read an index of a different collection")
	}
}

// Which listings a page embeds, read from its fields.
func TestOnReadsListingsFromAPage(t *testing.T) {
	if got := On(map[string]any{Field: "recent"}); len(got) != 1 ||
		got[0] != "recent" {
		t.Errorf("a single name was not read: %v", got)
	}
	if got := On(map[string]any{Field: []any{"a", "b", ""}}); len(got) != 2 {
		t.Errorf("a list was not read, or the empty entry survived: %v", got)
	}
	if got := On(map[string]any{"title": "x"}); got != nil {
		t.Errorf("a page with no listings returned %v", got)
	}
}

// A field the record does not carry is left out, not set to null.
//
// The catalogue feed is read by software somebody else pointed at it, and
// "guarantee_terms": null is a statement that the field exists and is empty
// rather than the field not being part of this product. It also disagreed with
// the structured data on the page, which omits what it does not know.
//
// Present-and-empty is a different thing and is untouched: "" is a value
// somebody left blank, and the claim gate refuses to let a blank box
// substantiate a claim, which depends on that distinction surviving.
func TestARowOmitsAnUnsetFieldRatherThanNullingIt(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tree, _, err := collection.PutMany(st, "", "products",
		[]collection.Record{{Fields: map[string]any{
			"slug": "desk-blotter", "name": "Desk blotter",
			// Present and blank, deliberately.
			"materials_evidence": "",
		}}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	idx, err := collection.Build(st, tree, "products", nil)
	if err != nil {
		t.Fatal(err)
	}
	l := &Listing{
		Name: "catalogue", Collection: "products", Rows: 10, Sort: "name",
		Fields: []string{"slug", "name", "guarantee_terms",
			"materials_evidence"},
	}
	res, err := Resolve(l, idx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 1 {
		t.Fatalf("wanted one row, got %d", len(res.Rows))
	}
	row := res.Rows[0]
	if v, present := row["guarantee_terms"]; present {
		t.Errorf("an unset field is in the row as %#v; serialised, that is a "+
			"claim that the product has the field and it is empty", v)
	}
	if v, present := row["materials_evidence"]; !present || v != "" {
		t.Errorf("a present-but-blank field came out as %#v, present=%v; the "+
			"claim gate depends on telling blank from absent", v, present)
	}

	// And nothing in a serialised row is null.
	encoded, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "null") {
		t.Errorf("a serialised row carries a null:\n%s", encoded)
	}
}

// A listing a section names is a listing the page embeds.
//
// Everything that protects this feature hangs off On: the per-page budget, the
// ETag that mixes in the data tree so a listing is not frozen at the page's own
// hash, and the public server's refusal to render when no resolver is wired. A
// section the page builder can add that On does not see gets none of them —
// the rows would be served stale, uncounted, and on a build with no resolver
// they would be served as a silent gap.
func TestOnSeesListingSections(t *testing.T) {
	body := map[string]any{
		"listings": []any{"recent"},
		"sections": []any{
			map[string]any{"prose": map[string]any{"title": "Words"}},
			map[string]any{"listing": map[string]any{"name": "catalogue"}},
			map[string]any{"listing": map[string]any{"name": ""}},
		},
	}
	got := On(body)
	want := []string{"recent", "catalogue"}
	if len(got) != len(want) {
		t.Fatalf("On returned %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("On returned %v, want %v", got, want)
		}
	}
}

// One listing asked for twice is one query.
//
// A page that positions a listing and also names it in the page field is
// asking for the same rows, and counting it twice would spend the page's
// budget of eight on seven.
func TestOnNamesEachListingOnce(t *testing.T) {
	body := map[string]any{
		"listings": []any{"recent", "recent"},
		"sections": []any{
			map[string]any{"listing": map[string]any{"name": "recent"}},
		},
	}
	if got := On(body); len(got) != 1 || got[0] != "recent" {
		t.Errorf("On returned %v, want one recent", got)
	}
}

// Sections come back in the order they sit in the page, so the caller that
// fills them can put the same rows in two places.
func TestSectionsAreInPageOrder(t *testing.T) {
	body := map[string]any{"sections": []any{
		map[string]any{"listing": map[string]any{"name": "b"}},
		map[string]any{"quote": map[string]any{"text": "not a listing"}},
		map[string]any{"listing": map[string]any{"name": "a"}},
		"not even an object",
	}}
	got := Sections(body)
	if len(got) != 2 {
		t.Fatalf("got %d section(s), want 2", len(got))
	}
	if got[0]["name"] != "b" || got[1]["name"] != "a" {
		t.Errorf("sections came back as %v and %v", got[0]["name"], got[1]["name"])
	}
}

// The kind this package looks for and the kind a screen can add are the same.
//
// Two halves of one capability, each correct on its own: a catalogue entry
// renaming the section would leave this reading a key nothing writes, and
// every positioned listing would go quietly unresolved — a heading over an
// empty section, with no error anywhere. Neither file shows it.
func TestTheSectionKindIsInTheCatalogue(t *testing.T) {
	for _, k := range section.Kinds() {
		if k.Name == SectionKind {
			if _, ok := k.Stub["name"]; !ok {
				t.Errorf("the %q stub has no name field, so a section added "+
					"from a screen cannot say which listing it shows",
					SectionKind)
			}
			return
		}
	}
	t.Errorf("this package reads a %q section and the catalogue does not "+
		"offer one, so nothing can add one", SectionKind)
}

// Every reaches past the listing's row limit and past one page of the store,
// in the listing's order, and stops at the caller's cap while still saying
// how many matched.
func TestEveryReadsTheWholeListingInOrder(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	n := collection.MaxLimit + 25
	recs := make([]collection.Record, n)
	for i := range recs {
		recs[i] = collection.Record{Fields: map[string]any{
			"slug": fmt.Sprintf("p%05d", i), "rank": float64(n - i)}}
	}
	tree, _, err := collection.PutMany(st, "", "products", recs, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	idx, err := collection.Build(st, tree, "products", nil)
	if err != nil {
		t.Fatal(err)
	}
	l := &Listing{Name: "catalogue", Collection: "products", Rows: 20,
		Sort: "rank", Fields: []string{"slug", "rank"}}
	rows, total, err := Every(l, idx, nil, n+100)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != n || total != n {
		t.Fatalf("read %d of %d (total %d); the listing's row limit or the store's page cut it", len(rows), n, total)
	}
	for i := 1; i < len(rows); i++ {
		if rows[i-1]["rank"].(float64) > rows[i]["rank"].(float64) {
			t.Fatalf("row %d is out of the listing's order", i)
		}
	}
	rows, total, err = Every(l, idx, nil, 30)
	if err != nil || len(rows) != 30 || total != n {
		t.Errorf("capped at 30: %d rows, total %d, %v", len(rows), total, err)
	}
}

// What is still to come, by the site's clock when the listing is read: an
// event that ended a minute ago has gone, one with only a date is on all
// that day, one lasting days is on till its end, and one with no date is in
// neither.
func TestUpcomingAndPastAreByTheClockWhenRead(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	recs := []collection.Record{
		{Fields: map[string]any{"title": "Gone a minute", "starts": "2026-11-14T19:29"}},
		{Fields: map[string]any{"title": "Now", "starts": "2026-11-14T19:30"}},
		{Fields: map[string]any{"title": "Today, all day", "starts": "2026-11-14"}},
		{Fields: map[string]any{"title": "Next week", "starts": "2026-11-21T10:00"}},
		{Fields: map[string]any{"title": "Yesterday", "starts": "2026-11-13"}},
		{Fields: map[string]any{"title": "No date"}},
		{Fields: map[string]any{"title": "Festival, on till Sunday", "starts": "2026-11-12", "ends": "2026-11-16"}},
	}
	tree, _, err := collection.PutMany(s, "", "events", recs, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	idx, err := collection.Build(s, tree, "events", nil)
	if err != nil {
		t.Fatal(err)
	}
	old := Now
	Now = func() string { return "2026-11-14T19:30" }
	t.Cleanup(func() { Now = old })
	titles := func(m Match) []string {
		l := &Listing{Name: "events", Collection: "events", Fields: []string{"title", "starts"}, Sort: "starts",
			Where: []Condition{{Field: "ends", Else: "starts", Match: m}}}
		if !l.Timed() {
			t.Fatal("a listing by the clock does not say so")
		}
		res, err := Resolve(l, idx, nil)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range res.Rows {
			out = append(out, r["title"].(string))
		}
		return out
	}
	if got := strings.Join(titles(Upcoming), ", "); got != "Festival, on till Sunday, Today, all day, Now, Next week" {
		t.Fatalf("upcoming: %s", got)
	}
	if got := strings.Join(titles(Past), ", "); got != "Yesterday, Gone a minute" {
		t.Fatalf("past: %s", got)
	}
	bad := &Listing{Name: "x", Collection: "events", Fields: []string{"title"},
		Where: []Condition{{Field: "starts", Match: Upcoming, Value: "2020-01-01"}}}
	if bad.Validate() == nil {
		t.Fatal("upcoming took a value, which makes it a second way to say is")
	}
}

// A record has its page whether or not it is among the rows a page shows at
// once: the listing's conditions and allow-list decide, its rows do not.
func TestARecordPastTheRowsStillHasAPage(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var recs []collection.Record
	for i := 0; i < 300; i++ {
		recs = append(recs, collection.Record{Fields: map[string]any{
			"slug": fmt.Sprintf("post-%03d", i), "published": fmt.Sprintf("2020-01-%02d", 1+i%28),
			"state": map[bool]string{true: "draft", false: "live"}[i == 299], "secret": "kept back"}})
	}
	tree, _, err := collection.PutMany(st, "", "posts", recs, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	idx, err := collection.Build(st, tree, "posts", nil)
	if err != nil {
		t.Fatal(err)
	}
	l := &Listing{Name: "latest", Collection: "posts", Rows: 10, Sort: "published", Descending: true,
		Fields: []string{"slug", "published"}, Where: []Condition{{Field: "state", Match: Is, Value: "live"}}}
	row, err := Find(l, idx, nil, "slug", "post-000")
	if err != nil || row["slug"] != "post-000" {
		t.Fatalf("an older post has no page: %v %v", row, err)
	}
	if _, ok := row["secret"]; ok {
		t.Error("a field the listing does not name was shown")
	}
	if _, err := Find(l, idx, nil, "slug", "post-299"); err != ErrNoRecord {
		t.Errorf("a record the listing leaves out was found: %v", err)
	}
	if _, err := Find(l, idx, nil, "slug", "nothing"); err != ErrNoRecord {
		t.Errorf("a key nothing holds: %v", err)
	}
	if row, err := Find(l, idx, nil, "id", row["id"].(string)); err != nil || row["slug"] != "post-000" {
		t.Errorf("by id: %v %v", row, err)
	}
}

// The price a row shows a person is written from the price it is sold at.
//
// It was a copy kept by hand. A product type holds the price twice, in
// minor units for the Buy button and the catalogue feed and written out
// for the page, and nothing wrote the second again when the first changed:
// an owner moved indigo ink from 1200 to 1300 and published, and the page
// said £12.00 beside a button that charged £13.00, while /catalogue.json
// told shopping agents both. So a row's price_display is the price and
// currency it carries, written as the Buy button writes them, and the
// stored copy is what a row shows only when it has no price to write.
func TestTheWrittenPriceIsThePriceTheRowCharges(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	recs := []collection.Record{
		{Fields: map[string]any{"slug": "indigo-ink", "price": 1300.0, "currency": "GBP",
			"price_display": "£12.00", "secret": "kept back"}},
		{Fields: map[string]any{"slug": "euro-ink", "price": 950.0, "currency": "eur",
			"price_display": "£9.50"}},
		{Fields: map[string]any{"slug": "ink-club", "price": 420.0, "currency": "GBP",
			"interval": "month", "price_display": "£4.00"}},
		{Fields: map[string]any{"slug": "yen-ink", "price": 1500.0, "currency": "JPY",
			"price_display": "¥1,400"}},
		{Fields: map[string]any{"slug": "commission", "currency": "GBP",
			"price_display": "Price on request"}},
		{Fields: map[string]any{"slug": "half-penny", "price": 12.5, "currency": "GBP",
			"price_display": "£12.50"}},
	}
	tree, _, err := collection.PutMany(st, "", "products", recs, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	idx, err := collection.Build(st, tree, "products", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"indigo-ink": "£13.00", "euro-ink": "€9.50", "ink-club": "£4.20 a month",
		"yen-ink": "¥1500",
		// No price to write from, or none the Buy button and the feed can
		// read: the text somebody wrote is all there is.
		"commission": "Price on request", "half-penny": "£12.50",
	}
	for _, l := range []*Listing{
		{Name: "shop", Collection: "products", Rows: 20,
			Fields: []string{"slug", "price", "currency", "price_display"}},
		// With no allow-list, a record that carries the written price.
		{Name: "everything", Collection: "products", Rows: 20},
	} {
		got, err := Resolve(l, idx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Rows) != len(want) {
			t.Fatalf("%s: %d rows", l.Name, len(got.Rows))
		}
		for _, row := range got.Rows {
			slug := row["slug"].(string)
			if row["price_display"] != want[slug] {
				t.Errorf("%s: %s is shown at %v, want %q", l.Name, slug, row["price_display"], want[slug])
			}
		}
		// A record's own page, the one a Buy button is on.
		row, err := Find(l, idx, nil, "slug", "indigo-ink")
		if err != nil || row["price_display"] != "£13.00" {
			t.Errorf("%s: the product page shows %v (%v), want £13.00", l.Name, row["price_display"], err)
		}
	}
	// A listing that does not expose the written price is not given one.
	l := &Listing{Name: "names", Collection: "products", Rows: 20, Fields: []string{"slug", "price"}}
	got, err := Resolve(l, idx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range got.Rows {
		if _, ok := row["price_display"]; ok {
			t.Errorf("%v: a field the listing does not name was added", row["slug"])
		}
	}
}
