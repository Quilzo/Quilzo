// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package feature

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// One person reads what is added in the words their web app has, and still
// reads what it asks people for and how long that is kept.
func TestWhatIsAddedIsSaidPlainly(t *testing.T) {
	var p Package
	if err := json.Unmarshal([]byte(`{"name":"cake-orders","version":"1.0.0","title":"Cake orders",
		"types":[{"name":"cake","label":"Cake","fields":[{"name":"name","label":"Name","kind":"text"},{"name":"baked_on","kind":"date"}]}],
		"collections":[{"name":"our-cakes","type":"cake"}],
		"forms":[{"name":"cake_orders","label":"Order a cake","retention_days":90,"fields":[{"name":"email","label":"Your email address","kind":"email"}]}],
		"menus":[{"name":"main","items":[{"id":"cakes","label":"Cakes","page":"cakes"}]}],
		"pages":[{"name":"cakes","body":{"title":"Cakes"}},{"name":"my-orders","body":{"title":"My orders","members_only":true}}]}`), &p); err != nil {
		t.Fatal(err)
	}
	said := strings.Join(p.PlainLines(), "\n")
	for _, want := range []string{"A list, “our cakes”. Each one has Name and baked on", "A form, “Order a cake”. It asks for Your email address. What people send is deleted after 90 days",
		"A page, “Cakes”, for everybody", "A page, “My orders”, for people who signed in", "In the menu: "} {
		if !strings.Contains(said, want) {
			t.Errorf("it does not say %q:\n%s", want, said)
		}
	}
	for _, no := range []string{"cake_orders", "our-cakes", "my-orders", "draft", "content type"} {
		if strings.Contains(said, no) {
			t.Errorf("it says %q:\n%s", no, said)
		}
	}
	// What leaves the computer is told in full.
	p.Webhooks = []Webhook{{URL: "https://example.com/hook"}}
	if said := strings.Join(p.PlainLines(), "\n"); !strings.Contains(said, "https://example.com/hook") {
		t.Errorf("it does not say where it sends things:\n%s", said)
	}
}

// A new web app in the place of the one that is there is that one's next
// version, whatever it is called, so nothing of the old one is left behind.
func TestANewSiteTakesThePlaceOfTheOld(t *testing.T) {
	b := SiteBrief{Kind: "restaurant", Name: "Momo House"}
	old, err := BuildSite(b, "ana", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	b = SiteBrief{Kind: "product", Name: "Tea shop", InPlaceOf: old.Name}
	next, err := BuildSite(b, "ana", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if next.Name != old.Name || next.Title == old.Title {
		t.Errorf("the next is %q, %q; the old was %q, %q", next.Name, next.Title, old.Name, old.Title)
	}
	if b.InPlaceOf = ""; b.Package("Tea shop") == old.Name {
		t.Error("a new site by itself has the old one's name")
	}
}

// What needs somebody at the other end is known from what does not.
func TestWhatNeedsAnswersIsKnown(t *testing.T) {
	for body, want := range map[string]bool{
		`{"pages":[{"name":"a","body":{"title":"A"}}],"menus":[{"name":"main"}],"types":[{"name":"cake"}],"collections":[{"name":"cakes","type":"cake"}],"listings":[{"name":"all"}]}`: false,
		`{"forms":[{"name":"ask"}]}`: true, `{"chatbots":[{"name":"help"}]}`: true, `{"accounts":"open"}`: true, `{"bookings":{}}`: true,
		`{"agents":[{"name":"x"}]}`: true, `{"webhooks":[{"url":"https://example.com"}]}`: true,
		`{"pages":[{"name":"a","body":{"title":"A","members_only":true}}]}`: true,
	} {
		var p Package
		if err := json.Unmarshal([]byte(body), &p); err != nil {
			t.Fatal(err)
		}
		if got := p.NeedsAnswers(); got != want {
			t.Errorf("%s: %v", body, got)
		}
	}
}
