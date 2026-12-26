// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package evidence

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/claim"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/register"
)

// Readings: what a pipeline's readers read out of sealed documents, kept.
//
// A reader quotes the words each value rests on, and code found each quote
// in the text it was shown before the claim stood. What is kept here is
// found again, in the sealed file's own bytes read now, by the same code
// (claim.Locate at the place the run found it, then the field's parser
// over the words found): the register holds what the file says, not what
// a run said it said. Each is a register.Extracted, which no figure,
// status or coverage reads. A control test counts one only once it is
// promoted out of being a model's reading (programme.CheckQuery): code and
// a checker both verified it, or a person confirmed it.

// Reading is one value a pipeline's reader read out of a sealed file, as a
// run hands it to be kept.
type Reading struct {
	// File is the sealed file it was read from, and Field the value it is,
	// read as Type.
	File  register.Digest
	Field string
	Type  claim.Type
	// Value is the value as its field's parser writes it (claim.Normal).
	Value string
	// Quote is the words it rests on, and Start where in the file's text
	// (Text) the run found them, in bytes.
	Quote string
	Start int
	// Route is the model route that read it, by its configured name.
	Route string
	// Checker is what the run's checkers concluded: verified when one
	// held to it, refuted when one refuted it, and unchecked when none
	// looked.
	Checker register.Verdict
}

// Verdicts a reading carries.
const (
	Unchecked register.Verdict = "unchecked"
	Verified  register.Verdict = "verified"
	Refuted   register.Verdict = "refuted"
)

// Kept is what KeepReadings did.
type Kept struct {
	// Written is each reading written, by its record's identifier.
	Written []register.ID `json:"written,omitempty"`
	// Same counts readings the register held as they are already.
	Same int `json:"same,omitempty"`
	// Notes say what was not kept, and why: a reading a person confirmed
	// that a run read another way, one whose file's bytes are gone.
	Notes []string `json:"notes,omitempty"`
}

// KeepReadings finds each reading's quote again in its sealed file and
// writes what it found, as the evidence clerk acting for by, in one write.
// A reading a person confirmed is left as they confirmed it: a run that
// read the field another way is noted, and a person decides between them.
func (g *Ingester) KeepReadings(by register.Actor, why string, rs []Reading) (Kept, error) {
	var out Kept
	if len(rs) == 0 {
		return out, nil
	}
	clerk := register.Actor{Name: Clerk, Kind: audit.KindService, Verified: true, May: by.May}
	texts := map[register.Digest]string{}
	type pending struct {
		rec   register.Extracted
		words string
	}
	var write []pending
	for _, r := range rs {
		text, ok := texts[r.File]
		if !ok {
			body, err := g.Raw.Open(r.File)
			if err == nil {
				text, err = Text(body)
			}
			if err != nil {
				out.Notes = append(out.Notes, fmt.Sprintf("%s in %s was not kept: the file could not be read again (%v)",
					r.Field, short(r.File), err))
				texts[r.File] = ""
				continue
			}
			texts[r.File] = text
		}
		if text == "" {
			continue
		}
		rec, words := found(r, text)
		id, err := register.IDOf(rec)
		if err != nil {
			return out, fmt.Errorf("%w: %s in %s: %v", register.ErrInvalid, r.Field, short(r.File), err)
		}
		if e, err := g.Reg.Get(id); err == nil {
			was, _ := e.Record.(register.Extracted)
			held := g.Reg.TextOf(was.Quote)
			same := held.State == register.TextHeld && held.Words == words && sameReading(was, rec)
			switch {
			case same:
				out.Same++
				continue
			case was.Confirmed != nil:
				out.Notes = append(out.Notes, fmt.Sprintf("%s in %s was read as %s and is left as a person confirmed it, %s",
					r.Field, short(r.File), rec.Value, was.Value))
				continue
			}
		} else if !errors.Is(err, register.ErrNotFound) {
			return out, err
		}
		write = append(write, pending{rec, words})
	}
	if len(write) == 0 {
		return out, nil
	}
	recs := make([]register.Record, 0, len(write))
	for _, p := range write {
		q, err := g.Reg.PutText(clerk, register.KindExtracted, p.words)
		if err != nil {
			return out, err
		}
		p.rec.Quote = q
		recs = append(recs, p.rec)
	}
	if _, err := g.Reg.Put(clerk, why, recs...); err != nil {
		return out, err
	}
	// The file is kept for as long as a reading of it is, so a reading
	// can always be found again in the bytes it names.
	held := map[register.Digest]bool{}
	for _, rec := range recs {
		x := rec.(register.Extracted)
		id, _ := register.IDOf(x)
		out.Written = append(out.Written, id)
		if !held[x.Raw] {
			held[x.Raw] = true
			if err := g.Raw.HoldFor(x.Raw, register.KindExtracted); err != nil {
				return out, fmt.Errorf("the readings were written, and %s is not kept for as long as they are: %w", short(x.Raw), err)
			}
		}
	}
	return out, nil
}

// found is a reading as code finds it in its file's text: its quote at the
// place the run found it, and its value parsed from the words there. The
// span is refuted when either is not so, and the words are the run's.
func found(r Reading, text string) (register.Extracted, string) {
	rec := register.Extracted{Raw: r.File, Field: r.Field, Value: readValue(r.Type, r.Value),
		Start: int64(max(r.Start, 0)), End: int64(max(r.Start, 0) + len(r.Quote)),
		Route: routeSlug(r.Route), Span: Refuted, Checker: r.Checker}
	words := r.Quote
	if s, e, err := claim.Locate(text, r.Quote, r.Start); err == nil {
		rec.Start, rec.End, words = int64(s), int64(e), text[s:e]
		if claim.Reproduces(r.Type, words, r.Value) {
			rec.Span = Verified
		}
	}
	return rec, words
}

// sameReading says whether two readings say the same apart from their
// quote, which is held by a digest, and a person's confirmation.
func sameReading(a, b register.Extracted) bool {
	a.Quote, b.Quote, a.Confirmed, b.Confirmed = "", "", nil, nil
	return a.Raw == b.Raw && a.Field == b.Field && a.Value.String() == b.Value.String() &&
		a.Start == b.Start && a.End == b.End && a.Route == b.Route && a.Span == b.Span && a.Checker == b.Checker
}

// readValue is a value as the register holds it: a count as a number, yes
// or no as true or false, and anything else as the words its parser wrote.
func readValue(t claim.Type, v string) register.Scalar {
	switch t {
	case claim.TypeCount:
		if n, err := strconv.ParseFloat(v, 64); err == nil {
			return register.NumberValue(n)
		}
	case claim.TypeYesNo:
		return register.BoolValue(v == "yes")
	}
	return register.TextValue(v)
}

var reNotSlug = lazyre.New(`[^a-z0-9._-]+`)

// routeSlug is the route a model's answer came from, as the register names
// it: the route of "route (model)", in lower case, or "unrouted" for a
// model no gateway served.
func routeSlug(served string) string {
	r, _, _ := strings.Cut(served, " (")
	r = strings.Trim(reNotSlug.ReplaceAllString(strings.ToLower(strings.TrimSpace(r)), "-"), "-._")
	if len(r) > 64 {
		r = strings.Trim(r[:64], "-._")
	}
	if r == "" {
		return "unrouted"
	}
	return r
}

// short is a digest as a person reads it in a sentence.
func short(d register.Digest) string {
	if s, ok := strings.CutPrefix(string(d), "sha256:"); ok && len(s) >= 12 {
		return s[:12]
	}
	return string(d)
}

// ReadingEntry is a kept reading with the words it quotes.
type ReadingEntry struct {
	ID      register.ID        `json:"id"`
	Reading register.Extracted `json:"reading"`
	// Words are the words quoted, or why they are not shown.
	Words register.Held `json:"words"`
	// Promoted says a test may count it: code and a checker verified it,
	// or a person confirmed it.
	Promoted bool `json:"promoted"`
}

// Readings is a page of the readings kept, of one file when file names
// one (by its digest or identifier), and how many there are.
func (g *Ingester) Readings(file string, offset, limit int) ([]ReadingEntry, int, error) {
	var filters []register.Filter
	if file != "" {
		f, err := g.FileNamed(file)
		if err != nil {
			return nil, 0, err
		}
		filters = append(filters, register.Filter{Field: "raw", Value: string(f.Record.Digest)})
	}
	entries, total, err := g.Reg.Find(register.KindExtracted, filters, offset, limit)
	if err != nil {
		return nil, 0, err
	}
	out := make([]ReadingEntry, 0, len(entries))
	for _, e := range entries {
		x, _ := e.Record.(register.Extracted)
		out = append(out, ReadingEntry{ID: e.ID, Reading: x, Words: g.Reg.TextOf(x.Quote), Promoted: Promoted(x)})
	}
	return out, total, nil
}

// Promoted says whether a reading is promoted out of being a model's: code
// found its quote again and parsed its value from it, and a checker held
// to it, or a person confirmed it. It is the condition programme.CheckQuery
// holds a test's query of readings to.
func Promoted(x register.Extracted) bool {
	return x.Confirmed != nil || x.Span == Verified && x.Checker == Verified
}
