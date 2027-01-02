// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/a11y"
	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/phrase"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/starter"
	"github.com/quilzo/quilzo/internal/tmpl"
	"github.com/quilzo/quilzo/internal/trade"
)

// Every layout has what a shop says of itself at its foot, once, for those who
// read with their eyes and for those who do not, and in the page's language.
// Where nobody sells there is no sign of it.
func TestEveryLayoutHasWhatAShopSaysOfItself(t *testing.T) {
	rows := trade.Rows(business.Details{Name: "Maya’s pots", Reach: business.Online, Street: "Mangal Bazaar 4", Town: "Patan", Country: "NP", Phone: "+977 980 1234567", Email: "maya@example.com"},
		trade.Card{Number: "PAN 301", Wrong: "You get your money back.", Days: 3}, trade.App{Write: "/contact"})
	seen := map[string]bool{}
	for _, one := range starter.All() {
		src, err := one.HTML()
		if err != nil {
			t.Fatal(err)
		}
		seen[src] = true
		with := func(rows []trade.Row) string {
			st := &Site{Shop: func() []trade.Row { return rows }}
			ctx, _ := render.Sources{Shop: st.shopRows}.For("index", one.Sample, nil)
			out, err := tmpl.Render(src, ctx)
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
		none := with(nil)
		if strings.Contains(none, "about-shop") {
			t.Errorf("%s speaks of a shop where there is none", one.Name)
		}
		page := with(rows)
		_, foot, _ := strings.Cut(page, `<footer class="site-footer">`)
		for _, want := range []string{"About this shop</summary>", "<dt>Shop</dt><dd>Maya’s pots</dd>", "No shop to visit", `<a href="tel:+9779801234567">+977 980 1234567</a>`,
			`<a href="mailto:maya@example.com">`, "PAN 301", "within 3 days", "When you get it", "You get your money back.", `<dt>Complaints</dt><dd><a href="/contact">Write to us about it</a></dd>`} {
			if strings.Count(foot, want) != 1 {
				t.Errorf("%s says %q %d times at its foot", one.Name, want, strings.Count(foot, want))
			}
		}
		if strings.Contains(page, "Mangal") || strings.Contains(page, "Patan") {
			t.Errorf("%s says where somebody lives", one.Name)
		}
		before := map[string]bool{}
		for _, f := range a11y.Check(one.Name, none).Findings {
			before[f.Rule] = true
		}
		for _, f := range a11y.Check(one.Name, page).Findings {
			if !before[f.Rule] {
				t.Errorf("%s: %s, %s", one.Name, f.Rule, f.Detail)
			}
		}
		_, said, _ := strings.Cut(phrase.In(page, "ne"), `<details class="about-shop">`)
		said, _, _ = strings.Cut(said, "</details>")
		if !strings.Contains(said, "यो पसलको बारेमा") || !strings.Contains(said, "3 दिनभित्र") || strings.Contains(said, `lang="en"`) {
			t.Errorf("%s in Nepali: %s", one.Name, said)
		}
	}
	if len(seen) != 6 {
		t.Errorf("%d layouts were looked at", len(seen))
	}
}
