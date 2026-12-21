// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package provenance

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Article 50(4) of the EU AI Act, for text.
//
// A deployer of an AI system that generates or manipulates text published to
// inform the public on matters of public interest discloses that the text was
// artificially generated or manipulated. The obligation does not apply "where
// the AI-generated content has undergone a process of human review or
// editorial control and where a natural or legal person holds editorial
// responsibility for the publication of the content".
//
// So a page a model wrote goes out one of two ways: it says so where a reader
// sees it, or a named person read exactly these bytes and answers for them.
// The machine-readable mark in the page's head (MetaTags) is Article 50(2)'s
// and is there either way; it is not a disclosure a reader is shown.
//
// Which pages inform the public on matters of public interest is a judgement
// this package cannot make, so every page a model wrote is treated as if it
// does. A site that only publishes its opening hours can leave the setting
// that enforces this off.

// Errors Review gives, so each surface can say what to do about them.
var (
	// ErrUnrecorded is a page with no provenance record: nothing says a
	// model wrote it, so there is nothing to review yet.
	ErrUnrecorded = errors.New("nothing records who or what wrote it")
	// ErrStale is a record of an earlier version: a review would be of
	// bytes the page no longer has.
	ErrStale = errors.New("its provenance record describes an earlier version of it")
	// ErrNotGenerated is a page whose record says no model wrote it.
	ErrNotGenerated = errors.New("its record says no model wrote it, so there is nothing to review")
)

// Review records that by, a person, read the page's content as it is now,
// whose object id is hash, and takes editorial responsibility for publishing
// it. at is when, and note is what they said.
//
// Only a record that says a model wrote some or all of the page is reviewed.
// A review recorded earlier, by them or anybody else, is replaced: the latest
// person to read it is the one who answers for it now.
//
// A record of an earlier version a model wrote is the usual case, not an odd
// one: a model drafts a page and a person changes it before it goes out. Then
// these bytes are a person's work with a model's in it, which is what
// CompositeWithTrainedAlgorithmicMedia says, so the record is made that, of
// exactly these bytes, keeping the model, and reviewed. Stale is true then. A
// record of an earlier version a person wrote says nothing about whether a
// model changed it since, so that one is refused.
func (i *Index) Review(page, hash, by, note string, at int64) (r Record, stale bool, err error) {
	if strings.TrimSpace(by) == "" {
		return Record{}, false, fmt.Errorf("a review names the person who made it")
	}
	r, ok := i.Records[page]
	switch {
	case !ok:
		return Record{}, false, ErrUnrecorded
	case !r.SourceType.RequiresDisclosure() && r.ContentHash != hash:
		return Record{}, false, ErrStale
	case !r.SourceType.RequiresDisclosure():
		return Record{}, false, ErrNotGenerated
	case r.ContentHash != hash:
		stale = true
		r.ContentHash, r.SourceType, r.At = hash, CompositeWithTrainedAlgorithmicMedia, at
		r.Note = "a model wrote an earlier version, changed since; recorded as composite when " +
			strings.TrimSpace(by) + " reviewed this one"
	}
	r.ReviewedBy, r.ReviewedAt, r.ReviewNote = by, at, strings.TrimSpace(note)
	i.Records[page] = r
	return r, stale, nil
}

// ReviewRecorded reports whether the reviewer recorded the review
// themselves, rather than somebody typing their name in.
func (r Record) ReviewRecorded() bool {
	return strings.TrimSpace(r.ReviewedBy) != "" && r.ReviewedAt != 0
}

// Standing is where one page stands under Article 50(4).
type Standing struct {
	Page string `json:"page"`
	// Hash is the object id of the content the answer is about.
	Hash string `json:"sha256"`
	// Have says a provenance record exists, and Stale that it describes
	// other bytes than these.
	Have   bool   `json:"recorded"`
	Stale  bool   `json:"stale,omitempty"`
	Record Record `json:"-"`
	// Generated is whether the record says a model wrote some or all of it.
	Generated bool `json:"requires_disclosure"`
	// Disclosed is whether the page as drawn shows readers the disclosure,
	// and Reviewed whether a person of this store recorded a review of
	// exactly these bytes.
	Disclosed bool `json:"discloses"`
	Reviewed  bool `json:"reviewed"`
	// Publishes is whether the Article 50(4) gate lets it through.
	Publishes bool `json:"would_publish"`
	// Why is what is missing, when it does not.
	Why string `json:"why,omitempty"`
}

// Judge says where each page stands under Article 50(4).
//
// pages maps each page to the object id of its content. disclosed answers
// whether a page is drawn with the disclosure readers see; person whether a
// name is a person of this store, not a model and not a program's
// credential.
//
// A page with no record is not this gate's to refuse: nothing says a model
// wrote it, and the provenance gate already refuses a page nobody has
// declared. A page whose record describes an earlier version is refused if
// that record says a model wrote it, because a later edit does not make a
// model's page a person's, and a review of the earlier bytes is not a review
// of these.
func Judge(idx *Index, pages map[string]string, disclosed func(page string) bool,
	person func(name string) bool) []Standing {

	names := make([]string, 0, len(pages))
	for n := range pages {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]Standing, 0, len(names))
	for _, name := range names {
		st := Standing{Page: name, Hash: pages[name], Publishes: true}
		r, ok := idx.Get(name)
		if !ok {
			out = append(out, st)
			continue
		}
		st.Have, st.Record = true, r
		st.Stale = r.ContentHash != pages[name]
		st.Generated = r.SourceType.RequiresDisclosure()
		if !st.Generated {
			out = append(out, st)
			continue
		}
		if st.Stale {
			st.Publishes = false
			st.Why = "a model wrote an earlier version of it, it has changed since, and nobody has reviewed this one"
			out = append(out, st)
			continue
		}
		st.Disclosed = disclosed != nil && disclosed(name)
		st.Reviewed = r.ReviewRecorded() && person != nil && person(r.ReviewedBy)
		st.Publishes = st.Disclosed || st.Reviewed
		if !st.Publishes {
			st.Why = whyNot(r, person)
		}
		out = append(out, st)
	}
	return out
}

// whyNot is what a model's page lacks, said as precisely as the record
// allows.
func whyNot(r Record, person func(string) bool) string {
	const none = "a model wrote it, and it shows readers no disclosure"
	who := strings.TrimSpace(r.ReviewedBy)
	switch {
	case who == "":
		return none + " and nobody has reviewed it"
	case r.ReviewedAt == 0:
		return none + "; its record names " + who + " as its reviewer, " +
			"which is somebody else's word and not a review " + who + " recorded"
	case person == nil || !person(who):
		return none + "; " + who + ", recorded as reviewing it, is not a person of this store"
	}
	return none + " and nobody has reviewed it"
}

// Refused is the standings the gate refuses.
func Refused(standings []Standing) []Standing {
	var out []Standing
	for _, s := range standings {
		if !s.Publishes {
			out = append(out, s)
		}
	}
	return out
}
