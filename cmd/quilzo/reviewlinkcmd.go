// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/mail"
	"github.com/quilzo/quilzo/internal/mailaddr"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// Review links: a draft for somebody outside the store to look at before
// it ships, a client, a legal reviewer, a subject expert, with a note on
// each section and an approval confirmed by mail.
//
//	quilzo review link [PAGE...] [--all] --for NAME --email ADDRESS [--until 7d]
//	quilzo review links
//	quilzo review unlink ID
//
// A link shows the pages it was made for as the draft was when it was made,
// rendered as they would publish: later edits do not reach it, and the
// commit it shows is recorded. Like a shared page (sharecmd.go) it holds a
// random secret, shown once, of which the store keeps a digest that is the
// id it is listed, logged and ended by; it lives thirty days at the most;
// and the public site serves it under /shared/ with the same headers, a
// banner on every page, and the site's own forms made inert.
//
// Under each section the reviewer may leave a note, and at the end of each
// page approve the draft or ask for changes, with plain forms and no script
// (internal/public reviewlink.go). Notes are kept per link, page and
// section in review-links/ID.json. A verdict is recorded only once the code
// mailed to the address the link was made for is typed back; with no mail
// set up, none is. None of it counts toward `review require N`, which is
// for this store's own people: `review status` and the Review screen show
// it beside the approvals that do.

// maxReviewLinkLife is the longest a review link lives, as a shared page.
const maxReviewLinkLife = MaxShareDays * 24 * time.Hour

func reviewLinksPath(root string) string { return filepath.Join(root, "review-links.json") }

// reviewActivityPath is where what was left on one link is kept: a file of
// its own, so a link's notes are changed without reading every other's.
func reviewActivityPath(root, id string) string {
	return filepath.Join(root, "review-links", id+".json")
}

// reviewLink is one link, as the store keeps it.
type reviewLink struct {
	// ID is a digest of the secret in the link's address (reviewLinkIDFor).
	ID    string   `json:"id"`
	Pages []string `json:"pages"`
	// All says the link was made for every page of the draft.
	All    bool   `json:"all,omitempty"`
	Commit string `json:"commit"`
	For    string `json:"for"`
	// Email is where the code that confirms a verdict is mailed. It is
	// kept here, in a file only the store's account reads, and is shown
	// everywhere else masked.
	Email string `json:"email"`
	// FormKey is the link's own random key, which the token in its forms
	// is made from.
	FormKey string    `json:"form_key"`
	By      string    `json:"by"`
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
	Revoked time.Time `json:"revoked,omitzero"`
}

func (l reviewLink) live(now time.Time) bool { return l.Revoked.IsZero() && now.Before(l.Expires) }

func (l reviewLink) public() public.ReviewLink {
	return public.ReviewLink{ID: l.ID, Pages: slices.Clone(l.Pages), Commit: l.Commit, For: l.For,
		Email: l.Email, FormKey: l.FormKey, Created: l.Created, Expires: l.Expires}
}

type reviewLinks struct {
	Links []reviewLink `json:"links"`
}

var reReviewSecret = lazyre.New(`^[0-9a-f]{32}$`)

// reviewLinkIDFor is the id a link's secret is kept and named by. Its own
// prefix, so it never stands for a shared page's secret, nor one for it.
func reviewLinkIDFor(secret string) string {
	sum := sha256.Sum256([]byte("quilzo review link\x00" + secret))
	return hex.EncodeToString(sum[:16])
}

func loadReviewLinks(root string) (reviewLinks, error) {
	var f reviewLinks
	return f, loadJSON(reviewLinksPath(root), &f)
}

// changeReviewLinks changes the links as they are when it is made. A link
// long ended is let go after a while, with what was left on it: the record
// of both is in the audit log.
func changeReviewLinks(root string, change func(*reviewLinks) error) error {
	return atomicfile.Update(reviewLinksPath(root), func(f *reviewLinks) error {
		if err := change(f); err != nil {
			return err
		}
		kept := f.Links[:0]
		for _, l := range f.Links {
			if time.Since(l.Expires) < 90*24*time.Hour {
				kept = append(kept, l)
				continue
			}
			if reReviewSecret.MatchString(l.ID) {
				_ = os.Remove(reviewActivityPath(root, l.ID))
				_ = os.Remove(reviewActivityPath(root, l.ID) + ".lock")
			}
		}
		f.Links = kept
		return nil
	})
}

// reviewName checks the name a link is made for: one line a person reads.
func reviewName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	switch {
	case name == "":
		return "", errMisused{errors.New("a review link names whom it is for: --for NAME")}
	case utf8.RuneCountInString(name) > 100:
		return "", errors.New("--for is a name of 100 characters at the most")
	case strings.IndexFunc(name, unicode.IsControl) >= 0:
		return "", errors.New("--for is a name, with no control characters")
	}
	return name, nil
}

// newReviewLink makes a link to pages of the draft as it is now, or to
// every page with all, and returns it with the secret in its address: the
// one time anybody is given it.
func newReviewLink(root string, s *store.Store, names []string, all bool, forName, email, by string,
	life time.Duration, now time.Time) (reviewLink, string, error) {
	if life <= 0 || life > maxReviewLinkLife {
		return reviewLink{}, "", fmt.Errorf("a review link lives at most %d days (--until 30d)", MaxShareDays)
	}
	forName, err := reviewName(forName)
	if err != nil {
		return reviewLink{}, "", err
	}
	email = strings.TrimSpace(email)
	if !mailaddr.Valid(email) {
		return reviewLink{}, "", errors.New("--email is not an address a code can be mailed to")
	}
	commit := s.GetRef(site.RefDraft)
	if commit == "" {
		return reviewLink{}, "", errors.New("there is no draft to review")
	}
	pages, err := site.PagesAt(s, commit)
	if err != nil {
		return reviewLink{}, "", err
	}
	var chosen []string
	if all {
		for name, body := range pages {
			if !site.IsBlock(body) {
				chosen = append(chosen, name)
			}
		}
		sort.Strings(chosen)
		if len(chosen) == 0 {
			return reviewLink{}, "", errors.New("the draft has no pages to review")
		}
	} else {
		for _, name := range names {
			body, ok := pages[name]
			if !ok {
				return reviewLink{}, "", errNotFound{fmt.Errorf("the draft has no page called %s", name)}
			}
			if site.IsBlock(body) {
				return reviewLink{}, "", fmt.Errorf("%s is a block, shown on the pages that reuse it; "+
					"name those pages instead", name)
			}
			if !slices.Contains(chosen, name) {
				chosen = append(chosen, name)
			}
		}
	}
	// Sixteen random bytes in the address, as a shared page's, and a key of
	// its own for the token its forms carry.
	secret, key := randomHex(16), randomHex(32)
	l := reviewLink{ID: reviewLinkIDFor(secret), Pages: chosen, All: all, Commit: commit, For: forName,
		Email: email, FormKey: key, By: by, Created: now.UTC(), Expires: now.Add(life).UTC()}
	return l, secret, changeReviewLinks(root, func(f *reviewLinks) error {
		f.Links = append(f.Links, l)
		return nil
	})
}

// revokeReviewLink ends a link at once.
func revokeReviewLink(root, id string, now time.Time) (reviewLink, error) {
	var out reviewLink
	err := changeReviewLinks(root, func(f *reviewLinks) error {
		for i := range f.Links {
			if f.Links[i].ID == id {
				if f.Links[i].Revoked.IsZero() {
					f.Links[i].Revoked = now.UTC()
				}
				out = f.Links[i]
				return nil
			}
		}
		return errNotFound{fmt.Errorf("no review link %s", id)}
	})
	return out, err
}

// findReviewLink is the live link whose address holds secret: by the
// digest of what was presented, against every link and in constant time,
// as a shared page is found.
func findReviewLink(root, secret string, now time.Time) (reviewLink, bool) {
	if !reReviewSecret.MatchString(secret) {
		return reviewLink{}, false
	}
	f, err := loadReviewLinks(root)
	if err != nil {
		return reviewLink{}, false
	}
	want := []byte(reviewLinkIDFor(secret))
	var found *reviewLink
	for i := range f.Links {
		if subtle.ConstantTimeCompare([]byte(f.Links[i].ID), want) == 1 {
			found = &f.Links[i]
		}
	}
	if found == nil || !found.live(now) {
		return reviewLink{}, false
	}
	return *found, true
}

// reviewLinkURL is where a link with this secret is opened.
func reviewLinkURL(root, secret string) string { return shareURL(root, secret) + "/" }

// reviewKey matches a section id that can name a note: the ids sections
// are given (internal/section id.go).
var reviewKey = lazyre.New(`^[0-9a-f]{8}$`)

// reviewSections is each section of a page, as a review link names it
// for a note: its id, and its place, kind and heading. The page itself is
// drawn as it would be published, with nothing put in it, so a reviewer
// approves what goes out: a section added for a form would number, count
// and alternate a layout's sections differently.
func reviewSections(body any, pages map[string]any) []public.ReviewSection {
	expanded, _ := site.ExpandBlocks(body, pages)
	m, ok := expanded.(map[string]any)
	if !ok {
		return nil
	}
	list, ok := m[section.Field].([]any)
	if !ok || len(list) == 0 {
		return nil
	}
	placed := section.On(expanded)
	secs := make([]public.ReviewSection, 0, min(len(list), 10000))
	seen := map[string]bool{}
	for i, entry := range list {
		if i > 9999 {
			break
		}
		key := section.IDOf(entry)
		if !reviewKey.MatchString(key) || seen[key] {
			key = "n" + strconv.Itoa(i+1)
		}
		seen[key] = true
		label := "section " + strconv.Itoa(i+1)
		if i < len(placed) {
			if placed[i].Kind != "" {
				label += ", " + placed[i].Kind
			}
			if l := strings.TrimSpace(placed[i].Label); l != "" {
				label += ": " + plaintext.Clip(l, 120, "…")
			}
		}
		secs = append(secs, public.ReviewSection{Key: key, Label: label})
	}
	return secs
}

// renderReviewPage renders a page of a review link as the draft was at
// its commit, through the same path a shared page takes.
func renderReviewPage(root string, design *Design, commit, page string, now time.Time) (public.ReviewPage, bool) {
	s, err := openEncrypted(root)
	if err != nil {
		return public.ReviewPage{}, false
	}
	pages, err := site.PagesAt(s, commit)
	if err != nil {
		return public.ReviewPage{}, false
	}
	body, ok := pages[page]
	if !ok {
		return public.ReviewPage{}, false
	}
	secs := reviewSections(body, pages)
	out, ok := renderDraftPage(root, design, s, commit, page, body, pages, now)
	if !ok {
		return public.ReviewPage{}, false
	}
	return public.ReviewPage{HTML: out, Sections: secs}, true
}

func readReviewActivity(root, id string) (public.ReviewActivity, error) {
	var a public.ReviewActivity
	if !reReviewSecret.MatchString(id) {
		return a, errors.New("not a review link")
	}
	return a, loadJSON(reviewActivityPath(root, id), &a)
}

// siteReviewLinks lets the public site serve review links and keep what
// is left on them.
func siteReviewLinks(root string, design *Design) *public.ReviewLinks {
	return &public.ReviewLinks{
		Open: func(secret string) (public.ReviewLink, bool) {
			l, ok := findReviewLink(root, secret, time.Now())
			return l.public(), ok
		},
		Render: func(l public.ReviewLink, page string) (public.ReviewPage, bool) {
			return renderReviewPage(root, design, l.Commit, page, time.Now())
		},
		Read: func(l public.ReviewLink) (public.ReviewActivity, error) { return readReviewActivity(root, l.ID) },
		Keep: func(l public.ReviewLink, change func(*public.ReviewActivity) error) error {
			if !reReviewSecret.MatchString(l.ID) {
				return errors.New("not a review link")
			}
			return atomicfile.Update(reviewActivityPath(root, l.ID), change)
		},
		// Asked per request, so setting up mail opens verdicts without a
		// restart.
		Ready: func() bool {
			m, err := loadMailer(root)
			return err == nil && m != nil
		},
		Mail: func(m mail.Message) error {
			mailer, err := loadMailer(root)
			if err != nil {
				return err
			}
			if mailer == nil {
				return errNoMail
			}
			return deliverMail(mailer, m)
		},
		Audit: func(action string, l public.ReviewLink, page string, ok bool, detail map[string]string) {
			outcome := audit.Success
			if !ok {
				outcome = audit.Denied
			}
			d := map[string]string{"link": l.ID, "reviewer": "outside"}
			maps.Copy(d, detail)
			resource := "/shared"
			if page != "" {
				resource = "/" + page
			}
			// An outside reviewer, by the link they hold: not a user of the
			// store, and nobody whose identity a credential proved.
			record(root, audit.Record{Action: action, Resource: resource, Outcome: outcome,
				Principal: "outside-reviewer:" + l.ID, Kind: audit.KindUnknown, Detail: d})
		},
	}
}

// outsideReview is the review links and what was left on them, for
// `review status` and the Review screen: the live links, and every note
// and verdict, newest first.
func outsideReview(root string, s *store.Store) (admin.OutsideReview, error) {
	out := admin.OutsideReview{Links: []admin.OutsideLink{}, Entries: []admin.OutsideEntry{}}
	f, err := loadReviewLinks(root)
	if err != nil || len(f.Links) == 0 {
		return out, err
	}
	now := time.Now()
	draft := s.GetRef(site.RefDraft)
	ids := map[string]map[string]string{}
	idsAt := func(commit string) map[string]string {
		if m, ok := ids[commit]; ok {
			return m
		}
		m, _ := site.PageIDsAt(s, commit)
		ids[commit] = m
		return m
	}
	// changed says whether any of pages reads differently in the draft now
	// than it did at commit.
	changed := func(commit string, pages []string) bool {
		if commit == draft || draft == "" {
			return false
		}
		then, now := idsAt(commit), idsAt(draft)
		for _, p := range pages {
			if then[p] != now[p] {
				return true
			}
		}
		return false
	}
	for _, l := range f.Links {
		moved := changed(l.Commit, l.Pages)
		if l.live(now) {
			out.Links = append(out.Links, admin.OutsideLink{ID: l.ID, For: l.For, Email: public.MaskEmail(l.Email),
				By: l.By, Pages: l.Pages, Commit: l.Commit, Created: l.Created, Expires: l.Expires,
				Revoked: l.Revoked, Live: true, Changed: moved})
		}
		act, aerr := readReviewActivity(root, l.ID)
		if aerr != nil {
			continue
		}
		for _, n := range act.Notes {
			where := n.Label
			if where == "" {
				where = n.Section
			}
			out.Entries = append(out.Entries, admin.OutsideEntry{At: n.At, Link: l.ID, For: l.For, Name: n.Name,
				What: "note", Page: n.Page, Section: where, Text: n.Text, Commit: n.Commit,
				Earlier: n.Commit != draft, Changed: changed(n.Commit, []string{n.Page})})
		}
		for _, v := range act.Verdicts {
			out.Entries = append(out.Entries, admin.OutsideEntry{At: v.At, Link: l.ID, For: l.For, Name: v.Name,
				What: verdictWhat(v.Verdict), Page: v.Page, Text: v.Note, Confirmed: v.Confirmed,
				Email: v.Email, Commit: v.Commit, Earlier: v.Commit != draft, Changed: changed(v.Commit, l.Pages)})
		}
		if p := act.Pending; p != nil && now.Before(p.Expires) {
			out.Entries = append(out.Entries, admin.OutsideEntry{At: p.Sent, Link: l.ID, For: l.For, Name: p.Name,
				What: verdictWhat(p.Verdict), Page: p.Page, Text: p.Note, Waiting: true,
				Email: public.MaskEmail(l.Email), Commit: l.Commit})
		}
	}
	// Newest first, also of two in one tick of the clock.
	slices.Reverse(out.Entries)
	sort.SliceStable(out.Entries, func(i, j int) bool { return out.Entries[i].At.After(out.Entries[j].At) })
	return out, nil
}

func verdictWhat(v string) string {
	if v == "approve" {
		return "approved"
	}
	return "asked for changes"
}

// outsideReviewHook is the Review screen's view of the review links.
func outsideReviewHook(root string) func() (admin.OutsideReview, error) {
	return func() (admin.OutsideReview, error) {
		s, err := openEncrypted(root)
		if err != nil {
			return admin.OutsideReview{}, err
		}
		return outsideReview(root, s)
	}
}

// showOutsideReview prints the review links and what was left on them,
// under `review status`.
func showOutsideReview(o admin.OutsideReview) {
	if len(o.Links) == 0 && len(o.Entries) == 0 {
		return
	}
	w.Human("\n%sreview links%s %s(approvals from outside are recorded and do not count toward review require)%s\n",
		bold, reset, dim, reset)
	for _, l := range o.Links {
		state := "unchanged since"
		if l.Changed {
			state = yellow + "the draft has changed since" + reset
		}
		w.Human("  for %s %s, until %s, commit %s, %s\n    %s%s: %s%s\n", onOneLine(l.For), l.Email,
			l.Expires.Local().Format("2 Jan 15:04"), short(l.Commit), state, dim, l.ID,
			onOneLine(strings.Join(l.Pages, ", ")), reset)
	}
	for _, e := range o.Entries {
		said := "not confirmed"
		switch {
		case e.Waiting:
			said = yellow + "waiting for the mailed code, not recorded" + reset
		case e.Confirmed:
			said = green + "confirmed by the code mailed to " + e.Email + reset
		}
		where := e.Page
		if e.Section != "" {
			where += ", " + e.Section
		}
		w.Human("  %s  %s %s on %s  [%s]\n", e.At.Local().Format("2 Jan 15:04"), onOneLine(e.Name), e.What,
			onOneLine(where), said)
		if e.Earlier {
			note := "on commit " + short(e.Commit) + ", an earlier draft"
			if e.Changed {
				note += "; its pages have changed since"
			}
			w.Human("    %s%s%s\n", yellow, note, reset)
		}
		if e.Text != "" {
			w.Human("    %s\n", indentedForTerminal(e.Text, "    "))
		}
	}
}

// reviewLinkMake is `quilzo review link`.
func reviewLinkMake(root string, args []string) error {
	fs := flag.NewFlagSet("review link", flag.ContinueOnError)
	all := fs.Bool("all", false, "every page of the draft")
	forName := fs.String("for", "", "whom the link is for, by name")
	email := fs.String("email", "", "their address, where the code that confirms a verdict is mailed")
	until := flagDuration(fs, "until", 7*24*time.Hour, "how long the link lives, up to 30d")
	var names []string
	if err := parseFlags(fs, args, &names, 1<<30); err != nil {
		return err
	}
	usage := errMisused{errors.New("usage: quilzo review link [PAGE...] [--all] --for NAME --email ADDRESS [--until 7d]")}
	switch {
	case *all && len(names) > 0:
		return errMisused{errors.New("name the pages, or --all for every page, not both")}
	case !*all && len(names) == 0:
		return usage
	case strings.TrimSpace(*forName) == "" || strings.TrimSpace(*email) == "":
		return usage
	}
	caller := resolveCaller(root, flagToken)
	// Showing a draft outside takes what publishing it takes, as sharing a
	// page does: whoever may publish every page the link shows.
	if *all {
		if err := authorise(root, caller, auth.ActPublish, "/"); err != nil {
			return err
		}
	} else {
		for _, name := range names {
			if err := authorise(root, caller, auth.ActPublish, "/"+name); err != nil {
				return err
			}
		}
	}
	if err := needStore(root); err != nil {
		return err
	}
	s, err := openEncrypted(root)
	if err != nil {
		return err
	}
	l, secret, err := newReviewLink(root, s, names, *all, *forName, *email, caller.Name, *until, time.Now())
	if err != nil {
		return err
	}
	record(root, caller.auditRecord("review.link.created", "/", audit.Success, map[string]string{
		"link": l.ID, "pages": truncate(strings.Join(l.Pages, ","), 200), "commit": short(l.Commit),
		"for": l.For, "address": public.MaskEmail(l.Email), "until": l.Expires.Format(time.RFC3339)}))
	url := reviewLinkURL(root, secret)
	if w.JSON(map[string]any{"id": l.ID, "url": url, "expires": l.Expires, "commit": l.Commit,
		"pages": l.Pages, "for": l.For, "email_masked": public.MaskEmail(l.Email)}) {
		return nil
	}
	// The address alone on stdout, since it holds the secret and is shown
	// once, and what is said of it on stderr.
	w.Human("%s%s%s\n", bold, url, reset)
	n := w.Notes()
	n.Human("  %sfor %s; %s as the draft is now (commit %s), until %s. This address is shown once, so copy it now. "+
		"A verdict is confirmed by a code mailed to %s and does not count toward review require; "+
		"quilzo review unlink %s ends it%s\n", n.Dim(), l.For, strings.Join(l.Pages, ", "), short(l.Commit),
		l.Expires.Local().Format("2 Jan 15:04"), public.MaskEmail(l.Email), l.ID, n.Reset())
	if m, merr := loadMailer(root); merr != nil || m == nil {
		n.Human("  %sno mail is set up (quilzo mail set), so the reviewer can leave notes and cannot approve%s\n",
			n.Dim(), n.Reset())
	}
	return nil
}

// reviewLinksList is `quilzo review links`.
func reviewLinksList(root string) error {
	caller := resolveCaller(root, flagToken)
	if err := authorise(root, caller, auth.ActEditDraft, "/"); err != nil {
		return err
	}
	f, err := loadReviewLinks(root)
	if err != nil {
		return err
	}
	// Whether the pages each link shows read differently in the draft now.
	changed := func(reviewLink) bool { return false }
	if s, serr := openEncrypted(root); serr == nil {
		if draft := s.GetRef(site.RefDraft); draft != "" {
			now, _ := site.PageIDsAt(s, draft)
			changed = func(l reviewLink) bool {
				if l.Commit == draft {
					return false
				}
				then, _ := site.PageIDsAt(s, l.Commit)
				for _, p := range l.Pages {
					if then[p] != now[p] {
						return true
					}
				}
				return false
			}
		}
	}
	now := time.Now()
	sort.Slice(f.Links, func(i, j int) bool { return f.Links[i].Created.After(f.Links[j].Created) })
	record(root, caller.auditRecord("review.link.listed", "/", audit.Success,
		map[string]string{"links": strconv.Itoa(len(f.Links))}))
	type listed struct {
		ID      string    `json:"id"`
		For     string    `json:"for"`
		Email   string    `json:"email_masked"`
		By      string    `json:"by"`
		Pages   []string  `json:"pages"`
		Commit  string    `json:"commit"`
		Created time.Time `json:"created"`
		Expires time.Time `json:"expires"`
		State   string    `json:"state"`
		Changed bool      `json:"changed"`
	}
	out := []listed{}
	for _, l := range f.Links {
		state := "live"
		switch {
		case !l.Revoked.IsZero():
			state = "revoked"
		case !l.live(now):
			state = "expired"
		}
		out = append(out, listed{ID: l.ID, For: l.For, Email: public.MaskEmail(l.Email), By: l.By, Pages: l.Pages,
			Commit: l.Commit, Created: l.Created, Expires: l.Expires, State: state, Changed: changed(l)})
	}
	if w.JSON(out) {
		return nil
	}
	if len(out) == 0 {
		w.Human("  %sno review links; quilzo review link PAGE --for NAME --email ADDRESS makes one%s\n", dim, reset)
		return nil
	}
	for _, l := range out {
		state := green + "until " + l.Expires.Local().Format("2 Jan 15:04") + reset
		if l.State != "live" {
			state = dim + l.State + reset
		}
		since := "unchanged since"
		if l.Changed {
			since = yellow + "the draft has changed since" + reset
		}
		w.Human("%s%s%s %s  %s, made by %s  [%s]\n    %s, commit %s, %s\n", bold, onOneLine(l.For), reset, l.Email,
			l.ID, onOneLine(l.By), state, onOneLine(strings.Join(l.Pages, ", ")), short(l.Commit), since)
	}
	return nil
}

// reviewUnlink is `quilzo review unlink ID`.
func reviewUnlink(root string, args []string) error {
	pos, err := positionals(args, 1)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{errors.New("usage: quilzo review unlink ID")}
	}
	caller := resolveCaller(root, flagToken)
	f, err := loadReviewLinks(root)
	if err != nil {
		return err
	}
	// By the id it is listed by, or by the address's secret.
	id, pages := pos[0], []string(nil)
	for _, l := range f.Links {
		if l.ID == pos[0] || l.ID == reviewLinkIDFor(pos[0]) {
			id, pages = l.ID, l.Pages
		}
	}
	// Whoever may edit every page the link shows may end it; a link nobody
	// made is asked about the whole site, so whether it exists is no
	// answer to somebody who may not.
	if len(pages) == 0 {
		pages = []string{""}
	}
	for _, p := range pages {
		if err := authorise(root, caller, auth.ActEditDraft, "/"+p); err != nil {
			return err
		}
	}
	l, err := revokeReviewLink(root, id, time.Now())
	if err != nil {
		return err
	}
	record(root, caller.auditRecord("review.link.revoked", "/", audit.Success, map[string]string{
		"link": l.ID, "for": l.For}))
	w.Human("  %srevoked: the link shows nothing from now on, and takes no more notes%s\n", green, reset)
	return nil
}
