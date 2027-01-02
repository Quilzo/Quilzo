// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/experiment"
	foundpkg "github.com/quilzo/quilzo/internal/found"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/pay"
	"github.com/quilzo/quilzo/internal/personalise"
	"github.com/quilzo/quilzo/internal/prodlist"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/site"
)

// What the business says of itself once (internal/business), and what stands
// between its site and the people who would buy from it (internal/found).
//
// The details are kept at the store's root, where the site reads them as each
// page is asked for and cannot write them. They are not in the draft: a
// holiday's hours are wanted on every page today, and not at the next publish.

func businessPath(root string) string { return filepath.Join(root, "business.json") }

// loadBusiness is the details, nil when nothing has been said.
func loadBusiness(root string) (*business.Details, error) {
	b, err := atomicfile.Read(businessPath(root))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	d, err := business.Parse(b)
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// changeBusiness changes the pieces it is given, on the record: which, and
// never what they say.
func changeBusiness(root string, pieces map[string]string, caller *Caller) (business.Details, error) {
	if err := mayChangeBusiness(root, caller); err != nil {
		return business.Details{}, err
	}
	// Two changes at once are two changes, and not the later one alone.
	unlock, err := atomicfile.Lock(businessPath(root) + ".lock")
	if err != nil {
		return business.Details{}, err
	}
	defer unlock()
	var d business.Details
	// Details that cannot be read are no start for new ones, and all of them
	// given again are.
	if was, err := loadBusiness(root); err != nil && len(pieces) < len(business.Fields) {
		return d, fmt.Errorf("%w. Give all of them again, or start over with: quilzo business off", err)
	} else if was != nil {
		d = *was
	}
	d, err = d.With(pieces)
	if err != nil {
		return d, err
	}
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return d, err
	}
	if err := atomicfile.Write(businessPath(root), append(b, '\n'), 0o600); err != nil {
		return d, err
	}
	return d, recordE(root, caller.auditRecord("business.set", "/", audit.Success,
		map[string]string{"changed": strings.Join(slices.Sorted(maps.Keys(pieces)), ", ")}))
}

func mayChangeBusiness(root string, caller *Caller) error {
	if caller.aJob() {
		return errBlocked{errors.New("what the business says of itself is on every page at once, so a person changes it, and no job")}
	}
	if err := authorise(root, caller, auth.ActPublish, "/"); err != nil {
		return fmt.Errorf("the business's details are on every page at once, as publishing is: %w", err)
	}
	return nil
}

func forgetBusiness(root string, caller *Caller) error {
	if err := mayChangeBusiness(root, caller); err != nil {
		return err
	}
	unlock, err := atomicfile.Lock(businessPath(root) + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	if err := os.Remove(businessPath(root)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return recordE(root, caller.auditRecord("business.off", "/", audit.Success, nil))
}

// foundSite is what the checks look at: the pages that are live and that
// search engines may list, as the site itself decides both.
func foundSite(root string) (foundpkg.Site, error) {
	cfg := mustConfig(root)
	at, _ := visitedAt(root)
	out := foundpkg.Site{Base: at, Index: "index",
		Pages: map[string]any{}, Told: cfg.Bool("site.indexnow")}
	d, err := loadBusiness(root)
	if err != nil {
		out.Broken = err.Error()
	}
	out.Business = d
	s, err := openEncrypted(root)
	if err != nil {
		return out, err
	}
	live := s.GetRef(site.RefLive)
	if live == "" {
		return out, nil
	}
	pages, err := site.PagesAt(s, live)
	if err != nil {
		return out, err
	}
	visible := site.Visible(site.WithBlocks(pages), time.Now())
	exps, _ := experiment.Load(experimentsPath(root))
	rules, _ := personalise.Load(personalisePath(root))
	locales, _ := loadLocales(root)
	variants := public.Variants(exps, rules, visible, out.Index, locales)
	priced := productsNow(root, strings.TrimSpace(cfg.Raw("site.name")), pages, &out)
	for name, body := range visible {
		if _, stands := render.DetailOf(body); stands {
			continue
		}
		// The first page is looked at even when it asks to be left out:
		// that is one of the things to find.
		if name == out.Index || public.Listed(out.Base, name, out.Index, body, variants) {
			out.Pages[name] = body
		}
	}
	out.Priced = priced || pricedOnBooking(root, out.Pages)
	return out, nil
}

// pricedOnBooking says whether a page books a service that says its price.
func pricedOnBooking(root string, pages map[string]any) bool {
	setup, err := loadBookingSetup(root)
	if err != nil || setup == nil {
		return false
	}
	for _, body := range pages {
		for _, name := range public.BookedOn(body) {
			if svc, ok := setup.Service(name); ok && strings.ContainsAny(svc.Price, "0123456789") {
				return true
			}
		}
	}
	return false
}

// productsNow fills in what is for sale: how many products are in the lists
// shopping searches read, what each of the others lacks, and what the records
// say that the listing of them leaves out. It answers whether one says its
// price, which it may without being in any list.
func productsNow(root, shop string, pages map[string]any, out *foundpkg.Site) (priced bool) {
	l, idx, err := catalogueOf(root)
	if err != nil || idx == nil {
		return false
	}
	rows, _, err := listing.Every(l, idx, nil, prodlist.Most)
	if err != nil {
		return false
	}
	for _, row := range public.WithPages(pages, l.Name, rows) {
		it, lacks := prodlist.Of(row, out.Base, shop)
		if o, ok := pay.OfferOf(row); ok && o.Amount > 0 || it.Price != "" && !slices.Contains(lacks, "a price") {
			priced = true
		}
		if len(lacks) == 0 {
			out.Listed++
			continue
		}
		out.Unlisted = append(out.Unlisted, foundpkg.Product{ID: it.ID, Name: cmp.Or(it.Title, it.ID, "one with no name"), Lacks: lacks})
	}
	if st, err := loadPayState(root); err == nil && st.Provider != "" && priced {
		out.Sold = l.Name
	}
	for _, f := range []string{"gtin", "brand", "mpn", "condition"} {
		if !l.Exposes() && !slices.Contains(l.Fields, f) && slices.ContainsFunc(idx.Records, func(r collection.Record) bool {
			v, _ := r.Fields[f].(string)
			return strings.TrimSpace(v) != ""
		}) {
			out.Unseen = append(out.Unseen, f)
		}
	}
	return priced
}

// sellsTo is the countries a shop delivers to, or the one it is in.
func sellsTo(root string) []string {
	if st, err := loadPayState(root); err == nil && len(st.Options.ShipTo) > 0 {
		return st.Options.ShipTo
	}
	if d, err := loadBusiness(root); err == nil && d != nil && d.Country != "" {
		return []string{d.Country}
	}
	return nil
}

// chatGPTSells are the countries ChatGPT's shopping takes products for, as
// its specification stood in December 2026.
var chatGPTSells = []string{"US", "CA", "MX"}

func chatGPTCountries(root string) []string {
	var out []string
	for _, c := range sellsTo(root) {
		if slices.Contains(chatGPTSells, c) {
			out = append(out, c)
		}
	}
	return out
}

// tellSearchEngines turns IndexNow on, which is a setting like another.
func tellSearchEngines(root string, caller *Caller) error {
	if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
		return err
	}
	c, err := loadConfig(root)
	if err != nil {
		return err
	}
	const key = "site.indexnow"
	before := c.Raw(key)
	if err := c.Set(key, "true", "", caller.accepter()); err != nil {
		return err
	}
	if err := saveConfig(root, c); err != nil {
		return err
	}
	return recordE(root, caller.auditRecord("config.set", "/", audit.Success, map[string]string{"setting": key, "from": before, "to": "true"}))
}

// siteAsked is what a visitor's own assistant can ask of the site.
func siteAsked(root string, s foundpkg.Site) admin.AskedNow {
	if !strings.HasPrefix(s.Base, "https://") || len(s.Pages) == 0 {
		return admin.AskedNow{}
	}
	out := admin.AskedNow{At: s.Base + "/mcp", Hours: s.Business != nil && s.Business.Texts()["hours"] != "", Sells: s.Listed+len(s.Unlisted) > 0,
		Proof: strings.TrimSpace(mustConfig(root).Raw("site.openai_proof"))}
	if setup, err := loadBookingSetup(root); err == nil && setup != nil && !setup.Paused {
		for _, body := range s.Pages {
			out.Free = out.Free || len(public.BookedOn(body)) > 0
		}
	}
	return out
}

// proofWord is the shape of a word OpenAI gives.
var proofWord = lazyre.New(`^[A-Za-z0-9._~+/=-]{1,300}$`)

// keepProof keeps the word that shows OpenAI whose the site is, a setting
// like another, or takes it away.
func keepProof(root, word string, caller *Caller) error {
	if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
		return err
	}
	if word != "" && !proofWord.MatchString(word) {
		return errors.New("that is not the word alone: copy it as OpenAI shows it, with nothing around it")
	}
	c, err := loadConfig(root)
	if err != nil {
		return err
	}
	const key = "site.openai_proof"
	if err := c.Set(key, word, "", caller.accepter()); err != nil {
		return err
	}
	if err := saveConfig(root, c); err != nil {
		return err
	}
	return recordE(root, caller.auditRecord("config.set", "/", audit.Success, map[string]string{"setting": key}))
}

// layoutDraws says whether the site's page layout has a place for a kind of
// section. A layout somebody changed is the site's own, and a newer program
// leaves it as it is.
func layoutDraws(kind string) bool {
	src, err := readLayout(newsletterDesignDir, render.DefaultLayout)
	return err != nil || strings.Contains(src, "s."+kind)
}

func foundHooks(root string, signedIn func(admin.Actor) *Caller) *admin.FoundHooks {
	return &admin.FoundHooks{
		Look: func() (admin.FoundNow, error) {
			s, err := foundSite(root)
			now := admin.FoundNow{Points: foundpkg.Look(s), Broken: s.Broken, Site: strings.TrimSpace(mustConfig(root).Raw("site.name"))}
			if s.Listed+len(s.Unlisted) > 0 && strings.HasPrefix(s.Base, "https://") {
				now.Products = admin.ProductsNow{List: s.Base + public.ProductsPath, Listed: s.Listed, Unlisted: s.Unlisted, Unseen: s.Unseen, Catalogue: strings.TrimSpace(mustConfig(root).Raw("site.catalogue"))}
				if len(chatGPTCountries(root)) > 0 {
					now.Products.Lines = s.Base + public.ProductLinesPath
				}
			}
			if s.Business != nil {
				now.Set, now.Texts = true, s.Business.Texts()
			}
			now.Asked, now.NoPlace = siteAsked(root, s), !layoutDraws("business")
			return now, err
		},
		Save: func(pieces map[string]string, by admin.Actor) error {
			_, err := changeBusiness(root, pieces, signedIn(by))
			return err
		},
		Off:   func(by admin.Actor) error { return forgetBusiness(root, signedIn(by)) },
		Tell:  func(by admin.Actor) error { return tellSearchEngines(root, signedIn(by)) },
		Prove: func(word string, by admin.Actor) error { return keepProof(root, word, signedIn(by)) },
	}
}

const businessUsage = "usage: quilzo business show\n" +
	"       quilzo business set KEY=VALUE [KEY=VALUE ...]\n" +
	"       quilzo business check\n" +
	"       quilzo business off"

// cmdBusiness is `quilzo business …`.
func cmdBusiness(root string, args []string) error {
	if len(args) == 0 {
		args = []string{bareRuns["business"]}
	}
	if args[0] != "set" {
		if err := noArguments(args[1:]); err != nil {
			return err
		}
	}
	caller := resolveCaller(root, flagToken)
	switch args[0] {
	case "show":
		d, err := loadBusiness(root)
		if err != nil {
			return err
		}
		if w.JSON(d) {
			return nil
		}
		if d == nil {
			w.Human("Nothing has been said about the business yet. Say it once and every page has it:\n" +
				"  quilzo business set kind=bakery reach=visit street=\"4 Mill Lane\" town=Leeds country=GB phone=\"+44 113 496 0000\" hours=\"Mon-Fri 9:00-17:00\"\n")
			return nil
		}
		for _, line := range strings.Split(strings.TrimSpace(d.Text(strings.TrimSpace(mustConfig(root).Raw("site.name")), time.Now().In(shopZone(root)()))), "\n") {
			w.Human("%s\n", printable(line))
		}
		if m := d.Missing(); len(m) > 0 {
			w.Human("Not said yet: %s\n", strings.Join(m, ", "))
		}
		return nil
	case "set":
		pieces := map[string]string{}
		for _, a := range args[1:] {
			k, v, ok := strings.Cut(a, "=")
			if !ok {
				return errMisused{fmt.Errorf("%q is not KEY=VALUE\n%s", a, businessUsage)}
			}
			pieces[strings.TrimSpace(k)] = v
		}
		if len(pieces) == 0 {
			lines := []string{businessUsage, "KEY is one of:"}
			for _, f := range business.Fields {
				lines = append(lines, fmt.Sprintf("  %-9s %s", f.Key, f.What))
			}
			return errMisused{errors.New(strings.Join(lines, "\n"))}
		}
		d, err := changeBusiness(root, pieces, caller)
		if errors.Is(err, business.ErrReach) {
			return errMisused{fmt.Errorf("%w: add reach=visit, reach=come or reach=online", err)}
		}
		if err != nil {
			return err
		}
		if w.JSON(d) {
			return nil
		}
		w.Human("Kept. Every page with a business section has it now, and so do search engines and assistants that ask.\n")
		if m := d.Missing(); len(m) > 0 {
			w.Human("Not said yet: %s\n", strings.Join(m, ", "))
		}
		return nil
	case "check":
		s, err := foundSite(root)
		if err != nil {
			return err
		}
		points := foundpkg.Look(s)
		if w.JSON(map[string]any{"points": points}) {
			return nil
		}
		w.Human("%s", foundText(points))
		return nil
	case "off":
		if err := forgetBusiness(root, caller); err != nil {
			return err
		}
		w.Human("The details are forgotten, and no page shows them.\n")
		return nil
	}
	return errMisused{fmt.Errorf("unknown business command %q\n%s", args[0], businessUsage)}
}

// foundText is the checks as lines, what to do first.
func foundText(points []foundpkg.Point) string {
	var b strings.Builder
	for _, p := range points {
		if p.Done {
			fmt.Fprintf(&b, "done   %s\n", p.Good)
			continue
		}
		fmt.Fprintf(&b, "to do  %s\n       %s\n", p.Title, p.Why)
		if p.Detail != "" {
			fmt.Fprintf(&b, "       %s\n", printable(p.Detail))
		}
	}
	return b.String()
}
