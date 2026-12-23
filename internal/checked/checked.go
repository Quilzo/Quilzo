// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package checked records that somebody confirmed a page is still true.
//
// # The question nothing here could answer
//
// "When did anybody last look at this?" A page is written, published, and then
// sits there. Prices change, a law changes, the person named on the contact
// page leaves, and nothing in the tool says so — because nothing distinguishes
// a page that is right from a page that nobody has read in three years.
//
// It is the most ordinary content-governance requirement there is, and the one
// this program had no answer for: the history says when a page was last
// *edited*, which is a different question. A page that has not been edited in
// three years is either perfectly accurate or badly out of date, and the
// history cannot tell you which.
//
// # Why the record carries a hash
//
// The same reason collab.Approval and note.Note carry one: the thing being
// vouched for can change afterwards, and a check that silently starts applying
// to different words is worse than no check.
//
// So a check is about the page as it stood. Edit the page and the check does
// not follow it — which is right, because an edit is somebody changing the
// content and not somebody confirming it. internal/i18n already does exactly
// this for translations, recording "the hash of the source it was made from,
// so staleness is exact".
//
// # Why these are not in the store
//
// A check is a statement about content rather than content, it is superseded
// by the next one, and the store cannot forget. Same conclusion as
// internal/form and internal/note, reached the same way.
//
// # Why an interval and not a date
//
// A due date has to be moved by hand every time, so it stops being moved. An
// interval is set once — "this needs looking at twice a year" — and the due
// date follows from the last check. The default is configuration, so a site
// with one answer for everything sets it once and names nothing per page.
package checked

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/config"
)

// A Record is one confirmation that a page was right.
type Record struct {
	Page string `json:"page"`
	// Content is the hash of what was checked. See the package comment.
	Content string `json:"content"`
	By      string `json:"by"`
	At      int64  `json:"at"`
	// Every is how long until it should be looked at again, as a duration
	// string. Empty means the site's default applies, which is the ordinary
	// case: most sites have one answer.
	Every string `json:"every,omitempty"`
	// Note is what they want the next person to know. Optional, and the part
	// that makes a record worth reading rather than counting.
	Note string `json:"note,omitempty"`
	// Owner is who this page is somebody's job, which is not the same
	// question as who last read it.
	//
	// By is the past tense and Owner is the present one. Survey already sorts
	// the pages needing attention to the top and had nobody to send them to,
	// so the answer to "who chases this" was whoever happened to look at it
	// last — which for the page nobody has ever checked, the first row in
	// every survey, is nobody at all.
	//
	// Optional, because a site with one editor does not need it and a field
	// that has to be filled in is a field that gets filled in with anything.
	// Carried across a check rather than re-stated: Set keeps the owner a
	// page already had unless the caller says otherwise, or confirming a page
	// would quietly make you responsible for it.
	Owner string `json:"owner,omitempty"`
}

// OwnerMax is the longest an owner may be.
//
// A name, or a team, or an address — not a paragraph. The field is free text
// because the people responsible for pages are not always principals of this
// server, and a limit is what keeps a free-text field from becoming a place to
// write things nothing will ever read.
const OwnerMax = 120

// checkOwner is the one rule an owner has to follow.
func checkOwner(owner string) error {
	if len(owner) > OwnerMax {
		return fmt.Errorf(
			"an owner is a name, and %d characters is longer than a name",
			len(owner))
	}
	return nil
}

// Interval is how long this page may go unchecked.
func (r Record) Interval(fallback time.Duration) time.Duration {
	if strings.TrimSpace(r.Every) == "" {
		return fallback
	}
	// Read as Validate took it: a check made `--every 7d` would otherwise
	// be due at the site's own interval, the 7d unread.
	d, err := config.ParseDuration(strings.TrimSpace(r.Every))
	if err != nil || d <= 0 {
		return fallback
	}
	return d
}

// Due is when this page should next be looked at.
func (r Record) Due(fallback time.Duration) time.Time {
	return time.Unix(r.At, 0).Add(r.Interval(fallback))
}

// State is what to say about a page.
type State string

const (
	// Fresh means somebody checked it and it has not changed or expired.
	Fresh State = "fresh"
	// Changed means it was edited after it was checked, so the check is about
	// words that are no longer there. Reported separately from Overdue
	// because the remedy is different: this one needs reading, not chasing.
	Changed State = "changed"
	// Overdue means the interval has passed.
	Overdue State = "overdue"
	// Never means nobody has ever said it was right.
	Never State = "never"
)

// Status says where a page stands.
//
// nowHash is the page as it is now, and may be empty when the page is not in
// the set being looked at — in which case the change cannot be tested and is
// not claimed, the same way note.Stale treats an unknown anchor.
func Status(r Record, nowHash string, fallback time.Duration, now time.Time) State {
	if r.At == 0 {
		return Never
	}
	// Changed before Overdue. A page that was edited last week and is also
	// past its interval needs somebody to read the edit, and saying "overdue"
	// sends them to look for something that has already happened.
	if r.Content != "" && nowHash != "" && r.Content != nowHash {
		return Changed
	}
	if now.After(r.Due(fallback)) {
		return Overdue
	}
	return Fresh
}

// NeedsAttention reports whether a state is one somebody has to act on.
func NeedsAttention(s State) bool { return s != Fresh }

// Store is a directory of records, one per page.
//
// One per page and not a history: the question is "when was this last
// confirmed", and every earlier answer is superseded by the latest. The audit
// log holds the sequence for anybody who needs it, which is where a sequence
// belongs.
type Store struct{ dir string }

// Open makes the directory if it is not there.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

// path builds a record's file, refusing anything that could leave the
// directory.
//
// A page name arrives from content and becomes a path segment, so it is
// checked where the path is built — the only place that can be sure.
func (st *Store) path(page string) (string, error) {
	if page == "" || strings.ContainsAny(page, `\:`) || strings.Contains(page, "..") {
		return "", fmt.Errorf("%q is not a usable page name", page)
	}
	for _, part := range strings.Split(page, "/") {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("%q is not a usable page name", page)
		}
	}
	p := filepath.Join(st.dir, filepath.FromSlash(page)+".json")
	if !strings.HasPrefix(filepath.Clean(p), filepath.Clean(st.dir)+string(filepath.Separator)) {
		return "", fmt.Errorf("%q is not a usable page name", page)
	}
	return p, nil
}

// Set records a check, replacing whatever was there.
func (st *Store) Set(r Record, now time.Time) (Record, error) {
	if strings.TrimSpace(r.Page) == "" {
		return Record{}, fmt.Errorf("a check has to be about a page")
	}
	if strings.TrimSpace(r.By) == "" {
		// Named, always. "This was confirmed correct" with nobody behind it is
		// a claim nobody can follow up, which is the whole point of recording
		// it rather than assuming it.
		return Record{}, fmt.Errorf(
			"a check records who made it; somebody has to be askable")
	}
	if e := strings.TrimSpace(r.Every); e != "" {
		// Days and weeks as well as Go's hours, as every other length of
		// time on the command line is read (config.ParseDuration): this
		// told somebody who typed 7d to write 168h instead.
		d, err := config.ParseDuration(e)
		if err != nil {
			return Record{}, fmt.Errorf(
				"%q is not a length of time. Try 1w for a week, or 365d "+
					"for a year", e)
		}
		if d <= 0 {
			return Record{}, fmt.Errorf(
				"an interval of %s means the page is overdue the moment it is "+
					"checked", e)
		}
	}
	if _, err := st.path(r.Page); err != nil {
		return Record{}, err
	}
	r.Owner = strings.TrimSpace(r.Owner)
	if err := checkOwner(r.Owner); err != nil {
		return Record{}, err
	}
	if r.Owner == "" {
		// Carried across the check rather than re-stated. Confirming a page is
		// still right says nothing about whose job it is, and a caller that
		// does not mention an owner has not asked for the owner to change —
		// so reading a page would quietly take it off whoever it belonged to.
		if was, err := st.Get(r.Page); err == nil {
			r.Owner = was.Owner
		}
	}
	r.At = now.Unix()
	return r, st.write(r)
}

// Own says whose job a page is, and nothing about whether it is right.
//
// Separate from Set because these are two different acts, usually by two
// different people: one assigns the work and the other does it. Folding them
// together would mean an owner could only be named by somebody willing to
// sign "I have read this and it is correct" at the same moment.
//
// A page nobody has ever checked can be owned — that is the case this is most
// for, since it is the first row of every survey — so this leaves At alone,
// and Status still reports such a page as Never.
//
// An empty owner clears it.
func (st *Store) Own(page, owner string) (Record, error) {
	r, err := st.Get(page)
	if err != nil {
		return Record{}, err
	}
	r.Page = page
	r.Owner = strings.TrimSpace(owner)
	if err := checkOwner(r.Owner); err != nil {
		return Record{}, err
	}
	if r.At == 0 && r.Owner == "" {
		// Nothing left to say. A file holding only a page name reads as a
		// check somebody made and forgot to date, which is worse than no file.
		return Record{}, st.Clear(page)
	}
	return r, st.write(r)
}

// write puts a record where it goes, whole or not at all.
func (st *Store) write(r Record) error {
	p, err := st.path(r.Page)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	// Through a temporary file of its own: one shared name let two checks
	// of a page at once mix in it.
	return atomicfile.Write(p, append(body, '\n'), 0o600)
}

// Get reads a page's record. A page nobody has checked returns the zero
// Record and no error: not having been checked is an ordinary state, not a
// failure to look something up.
func (st *Store) Get(page string) (Record, error) {
	p, err := st.path(page)
	if err != nil {
		return Record{}, err
	}
	body, err := atomicfile.Read(p)
	if os.IsNotExist(err) {
		return Record{}, nil
	}
	if err != nil {
		return Record{}, err
	}
	var r Record
	if err := json.Unmarshal(body, &r); err != nil {
		return Record{}, nil
	}
	return r, nil
}

// All reads every record, by page.
func (st *Store) All() (map[string]Record, error) {
	out := map[string]Record{}
	err := filepath.WalkDir(st.dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".json") {
			return nil
		}
		body, rerr := atomicfile.Read(p)
		if rerr != nil {
			return nil
		}
		var r Record
		if json.Unmarshal(body, &r) == nil && r.Page != "" {
			out[r.Page] = r
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return out, nil
}

// Clear removes a page's record.
//
// For a page that was deleted, and for a check somebody should not have made.
func (st *Store) Clear(page string) error {
	p, err := st.path(page)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// A Row is a page and where it stands, for a listing.
type Row struct {
	Page  string `json:"page"`
	State State  `json:"state"`
	// By and At describe the last check, empty when there was none.
	By   string `json:"by,omitempty"`
	At   int64  `json:"at,omitempty"`
	Note string `json:"note,omitempty"`
	// Due is when it is next wanted, zero when nobody has checked it.
	Due int64 `json:"due,omitempty"`
	// Owner is whose job this page is, empty when nobody has said.
	Owner string `json:"owner,omitempty"`
}

// Survey reports where every page stands, worst first.
//
// hashes is each page's current hash, which is what makes Changed detectable.
// Pages with no hash are still reported: a page that exists and has never been
// checked is the thing this is for.
func Survey(pages []string, hashes map[string]string, records map[string]Record,
	fallback time.Duration, now time.Time) []Row {

	out := make([]Row, 0, len(pages))
	for _, page := range pages {
		r := records[page]
		row := Row{
			Page:  page,
			State: Status(r, hashes[page], fallback, now),
			By:    r.By, At: r.At, Note: r.Note, Owner: r.Owner,
		}
		if r.At != 0 {
			row.Due = r.Due(fallback).Unix()
		}
		out = append(out, row)
	}

	// Worst first, so a list somebody skims puts the thing to act on at the
	// top. Within a state, oldest check first — the page nobody has looked at
	// for longest is the one to look at next.
	rank := map[State]int{Never: 0, Overdue: 1, Changed: 2, Fresh: 3}
	sort.SliceStable(out, func(i, j int) bool {
		if rank[out[i].State] != rank[out[j].State] {
			return rank[out[i].State] < rank[out[j].State]
		}
		if out[i].At != out[j].At {
			return out[i].At < out[j].At
		}
		return out[i].Page < out[j].Page
	})
	return out
}
