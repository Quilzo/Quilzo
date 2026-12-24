// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/anchor"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/checkpoint"
	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/medialib"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/timestamp"
)

// What the admin server needs that only this package knows.
//
// Every function here exists because internal/admin deliberately does not know
// where this store keeps its files, and should not learn: the moment the web UI
// knows about `<root>/webhooks.json` there are two places that decide the
// layout, and one of them will be wrong after the next change.

// mediaDir is where uploads live.
func mediaDir(root string) string { return filepath.Join(root, "media") }

func openMedia(root string) (*medialib.Library, error) {
	return medialib.Open(mediaDir(root))
}

func formsPath(root string) string     { return filepath.Join(root, "forms.json") }
func submissionDir(root string) string { return filepath.Join(root, "submissions") }

// formStampKeyPath is the key the site signs its forms' timing stamps with
// (form.Stamp): read by the site, made before it is confined (prepareSite),
// written by nobody once made.
func formStampKeyPath(root string) string { return filepath.Join(root, "forms.key") }

// formStampKey is that key, made the first time where the store can be
// written, as the newsletter's is (openNewsletter): a site that is not
// confined never runs prepareSite. Nil when it can be neither read nor
// made, and the site then signs with a key of its own run (public.Site's
// StampKey).
func formStampKey(root string) []byte {
	key, err := form.LoadStampKey(formStampKeyPath(root))
	if errors.Is(err, fs.ErrNotExist) && form.MakeStampKey(formStampKeyPath(root)) == nil {
		key, err = form.LoadStampKey(formStampKeyPath(root))
	}
	if err != nil {
		return nil
	}
	return key
}

func loadForms(root string) (*form.Set, error) {
	set, err := heldForms.load(formsPath(root))
	if err != nil {
		return set, err
	}
	return set, jobsReading(root, set)
}

func openSubmissions(root string) (*form.Store, error) {
	st, err := form.Open(submissionDir(root))
	if err != nil {
		return nil, err
	}
	st.Erased = func() { letGoOfAnswers(root, st, time.Now()) }
	return st, nil
}

func profilesPath(root string) string { return filepath.Join(root, "profiles.json") }

// loadProfiles reads the self-supplied details.
//
// A missing file is an empty map rather than an error: a store where nobody
// has set a display name is the ordinary state, not a broken one.
func loadProfiles(root string) (map[string]admin.PersonDetails, error) {
	out := map[string]admin.PersonDetails{}
	if err := loadJSON(profilesPath(root), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// changeDetails changes what one person says about themselves, in the
// details as they are stored when it is made, so two people saving theirs
// at once each keep their own.
func changeDetails(root, name string, change func(*admin.PersonDetails)) error {
	return atomicfile.Update(profilesPath(root), func(m *map[string]admin.PersonDetails) error {
		if *m == nil {
			*m = map[string]admin.PersonDetails{}
		}
		d := (*m)[name]
		change(&d)
		(*m)[name] = d
		return nil
	})
}

// loadHooks is the endpoints and every delivery recorded, wherever it was
// kept (sitestate.go).
func loadHooks(root string) (*hookFile, error) {
	f := &hookFile{}
	if err := loadJSON(hooksPath(root), f); err != nil {
		return f, err
	}
	d := &deliveryFile{}
	if err := loadJSON(deliveriesPath(root), d); err != nil {
		return f, err
	}
	f.Deliveries = append(f.Deliveries, d.Deliveries...)
	return f, nil
}

// saveDraft writes pages the way every other write surface does.
//
// The first version of this called site.SaveDraft and nothing else, and two
// tests that walk the source refused it — correctly, and this is exactly what
// they exist for. It skipped the type gate, so content arriving through import,
// a starter or the assistant would not have to satisfy the types every other
// route enforces; and it took whatever the draft was at the moment of writing
// as its parent, so two people importing at once would lose one of the two
// imports with no error.
//
// Both were invisible in the feature. Both would have shipped.
func saveDraft(root string, s *store.Store, pages map[string]any,
	message, author, base string) error {

	types, err := gateWrite(root, pages)
	if err != nil {
		return err
	}
	if _, err := site.SaveDraftFrom(s, pages, message, author, base); err != nil {
		return err
	}
	// The validation record goes after the content, so a crash between the two
	// leaves a page with no record rather than a record for a page that was
	// never stored. Unrecorded reads as unvalidated, which is the safe way
	// round.
	return types.Keep(nil)
}

// saveDraftOver is saveDraft for a writer that read the draft itself:
// merged with whatever landed since the commit it read, rather than checked
// against a base somebody else handed it (site.SaveDraftOver).
func saveDraftOver(root string, s *store.Store, pages map[string]any,
	message, author, read string) error {

	types, err := gateWrite(root, pages)
	if err != nil {
		return err
	}
	if _, _, err := site.SaveDraftOver(s, pages, message, author, read); err != nil {
		return err
	}
	return types.Keep(nil)
}

// recordAssisted marks pages as model-generated.
//
// Called after the assistant's proposal is accepted, so the pages carry the
// mark before anybody can try to publish them. The publish gate refuses
// unmarked pages, so writing them without this would only move the refusal to
// whoever presses publish — and by then the connection between "a model wrote
// this" and "these pages" is something a person has to remember.
func recordAssisted(root string, s *store.Store, pages []string,
	model, author string) error {

	c, err := s.GetCommit(s.GetRef(site.RefDraft))
	if err != nil {
		return err
	}
	tree, err := s.GetTree(c.Tree)
	if err != nil {
		return err
	}
	return changeProvenance(root, func(idx *provenance.Index) error {
		for _, page := range pages {
			hash, there := tree[page]
			if !there {
				return fmt.Errorf("%s is not in the draft that was just written", page)
			}
			if err := idx.Set(page, admin.AssistProvenance(model, author, hash)); err != nil {
				return err
			}
		}
		return nil
	})
}

// evidenceRows flattens timestamps and anchors into one list: a
// publication's, and the audit log heads' anchors, each named for which.
//
// They answer the same question — can somebody who does not trust us check
// when this was published — and two tables of one row each are harder to read
// than one table of two.
func evidenceRows(root string) ([]admin.Evidence, error) {
	var out []admin.Evidence

	if stamps, err := loadStamps(root); err == nil {
		// With the anchor of each stamp's own publication: the Detail column
		// was always empty, because nothing set it.
		for _, st := range joinAnchors(root, stamps.Stamps) {
			out = append(out, admin.Evidence{
				Kind: "timestamp", Subject: st.Root, Authority: st.Authority,
				// The trustworthy time is inside the token; this is our clock.
				// Both appear because a disagreement between them is itself
				// worth noticing.
				State: "issued", Detail: describeStampAnchor(st.Anchor),
				At: st.RequestedAt,
			})
		}
	}

	if file, err := loadAnchors(root); err == nil {
		for _, p := range file.Proofs {
			state := string(p.State)
			if !p.Anchored() {
				// Named rather than shown as a tick. A proof that has been
				// submitted and not yet committed to a block is evidence of an
				// intention, not of a time.
				state = "pending"
			}
			// An anchor of the audit log's head says so: it shares the file
			// with publications' anchors, and was listed as one of them.
			kind := "anchor"
			if p.Kind == anchor.LogHead {
				kind = "log-head anchor"
			}
			out = append(out, admin.Evidence{
				Kind: kind, Subject: p.Digest, Authority: p.Calendar,
				State: state, Detail: anchor.Describe(p), At: p.SubmittedAt,
			})
		}
	}
	out = append(out, witnessRows(root)...)
	return out, nil
}

// witnessRows are the cosignatures witnesses gave this log's heads, a row
// for each witness and head, newest head first.
func witnessRows(root string) []admin.Evidence {
	wf := &witnessedFile{}
	if loadJSON(witnessedPath(root), wf) != nil {
		return nil
	}
	var out []admin.Evidence
	for i := len(wf.Heads) - 1; i >= 0; i-- {
		h := wf.Heads[i]
		var names []string
		algs := map[string][]string{}
		at := map[string]time.Time{}
		for _, line := range h.Cosignatures {
			s, err := checkpoint.ParseSignature(line)
			if err != nil {
				continue
			}
			if _, seen := algs[s.Name]; !seen {
				names = append(names, s.Name)
			}
			alg := "ML-DSA-44"
			if len(s.Sig) == 8+ed25519.SignatureSize {
				alg = "Ed25519"
			}
			algs[s.Name] = append(algs[s.Name], alg)
			if t, ok := checkpoint.CosignedAt(s); ok && (at[s.Name].IsZero() || t.Before(at[s.Name])) {
				at[s.Name] = t
			}
		}
		for _, n := range names {
			out = append(out, admin.Evidence{
				Kind: "witness cosignature", Subject: h.Head.Root, Authority: n,
				State: "cosigned at " + count(h.Head.Size, "entry"), Detail: strings.Join(algs[n], " and "),
				At: at[n].Format(time.RFC3339),
			})
		}
	}
	return out
}

func describeStampAnchor(a *timestamp.Anchor) string {
	if a == nil {
		return ""
	}
	if !a.Confirmed {
		return a.Method + " submitted, not yet confirmed"
	}
	return a.Method + " " + a.Reference
}

// mustConfig reads configuration, falling back to defaults.
//
// The defaults are the recommended configuration, so a store whose config file
// is missing gets the safe values rather than zero values — which for a rate
// limit would mean no limit at all.
func mustConfig(root string) *config.Config {
	c, err := loadConfig(root)
	if err != nil || c == nil {
		return config.New()
	}
	return c
}
