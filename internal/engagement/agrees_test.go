// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package engagement

import (
	"strings"
	"testing"
	"time"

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

// A package holds the scope's controls and nothing about any other, in the
// controls' order and then the evidence's, and its note names what is
// missing only when something is.
func TestAPackageIsInOrderAndOnlyAboutItsScope(t *testing.T) {
	s, v := keys(t)
	evidence := []assurance.Evidence{ev("mfa", "acme-us", "audit:3", 90, 182), ev("backup", "acme-us", "audit:9", 0, 182),
		ev("mfa", "acme-us", "audit:1", 0, 90), ev("firewall", "acme-us", "audit:4", 0, 182)}
	p, err := Build(engaged(), []assurance.Control{control("mfa", "acme-us"), control("backup", "acme-us")}, evidence, logged(t, evidence),
		nil, signer{s}, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	var refs []string
	for _, it := range p.Items {
		refs = append(refs, it.Evidence.Ref)
	}
	if strings.Join(refs, " ") != "audit:9 audit:1 audit:3" {
		t.Errorf("it holds %v", refs)
	}
	if strings.Contains(p.Note, "nothing in the period") {
		t.Errorf("the note says something is missing:\n%s", p.Note)
	}
	if err := p.Verify(v); err != nil {
		t.Error(err)
	}
	// What is outside is said once, for why it is.
	p.Items[0].Evidence.Entity = "acme-de"
	p.Items[0].Evidence.From, p.Items[0].Evidence.To = day(-30), day(-20)
	p.Items[1].Evidence.From, p.Items[1].Evidence.To = day(-30), day(-20)
	if out := p.Outside(inUS); len(out) != 2 || out[0] != "audit:1 is outside the period" || out[1] != "audit:9 speaks for acme-de" {
		t.Errorf("outside: %q", out)
	}
}

// An engagement says when it opened, and its record who by.
func TestAnEngagementSaysWhoOpenedItAndWhen(t *testing.T) {
	e := engaged()
	if r := e.Record(); !r.Verified || r.Principal != "rashik" || r.Kind != audit.KindHuman {
		t.Errorf("%+v", r)
	}
	e.Kind = audit.KindUnknown
	if r := e.Record(); r.Verified {
		t.Error("somebody nobody knows is verified in the record")
	}
	e = engaged()
	e.Opened = time.Time{}
	if err := e.Validate(); err == nil || !strings.Contains(err.Error(), "has no start") {
		t.Errorf("an engagement that never opened: %v", err)
	}
}
