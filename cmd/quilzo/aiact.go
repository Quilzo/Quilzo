// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/gate"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// The EU AI Act's Article 50(4), for the pages a model wrote.
//
// Text an AI system generated or changed, published to inform the public on
// matters of public interest, says so, unless "the AI-generated content has
// undergone a process of human review or editorial control and ... a natural
// or legal person holds editorial responsibility for the publication of the
// content". internal/provenance has the reading of it; this is where the
// store's own answers are found and the gate is built.
//
// With compliance.ai_act on, a page whose provenance says a model wrote it is
// published in one of two ways:
//
//   - its layout prints {{ provenance.disclosure }}, so a reader is shown the
//     sentence (render.ShowsDisclosure, and internal/public fills it in); or
//   - a person of this store recorded, themselves, a review of exactly the
//     bytes being published: `quilzo provenance review PAGE`, the button on
//     the Provenance screen, or approving the change that puts them live.
//
// Off, nothing is refused, and the posture scan reports a published page
// that is neither (content.ai-undisclosed).

// aiActOn reports whether compliance.ai_act is on. A configuration that
// cannot be read is an error, not off: whether the gate applies is not
// known, and a gate that cannot run must not pass.
func aiActOn(root string) (bool, error) {
	cfg, err := loadConfig(root)
	if err != nil {
		return false, fmt.Errorf("whether compliance.ai_act is on cannot be read: %w", err)
	}
	return cfg.Bool("compliance.ai_act"), nil
}

// aiActGate is the Article 50(4) check, one of the content gates every way
// of publishing runs (publishgates.go). ref names the commit that would go
// live; tplDir is where its layouts are, which say whether a page shows the
// disclosure.
func aiActGate(root string, s *store.Store, at func() string, tplDir string) gate.Check {
	return gate.Check{
		Name: "ai act",
		Refusal: func(n int) string {
			return fmt.Sprintf("%d page(s) a model wrote would be published with no "+
				"disclosure shown and no person's review (EU AI Act Article 50(4); "+
				"compliance.ai_act is on).\n  Show readers the disclosure, by printing "+
				"{{ provenance.disclosure }} in the page's layout; or have somebody who "+
				"may publish it read it and take editorial responsibility for it: "+
				"quilzo provenance review PAGE, or the Provenance screen", n)
		},
		Run: func() (blocking, advisory []gate.Finding, err error) {
			on, err := aiActOn(root)
			if err != nil || !on {
				return nil, nil, err
			}
			standings, err := article50At(root, s, at(), tplDir)
			if err != nil {
				return nil, nil, err
			}
			for _, st := range provenance.Refused(standings) {
				blocking = append(blocking, gate.Finding{Page: st.Page, Detail: st.Why})
			}
			return blocking, nil, nil
		},
	}
}

// article50At is where every page in a commit stands under Article 50(4).
func article50At(root string, s *store.Store, commit, tplDir string) ([]provenance.Standing, error) {
	if commit == "" {
		return nil, nil
	}
	idx, err := loadProvenance(root)
	if err != nil {
		return nil, err
	}
	ids, err := site.PageIDsAt(s, commit)
	if err != nil {
		return nil, err
	}
	pages, err := site.PagesAt(s, commit)
	if err != nil {
		return nil, err
	}
	return provenance.Judge(idx, ids, disclosedBy(tplDir, pages), reviewerIsPerson(root)), nil
}

// disclosedBy answers, for the pages of one commit, whether the layout each
// is drawn with prints the disclosure. The design is read once, and only if
// a page a model wrote asks. A design that cannot be read shows nothing: a
// store whose pages are drawn somewhere else satisfies the gate by review.
func disclosedBy(tplDir string, pages map[string]any) func(string) bool {
	var design *Design
	read := false
	return func(page string) bool {
		if !read {
			read = true
			if d, err := loadDesign(tplDir); err == nil {
				design = d
			}
		}
		if design == nil {
			return false
		}
		_, src, err := design.Layouts.For(pages[page])
		return err == nil && render.ShowsDisclosure(src)
	}
}

// reviewerIsPerson answers whether a name recorded as a page's reviewer is a
// person of this store: never an agent, and where access is granted,
// somebody the policy binds, as kindOfPrincipal tells a person from a
// program's credential. A store that grants nothing has no principals to
// ask, and its reviews were recorded by whoever ran the command as
// themselves, which `provenance review` refuses a model and a program.
func reviewerIsPerson(root string) func(string) bool {
	inUse, err := policyInUse(root)
	var kind func(string) string
	if err == nil && inUse {
		kind = kindOfPrincipal(root)
	}
	return func(name string) bool {
		name = strings.TrimSpace(name)
		if name == "" || strings.HasPrefix(name, agent.PrincipalPrefix) || err != nil {
			return false
		}
		return kind == nil || kind(name) == "human"
	}
}

// provReview is `quilzo provenance review PAGE [--note "..."]`: a person
// records that they read the draft's content of PAGE as it is now and take
// editorial responsibility for publishing it.
func provReview(root string, args []string) error {
	fs := flag.NewFlagSet("review", flag.ContinueOnError)
	note := fs.String("note", "", "what you checked, or anything a later reader of the record should know")
	pos, flags := leadingArgs(args, 1)
	if err := parseFlags(fs, flags, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo provenance review PAGE [--note \"...\"]")}
	}
	page := pos[0]

	// A person's, as approving a script is (sitescripts.go): the review is
	// the exception Article 50(4) makes for human editorial control, and a
	// model's or a program's say-so is exactly what it does not cover.
	caller := resolveCaller(root, flagToken)
	if caller.Kind != audit.KindHuman || caller.Actor != "" {
		record(root, caller.auditRecord("provenance.reviewed", "/"+page, audit.Denied,
			map[string]string{"reason": "not a person"}))
		return errBlocked{fmt.Errorf("a page is reviewed by a person: Article 50(4) excuses a " +
			"model's page from its disclosure only when somebody reads it and answers for " +
			"publishing it, and a model's or a program's credential is not somebody")}
	}
	// Taking editorial responsibility for publishing a page is for somebody
	// who may publish it. The table asks only to edit, its parent's rung,
	// so this asks the rest here.
	if err := authorise(root, caller, auth.ActPublish, "/"+page); err != nil {
		record(root, caller.auditRecord("provenance.reviewed", "/"+page, audit.Denied,
			map[string]string{"reason": "authorisation"}))
		return err
	}

	s, err := open(root)
	if err != nil {
		return err
	}
	draft := s.GetRef(site.RefDraft)
	if draft == "" {
		return errNotFound{fmt.Errorf("there is no draft, so no page %q to review", page)}
	}
	hashes, err := pageHashes(s, draft)
	if err != nil {
		return err
	}
	hash, ok := hashes[page]
	if !ok {
		return errNotFound{fmt.Errorf("no page %q in the draft", page)}
	}

	now := time.Now()
	var rec provenance.Record
	var restated bool
	err = changeProvenance(root, func(idx *provenance.Index) error {
		var rerr error
		rec, restated, rerr = idx.Review(page, hash, caller.Name, *note, now.Unix())
		return rerr
	})
	switch {
	case errors.Is(err, provenance.ErrUnrecorded):
		return errNotFound{fmt.Errorf("%s: %w. Say who or what wrote it first: quilzo provenance set %s "+
			"--source trainedAlgorithmicMedia (or compositeWithTrainedAlgorithmicMedia)", page, err, page)}
	case errors.Is(err, provenance.ErrStale):
		return errBlocked{fmt.Errorf("%s: %w, which a person wrote, so nothing says whether a model changed it "+
			"since. Record this version first: quilzo provenance set %s --source ...", page, err, page)}
	case errors.Is(err, provenance.ErrNotGenerated):
		return errMisused{fmt.Errorf("%s: %w", page, err)}
	case err != nil:
		return err
	}

	detail := map[string]string{"page": page, "sha256": hash, "source": string(rec.SourceType),
		"model": rec.Model, "note": rec.ReviewNote}
	if restated {
		detail["restated"] = "a model wrote an earlier version; recorded as composite"
	}
	if err := recordE(root, caller.auditRecord("provenance.reviewed", "/"+page, audit.Success, detail)); err != nil {
		return err
	}

	// A page that is a translation is reviewed as one in the same act,
	// where the person may; where they may not, they are told what is left.
	translation, translationLeft := reviewedAsTranslation(root, s, caller, page, hash, *note)

	// What was reviewed, against what is live: the page is reviewed as the
	// draft has it, and somebody about to answer for it should see the
	// words that are new.
	var liveHash string
	if live := s.GetRef(site.RefLive); live != "" {
		if lh, lerr := pageHashes(s, live); lerr == nil {
			liveHash = lh[page]
		}
	}
	if w.JSON(map[string]any{"page": page, "sha256": hash, "source": rec.SourceType,
		"reviewed_by": rec.ReviewedBy, "reviewed_at": now.UTC().Format(time.RFC3339),
		"note": rec.ReviewNote, "disclosure": rec.Disclosure(),
		"changed_since_live": liveHash != hash, "restated": restated,
		"translation_review": translation, "translation_review_left": translationLeft}) {
		return nil
	}
	w.Human("%s%s%s reviewed by %s: you take editorial responsibility for publishing it\n",
		bold, page, reset, rec.ReviewedBy)
	if restated {
		w.Human("  a model wrote an earlier version and it has changed since, so it is recorded as %s\n",
			rec.SourceType.Describe())
	}
	w.Human("  %sbound to sha256:%s, %s%s\n", dim, short(hash), rec.SourceType.Describe(), reset)
	switch {
	case liveHash == "":
		w.Human("  %snot published yet%s\n", dim, reset)
	case liveHash == hash:
		w.Human("  %sthe same as what is live%s\n", dim, reset)
	default:
		c := site.Change{Path: page, Kind: "modified", Before: liveHash, After: hash}
		if fields, ferr := site.FieldChanges(s, c); ferr == nil && len(fields) > 0 {
			w.Human("  %schanged since it was published:%s\n", dim, reset)
			w.Human("%s", fieldChangesText(fields, "    "))
		}
	}
	w.Human("  %sreaders will see, where the layout shows it: %s%s\n", dim, rec.Disclosure(), reset)
	if translation != nil {
		w.Human("  %sand recorded as its review as a translation into %s: %d sentence(s) kept in the translation memory%s\n",
			dim, translation.Locale, translation.Kept, reset)
	}
	if translationLeft != "" {
		w.Human("  %snot reviewed as a translation: %s%s\n", yellow, translationLeft, reset)
	}
	w.Human("  %sa change to the page ends the review; it is reviewed again as it is then%s\n", dim, reset)
	return nil
}

// complianceAIActPages is `quilzo compliance ai-act pages [--json]`: every
// page in the draft and in what is live, with where it stands under Article
// 50(4).
func complianceAIActPages(root string, args []string) error {
	fs := flag.NewFlagSet("compliance ai-act pages", flag.ContinueOnError)
	tplDir := fs.String("templates", "templates", "where the layouts are, which say whether a page shows the disclosure")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	on, err := aiActOn(root)
	if err != nil {
		return err
	}
	s, err := open(root)
	if err != nil {
		return err
	}
	type row struct {
		provenance.Standing
		Source     string `json:"digital_source_type,omitempty"`
		Model      string `json:"model,omitempty"`
		ReviewedBy string `json:"reviewed_by,omitempty"`
		ReviewedAt string `json:"reviewed_at,omitempty"`
	}
	rowsAt := func(ref string) ([]row, error) {
		standings, err := article50At(root, s, s.GetRef(ref), *tplDir)
		if err != nil {
			return nil, err
		}
		out := make([]row, 0, len(standings))
		for _, st := range standings {
			r := row{Standing: st}
			if st.Have {
				r.Source, r.Model, r.ReviewedBy = string(st.Record.SourceType), st.Record.Model, st.Record.ReviewedBy
				if st.Record.ReviewedAt != 0 {
					r.ReviewedAt = time.Unix(st.Record.ReviewedAt, 0).UTC().Format(time.RFC3339)
				}
			}
			out = append(out, r)
		}
		return out, nil
	}
	draft, err := rowsAt(site.RefDraft)
	if err != nil {
		return err
	}
	live, err := rowsAt(site.RefLive)
	if err != nil {
		return err
	}
	refused := 0
	for _, r := range draft {
		if !r.Publishes {
			refused++
		}
	}
	if w.JSON(map[string]any{"setting": "compliance.ai_act", "on": on,
		"draft": draft, "live": live, "draft_refused": refused}) {
		return nil
	}

	if on {
		w.Human("%scompliance.ai_act is on:%s publishing refuses a page a model wrote unless it shows\n"+
			"readers the disclosure or a person reviewed it\n", bold, reset)
	} else {
		w.Human("%scompliance.ai_act is off:%s nothing is refused; this is what it would refuse\n", bold, reset)
	}
	section := func(title string, rows []row) {
		w.Human("\n%s%s%s, %d page(s)\n", bold, title, reset, len(rows))
		for _, r := range rows {
			var state, colour, detail string
			switch {
			case !r.Have:
				state, colour, detail = "unrecorded", dim, "no provenance record, so nothing says a model wrote it"
			case !r.Generated:
				state, colour, detail = "ok", green, r.Record.SourceType.Describe()
			case !r.Publishes:
				state, colour, detail = "refused", yellow, r.Why
			default:
				state, colour = "ok", green
				var how []string
				if r.Disclosed {
					how = append(how, "shows the disclosure")
				}
				if r.Reviewed {
					how = append(how, "reviewed by "+r.ReviewedBy+" on "+
						time.Unix(r.Record.ReviewedAt, 0).UTC().Format("2 Jan 2006"))
				}
				detail = r.Record.SourceType.Describe() + "; " + strings.Join(how, ", and ")
			}
			w.Human("  %s%-10s%s %-20s %s%s%s\n", colour, state, reset, onOneLine(r.Page), dim, detail, reset)
		}
	}
	section("draft", draft)
	section("published", live)
	if refused > 0 {
		w.Human("\n  %sprint {{ provenance.disclosure }} in the page's layout, or quilzo provenance review PAGE%s\n",
			dim, reset)
	}
	return nil
}
