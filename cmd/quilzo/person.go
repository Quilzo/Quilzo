// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/board"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/handoff"
	"github.com/quilzo/quilzo/internal/mailaddr"
	"github.com/quilzo/quilzo/internal/meeting"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/newsletter"
	"github.com/quilzo/quilzo/internal/rated"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/register/side"
)

// What each store keeps about a person, and how it erases it (personcmd.go).
// Each finder reads its store as the store's own command reads it, and
// each erasure is that command's own: eraseSubmissions, cancelBooking,
// removeSubscriber, eraseFromMeeting, eraseMemberRecords, removeMember and
// raiseErasure. A conversation had none, since each goes by itself after a
// while, so it is deleted here.

// exportFileLimit is the largest file an export carries the bytes of. A
// raw evidence file beside the register can be 64 MB; past this the
// export says what it is and where it is kept.
const exportFileLimit = 8 << 20

// keptUntil is when a retention period ends, as a held thing says it.
func keptUntil(t time.Time) *time.Time {
	t = t.UTC()
	return &t
}

// inDays is a number of days in words.
func inDays(d time.Duration) string {
	n := int(d.Hours() / 24)
	if n == 1 {
		return "1 day"
	}
	return fmt.Sprintf("%d days", n)
}

// personForms is every submission holding the address, in every form a
// submission is kept for, declared or not: a form taken off the site keeps
// what it collected until somebody erases it.
func personForms(q *personQuery) (personKept, error) {
	var k personKept
	set, err := loadForms(q.root)
	if err != nil {
		return k, err
	}
	names, err := formsHeld(q.root)
	if err != nil || len(names) == 0 {
		return k, err
	}
	st, err := openSubmissions(q.root)
	if err != nil {
		return k, err
	}
	var found []form.Submission
	for _, name := range names {
		subs, err := st.List(name)
		if disk := (*fs.PathError)(nil); errors.As(err, &disk) {
			return k, err
		} else if err != nil {
			continue // not a form's directory
		}
		// What could not be read is said, not left out: whose it is is not
		// known, and it goes at the form's time.
		if ids, err := st.Unread(name); err != nil {
			return k, err
		} else if len(ids) > 0 {
			k.held = append(k.held, personHeld{What: count(len(ids), "form submission") + " to " + name +
				" that could not be read, so nobody can say whose", Ref: strings.Join(ids, ", "),
				Kept: "until the form's time for them is up", Why: "damaged on the disk; look at them by hand", Unread: true})
		}
		f, declared := set.Get(name)
		for _, s := range subs {
			if !submissionNames(s, q.addr) {
				continue
			}
			found = append(found, s)
			at := time.Unix(s.At, 0).UTC()
			h := personHeld{What: "a form submission", Ref: s.Form + "/" + s.ID, At: at}
			if declared {
				h.Kept = inDays(f.Retention()) + " after it was sent"
				h.Until = keptUntil(at.Add(f.Retention()))
				h.Why = strings.TrimSpace(f.Purpose)
				if h.Why == "" {
					h.Why = strings.TrimSpace(f.Notice)
				}
				if f.Basis != "" {
					h.Why += " (lawful basis: " + f.Basis + ")"
				}
			} else {
				h.Kept = "until it is erased: the form is no longer declared, and nothing sweeps it"
				h.Why = "it was sent to the form " + s.Form + ", which the site no longer has"
			}
			if q.values {
				h.Values = submissionValues(st, s)
			}
			k.held = append(k.held, h)
		}
	}
	if len(found) > 0 {
		k.erase = func(c *Caller, _ register.ErasureBasis) (personErased, error) {
			n, err := eraseSubmissions(q.root, st, found, c)
			return personErased{Erased: n}, err
		}
	}
	return k, nil
}

// formsHeld is every form something is kept for, declared or not.
func formsHeld(root string) ([]string, error) {
	entries, err := os.ReadDir(submissionDir(root))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// eachSubmission is everything sent through every form that can be read.
func eachSubmission(root string) ([]form.Submission, error) {
	names, err := formsHeld(root)
	if err != nil || len(names) == 0 {
		return nil, err
	}
	st, err := openSubmissions(root)
	if err != nil {
		return nil, err
	}
	var out []form.Submission
	for _, name := range names {
		subs, err := st.List(name)
		if disk := (*fs.PathError)(nil); errors.As(err, &disk) {
			return nil, err
		} else if err != nil {
			continue // not a form's directory
		}
		out = append(out, subs...)
	}
	return out, nil
}

// submissionNames reports whether a submission holds the address: as the
// whole of a field, or as an address of its own in what somebody typed.
func submissionNames(s form.Submission, addr string) bool {
	for _, v := range s.Values {
		if mailaddr.In(v, addr) {
			return true
		}
	}
	return false
}

// submissionValues is everything a submission holds: the answers, where
// it came from, and its files.
func submissionValues(st *form.Store, s form.Submission) map[string]any {
	v := map[string]any{"answers": s.Values}
	if s.Source != "" {
		v["sent_from"] = s.Source
	}
	if len(s.Replies) > 0 {
		v["answered"] = s.Replies
	}
	if len(s.Notes) > 0 {
		v["notes"] = s.Notes
	}
	withFileValues(v, s.Files, func(ref form.FileRef) (form.FileRef, []byte, error) {
		_, data, err := st.File(s.Form, s.ID, ref.Field)
		return ref, data, err
	})
	return v
}

// withFileValues adds the files somebody sent to an export of what they
// sent: what each is, and what is in it when it is not too large to carry.
func withFileValues[T any](v map[string]any, held []T, read func(T) (form.FileRef, []byte, error)) {
	var files []map[string]any
	for _, one := range held {
		ref, data, err := read(one)
		f := map[string]any{"field": ref.Field, "name": ref.Name, "format": ref.Format, "size": ref.Size, "sha256": ref.SHA256}
		if err == nil && len(data) <= exportFileLimit {
			f["base64"] = base64.StdEncoding.EncodeToString(data)
		}
		files = append(files, f)
	}
	if len(files) > 0 {
		v["files"] = files
	}
}

// personBookings is every booking whose details hold the address.
func personBookings(q *personQuery) (personKept, error) {
	var k personKept
	if _, err := os.Stat(bookingsDir(q.root)); errors.Is(err, os.ErrNotExist) {
		return k, nil
	}
	book, err := openBookings(q.root)
	if err != nil {
		return k, err
	}
	all, err := book.AllDetails()
	if err != nil {
		return k, err
	}
	keep := time.Duration(booking.DefaultKeep) * 24 * time.Hour
	if s, err := loadBookingSetup(q.root); err == nil && s != nil {
		keep = s.Keep()
	}
	var ids []string
	for _, d := range all {
		if !mailaddr.In(d.Email, q.addr) && !mailaddr.In(d.Note, q.addr) && !mailaddr.In(d.Name, q.addr) {
			continue
		}
		ids = append(ids, d.ID)
		h := personHeld{What: "a booking for " + d.Service, Ref: d.ID, At: d.At.UTC(),
			Kept: inDays(keep) + " after the appointment", Why: "to keep the appointment, and to reach whoever made it about it"}
		if x, err := book.Find(d.ID); err == nil {
			h.Until = keptUntil(x.End().Add(keep))
			if !x.Live() {
				h.What += ", cancelled"
			}
		} else {
			h.Kept = "until the next sweep: the calendar no longer holds its time"
		}
		if q.values {
			h.Values = map[string]any{"name": d.Name, "email": d.Email, "service": d.Service, "start": d.Start, "booked": d.At}
			if d.Phone != "" {
				h.Values["phone"] = d.Phone
			}
			if d.Note != "" {
				h.Values["note"] = d.Note
			}
			if d.Source != "" {
				h.Values["made_through"] = d.Source
			}
		}
		k.held = append(k.held, h)
	}
	if len(ids) > 0 {
		k.erase = func(c *Caller, _ register.ErasureBasis) (personErased, error) {
			n := 0
			for _, id := range ids {
				var untold errUntold
				if err := cancelBooking(q.root, id, true, c); err != nil && !errors.As(err, &untold) {
					return personErased{Erased: n}, err
				}
				n++
			}
			return personErased{Erased: n}, nil
		}
	}
	return k, nil
}

// personReviews is what they were asked about, and said, after a visit or an
// order: filed under a keyed hash of the address the question went to.
func personReviews(q *personQuery) (personKept, error) {
	var k personKept
	st := saidStore(q.root)
	if _, err := os.Stat(st.Dir); errors.Is(err, os.ErrNotExist) {
		return k, nil
	}
	who, err := reviewWho(q.root, q.addr)
	if err != nil {
		return k, err
	}
	all, err := st.By(who)
	if err != nil {
		return k, err
	}
	answers, err := loadReviewAnswers(q.root)
	if err != nil {
		return k, err
	}
	var ids []string
	for _, e := range all {
		ids = append(ids, e.ID)
		h := personHeld{What: "a review of " + e.What + ", shown on the site", Ref: e.ID, At: e.Asked.UTC(),
			Kept: "until they take it back, or it is erased", Why: "they said how it was, for the next customer to read"}
		if e.Said == nil {
			h.What, h.Kept, h.Until = "a question how "+e.What+" was, not answered", inDays(rated.Keep)+" after it was asked", keptUntil(e.Asked.Add(rated.Keep))
			h.Why = "to know their answer from anybody else's"
		}
		if q.values {
			h.Values = map[string]any{"about": e.What, "day": e.Day}
			if e.Said != nil {
				h.Values["stars"], h.Values["words"], h.Values["name"], h.Values["said"] = e.Said.Stars, e.Said.Words, e.Said.Name, e.Said.At
			}
			if a := answers[e.ID]; a.Words != "" {
				h.Values["answered"] = a.Words
			}
		}
		k.held = append(k.held, h)
	}
	damaged, err := st.Unread()
	if err != nil {
		return k, err
	}
	for _, id := range damaged {
		k.held = append(k.held, personHeld{What: "a review that cannot be read, which may be theirs", Ref: id,
			Kept: "until somebody mends it or takes it away", Why: "damaged on the disk; look at it by hand", Unread: true})
	}
	if len(ids) > 0 {
		k.erase = func(c *Caller, _ register.ErasureBasis) (personErased, error) {
			n, err := forgetReviews(q.root, ids, c)
			return personErased{Erased: n}, err
		}
	}
	return k, nil
}

// personNewsletter is the newsletter's entry for the address, found by its
// keyed id as signing up finds it, without reading the list.
func personNewsletter(q *personQuery) (personKept, error) {
	var k personKept
	if _, err := os.Stat(newsletterDir(q.root)); errors.Is(err, os.ErrNotExist) {
		return k, nil
	}
	l, err := openNewsletter(q.root)
	if err != nil {
		return k, err
	}
	id := l.ID(q.addr)
	s, err := l.Get(id)
	if errors.Is(err, newsletter.ErrNotFound) {
		return k, nil
	}
	if err != nil {
		return k, err
	}
	h := personHeld{What: "a newsletter subscription", Ref: id, At: s.At.UTC(),
		Why: "they asked for the newsletter: " + s.Consent}
	if s.Confirmed.IsZero() {
		h.What += ", not confirmed"
		h.Kept = "a week after the last link was sent, unless they confirm"
		h.Until = keptUntil(s.At.Add(newsletter.Keep))
	} else {
		h.Kept = "until they leave, or are removed"
	}
	if q.values {
		h.Values = map[string]any{"email": s.Email, "joined": s.At, "how": s.Source, "agreed_to": s.Consent}
		if s.Name != "" {
			h.Values["name"] = s.Name
		}
		if s.Page != "" {
			h.Values["page"] = s.Page
		}
		if !s.Confirmed.IsZero() {
			h.Values["confirmed"] = s.Confirmed
		}
	}
	k.held = append(k.held, h)
	k.erase = func(c *Caller, _ register.ErasureBasis) (personErased, error) {
		was, err := removeSubscriber(q.root, id, c)
		if err != nil || !was {
			return personErased{}, err
		}
		return personErased{Erased: 1}, nil
	}
	return k, nil
}

// personTalks is every conversation a chatbot handed to a person in which the
// address was written, by the visitor or in an answer. A visitor is not asked
// who they are, so what they typed is the only thing that says.
func personTalks(q *personQuery) (personKept, error) {
	var k personKept
	st := handoffStore(q.root)
	all, err := st.List()
	if err != nil {
		return k, err
	}
	keep := handoffKeep(q.root)
	var found []handoff.Conversation
	for _, c := range all {
		if !talkNames(c, func(s string) bool { return mailaddr.In(s, q.addr) }) {
			continue
		}
		found = append(found, c)
		d := keep(c.Assistant)
		if d <= 0 {
			d = handoff.DefaultDays * 24 * time.Hour
		}
		h := personHeld{What: "a conversation with you, " + count(len(c.Messages), "message"), Ref: c.Assistant + "/" + c.ID,
			At: c.Opened.UTC(), Kept: inDays(d) + " after the last message", Until: keptUntil(c.Last.Add(d)),
			Why: "they asked to talk to a person"}
		if q.values {
			var said []map[string]any
			for _, m := range c.Messages {
				by := "them"
				if m.From == handoff.Person {
					by = m.By
				}
				said = append(said, map[string]any{"at": m.At, "by": by, "text": m.Text})
			}
			h.Values = map[string]any{"messages": said}
			if c.Question != "" {
				h.Values["asked"] = c.Question
			}
		}
		k.held = append(k.held, h)
	}
	damaged, err := st.Unread()
	if err != nil {
		return k, err
	}
	if len(damaged) > 0 {
		k.held = append(k.held, personHeld{What: count(len(damaged), "conversation") + " that could not be read, so nobody can say whose",
			Ref: strings.Join(damaged, ", "), Kept: "until the time conversations are kept is up",
			Why: "damaged on the disk; look at it by hand", Unread: true})
	}
	if len(found) > 0 {
		k.erase = func(c *Caller, _ register.ErasureBasis) (personErased, error) {
			n := 0
			for _, one := range found {
				if err := st.Delete(one.Assistant, one.ID); err != nil && !errors.Is(err, handoff.ErrNotFound) {
					return personErased{Erased: n}, err
				}
				n++
				if err := recordE(q.root, c.auditRecord("handoff.erase", "/ask/"+one.Assistant, audit.Success,
					map[string]string{"conversation": one.ID})); err != nil {
					return personErased{Erased: n}, err
				}
			}
			return personErased{Erased: n}, nil
		}
	}
	return k, nil
}

// talkNames is whether anything said in a conversation holds what is looked
// for.
func talkNames(c handoff.Conversation, has func(string) bool) bool {
	return has(c.Question) || slices.ContainsFunc(c.Messages, func(m handoff.Message) bool { return has(m.Text) })
}

// personMeetings is every meeting somebody was said to be the address in
// (quilzo meeting who): the account a commitment waits for.
func personMeetings(q *personQuery) (personKept, error) {
	var k personKept
	all, err := meeting.At(q.root).List()
	if err != nil {
		return k, err
	}
	keep := meetingKeep(q.root)
	type spoke struct{ id, name string }
	var who []spoke
	for _, m := range all {
		for _, sp := range m.People {
			if sp.Is == "" || !auth.SamePerson(sp.Is, q.addr) {
				continue
			}
			who = append(who, spoke{m.ID, sp.Name})
			said := 0
			var words []string
			for _, s := range m.Spans {
				if s.Speaker == sp.Name && !s.Erased {
					said++
					words = append(words, s.Text)
				}
			}
			h := personHeld{What: "a meeting they spoke in, " + count(said, "span"), Ref: m.ID + " as " + sp.Name,
				At: m.Imported.UTC(), Why: "what they said in " + m.Title + ", for its minutes and what people agreed to do",
				Kept: "until the meeting is removed"}
			if keep > 0 {
				h.Kept = inDays(keep) + " after its transcript was brought in"
				h.Until = keptUntil(m.Imported.Add(keep))
			}
			if q.values {
				h.Values = map[string]any{"meeting": m.Title, "held": m.Held, "name": sp.Name, "is": sp.Is, "said": words}
				if sp.Where != "" {
					h.Values["where"] = sp.Where
				}
				if sp.Consent != nil {
					h.Values["consent"] = sp.Consent
				}
			}
			k.held = append(k.held, h)
		}
	}
	if len(who) > 0 {
		k.erase = func(c *Caller, _ register.ErasureBasis) (personErased, error) {
			n := 0
			for _, s := range who {
				if _, err := eraseFromMeeting(q.root, s.id, s.name, true, c); err != nil {
					return personErased{Erased: n}, err
				}
				n++
			}
			return personErased{Erased: n}, nil
		}
	}
	return k, nil
}

// personMemberData is every record kept for one of the person's accounts,
// in every collection kept for members, declared or not, and every record
// whose answers hold their address: a record somebody sent about them, or
// one they sent before their account was linked to them.
func personMemberData(q *personQuery) (personKept, error) {
	var k personKept
	st, err := heldMemberData(q.root)
	if err != nil || st == nil {
		return k, err
	}
	set, err := memberdata.Load(q.root)
	if err != nil {
		return k, err
	}
	owners := map[string]bool{}
	if len(q.subjects) > 0 {
		if _, err := os.Stat(membersDir(q.root)); err == nil {
			members, err := openMembers(q.root)
			if err != nil {
				return k, err
			}
			ms, err := members.OfSubject(q.subjects...)
			if err != nil {
				return k, err
			}
			for _, m := range ms {
				owners[m.ID] = true
			}
		}
	}
	every, bad, err := memberUnread(st.Every())
	if err != nil {
		return k, err
	}
	// Of their own accounts, everything goes, the directories whole; of
	// anybody else's, the records whose answers name them.
	var found []memberdata.Record
	theirs := map[string]bool{}
	for _, r := range every {
		hit := owners[r.Owner]
		for _, v := range r.Values {
			if hit {
				break
			}
			hit = mailaddr.In(v, q.addr)
		}
		if !hit {
			continue
		}
		if owners[r.Owner] {
			theirs[r.Owner] = true
		} else {
			found = append(found, r)
		}
		h := personHeld{What: "a record kept for a member's account, in " + r.Collection,
			Ref: r.Collection + "/" + r.ID, At: r.Created.UTC()}
		if c, declared := set.Get(r.Collection); declared {
			// One kept until its owner deletes it has no day it goes on
			// (memberdata.Collection.UntilErased).
			h.Kept = c.Kept()
			if !c.UntilErased {
				h.Until = keptUntil(r.Updated.Add(c.Retention()))
			}
			h.Why = strings.TrimSpace(c.Purpose) + " (lawful basis: " + c.Basis + ")"
		} else {
			h.Kept = "until it is erased: the collection is no longer kept for members, and nothing sweeps it"
			h.Why = "it was kept in " + r.Collection + ", which the site no longer has"
		}
		if q.values {
			if c, declared := set.Get(r.Collection); declared {
				r = c.Worked(r, time.Now())
			}
			h.Values = map[string]any{"account": r.Owner, "answers": r.Values, "sent": r.Created, "changed": r.Updated}
			withFileValues(h.Values, r.Files, func(kf memberdata.Kept) (form.FileRef, []byte, error) {
				_, data, err := st.File(r, kf.Field, false)
				return kf.FileRef, data, err
			})
		}
		k.held = append(k.held, h)
	}
	// What could not be read is said, not left out. One in their own
	// account's directory is theirs, and goes with the rest; one in
	// anybody else's cannot be searched for their address, and the export
	// says so, so it is not taken for a store that holds nothing of them.
	others := 0
	for _, u := range bad {
		if !owners[u.Owner] {
			others++
			continue
		}
		theirs[u.Owner] = true
		h := personHeld{What: "a record kept for a member's account, in " + u.Collection + ", which could not be read",
			Ref: u.Collection + "/" + u.ID, Kept: "until it is erased",
			Why: "it is kept for one of their accounts; what it says is not known, because it could not be read"}
		if q.values {
			h.Values = map[string]any{"account": u.Owner, "answers": "could not be read"}
		}
		k.held = append(k.held, h)
	}
	if others > 0 {
		k.held = append(k.held, personHeld{What: fmt.Sprintf("%s kept for other accounts that could not be read, "+
			"so whether they name this person is not known", count(others, "record")),
			Ref: "memberdata", Kept: "until it is erased",
			Why:    "App data lists them, for somebody to look at and erase what is theirs",
			Unread: true})
	}
	if len(found) > 0 || len(theirs) > 0 {
		k.erase = func(c *Caller, _ register.ErasureBasis) (personErased, error) {
			n := 0
			for _, owner := range slices.Sorted(maps.Keys(theirs)) {
				m, err := eraseMemberOwner(q.root, st, "", owner, c)
				n += m
				if err != nil {
					return personErased{Erased: n}, err
				}
			}
			m, err := eraseMemberRecords(q.root, st, found, c)
			return personErased{Erased: n + m}, err
		}
	}
	return k, nil
}

// personMembers is every account linked to the person's pseudonym (quilzo
// person link), with the posts it wrote, which go with it.
func personMembers(q *personQuery) (personKept, error) {
	var k personKept
	if len(q.subjects) == 0 {
		return k, nil
	}
	if _, err := os.Stat(membersDir(q.root)); errors.Is(err, os.ErrNotExist) {
		return k, nil
	}
	store, err := openMembers(q.root)
	if err != nil {
		return k, err
	}
	ms, err := store.OfSubject(q.subjects...)
	if err != nil {
		return k, err
	}
	posts, err := openPosts(q.root)
	if err != nil {
		return k, err
	}
	// What could not be read is said, not left out, and said again when
	// their account has gone and it is still there.
	damaged, err := posts.Unread()
	if err != nil {
		return k, err
	}
	if len(damaged) > 0 {
		k.held = append(k.held, personHeld{What: count(len(damaged), "post") + " that could not be read, so nobody can say whose",
			Ref: strings.Join(damaged, ", "), Kept: "until somebody deletes it",
			Why: "damaged on the disk; look at it by hand, and take it away under Boards", Unread: true})
	}
	var ids []string
	for _, m := range ms {
		ids = append(ids, m.ID)
		written := len(posts.ByAuthor(m.ID))
		h := personHeld{What: "an account on the site, with " + count(written, "post"), Ref: m.ID, At: m.Created.UTC(),
			Kept: "until the account is deleted", Why: "their account on the site, which signing in needs"}
		if q.values {
			var keys []map[string]any
			for _, c := range m.Passkeys {
				key := map[string]any{"label": c.Label, "added": time.Unix(c.CreatedAt, 0).UTC()}
				if c.LastUsed > 0 {
					key["last_used"] = time.Unix(c.LastUsed, 0).UTC()
				}
				keys = append(keys, key)
			}
			h.Values = map[string]any{"name": m.Name, "joined": m.Created, "last_seen": m.LastSeen, "disabled": m.Disabled,
				"passkeys": keys, "unused_recovery_codes": m.Recovery, "sessions": store.Sessions(m.ID)}
			places, err := memberLockout(q.root).Places(m.ID)
			if err != nil {
				return k, err
			}
			if len(places) > 0 {
				h.Values["signed_in_from"] = places
			}
			var wrote []map[string]any
			for _, post := range posts.ByAuthor(m.ID) {
				wrote = append(wrote, map[string]any{"board": post.Board, "thread": post.Thread, "written": post.Created,
					"as": post.Name, "words": post.Body, "state": post.State})
			}
			if len(wrote) > 0 {
				h.Values["posts"] = wrote
			}
		}
		k.held = append(k.held, h)
	}
	if len(ids) > 0 {
		k.erase = func(c *Caller, _ register.ErasureBasis) (personErased, error) {
			n := 0
			for _, id := range ids {
				err := removeMember(q.root, store, id, func(id string) error {
					return recordE(q.root, c.auditRecord("member.removed", "/account", audit.Success,
						map[string]string{"member": id}))
				})
				// The account is gone; what could not be read is said with
				// what the other stores could not read.
				var left *board.UnreadError
				if err != nil && !errors.As(err, &left) {
					return personErased{Erased: n}, err
				}
				n++
			}
			return personErased{Erased: n}, nil
		}
	}
	return k, nil
}

// personRegister is the subject map's entry for the person, and every
// entry of words and files the side store keeps about them, beside the
// register. The register erases them, through its own decision.
func personRegister(q *personQuery) (personKept, error) {
	var k personKept
	if len(q.subjects) == 0 {
		return k, nil
	}
	s := q.reg.Side()
	seen := map[string]bool{}
	entries := 0
	// An erasure asked for and not decided yet, which `find` says beside
	// the entry it will erase.
	waiting := map[register.ID]bool{}
	if ps, err := q.reg.Proposals(); err == nil {
		for _, p := range ps {
			waiting[p.ID] = true
		}
	}
	for _, id := range q.subjects {
		mapped, err := s.Who(id)
		if err != nil {
			continue // erased, or never there: nothing of them is kept under it
		}
		h := personHeld{What: "whose a code in the security records is (the subject map)", Ref: id, At: mapped.Created.UTC(),
			Kept: "until the person is erased, which a second person decides",
			Why:  "the security records name people by a code, and this says whose it is"}
		if waiting[register.ErasureID(register.ID(id))] {
			h.What += ", its erasure asked for and waiting for a decision"
		}
		if q.values {
			h.Values = map[string]any{"name": mapped.Name, "type": mapped.Type}
		}
		k.held = append(k.held, h)
		about, err := s.About(id)
		if err != nil {
			return k, err
		}
		for _, e := range about {
			if seen[e.Digest] {
				continue
			}
			seen[e.Digest] = true
			entries++
			k.held = append(k.held, sideHeld(s, e, q.values))
		}
	}
	if len(k.held) == 0 {
		return k, nil
	}
	k.erase = func(c *Caller, basis register.ErasureBasis) (personErased, error) {
		r, by, err := registerWriter(q.root, c)
		if err != nil {
			return personErased{}, err
		}
		// Asked by the person themselves, on the grounds only they can
		// give; on the others, by whoever enters it.
		var asked register.ID
		switch basis {
		case "request", "objection", "consent-withdrawn":
			asked = register.ID(q.subjects[0])
		}
		raised, err := raiseErasure(q.root, c, r, by, register.ID(q.subjects[0]), basis, asked)
		if err != nil {
			return personErased{}, err
		}
		return personErased{Erased: entries, Waits: &raised}, nil
	}
	return k, nil
}

// sideHeld is one entry of the side store as a person is told it: which
// kinds of record hold it, since when, and how long each keeps it.
func sideHeld(s *side.Store, e side.Entry, values bool) personHeld {
	what := "words written about them"
	if e.Media != "text" {
		what = "a file about them (" + e.Media + ")"
	}
	var kinds []string
	for kind := range e.Kinds {
		kinds = append(kinds, kind)
	}
	sort.Strings(kinds)
	h := personHeld{What: what, Ref: e.Digest, At: time.Unix(e.First, 0).UTC(),
		Why: "a register record of the kind " + strings.Join(kinds, ", ") + " names it"}
	// Kept until every kind holding it has kept it as long as it keeps
	// anything, and until somebody erases it if one kind keeps it so.
	var last time.Time
	forever := false
	for kind, put := range e.Kinds {
		keep := register.RetentionOf(register.Kind(kind))
		if keep <= 0 {
			forever = true
			break
		}
		if end := time.Unix(put, 0).Add(keep); end.After(last) {
			last = end
		}
	}
	if forever || last.IsZero() {
		h.Kept = "until the person is erased"
	} else {
		h.Kept = "as long as the kinds of record holding it keep it"
		h.Until = keptUntil(last)
	}
	if values {
		h.Values = map[string]any{"media": e.Media, "size": e.Size}
		if content, err := s.Get(e.Digest); err == nil {
			switch {
			case e.Media == "text":
				h.Values["words"] = string(content)
			case len(content) <= exportFileLimit:
				h.Values["base64"] = base64.StdEncoding.EncodeToString(content)
			default:
				h.Values["kept"] = "too large to carry here; it is in the side store under its digest"
			}
		}
	}
	return h
}
