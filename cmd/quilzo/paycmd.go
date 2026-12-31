// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/pay"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// Taking payments for what the catalogue sells (internal/pay).
//
// Two administrators turn it on, because from then on a price on a page is a
// price somebody pays; one turns it off. The provider's key is a sealed
// secret (`quilzo secret set stripe`) or QUILZO_SECRET_STRIPE, read by the
// admin and never by the site. After anything is published or rolled back
// the links are brought into line with the live catalogue, and until they
// are, a product whose price changed shows no Buy button.

func payDir(root string) string       { return filepath.Join(root, "pay") }
func payStatePath(root string) string { return filepath.Join(payDir(root), "pay.json") }
func payBookPath(root string) string  { return filepath.Join(payDir(root), "links.json") }

// paySecret is the name the provider's key is kept under.
const paySecret = "stripe"

// payState is whether the site takes payments, and through whom.
type payState struct {
	// Provider is who takes the money; empty is no payments.
	Provider string      `json:"provider,omitempty"`
	Options  pay.Options `json:"options"`
	// By are the administrators who turned it on, and At when.
	By []string  `json:"by,omitempty"`
	At time.Time `json:"at,omitempty"`
	// Synced is when the links last matched the live catalogue, and Problem
	// what stopped the last attempt.
	Synced  time.Time `json:"synced,omitempty"`
	Problem string    `json:"problem,omitempty"`
	// Unseen is why it could not be asked, the last time, which deposits
	// were paid (depositcmd.go).
	Unseen string `json:"unseen,omitempty"`
}

func loadPayState(root string) (payState, error) {
	var st payState
	if err := loadJSON(payStatePath(root), &st); err != nil && !errors.Is(err, os.ErrNotExist) {
		return st, err
	}
	return st, nil
}

func savePayState(root string, st payState) error {
	if err := os.MkdirAll(payDir(root), 0o700); err != nil {
		return err
	}
	return saveJSON(payStatePath(root), st)
}

func loadPayBook(root string) (*pay.Book, error) {
	b := &pay.Book{}
	if err := loadJSON(payBookPath(root), b); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return b, nil
}

// payProviderSeam replaces the provider in tests.
var payProviderSeam func(root string) (pay.Provider, error)

// payProvider is the provider the site sells through, with its key.
func payProvider(root, name string) (pay.Provider, error) {
	if payProviderSeam != nil {
		return payProviderSeam(root)
	}
	if name != pay.ProviderStripe {
		return nil, fmt.Errorf("%q is not a provider this sells through; stripe is", name)
	}
	key, err := readSecret(root, paySecret)
	if err != nil {
		return nil, err
	}
	if !pay.ValidStripeKey(key) {
		return nil, errors.New("the stripe credential is not a Stripe secret or restricted key (sk_… or rk_…)")
	}
	return stripeWith(key), nil
}

// payKeyMode is the mode of the provider's key, ModeLive or ModeTest, or
// "" while payments are off or the key cannot be read. The status plans by
// it as a sync does: counted without it, every link a test key made was
// "selling" once the live key was set, though a customer could pay
// through none of them.
func payKeyMode(root, provider string) string {
	if provider == "" {
		return ""
	}
	prov, err := payProvider(root, provider)
	if err != nil {
		return ""
	}
	return prov.Mode()
}

// liveOffers are what the published catalogue sells: every row of the
// listing site.catalogue names, at the live site, that is an offer.
func liveOffers(root string) ([]pay.Offer, error) {
	out, err := depositOffers(root)
	if err != nil {
		return nil, err
	}
	_, rows, err := catalogueRows(root, pay.MaxLinks)
	if errors.Is(err, errNoCatalogue) && len(out) > 0 {
		// Somebody who takes bookings and sells nothing else has no
		// catalogue, and needs none.
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if o, ok := pay.OfferOf(r); ok {
			out = append(out, o)
		}
	}
	return out, nil
}

// errNoCatalogue is a site that names no catalogue, so sells nothing.
var errNoCatalogue = errors.New("nothing here has a price yet: name the listing of your products with site.catalogue, or give a service a deposit under Bookings")

// catalogueRows are the rows of the listing site.catalogue names, at the
// live site, and that listing's name.
func catalogueRows(root string, most int) (string, []listing.Row, error) {
	l, idx, err := catalogueOf(root)
	if err != nil || idx == nil {
		return "", nil, err
	}
	rows, _, err := listing.Every(l, idx, nil, most)
	return l.Name, rows, err
}

// catalogueOf is the listing site.catalogue names, and the records it is
// taken from as they are live; no records while nothing is published.
func catalogueOf(root string) (*listing.Listing, *collection.Index, error) {
	cfg, err := loadConfig(root)
	if err != nil {
		return nil, nil, err
	}
	name := strings.TrimSpace(cfg.Raw("site.catalogue"))
	if name == "" {
		return nil, nil, errNoCatalogue
	}
	l, idx, err := liveRecords(root, name)
	if errors.Is(err, errNoListing) {
		err = fmt.Errorf("site.catalogue names %q and no listing has that name", name)
	}
	return l, idx, err
}

var errNoListing = errors.New("there is no listing of that name")

// liveRecords is a listing by name, and the records it is taken from as they
// are live.
func liveRecords(root, name string) (*listing.Listing, *collection.Index, error) {
	set, err := loadListings(root)
	if err != nil {
		return nil, nil, err
	}
	l, ok := set.Get(name)
	if !ok {
		return nil, nil, errNoListing
	}
	s, err := open(root)
	if err != nil {
		return nil, nil, err
	}
	tree, err := liveTree(s)
	if err != nil || tree == "" {
		return l, nil, err
	}
	idx, err := collection.Build(s, tree, l.Collection, nil)
	return l, idx, err
}

// liveTree is the tree the live site serves, or "" before anything is.
func liveTree(s *store.Store) (string, error) {
	cid := s.GetRef(site.RefLive)
	if cid == "" {
		return "", nil
	}
	c, err := s.GetCommit(cid)
	if err != nil {
		return "", err
	}
	return c.Tree, nil
}

// holdPay takes the lock that every change to payments holds for the whole
// of it, in every process: reading the state and the book of links, the
// calls to the provider, and writing them back. It was a lock of one
// process, and the server syncs on its own while the command line and the
// admin turn payments off. Turned off while a sync was making links, the
// links it made were left out of the book that turning off retired, or
// made after turning off had read the book, and either way they went on
// selling with payments off. The provider's idempotency keys still make
// one link of the same offer made twice.
func holdPay(root string) (func(), error) {
	if err := os.MkdirAll(payDir(root), 0o700); err != nil {
		return nil, err
	}
	return atomicfile.Lock(filepath.Join(payDir(root), "pay.lock"))
}

// syncPay brings the links into line with the live catalogue, and records
// how that went. It does nothing when payments are off.
func syncPay(root string, caller *Caller) (made, retired []pay.Link, err error) {
	// Off, nothing is touched. Taking the lock first made the payments
	// folder and its lock on every publish of a store that sells nothing.
	// A state that cannot be read goes on, to be reported under the lock.
	if st, err := loadPayState(root); err == nil && st.Provider == "" {
		return nil, nil, nil
	}
	unlock, err := holdPay(root)
	if err != nil {
		return nil, nil, err
	}
	defer unlock()
	st, err := loadPayState(root)
	if err != nil || st.Provider == "" {
		return nil, nil, err
	}
	fail := func(err error) ([]pay.Link, []pay.Link, error) {
		st.Problem = err.Error()
		_ = savePayState(root, st)
		record(root, caller.auditRecord("pay.synced", "/", audit.Failure, map[string]string{"problem": clip(err.Error(), 300)}))
		return made, retired, err
	}
	offers, err := liveOffers(root)
	if err != nil && !errors.Is(err, errNoCatalogue) {
		// Nothing for sale is a catalogue to match as well: the last deposit
		// taken off a service leaves a link to retire.
		return fail(err)
	}
	prov, err := payProvider(root, st.Provider)
	if err != nil {
		return fail(err)
	}
	book, err := loadPayBook(root)
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	codes, err := loadVouchers(root)
	if err != nil {
		return fail(err)
	}
	made, retired, err = pay.Sync(ctx, prov, book, offers, st.Options.WithCodes(codes.Live(time.Now(), prov.Mode())), time.Now())
	// The book is saved whatever happened: a link that was made is a link
	// that exists, and forgetting it would make it again.
	if serr := saveJSON(payBookPath(root), book); serr != nil && err == nil {
		err = serr
	}
	if err != nil {
		return fail(err)
	}
	st.Synced, st.Problem = time.Now().UTC(), ""
	if err := savePayState(root, st); err != nil {
		return made, retired, err
	}
	record(root, caller.auditRecord("pay.synced", "/", audit.Success, map[string]string{
		"made": strconv.Itoa(len(made)), "retired": strconv.Itoa(len(retired)), "offers": strconv.Itoa(len(offers))}))
	return made, retired, nil
}

// syncPayAfterLive brings the links into line after the live site changed.
// The site already shows no Buy button for a price no link sells, so a
// failure here is said and recorded, and does not undo the publish.
func syncPayAfterLive(root string, caller *Caller) {
	made, retired, err := syncPay(root, caller)
	switch {
	case err != nil:
		w.Human("%spayments: the links were not brought up to date, so a changed price shows no Buy button until they are: %v\n  quilzo pay sync%s\n",
			yellow, err, reset)
	case len(made)+len(retired) > 0:
		w.Human("%spayments: %d new payment link(s), %d retired%s\n", dim, len(made), len(retired), reset)
	}
}

// payReader answers the site's question, where a Buy button goes and what
// it charges, from the book on disk: looked at once a second at most, and
// read again only when it changed.
type payReader struct {
	root    string
	mu      sync.Mutex
	checked time.Time
	seen    [2]time.Time
	on      bool
	book    *pay.Book
}

func (r *payReader) Buy(row map[string]any) (string, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refresh()
	if !r.on {
		return "", ""
	}
	return r.book.Buy(row)
}

// Till is the checkout whose address ends so, while it sells.
func (r *payReader) Till(end string) (to, offer string, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refresh()
	if !r.on || end == "" {
		return "", "", false
	}
	for _, l := range r.book.Links {
		if l.Live() && strings.HasSuffix(l.URL, "/"+end) && pay.Checkout(l.Provider, l.URL) {
			return l.URL, l.ID, true
		}
	}
	return "", "", false
}

// Tag names the links as they stand, for a page's ETag; "" while nothing
// is for sale, so a site without payments keeps the tags it had.
func (r *payReader) Tag() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refresh()
	if !r.on {
		return ""
	}
	return fmt.Sprintf("p%x%x", r.seen[0].UnixNano(), r.seen[1].UnixNano())
}

// refresh reads the state and the book again when they changed, looking at
// most once a second. Called with mu held.
func (r *payReader) refresh() {
	if now := time.Now(); r.book == nil || now.Sub(r.checked) >= time.Second {
		r.checked = now
		var mods [2]time.Time
		for i, p := range []string{payStatePath(r.root), payBookPath(r.root)} {
			if fi, err := os.Stat(p); err == nil {
				mods[i] = fi.ModTime()
			}
		}
		if mods != r.seen || r.book == nil {
			st, _ := loadPayState(r.root)
			book, err := loadPayBook(r.root)
			if err != nil {
				book = &pay.Book{}
			}
			r.on, r.book, r.seen = st.Provider != "", book, mods
		}
	}
}

// cmdPay is `quilzo pay [status] | enable stripe | disable | sync | orders`.
func cmdPay(root string, args []string) error {
	if len(args) == 0 {
		args = []string{"status"}
	}
	caller := resolveCaller(root, flagToken)
	switch args[0] {
	case "status":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return payStatus(root)
	case "enable":
		return payEnable(root, args[1:], caller)
	case "disable":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return payDisable(root, caller)
	case "sync":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		made, retired, err := syncPay(root, caller)
		if err != nil {
			return err
		}
		if st, _ := loadPayState(root); st.Provider == "" {
			return errors.New("payments are off; quilzo pay enable stripe turns them on")
		}
		if w.JSON(map[string]any{"made": made, "retired": retired}) {
			return nil
		}
		for _, l := range made {
			w.Human("  %snew%s  %s at %s  %s\n", green, reset, l.Title, l.Price(), l.URL)
		}
		for _, l := range retired {
			w.Human("  %sretired%s  %s at %s\n", dim, reset, l.Title, l.Price())
		}
		w.Human("the payment links match the live catalogue\n")
		return nil
	case "orders":
		return payOrders(root, args[1:], caller)
	case "voucher":
		return payVoucherCmd(root, args[1:], caller)
	}
	return errMisused{fmt.Errorf("unknown pay command %q; try status, enable, disable, sync, voucher or orders", args[0])}
}

func payStatus(root string) error {
	st, err := loadPayState(root)
	if err != nil {
		return err
	}
	book, err := loadPayBook(root)
	if err != nil {
		return err
	}
	offers, oerr := liveOffers(root)
	mode := payKeyMode(root, st.Provider)
	missing, stale := book.PlanFor(offers, mode)
	live := book.SellingIn(mode)
	_, kerr := readSecret(root, paySecret)
	out := map[string]any{"provider": st.Provider, "options": st.Options, "by": st.By, "at": st.At,
		"synced": st.Synced, "problem": st.Problem, "offers": len(offers), "live_links": live,
		"to_make": len(missing), "to_retire": len(stale), "key": kerr == nil}
	if oerr != nil {
		out["catalogue"] = oerr.Error()
	}
	if w.JSON(out) {
		return nil
	}
	if st.Provider == "" {
		w.Human("payments are off\n")
	} else {
		w.Human("payments through %s, turned on by %s on %s\n", st.Provider, strings.Join(st.By, " and "), st.At.Format("2 Jan 2006"))
	}
	if kerr != nil {
		w.Human("  %sno key: quilzo secret set stripe < key.txt (a restricted key: write Prices, Products, Payment Links, Coupons and Promotion Codes, read Checkout Sessions)%s\n", yellow, reset)
	}
	if oerr != nil {
		w.Human("  %s%v%s\n", yellow, oerr, reset)
	} else {
		w.Human("  %d product(s) for sale, %d payment link(s) selling", len(offers), live)
		if st.Provider != "" && len(missing)+len(stale) > 0 {
			w.Human(", %d to make and %d to retire: quilzo pay sync", len(missing), len(stale))
		}
		w.Human("\n")
	}
	if st.Provider != "" && st.Problem != "" {
		w.Human("  %sthe last sync stopped: %s%s\n", yellow, st.Problem, reset)
	}
	return nil
}

// payEnable is `quilzo pay enable stripe [--ship-to GB,IE] [--done "…"]`,
// which waits for a second administrator.
func payEnable(root string, args []string, caller *Caller) error {
	pos, flags := leadingArgs(args, 1)
	fs := flag.NewFlagSet("pay enable", flag.ContinueOnError)
	shipTo := fs.String("ship-to", "", "countries to deliver to, as ISO codes (GB,IE); none asks for no address")
	done := fs.String("done", "", "what the checkout says once somebody has paid")
	why := fs.String("reason", "", "why, for the record")
	if err := parseFlags(fs, flags, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{errors.New("usage: quilzo pay enable stripe [--ship-to GB,IE] [--done \"…\"]")}
	}
	ch := dual.PayChange{Provider: pos[0], Done: strings.TrimSpace(*done)}
	for _, c := range strings.Split(*shipTo, ",") {
		if c = strings.ToUpper(strings.TrimSpace(c)); c != "" {
			ch.ShipTo = append(ch.ShipTo, c)
		}
	}
	on, err := requestPay(root, ch, *why, caller)
	if err != nil || !on {
		return err
	}
	w.Human("payments are on, through %s\n", ch.Provider)
	syncPayAfterLive(root, caller)
	return nil
}

// requestPay asks for payments to be turned on, and turns them on when the
// caller is the only administrator; it reports whether they are on now.
func requestPay(root string, ch dual.PayChange, why string, caller *Caller) (bool, error) {
	if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
		return false, err
	}
	if ch.Provider != pay.ProviderStripe {
		return false, fmt.Errorf("%q is not a provider this sells through; stripe is", ch.Provider)
	}
	if err := (pay.Options{ShipTo: ch.ShipTo, Done: ch.Done}).Validate(); err != nil {
		return false, err
	}
	// Checked before anybody is asked to approve something that cannot work.
	if _, err := payProvider(root, ch.Provider); err != nil {
		return false, err
	}
	if _, err := liveOffers(root); err != nil {
		return false, err
	}
	what := "take payments through Stripe's hosted checkout"
	if len(ch.ShipTo) > 0 {
		what += ", delivering to " + strings.Join(ch.ShipTo, ", ")
	}
	apply, err := proposeSecond(root, caller, dual.Pay, what, ch, why)
	if err != nil || !apply {
		return false, err
	}
	return true, applyPay(root, ch, []string{caller.Name}, caller)
}

// applyPay turns payments on, as approved. The links are made by whoever
// called it, which says how that went.
func applyPay(root string, ch dual.PayChange, by []string, caller *Caller) error {
	unlock, err := holdPay(root)
	if err != nil {
		return err
	}
	defer unlock()
	st, err := loadPayState(root)
	if err != nil {
		return err
	}
	st.Unseen = ""
	st.Provider, st.Options, st.By, st.At = ch.Provider, pay.Options{ShipTo: ch.ShipTo, Done: ch.Done}, by, time.Now().UTC()
	if err := savePayState(root, st); err != nil {
		return err
	}
	return recordE(root, caller.auditRecord("pay.enabled", "/", audit.Success, map[string]string{
		"provider": ch.Provider, "ship_to": strings.Join(ch.ShipTo, ",")}))
}

// payPending reports whether a request to turn payments on is waiting.
func payPending(root string) bool {
	pend, err := dualStore(root).Pending(time.Now())
	if err != nil {
		return false
	}
	for _, r := range pend {
		if r.Kind == dual.Pay {
			return true
		}
	}
	return false
}

// payDisable is `quilzo pay disable`.
func payDisable(root string, caller *Caller) error {
	st, err := loadPayState(root)
	if err != nil {
		return err
	}
	retired, problem, err := turnPayOff(root, caller)
	if err != nil {
		return err
	}
	if st.Provider == "" {
		w.Human("payments are already off\n")
		return nil
	}
	w.Human("payments are off; %d payment link(s) retired at %s\n", retired, st.Provider)
	if problem != "" {
		w.Human("  %ssome links could not be retired, so retire them in the provider's dashboard: %s%s\n", yellow, problem, reset)
	}
	return nil
}

// turnPayOff turns payments off at once, and retires every link it can: how
// many, and what stopped the rest.
func turnPayOff(root string, caller *Caller) (retired int, problem string, err error) {
	if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
		return 0, "", err
	}
	unlock, err := holdPay(root)
	if err != nil {
		return 0, "", err
	}
	defer unlock()
	st, err := loadPayState(root)
	if err != nil || st.Provider == "" {
		return 0, "", err
	}
	provider := st.Provider
	st.Provider, st.Problem, st.Unseen = "", "", ""
	if err := savePayState(root, st); err != nil {
		return 0, "", err
	}
	// The buttons are gone now; the links at the provider go next, so a link
	// somebody copied stops selling too.
	book, err := loadPayBook(root)
	if err != nil {
		return 0, "", err
	}
	if _, stale := book.Plan(nil); len(stale) > 0 {
		if prov, perr := payProvider(root, provider); perr == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			_, gone, serr := pay.Sync(ctx, prov, book, nil, pay.Options{}, time.Now())
			cancel()
			retired = len(gone)
			if serr != nil {
				problem = serr.Error()
			}
			if err := saveJSON(payBookPath(root), book); err != nil {
				return retired, problem, err
			}
		} else {
			problem = perr.Error()
		}
	}
	return retired, problem, recordE(root, caller.auditRecord("pay.disabled", "/", audit.Success, map[string]string{
		"provider": provider, "retired": strconv.Itoa(retired)}))
}

// payOrders is `quilzo pay orders [--limit N]`: the latest completed
// checkouts, read from the provider and not kept.
func payOrders(root string, args []string, caller *Caller) error {
	fs := flag.NewFlagSet("pay orders", flag.ContinueOnError)
	limit := fs.Int("limit", 25, "how many, newest first (at most 100)")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	orders, err := readOrders(root, *limit, caller)
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{"orders": orders}) {
		return nil
	}
	if len(orders) == 0 {
		w.Human("no completed checkouts yet\n")
		return nil
	}
	// A buyer typed their name, address and email at the provider's
	// checkout, so each is printed as text on this line (onOneLine).
	// Printed as the provider sent them, an escape in a buyer's name
	// cleared the line above and wrote another.
	for _, o := range orders {
		paid := "paid"
		if !o.Paid {
			paid = "not paid"
		}
		w.Human("%s  %-14s %-8s %s  %s <%s>\n", o.At.Format("2 Jan 15:04"), o.Total(), paid, onOneLine(o.Offer),
			onOneLine(o.Name), onOneLine(o.Email))
		if o.Ship != "" {
			w.Human("    deliver to %s\n", onOneLine(o.Ship))
		}
		if from := public.PaidFrom(o.From); from != "" {
			w.Human("    came from %s\n", from)
		}
	}
	return nil
}

// readOrders reads the latest orders from the provider, names what each
// sold from the book, and records that somebody looked, never what they saw.
func readOrders(root string, limit int, caller *Caller) ([]pay.Order, error) {
	st, err := loadPayState(root)
	if err != nil {
		return nil, err
	}
	if st.Provider == "" {
		return nil, errors.New("payments are off; quilzo pay enable stripe turns them on")
	}
	prov, err := payProvider(root, st.Provider)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	orders, err := prov.Orders(ctx, limit)
	if err != nil {
		return nil, err
	}
	book, err := loadPayBook(root)
	if err != nil {
		return nil, err
	}
	for i := range orders {
		if l, ok := book.Named(orders[i].Link); ok {
			orders[i].Offer = l.ID
		}
	}
	record(root, caller.auditRecord("pay.orders.read", "/", audit.Success, map[string]string{"count": strconv.Itoa(len(orders))}))
	return orders, nil
}

// payHooks are the Payments screen's.
func payHooks(root string, signedIn func(admin.Actor) *Caller) *admin.PayHooks {
	return &admin.PayHooks{
		Status: func() (admin.PayStatus, error) {
			st, err := loadPayState(root)
			if err != nil {
				return admin.PayStatus{}, err
			}
			out := admin.PayStatus{Writes: buyersAreWrittenTo(root), Provider: st.Provider, Options: st.Options, By: st.By, At: st.At,
				Synced: st.Synced, Problem: st.Problem, Waiting: payPending(root)}
			payKeyState(root, &out)
			book, err := loadPayBook(root)
			if err != nil {
				return out, err
			}
			offers, oerr := liveOffers(root)
			if oerr != nil {
				out.Catalogue = oerr.Error()
			}
			mode := payKeyMode(root, st.Provider)
			missing, stale := book.PlanFor(offers, mode)
			out.Offers, out.ToMake, out.ToRetire = len(offers), len(missing), len(stale)
			for _, o := range offers {
				if !o.OnBooking() {
					out.Products++
				}
			}
			out.Live, out.Currency = book.SellingIn(mode), "GBP"
			if len(offers) > 0 {
				out.Currency = offers[0].Currency
			}
			return out, nil
		},
		Enable: func(shipTo []string, done string, by admin.Actor) (bool, error) {
			caller := signedIn(by)
			on, err := requestPay(root, dual.PayChange{Provider: pay.ProviderStripe, ShipTo: shipTo, Done: done}, "", caller)
			if err == nil && on {
				_, _, err = syncPay(root, caller)
			}
			return on, err
		},
		Disable: func(by admin.Actor) error {
			_, problem, err := turnPayOff(root, signedIn(by))
			if err == nil && problem != "" {
				err = fmt.Errorf("payments are off, and Stripe did not take back every link, so turn those off there: %s", problem)
			}
			return err
		},
		KeepKey: func(ctx context.Context, key string, by admin.Actor) (admin.PayKeyKept, error) {
			return keepPayKey(ctx, root, key, signedIn(by))
		},
		DropKey:     func(by admin.Actor) (string, error) { return dropPayKey(root, signedIn(by)) },
		Vouchers:    func(by admin.Actor) ([]admin.VoucherNow, error) { return vouchersNow(root, signedIn(by)) },
		AddVoucher:  func(v pay.Voucher, by admin.Actor) (pay.Voucher, error) { return addVoucher(root, v, signedIn(by)) },
		StopVoucher: func(code string, by admin.Actor) error { return stopVoucher(root, code, signedIn(by)) },
		LastDay:     func(day string) (time.Time, error) { return lastDay(root, day) },
		Sync: func(by admin.Actor) (int, int, error) {
			caller := signedIn(by)
			if err := authorise(root, caller, auth.ActPublish, "/"); err != nil {
				return 0, 0, err
			}
			if st, _ := loadPayState(root); st.Provider == "" {
				return 0, 0, errors.New("payments are off")
			}
			made, retired, err := syncPay(root, caller)
			return len(made), len(retired), err
		},
		Orders: func(limit int, by admin.Actor) ([]pay.Order, error) {
			caller := signedIn(by)
			if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
				return nil, err
			}
			return readOrders(root, limit, caller)
		},
	}
}
