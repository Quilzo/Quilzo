// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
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

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/mailaddr"
	"github.com/quilzo/quilzo/internal/register"
)

// quilzo person: one person, across every store that keeps something about
// them.
//
// A person asking what is kept about them, or to be forgotten, gives an
// address. What a site keeps about them was in six places, each with its
// own way to look and its own erasure: form submissions (`form erase`),
// bookings (`booking cancel --erase`), the newsletter (`newsletter
// remove`), accounts (`member remove`), meetings (`meeting erase`) and the
// register's subject map (`register erase`); records kept for members
// (`memberdata erase`) made seven, and reviews eight. An operator had to know all of them
// and find the person in each, and one missed was data kept that the
// person was told had gone.
//
// So the address is the person. It is put in the one form addresses are
// kept in (mailaddr.Normal), and each store is asked what it keeps about
// it: a submission or a booking that holds it, the newsletter's entry for
// it, the accounts linked to the pseudonym the register's subject map
// knows it by, the meetings where somebody was said to be it, and the
// subject map's entry with the words and files about them. Each is erased
// through the code that store's own command erases with, so there is one
// erasure of each, whichever command asks for it.
//
// What the stores hold stays where each keeps it. The submissions, the
// bookings and the list are written by the public site, which is confined
// away from the store's root (siteconfine.go): it cannot write the side
// store, and a site that could would let a flaw in the one process facing
// the internet rewrite whom the register's pseudonyms stand for. An
// account holds no address by design; it is linked to the person by their
// pseudonym (`person link`), so the address stays in the subject map alone.
//
// The admin's screen (internal/admin/oneperson.go) does the same through the
// same functions: personGather, personTaken, eraseKept and linkPerson. It is
// the only one of the two there is for a Quilzo that is online.
//
// The subject map's entry is the register's, and the register erases a
// person once, decided by somebody other than whoever asked, with a signed
// record of it (register.RaiseErasure). `person erase` asks for that in
// the same act and says what waits; every other store is erased at once.
// The audit log names the person by a keyed digest of the address, the
// log's own pseudonym of it, and never the address.

func declarePersoncmd() {
	registerCLI(cliModule{
		module:  "person",
		command: "person",
		heading: "personal data: one person in every store (find, export, erase)",
		help: "  quilzo person find EMAIL [--values]      what every store keeps about a person: what it is, where, since when, how\n" +
			"                                            long and why; what it holds only with --values\n" +
			"  quilzo person find NAME                  whose address goes with a name or a telephone number, and what is kept\n" +
			"                                            under it with no address\n" +
			"  quilzo person export EMAIL -o FILE       everything kept about them, what it holds included, as one file for them:\n" +
			"                                            a page to read when FILE ends in .html, and JSON when it does not; never\n" +
			"                                            over a file that is there\n" +
			"  quilzo person erase EMAIL --basis BASIS [--yes]  erase them from every store at once, each through its own\n" +
			"                                            erasure; the subject map's entry waits for a second person to decide;\n" +
			"                                            BASIS is request, objection, consent-withdrawn, no-longer-needed,\n" +
			"                                            unlawful or legal-obligation\n" +
			"  quilzo person link EMAIL --member ID     say a site account is theirs, so it is found and erased with the rest\n",
		run: cmdPerson,
		// One permission for all four: grant, which removing an account
		// already needs (quilzo member), and which reading what every store
		// keeps about somebody is no less than.
		needs: map[string]need{
			"person":        {action: auth.ActGrant, hint: "what is kept about a person, accounts included, is read and erased by whoever decides who has an account"},
			"person find":   {action: auth.ActGrant, hint: "what is kept about a person, accounts included, is read by whoever decides who has an account"},
			"person export": {action: auth.ActGrant, hint: "what is kept about a person, accounts included, is handed over by whoever decides who has an account"},
			"person erase":  {action: auth.ActGrant, hint: "an account is removed by whoever decides who has one, and a person's erasure removes theirs"},
			"person link":   {action: auth.ActGrant, hint: "whose an account is, is decided by whoever decides who has one"},
		},
		reads:  [][]string{{"person", "find", "nobody@example.com"}},
		absent: []string{"person", "export", "nobody@example.com", "-o", "nobody.json"},
	})
	register.Without("person", register.SurfaceMCP, "an agent must not read everything a site keeps about somebody "+
		"or erase them: that is decided by a person who may grant, and this command refuses any agent")
	register.Without("person", register.SurfaceAPI, "a program's token must not read everything kept about somebody "+
		"or erase them, and the command refuses one: a person does it in the admin or at the console")
}

func cmdPerson(root string, args []string) error {
	if len(args) == 0 {
		return personUsage()
	}
	caller := resolveCaller(root, flagToken)
	switch args[0] {
	case "find":
		return personFind(root, args[1:], caller)
	case "export":
		return personExport(root, args[1:], caller)
	case "erase":
		return personErase(root, args[1:], caller)
	case "link":
		return personLink(root, args[1:], caller)
	}
	return errMisused{fmt.Errorf("unknown person command %q; try find, export, erase or link", clip(args[0], 40))}
}

func personUsage() error {
	return errMisused{errors.New("usage: quilzo person find EMAIL|NAME [--values] | export EMAIL -o FILE | " +
		"erase EMAIL --basis BASIS [--yes] | link EMAIL --member ID")}
}

// personAddress is the address a person is found by, in the one form it is
// kept in, or the command line's mistake.
func personAddress(word string) (string, error) {
	addr, ok := mailaddr.Normal(word)
	if !ok {
		return "", errMisused{fmt.Errorf("%q is not an email address; a person is found by theirs", clip(word, 80))}
	}
	return addr, nil
}

// personCaller refuses anybody but a person: what is kept about somebody is
// read, handed over and erased by a person answering them, never by an
// agent or a program, whatever they are granted. It is asked after the
// policy, so a reader is refused for want of the permission.
func personCaller(root string, c *Caller, act auth.Action) error {
	if err := authorise(root, c, act, "/"); err != nil {
		return err
	}
	if c.Kind != audit.KindHuman || c.Actor != "" {
		return errBlocked{errors.New("what is kept about a person is read, handed over and erased by a person; " +
			"an agent or a program's token may not, whatever it is granted")}
	}
	return nil
}

// personDigest is how the audit log names a person: the log's own
// pseudonym of their address, under its key, so whoever holds the key can
// tell which person an entry was about and the log alone tells nobody.
// Empty where this account cannot read the key, and the entry then names
// nobody.
func personDigest(root, addr string) string {
	key, err := atomicfile.Read(auditKeyPath(root))
	if err != nil || len(key) == 0 {
		return ""
	}
	return audit.Pseudonym(key, addr)
}

// personHeld is one thing a store keeps about a person: what it is, where,
// since when, for how long and why, and, asked for, what it holds.
type personHeld struct {
	// Store is which store keeps it: forms, conversations, bookings, reviews,
	// newsletter, meetings, memberdata, members or register.
	Store string `json:"store"`
	// What it is, and Ref which one: an identifier, never a value.
	What string `json:"what"`
	Ref  string `json:"ref"`
	// At is when it was made or first kept.
	At time.Time `json:"at"`
	// Kept is the retention that applies, in words, and Until when it
	// ends; no Until is kept until somebody erases it.
	Kept  string     `json:"kept"`
	Until *time.Time `json:"until,omitempty"`
	// Why it is kept.
	Why string `json:"why"`
	// Values is what it holds, with --values and in an export.
	Values map[string]any `json:"values,omitempty"`
	// Unread is that it could not be read, so whether it is about them is
	// not known: an erasure leaves it, says so, and is not complete.
	Unread bool `json:"unread,omitempty"`
}

// personErased is what an erasure did in one store.
type personErased struct {
	Store  string `json:"store"`
	Erased int    `json:"erased"`
	// Waits is the subject map's erasure, asked for and not decided yet.
	Waits *raisedErasure `json:"waits,omitempty"`
}

// personKept is what one store keeps about a person, and how that store
// erases it.
type personKept struct {
	store string
	held  []personHeld
	// erase erases it through the store's own erasure, as c; nil when the
	// store keeps nothing about them.
	erase func(c *Caller, basis register.ErasureBasis) (personErased, error)
}

// personQuery is a person as every store is asked about them.
type personQuery struct {
	root   string
	addr   string
	values bool
	// subjects are the pseudonyms the subject map knows them by: the one
	// their address is filed under, then any other a map merged into it
	// gave them. None when the map does not name them.
	subjects []string
	reg      *register.Register
}

// personStores is every store asked, in the order they are listed and
// erased: the module stores first, at once, then the subject map, whose
// erasure waits for its decision.
var personStores = []struct {
	name string
	find func(q *personQuery) (personKept, error)
}{
	{"forms", personForms},
	{"conversations", personTalks},
	{"bookings", personBookings},
	{"reviews", personReviews},
	{"newsletter", personNewsletter},
	{"meetings", personMeetings},
	// Before the accounts: an account removed takes its records with it
	// (removeMember), and asked first they are counted and erased as the
	// records they are, through their own erasure.
	{"memberdata", personMemberData},
	{"members", personMembers},
	{"register", personRegister},
}

// personGather asks every store what it keeps about the person at addr.
func personGather(root, addr string, values bool) ([]personKept, error) {
	q, err := askAbout(root, addr, values)
	if err != nil {
		return nil, err
	}
	var kept []personKept
	for _, s := range personStores {
		k, err := s.find(q)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.name, err)
		}
		k.store = s.name
		for i := range k.held {
			k.held[i].Store = s.name
		}
		kept = append(kept, k)
	}
	return kept, nil
}

// askAbout is the question put to every store: the address, and the
// pseudonyms the subject map knows it by.
func askAbout(root, addr string, values bool) (*personQuery, error) {
	q := &personQuery{root: root, addr: addr, values: values}
	r, err := openRegister(root)
	if err != nil {
		return nil, err
	}
	q.reg = r
	if p, ok, err := r.Side().Lookup(addr); err != nil {
		return nil, fmt.Errorf("the subject map: %w", err)
	} else if ok {
		q.subjects = []string{p}
		others, err := r.Side().Others(p)
		if err != nil {
			return nil, fmt.Errorf("the subject map: %w", err)
		}
		sort.Strings(others)
		q.subjects = append(q.subjects, others...)
	}
	return q, nil
}

// personTotals is how many things each store keeps, and in all.
func personTotals(kept []personKept) (map[string]int, int) {
	counts := map[string]int{}
	all := 0
	for _, k := range kept {
		counts[k.store] = len(k.held)
		all += len(k.held)
	}
	return counts, all
}

// personDetail is an audit entry's detail about a person: their digest and
// how many things each store keeps, never what any of it says.
func personDetail(root, addr string, counts map[string]int) map[string]string {
	d := map[string]string{}
	if dg := personDigest(root, addr); dg != "" {
		d["person"] = dg
	}
	for store, n := range counts {
		d[store] = strconv.Itoa(n)
	}
	return d
}

// personNotes are what a reader of a find or an export is told about what
// is kept on purpose after a person is gone, so nothing reads as a promise
// it is not.
func personNotes() []string {
	return []string{
		"The audit log names the person by a keyed digest of the address, never the address, and keeps it: " +
			"every entry is part of a hash chain that still verifies after an erasure.",
		"An address that left the newsletter, or was removed from it, is kept as a keyed hash so an older list " +
			"imported again cannot put it back; the hash is not the address.",
		"An address that asked not to be asked how it was is kept as a keyed hash, so that it is not asked again; " +
			"the hash is not the address.",
		"A meeting keeps the name its transcript gave a speaker beside the words taken out; it finds the person " +
			"by the account they were said to be.",
		"What somebody bought is kept by the payment service and not here. Ask it, or look under Payments.",
	}
}

func personFind(root string, args []string, caller *Caller) error {
	fs := flag.NewFlagSet("person find", flag.ContinueOnError)
	values := fs.Bool("values", false, "show what each thing holds, not only where it is")
	var pos []string
	if err := parseFlags(fs, args, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{errors.New("usage: quilzo person find EMAIL|NAME [--values]")}
	}
	addr, isAddress := mailaddr.Normal(pos[0])
	if !isAddress {
		return personFindName(root, pos[0], caller)
	}
	if err := personCaller(root, caller, auth.ActGrant); err != nil {
		return err
	}
	kept, err := personGather(root, addr, *values)
	if err != nil {
		return err
	}
	counts, all := personTotals(kept)
	detail := personDetail(root, addr, counts)
	detail["values"] = strconv.FormatBool(*values)
	if err := recordE(root, caller.auditRecord("person.find", "/", audit.Success, detail)); err != nil {
		return err
	}
	held := []personHeld{}
	for _, k := range kept {
		held = append(held, k.held...)
	}
	if w.JSON(map[string]any{"address": addr, "held": held, "counts": counts, "notes": personNotes()}) {
		return nil
	}
	if all == 0 {
		w.Human("  nothing is kept about %s in any store\n", addr)
		return nil
	}
	w.Human("  %s%s%s: %s\n", bold, addr, reset, count(all, "thing")+" kept")
	for _, h := range held {
		until := ""
		if h.Until != nil {
			until = ", until " + h.Until.Format("2 Jan 2006")
		}
		w.Human("  %-11s %s %s%s%s, %s\n", h.Store, h.What, dim, onOneLine(h.Ref), reset, h.At.Format("2 Jan 2006"))
		w.Human("  %-11s   kept %s%s; %s\n", "", h.Kept, until, onOneLine(h.Why))
		if *values {
			for _, k := range slices.Sorted(maps.Keys(h.Values)) {
				w.Human("  %-11s   %s: %s\n", "", k, onOneLine(valueWords(h.Values[k])))
			}
		}
	}
	return nil
}

// valueWords is a value as one line of a terminal says it.
func valueWords(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// personExported is the file `person export` writes: what a person asking
// what is kept about them is owed, from every store, with what each thing
// is and why it is kept.
type personExported struct {
	Address  string         `json:"address"`
	Exported time.Time      `json:"exported"`
	Held     []personHeld   `json:"held"`
	Counts   map[string]int `json:"counts"`
	Notes    []string       `json:"notes"`
}

// personTaken is that file for the person at addr.
func personTaken(root, addr string) (personExported, error) {
	kept, err := personGather(root, addr, true)
	if err != nil {
		return personExported{}, err
	}
	counts, _ := personTotals(kept)
	doc := personExported{Address: addr, Exported: time.Now().UTC(), Held: []personHeld{}, Counts: counts, Notes: personNotes()}
	for _, k := range kept {
		doc.Held = append(doc.Held, k.held...)
	}
	return doc, nil
}

// data is the file for a program to read.
func (d personExported) data() ([]byte, error) {
	b, err := json.MarshalIndent(d, "", "  ")
	return append(b, '\n'), err
}

func personExport(root string, args []string, caller *Caller) error {
	fs := flag.NewFlagSet("person export", flag.ContinueOnError)
	to := fs.String("o", "", "the file to write; one that is there is never written over")
	var pos []string
	if err := parseFlags(fs, args, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 || strings.TrimSpace(*to) == "" {
		return errMisused{errors.New("usage: quilzo person export EMAIL -o FILE")}
	}
	addr, err := personAddress(pos[0])
	if err != nil {
		return err
	}
	if err := personCaller(root, caller, auth.ActGrant); err != nil {
		return err
	}
	// Refused before anything is read: what is there may be another
	// person's export.
	if _, err := os.Lstat(*to); err == nil {
		return errMisused{fmt.Errorf("%s is there already, and an export is never written over a file; name another", *to)}
	}
	doc, err := personTaken(root, addr)
	if err != nil {
		return err
	}
	all := len(doc.Held)
	if all == 0 {
		return errNotFound{fmt.Errorf("nothing is kept about %s in any store, so there is nothing to export", addr)}
	}
	body, err := doc.data()
	if strings.EqualFold(filepath.Ext(*to), ".html") {
		body, err = doc.page(siteName(root))
	}
	if err != nil {
		return err
	}
	// O_EXCL, so a file made since the look above is not written over
	// either; 0600, because it is everything kept about somebody.
	f, err := os.OpenFile(*to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return errMisused{fmt.Errorf("%s is there already, and an export is never written over a file; name another", *to)}
	}
	if err != nil {
		return err
	}
	if _, err := f.Write(body); err != nil {
		f.Close()
		_ = os.Remove(*to)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(*to)
		return err
	}
	// Counts and the digest; never the file's name, which may be theirs.
	if err := recordE(root, caller.auditRecord("person.export", "/", audit.Success,
		personDetail(root, addr, doc.Counts))); err != nil {
		return err
	}
	if w.JSON(map[string]any{"address": addr, "file": *to, "counts": doc.Counts}) {
		return nil
	}
	w.Human("  wrote %s: %s about %s\n", *to, count(all, "thing")+" kept", addr)
	return nil
}

func personErase(root string, args []string, caller *Caller) error {
	fs := flag.NewFlagSet("person erase", flag.ContinueOnError)
	basis := fs.String("basis", "", "the ground they are erased on: "+strings.Join(register.ErasureBasis("").Values(), ", "))
	yes := fs.Bool("yes", false, "erase them; at a terminal, without this, only say what would go")
	var pos []string
	if err := parseFlags(fs, args, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{errors.New("usage: quilzo person erase EMAIL --basis BASIS [--yes]")}
	}
	if !slices.Contains(register.ErasureBasis("").Values(), *basis) {
		return errMisused{fmt.Errorf("--basis is one of %s", strings.Join(register.ErasureBasis("").Values(), ", "))}
	}
	addr, err := personAddress(pos[0])
	if err != nil {
		return err
	}
	if err := personCaller(root, caller, auth.ActGrant); err != nil {
		return err
	}
	kept, err := personGather(root, addr, false)
	if err != nil {
		return err
	}
	counts, all := personTotals(kept)
	if all == 0 {
		return errNotFound{fmt.Errorf("nothing is kept about %s in any store, so there is nothing to erase", addr)}
	}
	var would []string
	for _, k := range kept {
		if len(k.held) > 0 {
			would = append(would, fmt.Sprintf("  %-11s %s", k.store, count(len(k.held), "thing")+" kept"))
		}
	}
	if erasureHeld(*yes, "this would erase "+addr+" from every store that keeps something about them:\n"+
		strings.Join(would, "\n")) {
		return nil
	}
	g := eraseKept(root, addr, kept, register.ErasureBasis(*basis), caller)
	done, faulty, unread, failed := g.Erased, g.Failed, g.Unread, g.err
	// What was erased is said either way, and what failed is the error.
	if !w.JSON(map[string]any{"address": addr, "basis": *basis, "erased": done, "counts": counts,
		"complete": g.complete(), "failed": faulty, "unread": unread}) {
		for _, e := range done {
			switch {
			case e.Waits != nil:
				w.Human("  %-11s the subject map's entry and %s: asked for, and nothing is erased until it is decided, by %s:\n"+
					"  %-11s   %s\n", e.Store, count(e.Erased, "entry")+" of text and files", e.Waits.decidedBy(), "", e.Waits.approve())
			default:
				w.Human("  %-11s %s erased\n", e.Store, count(e.Erased, "thing"))
			}
		}
		for _, h := range unread {
			w.Human("  %-11s not erased: %s\n  %-11s   %s\n  %-11s   %s\n", h.Store, h.What, "", onOneLine(h.Ref), "", h.Why)
		}
		if g.complete() {
			w.Human("  %s erased from every store that kept something about them\n", addr)
		}
	}
	if len(faulty) > 0 {
		return fmt.Errorf("erased %s; not erased from %s, which failed:\n%w", count(g.erased(), "thing"),
			strings.Join(faulty, ", "), failed)
	}
	if failed == nil && len(unread) > 0 {
		return fmt.Errorf("erased %s, and this is not complete: something in %s could not be read, and may be about them. "+
			"Once it is mended or taken away, run this again", count(g.erased(), "thing"), strings.Join(storesOf(unread), ", "))
	}
	return failed
}

// personGone is what an erasure did, store by store.
type personGone struct {
	Erased []personErased
	// Failed are the stores that could not, and Unread what could not be
	// read and so was left.
	Failed []string
	Unread []personHeld
	err    error
}

// complete is whether nothing about them is left but what waits for its own
// decision.
func (g personGone) complete() bool { return g.err == nil && len(g.Unread) == 0 }

func (g personGone) erased() int {
	n := 0
	for _, e := range g.Erased {
		n += e.Erased
	}
	return n
}

func storesOf(held []personHeld) []string {
	var out []string
	for _, h := range held {
		out = append(out, h.Store)
	}
	return out
}

// eraseKept erases what was found about the person at addr, for caller, and
// writes down that it did.
//
// Each store in turn, through its own erasure, and every one of them even
// when one fails: the stores are apart, and a damaged booking is no reason to
// keep somebody's newsletter address. What failed is said, store by store;
// asked again, find lists only what is left, so the erasure is finished by
// running it again once the fault is mended.
func eraseKept(root, addr string, kept []personKept, basis register.ErasureBasis, caller *Caller) personGone {
	g := personGone{Failed: []string{}, Unread: []personHeld{}}
	var faults []error
	for _, k := range kept {
		for _, h := range k.held {
			if h.Unread {
				g.Unread = append(g.Unread, h)
			}
		}
		if k.erase == nil || len(k.held) == 0 {
			continue
		}
		e, err := k.erase(caller, basis)
		e.Store = k.store
		if err != nil && goneMeanwhile(root, addr, k.store) {
			err = nil
		}
		if err != nil {
			faults = append(faults, fmt.Errorf("%s: %w", k.store, err))
			g.Failed = append(g.Failed, k.store)
			continue
		}
		g.Erased = append(g.Erased, e)
	}
	// And what a write that was stopped left of them, beside the stores.
	atomicfile.Sweep(root, time.Now())
	g.err = errors.Join(faults...)
	detail := personDetail(root, addr, nil)
	detail["basis"] = string(basis)
	if len(g.Failed) > 0 {
		detail["failed"] = strings.Join(g.Failed, ",")
	}
	if len(g.Unread) > 0 {
		detail["unread"] = strings.Join(storesOf(g.Unread), ",")
	}
	for _, e := range g.Erased {
		detail[e.Store] = strconv.Itoa(e.Erased)
		if e.Waits != nil {
			detail["erasure"] = string(e.Waits.Erasure)
		}
	}
	outcome := audit.Success
	if !g.complete() {
		outcome = audit.Failure
	}
	if err := recordE(root, caller.auditRecord("person.erase", "/", outcome, detail)); err != nil && g.err == nil {
		g.err = err
	}
	return g
}

// goneMeanwhile is whether a store keeps nothing about them any more: two
// people pressed Erase at once, or somebody left the newsletter while this
// ran, and what the store would not erase was not there.
func goneMeanwhile(root, addr, store string) bool {
	q, err := askAbout(root, addr, false)
	if err != nil {
		return false
	}
	for _, s := range personStores {
		if s.name == store {
			k, err := s.find(q)
			return err == nil && len(k.held) == 0
		}
	}
	return false
}

func personLink(root string, args []string, caller *Caller) error {
	fs := flag.NewFlagSet("person link", flag.ContinueOnError)
	id := fs.String("member", "", "the account's identifier, as quilzo member list shows it")
	var pos []string
	if err := parseFlags(fs, args, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 || strings.TrimSpace(*id) == "" {
		return errMisused{errors.New("usage: quilzo person link EMAIL --member ID")}
	}
	addr, err := personAddress(pos[0])
	if err != nil {
		return err
	}
	if err := personCaller(root, caller, auth.ActGrant); err != nil {
		return err
	}
	p, err := linkPerson(root, addr, *id, caller)
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{"address": addr, "member": *id, "subject": p}) {
		return nil
	}
	w.Human("  the account %s is %s's: it is found and erased with what else is kept about them\n", *id, addr)
	return nil
}

// linkPerson says that an account on the site is the person's at addr, and
// answers the pseudonym it is now kept under.
func linkPerson(root, addr, id string, caller *Caller) (register.ID, error) {
	store, err := openMembers(root)
	if err != nil {
		return "", err
	}
	if _, err := store.Get(id); err != nil {
		return "", errNotFound{fmt.Errorf("there is no account %s: %w", clip(id, 40), err)}
	}
	r, _, err := registerWriter(root, caller)
	if err != nil {
		return "", err
	}
	// The address goes in the subject map, the one place it is kept, and
	// the account holds only the pseudonym.
	p, err := r.SubjectFor(addr, "person")
	if err != nil {
		return "", err
	}
	if err := store.Link(id, string(p)); err != nil {
		return "", err
	}
	detail := personDetail(root, addr, nil)
	detail["member"] = id
	return p, recordE(root, caller.auditRecord("person.link", "/account", audit.Success, detail))
}
