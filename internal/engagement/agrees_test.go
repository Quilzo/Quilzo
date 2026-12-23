// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package engagement

import (
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/assurance"
	"github.com/quilzo/quilzo/internal/audit"
)

// A proof of one act does not vouch for another. Whatever of a piece of
// evidence is changed after the log recorded it, the auditor's check says
// so, and so does the build, which names what differs.
func TestEvidenceSaysWhatItsEntrySays(t *testing.T) {
	s, v := keys(t)
	controls := []assurance.Control{control("mfa", "acme-us"), control("backups", "acme-us")}
	failed := ev("mfa", "acme-us", "audit:1", 0, 91)
	failed.Outcome, failed.What = assurance.Failed, "two people without a second factor"
	evidence := []assurance.Evidence{failed}
	events := logged(t, evidence)
	p, err := Build(engaged(), controls, evidence, events, inUS, signer{s}, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Verify(v); err != nil {
		t.Fatalf("an untouched package: %v", err)
	}
	for name, change := range map[string]func(*assurance.Evidence){
		"outcome":   func(e *assurance.Evidence) { e.Outcome = assurance.Operated },
		"finding":   func(e *assurance.Evidence) { e.What = "everybody has a second factor" },
		"company":   func(e *assurance.Evidence) { e.Entity = "acme-de" },
		"source":    func(e *assurance.Evidence) { e.Source = "an independent auditor" },
		"reference": func(e *assurance.Evidence) { e.Ref = "audit:2" },
		"control":   func(e *assurance.Evidence) { e.Control = "backups" },
		"service":   func(e *assurance.Evidence) { e.Kind = audit.KindService },
		"period":    func(e *assurance.Evidence) { e.To = day(180) },
	} {
		t.Run(name, func(t *testing.T) {
			doctored := p
			doctored.Items = append([]Item{}, p.Items...)
			change(&doctored.Items[0].Evidence)
			if err := doctored.Verify(v); err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("a package whose evidence was changed verified: %v", err)
			}
			filed := failed
			change(&filed)
			if name == "company" {
				filed.Entity = "" // still in the engagement's scope
			}
			if _, err := Build(engaged(), controls, []assurance.Evidence{filed}, events, inUS, signer{s}, now, nil); err == nil {
				t.Error("evidence changed after it was recorded went into a package")
			} else if (name == "outcome" || name == "finding" || name == "source" || name == "company") &&
				(!strings.Contains(err.Error(), "say otherwise") || !strings.Contains(err.Error(), name)) {
				t.Errorf("the build does not say what differs: %v", err)
			}
		})
	}
}

// One ticket may stand behind two quarters' evidence. Each piece carries
// the entry that recorded it.
func TestOneArtefactForTwoPeriods(t *testing.T) {
	s, v := keys(t)
	first, second := ev("mfa", "acme-us", "ticket:7", 0, 60), ev("mfa", "acme-us", "ticket:7", 60, 91)
	evidence := []assurance.Evidence{first, second, first}
	p, err := Build(engaged(), []assurance.Control{control("mfa", "acme-us")}, evidence, logged(t, evidence[:2]), inUS, signer{s}, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Verify(v); err != nil || len(p.Items) != 3 {
		t.Errorf("%d items, and the check says %v", len(p.Items), err)
	}
}

// The log writes the person who gathered evidence by their handle wherever
// the record names them. Evidence that names them too is still the act the
// entry recorded.
func TestEvidenceNamingItsGathererVerifies(t *testing.T) {
	s, v := keys(t)
	e := ev("mfa", "acme-us", "https://files.example.com/rashik/q3?token=s3cret", 0, 91)
	e.Source, e.What = "rashik", "rashik went through every account, and rashik2 was not one"
	evidence := []assurance.Evidence{e}
	events := logged(t, evidence)
	if last := events[len(events)-1].Detail; strings.Contains(last["source"], "rashik") || strings.Contains(last["ref"], "s3cret") ||
		!strings.Contains(last["what"], "rashik2") {
		t.Fatalf("the log wrote %+v", last)
	}
	p, err := Build(engaged(), []assurance.Control{control("mfa", "acme-us")}, evidence, events, inUS, signer{s}, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Verify(v); err != nil {
		t.Error(err)
	}
	p.Items = append([]Item{}, p.Items...)
	p.Items[0].Evidence.What = "lee went through every account, and rashik2 was not one"
	if err := p.Verify(v); err == nil {
		t.Error("somebody else's name in the finding verified")
	}
}

// Words erased from beside the register are read from the entry, and
// evidence the register holds with no entry of its own is named, proves
// nothing and counts for nothing.
func TestWhatTheRegisterHoldsApart(t *testing.T) {
	s, v := keys(t)
	kept, bare := ev("mfa", "acme-us", "audit:1", 0, 91), ev("backups", "acme-us", "the register", 0, 91)
	events := logged(t, []assurance.Evidence{kept})
	erased := kept
	erased.What, erased.Source = "", ""
	controls := []assurance.Control{control("mfa", "acme-us"), control("backups", "acme-us")}
	apart := func(e assurance.Evidence) bool { return e.Ref == bare.Ref }
	p, err := Build(engaged(), controls, []assurance.Evidence{erased, bare}, events, inUS, signer{s}, now, apart)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Verify(v); err != nil {
		t.Error(err)
	}
	if len(p.Items) != 1 || p.Items[0].Evidence.What != kept.What || p.Items[0].Evidence.Source != kept.Source {
		t.Errorf("the words the log holds are not in the package: %+v", p.Items)
	}
	if len(p.Apart) != 1 || !strings.Contains(p.Apart[0], "backups") || !strings.Contains(p.Note, "carry no proof") {
		t.Errorf("apart %q, and the note says %q", p.Apart, p.Note)
	}
	if len(p.Unevidenced) != 1 || p.Unevidenced[0] != "backups" {
		t.Errorf("a control with no proof of anything is not said to have none: %q", p.Unevidenced)
	}
	if _, err := Build(engaged(), controls, []assurance.Evidence{kept, bare}, events, inUS, signer{s}, now, nil); err == nil {
		t.Error("evidence with no entry and no reason for it went into a package")
	}
}
