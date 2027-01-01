// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"maps"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/cloudput"
	"github.com/quilzo/quilzo/internal/letterbox"
	"github.com/quilzo/quilzo/internal/letterbox/js"
	"github.com/quilzo/quilzo/internal/pay"
	"github.com/quilzo/quilzo/internal/public"
)

// The letterbox goes there before the pages that write to it, and hears what
// the new ones have before anybody sees them. Where it cannot be made ready the
// pages go all the same, and say how else the shop is reached.

// pagesBox is the letterbox beside the pages.
type pagesBox struct {
	// At is its address, "" until it was there once.
	At string `json:"at,omitempty"`
	// Place is where it keeps things, and never changes: somewhere else would
	// be another letterbox, and an empty one.
	Place string `json:"place,omitempty"`
	// Version is the program's own, and Listens the mark of the key it listens
	// to.
	Version int    `json:"version,omitempty"`
	Listens string `json:"listens,omitempty"`
	// Key is the number of the key that pages are made with, and Safe the
	// first that nobody else can have: a computer or a copy was stolen that
	// had those before.
	Key  uint32 `json:"key,omitempty"`
	Safe uint32 `json:"safe,omitempty"`
	// With is what it was put there with beside the program for forms and
	// bookings, and Anew that it needs something else by now.
	With letterbox.Needs `json:"with,omitzero"`
	Anew bool            `json:"anew,omitempty"`
	// Secrets is a mark of the secrets it was given.
	Secrets string `json:"secrets,omitempty"`
	// Own is the person's own address, from when both halves of it answer.
	// Cloudflare's goes on beside it.
	Own ownAddress `json:"own,omitzero"`
}

// ownAddress is where the pages are on a domain of the person's own, and the
// letterbox beside them, both https://… and nothing after it.
type ownAddress struct {
	Page string `json:"page"`
	Box  string `json:"box"`
}

// homes are the addresses of pages that Cloudflare has at site, each with its
// own of the letterbox: none where there is only that one.
func (b *pagesBox) homes(site string) []public.LetterboxHome {
	if b == nil || b.At == "" || b.Own == (ownAddress{}) {
		return nil
	}
	return []public.LetterboxHome{{Page: strings.TrimSuffix(site, "/"), Box: b.At}, {Page: b.Own.Page, Box: b.Own.Box}}
}

// mainAddress is the one that the pages call their own, for search engines and
// whoever passes a link on.
func (b *pagesBox) mainAddress(site string) string {
	if b == nil || b.Own == (ownAddress{}) {
		return site
	}
	return b.Own.Page
}

// pagesBefore is a form as it was on pages before these, for whoever has one
// of them open still.
type pagesBefore struct {
	Form  string    `json:"form"`
	Until time.Time `json:"until"`
}

// openStill keeps the forms of a set that is online no more, or that may have
// been for a moment.
func (k *pagesKept) openStill(s *pagesSet, now time.Time) {
	before := map[string]pagesBefore{}
	for ver, f := range k.Before {
		if f.Until.After(now) {
			before[ver] = f
		}
	}
	if s != nil && s.Box != nil {
		for name, ver := range s.Box.Forms {
			before[ver] = pagesBefore{Form: name, Until: now.Add(stillOpen).UTC()}
		}
	}
	k.Before = before
}

// listensTo is the mark of the key this computer asks with.
func listensTo(k *letterbox.Keys) string {
	sum := sha256.Sum256(k.Sign.Public())
	return hex.EncodeToString(sum[:8])
}

// The letterbox that stands in the copy that is looked at before there is one,
// so that the same pages are the same whatever theirs will be. The number of
// its key is the true one: with another lock they are other pages.
var (
	boxBefore = strings.Replace(beforeAddress, "https://", "https://letterbox-", 1)
	appBefore = strings.Repeat("0", 24)
	pubBefore = make([]byte, letterbox.PublicLen)
)

func boxStandIn(k *pagesKept) *public.Letterbox {
	n := uint32(1)
	if k.Box != nil {
		n = max(n, k.Box.Key)
	}
	return &public.Letterbox{At: boxBefore, App: appBefore, Key: n, Pub: pubBefore}
}

// placeOf is where a letterbox keeps what people write: in the European Union
// for a business there, whose customers the law has in mind.
func placeOf(root string) string {
	d, err := loadBusiness(root)
	if err != nil || d == nil || !slices.Contains(unionCountries, strings.ToUpper(d.Country)) {
		return ""
	}
	return "eu"
}

// unionCountries are those of the European Economic Area.
var unionCountries = strings.Fields("AT BE BG HR CY CZ DK EE FI FR DE GR HU IE IT LV LT LU MT NL PL PT RO SK SI ES SE IS LI NO")

// boxKeys are the keys of the web app, made the first time.
func (o *pagesOnline) boxKeys(k *pagesKept) (*letterbox.Keys, error) {
	keys, err := loadBoxKeys(o.root, k.App)
	if !errors.Is(err, fs.ErrNotExist) {
		return keys, err
	}
	if k.Box != nil && k.Box.Key > 0 {
		return keysAnew(k)
	}
	if keys, err = letterbox.NewKeys(k.App); err != nil {
		return nil, err
	}
	return keys, saveBoxKeys(keys)
}

// keysAnew makes keys where those there were are lost. Their number is one no
// key had: a page still open would lock with the old one under it.
func keysAnew(k *pagesKept) (*letterbox.Keys, error) {
	keys, err := letterbox.NewKeys(k.App)
	if err != nil {
		return nil, err
	}
	keys.Letters[0].N = k.Box.Key + 1
	return keys, saveBoxKeys(keys)
}

// boxUp has the letterbox there, in this version and listening to this
// computer, and answers with what pages have to know of it. Where that did not
// work it answers with both: pages may go, and say how else the shop is
// reached until it does.
func (o *pagesOnline) boxUp(ctx context.Context, c *cloudput.Cloudflare, k *pagesKept) (*public.Letterbox, error) {
	if _, err := o.boxKeys(k); err != nil {
		return nil, err
	}
	if err := partsReady(ctx, o.root, k); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// What one part could not get ready waits, and nothing else for it.
		o.also(plainly(err))
	}
	keys, err := o.boxKeys(k)
	if err != nil {
		return nil, err
	}
	n, pub, err := keys.Public()
	if err != nil {
		return nil, err
	}
	now := pagesBox{Place: placeOf(o.root)}
	if k.Box != nil {
		now = *k.Box
	}
	// What is locked with a key that is lost opens nowhere.
	now.Key, now.Safe = n, max(now.Safe, keys.Letters[0].N)
	offer, err := offerOf(o.root, k, time.Now())
	if err != nil {
		return nil, err
	}
	with := offer.Needs()
	with.Parts, with.Pay, with.Push = with.Parts || now.With.Parts, with.Pay && keys.Pay != "", with.Push && keys.Push != ""
	anew := with != now.With || secretsOf(keys) != now.Secrets
	now.Anew = false
	to := &public.Letterbox{At: now.At, App: k.App, Key: n, Pub: pub}
	name := cloudput.BoxName(k.Name)
	if now.At != "" && now.Version >= js.Version && now.Listens == listensTo(keys) && !anew {
		// Somebody may have deleted it at Cloudflare.
		there, err := c.BoxThere(ctx, k.Account, name, k.App)
		switch {
		case err != nil && stops(ctx, err):
			return nil, err
		case err != nil:
			return to, err
		case there && now == *k.Box:
			return to, nil
		case there:
			return to, changePages(o.root, k, func(k *pagesKept) { k.Box = &now })
		}
	}
	if now.Version > js.Version {
		return nil, errors.New("your letterbox online is from a newer Quilzo than this one. Get the newest Quilzo first")
	}
	// Written down before it is there, so that one whose answer was lost is
	// known, and taken down with the pages.
	before := now
	before.Version, before.Listens = 0, ""
	if err := changePages(o.root, k, func(k *pagesKept) { k.Box = &before }); err != nil {
		return nil, err
	}
	o.say("Making the letterbox ready", 0, 0)
	box := cloudput.Box{Account: k.Account, Name: name, App: k.App, Place: now.Place, Sign: keys.Sign.Public(), Model: with.Model}
	box.Run, box.Modules = js.Modules(with.Parts)
	if with.Pay {
		box.Pay = keys.Pay
	}
	if with.Push {
		box.Push = keys.Push
	}
	at, err := c.PutBox(ctx, box, o.say)
	if err != nil {
		if stops(ctx, err) {
			return nil, err
		}
		there, aerr := c.AddressOf(ctx, k.Account, name, "")
		if aerr != nil {
			return nil, err
		}
		to.At = there.Site
		return to, err
	}
	now.At, now.Version, now.Listens, now.With = at, js.Version, listensTo(keys), with
	now.Secrets = secretsOf(keys)
	to.At = at
	return to, changePages(o.root, k, func(k *pagesKept) { k.Box = &now })
}

// stops is whether a letterbox that was not put there keeps the pages back as
// well: nothing would go with the same key, the name is somebody else's, or
// the person pressed Stop.
func stops(ctx context.Context, err error) bool {
	problem := (*cloudput.Problem)(nil)
	return ctx.Err() != nil || errors.Is(err, cloudput.ErrTaken) || errors.Is(err, cloudput.ErrAgain) ||
		errors.As(err, &problem) && (problem.Status == http.StatusUnauthorized || problem.Status == http.StatusForbidden)
}

// boxLeft is whether the pages went without their letterbox, or it needs more
// than it has. It is then made ready while Quilzo is open.
func (k *pagesKept) boxLeft() bool {
	live := k.live()
	return live != nil && live.Box != nil && k.Box != nil && (k.Box.Version == 0 || k.Box.Anew) && !k.Closing && !k.Unsure && !k.Copied
}

// mendBox puts it there after them: they know its address already.
func (o *pagesOnline) mendBox(by admin.Actor) error {
	return o.begin("letters.ready", by, func(ctx context.Context, c *cloudput.Cloudflare, at cloudput.Connection, k *pagesKept) (string, error) {
		if k.Account != at.Account || !k.boxLeft() {
			return "", nil
		}
		if _, err := o.boxUp(ctx, c, k); err != nil {
			return "", err
		}
		o.settle(ctx, k, nil, by)
		return "People can write to you there now", nil
	})
}

// tellBox has the letterbox take what the pages on their way have. A new one
// needs some seconds before it answers the first time.
func (o *pagesOnline) tellBox(ctx context.Context, k *pagesKept, wait time.Duration) error {
	keys, err := loadBoxKeys(o.root, k.App)
	if err != nil {
		return err
	}
	ready, done := context.WithTimeout(ctx, wait)
	defer done()
	if err := (&letterbox.Client{At: k.Box.At, Keys: keys, HTTP: boxHTTP}).Ready(ready); err != nil {
		return err
	}
	_, err = lookInto(ctx, o.root, func(l *boxLook) { l.mine = true })
	return err
}

// boxReadySoon is how long the pages wait for the letterbox. After that they go
// without it, and it is looked for while Quilzo is open.
var boxReadySoon = 15 * time.Second

// going writes down which pages are on their way, before the letterbox hears of
// them and anybody can see them: whatever happens next, what they write to is
// known here.
func (o *pagesOnline) going(k *pagesKept, s pagesSet) error {
	return changePages(o.root, k, func(k *pagesKept) {
		if k.Unsure {
			k.openStill(k.Going, time.Now())
		}
		k.Going, k.Closing, k.Emptied = &s, false, false
	})
}

// isLive is what is written down when another set answers from now on.
func (k *pagesKept) isLive(build string, now time.Time) {
	if was := k.live(); was != nil && was.Build != build {
		k.openStill(was, now)
	}
	k.Live, k.Unsure, k.Going, k.Moved, k.Copied, k.Strange = build, false, nil, now.UTC(), false, false
}

// settle is what is done when the pages are there: the letterbox takes what
// they have and nothing more, a message goes through it as a visitor's does,
// and links to buy that no page shows any more are closed. What Quilzo makes
// again by itself sells what it sold.
func (o *pagesOnline) settle(ctx context.Context, k *pagesKept, boxErr error, by admin.Actor) {
	if boxErr == nil {
		_, boxErr = lookInto(ctx, o.root, func(l *boxLook) { l.mine = true })
	}
	if boxErr != nil && k.Box != nil {
		o.also("Messages: getting ready. Until then your pages say how else people reach you.")
	}
	if by.Name == "" {
		return
	}
	if _, _, err := syncPay(o.root, sessionCaller(by)); err != nil {
		o.also("The links to buy were not brought up to date: " + plainly(err))
	}
}

// errUnread is a letterbox that was not taken down with letters in it.
var errUnread = errors.New("messages may still wait there, and they could not be fetched just now. Nothing was taken down. " +
	"Try again in a few minutes, or delete them unread")

// boxDown closes the letterbox, fetches what is in it, and takes it away. The
// pages are there still: whoever writes meanwhile reads how else the shop is
// reached.
func (o *pagesOnline) boxDown(ctx context.Context, c *cloudput.Cloudflare, k *pagesKept, unread bool) error {
	name := cloudput.BoxName(k.Name)
	if k.Box.At != "" && !unread {
		o.say("Fetching what people sent", 0, 0)
		if err := changePages(o.root, k, func(k *pagesKept) { k.Closing = true }); err != nil {
			return err
		}
		_, err := lookInto(ctx, o.root, func(l *boxLook) { l.shut = true })
		switch {
		case err == nil:
			if err := changePages(o.root, k, func(k *pagesKept) { k.Emptied = true }); err != nil {
				return err
			}
		case ctx.Err() != nil:
			return ctx.Err()
		case k.Emptied && errors.Is(err, letterbox.ErrNotThere):
			// Its address went in a try before this one, and nothing came
			// after all of it was fetched.
		default:
			// It may be gone already: taken away there, or by a try before
			// this one whose answer was lost.
			there, terr := c.BoxThere(ctx, k.Account, name, k.App)
			if terr != nil {
				return terr
			}
			if there {
				o.mu.Lock()
				o.unread = true
				o.mu.Unlock()
				return errUnread
			}
		}
	}
	o.say("Taking the letterbox down", 0, 0)
	if err := c.TakeBoxDown(ctx, k.Account, name, k.App); err != nil {
		return err
	}
	if err := letterboxGone(o.root); err != nil {
		return err
	}
	return changePages(o.root, k, func(k *pagesKept) { k.Box, k.Before = nil, nil })
}

// forgetBox forgets a letterbox that is gone: what was known of it, and its
// keys, for nothing locked with them can come any more.
func forgetBox(root, app string) error {
	if err := atomicfile.Remove(boxStatePath(root)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return forgetBoxKeys(app)
}

// proofPages is how many pages are looked at to see whether they are still the
// ones that were sent.
const proofPages = 12

// proofOf is the mark of the first page and of those that take something, by
// their address: what somebody who got in there would change.
func proofOf(files map[string][]byte) map[string]string {
	out := map[string]string{}
	for _, name := range slices.SortedFunc(maps.Keys(files), func(a, b string) int {
		return cmp.Or(cmp.Compare(strings.Count(a, "/"), strings.Count(b, "/")), strings.Compare(a, b))
	}) {
		if name != "index.html" && (path.Base(name) != "index.html" || !bytes.Contains(files[name], []byte(" data-box="))) {
			continue
		}
		if len(out) == proofPages && name != "index.html" {
			break
		}
		sum := sha256.Sum256(files[name])
		out["/"+strings.TrimSuffix(strings.TrimSuffix(name, "index.html"), "/")] = hex.EncodeToString(sum[:])
	}
	return out
}

// buysIn are the links to buy that the pages show, by their names at the
// payment company.
func buysIn(root string, files map[string][]byte) ([]string, error) {
	book, err := loadPayBook(root)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, l := range book.Links {
		if !l.Live() {
			continue
		}
		for name, body := range files {
			if path.Ext(name) == ".html" && hasLinkTo(body, l.URL) {
				out = append(out, l.Ref)
				break
			}
		}
	}
	return out, nil
}

// hasLinkTo is whether a page has a link to that address, and not only to a
// longer one that begins like it.
func hasLinkTo(page []byte, url string) bool {
	for {
		_, after, found := bytes.Cut(page, []byte(url))
		if !found {
			return false
		}
		if len(after) == 0 || !('0' <= after[0] && after[0] <= '9' || 'a' <= after[0]|0x20 && after[0]|0x20 <= 'z' || after[0] == '_' || after[0] == '-') {
			return true
		}
		page = after
	}
}

// buysClosed is whether one of those links sells nothing any more.
func buysClosed(root string, refs []string) (bool, error) {
	book, err := loadPayBook(root)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(book.Links, func(l pay.Link) bool { return !l.Live() && slices.Contains(refs, l.Ref) }), nil
}

// shownOnline is whether a page that is online, or on its way there, sells
// through a link. Such a link is closed only once no page shows it, so a new
// price here leaves nobody with a button that goes nowhere.
func shownOnline(root string) func(ref string) bool {
	k, err := loadPages(root)
	if err != nil || k.Site == "" && k.Going == nil {
		return func(string) bool { return false }
	}
	return func(ref string) bool {
		for _, s := range []*pagesSet{k.live(), k.Going} {
			// What a set from before this was kept shows is not known.
			if s != nil && (s.Buys == nil || slices.Contains(s.Buys, ref)) {
				return true
			}
		}
		return false
	}
}
