// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package programme

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/approval"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/register"
)

const daysLong = 24 * time.Hour

// kim is a third person, who holds nothing until a test grants it.
var kim = register.Actor{Name: "kim", Subject: "c1300000000000000000000000000003", Kind: dana.Kind, Verified: true, May: allow}

// knows puts kim in the subject map with what they may do on the register.
func (b *bench) knows(t testing.TB, as ...auth.Binding) {
	t.Helper()
	if _, err := b.Reg.Side().Adopt(kim.Name, "person", string(kim.Subject)); err != nil {
		t.Fatal(err)
	}
	for _, g := range as {
		g.Principal, g.Resource = kim.Name, register.Area
		if err := b.access.Grant(g); err != nil {
			t.Fatal(err)
		}
	}
}

// shown is evidence of a control, as a service recorded it.
func (b *bench) shown(t testing.TB, control register.ID, out register.Outcome, at time.Time) {
	t.Helper()
	if _, err := b.Reg.Side().Adopt("scanner", "service", "5ca00000000000000000000000000009"); err != nil && !strings.Contains(err.Error(), "already") {
		t.Fatal(err)
	}
	b.put(t, importer, register.Evidence{Control: control, Recorded: "5ca00000000000000000000000000009", At: register.TimeOf(at), Outcome: out,
		Grade: register.GradeImported, What: TextOf("a scan"), Artefact: "scan/" + at.Format("20060102150405")})
}

// first is the first of a call's answers, or the end of the test.
func first[A, B any](a A, _ B, err error) A { return must(a, err) }

func controlOf(ref string, d register.Domain) register.Control {
	return register.Control{Ref: ref, Title: "Control " + ref, Domain: d, Owner: dana.Subject}
}

// A risk's numbers come from its facts by one formula, whoever says them,
// and a record whose numbers are not what its facts give is refused.
func TestRiskOrdinalFromFormula(t *testing.T) {
	b := newBench(t)
	one, two := controlOf("AC-01", "identity"), controlOf("AC-02", "endpoints")
	b.put(t, importer, one, two)
	b.shown(t, mustID(t, one), register.Pass, b.now().Add(-time.Hour))
	for name, tc := range map[string]struct {
		facts              RiskFacts
		likelihood, impact int64
		status             register.RiskStatus
	}{
		"nothing at all":          {RiskFacts{Seen: "never"}, 1, 1, "open"},
		"others had it":           {RiskFacts{Seen: "elsewhere", Data: "internal"}, 2, 2, "open"},
		"from outside, here":      {RiskFacts{Seen: "here", Outside: true, Data: "confidential", Stops: "standard"}, 4, 3, "open"},
		"the worst there is":      {RiskFacts{Seen: "often", Outside: true, Data: "restricted", Stops: "critical", Permanent: true}, 5, 5, "open"},
		"public data only":        {RiskFacts{Seen: "never", Data: "public", Stops: "important"}, 1, 3, "open"},
		"treated by one passing":  {RiskFacts{Seen: "here", Data: "restricted", Controls: []string{"AC-01"}}, 2, 4, "treating"},
		"one of two has not been": {RiskFacts{Seen: "here", Data: "restricted", Controls: []string{"AC-02", "AC-01", "AC-01"}}, 3, 4, "treating"},
		"never, and treated":      {RiskFacts{Seen: "never", Controls: []string{"AC-01"}}, 1, 1, "treating"},
	} {
		r, _, err := b.RaiseRisk(dana, RiskAsk{Ref: "R " + name, Title: name, RiskFacts: tc.facts})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if r.Likelihood != tc.likelihood || r.Impact != tc.impact || r.Status != tc.status || r.Raised != dana.Subject || r.Owner != dana.Subject {
			t.Errorf("%s: likelihood %d, impact %d, %s; want %d, %d, %s", name, r.Likelihood, r.Impact, r.Status, tc.likelihood, tc.impact, tc.status)
		}
		why := strings.Join(WhyRisk(r), " ")
		if want := "likelihood " + string(rune('0'+tc.likelihood)) + " and impact " + string(rune('0'+tc.impact)); !strings.Contains(why, want) {
			t.Errorf("%s: the explanation does not come to %q: %s", name, want, why)
		}
	}
	// A control that fails makes what it treats more likely.
	b.shown(t, mustID(t, two), register.Fail, b.now())
	r, _, err := b.RaiseRisk(dana, RiskAsk{Ref: "R failing", Title: "T", RiskFacts: RiskFacts{Seen: "here", Controls: []string{"AC-01", "AC-02"}}})
	if err != nil || r.Likelihood != 4 || r.Holding != 1 || r.Failing != 1 {
		t.Errorf("with a control failing it is likelihood %d, %d holding and %d failing: %v", r.Likelihood, r.Holding, r.Failing, err)
	}
	r.Likelihood = 1
	if _, err := b.Reg.Put(dana, "typed in", r); !errors.Is(err, register.ErrInvalid) || !strings.Contains(err.Error(), "these give likelihood 4") {
		t.Errorf("numbers somebody typed were answered %v", err)
	}
	for name, ask := range map[string]RiskAsk{
		"no facts":             {Ref: "R-x", Title: "T"},
		"a control not held":   {Ref: "R-x", Title: "T", RiskFacts: RiskFacts{Seen: "never", Controls: []string{"ZZ-9"}}},
		"one there already":    {Ref: "R failing", Title: "T", RiskFacts: RiskFacts{Seen: "never"}},
		"no reference":         {Title: "T", RiskFacts: RiskFacts{Seen: "never"}},
		"a word nobody knows":  {Ref: "R-x", Title: "T", RiskFacts: RiskFacts{Seen: "maybe"}},
		"a class nobody knows": {Ref: "R-x", Title: "T", RiskFacts: RiskFacts{Seen: "never", Data: "secretish"}},
	} {
		if _, _, err := b.RaiseRisk(dana, ask); err == nil {
			t.Errorf("a risk with %s was written", name)
		}
	}
}

// Whoever raised a risk does not accept it, whoever asks for the
// acceptance; somebody else does, and above the threshold two people do.
func TestRaiserCannotAcceptRisk(t *testing.T) {
	b := newBench(t)
	first(b.RaiseRisk(dana, RiskAsk{Ref: "R-1", Title: "Laptop theft", RiskFacts: RiskFacts{Seen: "here", Data: "internal"}}))
	d := must(b.AcceptRisk(lee, "R-1", "The disks are encrypted, and the loss is a laptop."))
	if !d.Waits || d.Needed != 1 {
		t.Fatalf("the acceptance did not wait for one person: %+v", d)
	}
	if _, err := b.approve("dana", d.ID); err == nil {
		t.Error("the person who raised the risk accepted it, because somebody else asked")
	}
	if _, err := b.approve("lee", d.ID); err == nil {
		t.Error("the person who asked for the acceptance gave it")
	}
	if got := first(b.RiskNamed("R-1")); got.Risk.Status != "open" {
		t.Fatalf("the risk is %s before anybody accepted it", got.Risk.Status)
	}
	b.knows(t, auth.Binding{Role: auth.RoleAdmin})
	must(b.approve("kim", d.ID))
	got := first(b.RiskNamed("R-1"))
	if got.Risk.Status != "accepted" || got.Risk.Approval == nil || got.Risk.Approval.Raised != dana.Subject || !got.Settled() {
		t.Fatalf("the risk was not accepted as it should be: %+v", got.Risk)
	}
	if words, ok := b.Words(got.Risk.Reason); !ok || !strings.Contains(words, "encrypted") {
		t.Errorf("why it was accepted is %q", words)
	}
	if _, err := b.AcceptRisk(lee, "R-1", "again"); !errors.Is(err, register.ErrInvalid) {
		t.Errorf("accepting it again was answered %v", err)
	}
	if _, err := b.AcceptRisk(lee, "R-1", "  "); err == nil {
		t.Error("a risk is accepted with no reason")
	}

	// Impact four and more takes two people.
	first(b.RaiseRisk(dana, RiskAsk{Ref: "R-2", Title: "Payroll leaks", RiskFacts: RiskFacts{Seen: "elsewhere", Data: "restricted"}}))
	d = must(b.AcceptRisk(dana, "R-2", "Until the supplier is replaced."))
	if d.Needed != 2 {
		t.Fatalf("a risk of impact 4 is accepted by %d", d.Needed)
	}
	if got := must(b.approve("lee", d.ID)); !got.Waits || got.Signed != 1 {
		t.Fatalf("one of the two accepted it: %+v", got)
	}
	if got := must(b.approve("kim", d.ID)); got.Waits {
		t.Errorf("it still waits with both: %+v", got)
	}

	// Closing one is decided the same way.
	d = must(b.CloseRisk(dana, "R-1", "There are no laptops any more."))
	if _, err := b.approve("dana", d.ID); err == nil {
		t.Error("the person who raised the risk closed it")
	}
	must(b.approve("lee", d.ID))
	if got := first(b.RiskNamed("R-1")); got.Risk.Status != "closed" || !got.Settled() {
		t.Errorf("the risk is %s after it was closed", got.Risk.Status)
	}
}

// An accepted risk is a problem again when a control that treated it fails,
// and when its acceptance lapses; saying its facts again opens it.
func TestAnAcceptanceIsOfTheRiskAsItWas(t *testing.T) {
	b := newBench(t)
	c := controlOf("AC-01", "identity")
	b.put(t, importer, c)
	b.shown(t, mustID(t, c), register.Pass, b.now())
	first(b.RaiseRisk(dana, RiskAsk{Ref: "R-1", Title: "Shared accounts", RiskFacts: RiskFacts{Seen: "here", Data: "internal", Controls: []string{"AC-01"}}}))
	b.agreed(t, must(b.AcceptRisk(dana, "R-1", "The accounts are few.")))
	if l := first(b.RiskNamed("R-1")); l.Problem != "" || l.Likelihood != 2 || len(l.Domains) != 1 || l.Refs[0] != "AC-01" {
		t.Fatalf("an accepted risk with nothing changed is %+v", l)
	}
	b.clock.forward(daysLong)
	b.shown(t, mustID(t, c), register.Fail, b.now())
	l := first(b.RiskNamed("R-1"))
	if l.Settled() || l.Likelihood != 4 || l.Risk.Likelihood != 2 || !strings.Contains(l.Problem, "accepted at likelihood 2 and impact 2, and is at 4 and 2 now that 1 control fails that treat") &&
		!strings.Contains(l.Problem, "is at 4 and 2 now") {
		t.Fatalf("with its control failing the accepted risk is %+v", l)
	}
	// Accepted again at what it is now, it is settled again.
	b.agreed(t, must(b.AcceptRisk(dana, "R-1", "The control is being replaced this month.")))
	if l = first(b.RiskNamed("R-1")); !l.Settled() || l.Risk.Likelihood != 4 {
		t.Fatalf("accepted again it is %+v", l)
	}
	b.clock.forward(366 * daysLong)
	if l = first(b.RiskNamed("R-1")); l.Settled() || !strings.Contains(l.Problem, "its acceptance lapsed on") {
		t.Fatalf("a year later the acceptance is %+v", l)
	}
	r, _, err := b.ReviseRisk(lee, "R-1", RiskFacts{Seen: "often", Data: "restricted"}, "It happened twice in March.")
	if err != nil || r.Status != "open" || r.Approval != nil || r.Raised != dana.Subject || r.Likelihood != 4 || r.Impact != 4 || len(r.Controls) != 0 {
		t.Errorf("a risk whose facts were said again is %+v: %v", r, err)
	}
	if _, _, err := b.ReviseRisk(lee, "R-1", RiskFacts{Seen: "never"}, ""); err == nil {
		t.Error("a risk's facts changed with no reason")
	}
}

// ask is an exception to the control AC-01 for so many days.
func (b *bench) ask(t testing.TB, ref string, days int, renews, changed string) (Decided, error) {
	t.Helper()
	return b.AskException(dana, ExceptionAsk{Ref: ref, Control: "AC-01", Reason: "The old mail server cannot do it.", Days: days, Renews: renews, Changed: changed})
}

func (b *bench) unmet(t testing.TB) register.ID {
	t.Helper()
	c := controlOf("AC-01", "identity")
	b.put(t, importer, c)
	b.shown(t, mustID(t, c), register.Fail, b.now().Add(-time.Hour))
	return mustID(t, c)
}

func exceptionLine(t testing.TB, b *bench, ref string) ExceptionLine {
	t.Helper()
	l, _, err := b.ExceptionNamed(ref)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// An exception runs until the moment it ends and not a second longer, with
// nothing having to run for that to be so.
func TestExceptionLapsesAtExpiry(t *testing.T) {
	b := newBench(t)
	b.unmet(t)
	b.agreed(t, must(b.ask(t, "EX-1", 30, "", "")))
	head := b.Reg.Head()
	if l := exceptionLine(t, b, "EX-1"); l.State != ExceptionRunning || l.Problem != "" || l.Times != 1 || l.Days != 30 || l.Row() != "" {
		t.Fatalf("an exception just given is %+v", l)
	}
	b.clock.forward(30*daysLong - time.Second)
	if l := exceptionLine(t, b, "EX-1"); l.State != ExceptionRunning {
		t.Errorf("a second before it ends it is %s", l.State)
	}
	b.clock.forward(time.Second)
	if l := exceptionLine(t, b, "EX-1"); l.State != ExceptionLapsed {
		t.Errorf("at the moment it ends it is %s", l.State)
	}
	if b.Reg.Head() != head {
		t.Error("lapsing wrote something")
	}
}

// What a lapsed exception covered is a problem again, in the list of
// exceptions and in the posture of record; unless it is met by then.
func TestLapsedExceptionShowsAsProblem(t *testing.T) {
	b := newBench(t)
	c := b.unmet(t)
	b.agreed(t, must(b.ask(t, "EX-1", 30, "", "")))
	p := must(b.PostureOfRecord())
	if len(p.Due) != 0 || p.Whole.Excepted != 1 || p.Whole.Failing != 1 {
		t.Fatalf("with an exception running the posture is %+v", p)
	}
	b.clock.forward(31 * daysLong)
	l := exceptionLine(t, b, "EX-1")
	if !strings.Contains(l.Problem, "it lapsed on 24 December 2026 and the control it covered does not pass") {
		t.Errorf("the lapsed exception's problem is %q", l.Problem)
	}
	p = must(b.PostureOfRecord())
	if len(p.Due) != 1 || p.Due[0].Need != NeedLapsed || p.Due[0].Domains[0] != "identity" || p.Whole.Excepted != 0 || p.Rows[0].Due != 1 {
		t.Fatalf("the posture's decisions are %+v", p.Due)
	}
	b.shown(t, c, register.Pass, b.now())
	if l := exceptionLine(t, b, "EX-1"); l.Problem != "" || l.Unmet {
		t.Errorf("with the control passing the lapsed exception is still a problem: %q", l.Problem)
	}
	if p = must(b.PostureOfRecord()); len(p.Due) != 0 {
		t.Errorf("with the control passing these are still to decide: %+v", p.Due)
	}
}

// One that waited past its own end is not given: it would be an exception
// that had never run, on the record as one that did.
func TestAnExceptionIsNotGivenAfterItsEnd(t *testing.T) {
	b := newBench(t)
	b.unmet(t)
	d := must(b.ask(t, "EX-1", 5, "", ""))
	b.clock.forward(5 * daysLong)
	if _, err := b.approve("lee", d.ID); err == nil || !strings.Contains(err.Error(), "would have ended on 29 November 2026, before it was given") {
		t.Errorf("an exception approved at its end was answered %v", err)
	}
	if l := first(b.Exceptions()); len(l) != 0 {
		t.Errorf("it is in the register: %+v", l)
	}
}

// An exception runs for at most a year and a day, whoever asks and however
// it is written.
func TestTermBeyondMaxRefused(t *testing.T) {
	b := newBench(t)
	b.unmet(t)
	for _, days := range []int{0, -3, 367, 4000} {
		if _, err := b.ask(t, "EX-1", days, "", ""); !errors.Is(err, register.ErrInvalid) || !strings.Contains(err.Error(), "from 1 to 366") {
			t.Errorf("an exception of %d days was answered %v", days, err)
		}
	}
	if waits := must(b.Reg.Proposals()); len(waits) != 0 {
		t.Errorf("%d refused exceptions wait", len(waits))
	}
	x := register.Exception{Ref: "EX-9", About: mustID(t, controlOf("AC-01", "identity")), Reason: TextOf("x"), Owner: dana.Subject,
		Starts: register.TimeOf(b.now()), Expires: register.TimeOf(b.now().Add(367 * daysLong))}
	x.Approval = b.byHand(t, x)
	if _, err := b.Reg.Put(dana, "by hand", x); !errors.Is(err, register.ErrInvalid) || !strings.Contains(err.Error(), "at most 366 days") {
		t.Errorf("one written by hand was answered %v", err)
	}
	if d := must(b.ask(t, "EX-1", 366, "", "")); d.Needed != 2 {
		t.Errorf("an exception longer than a quarter takes %d", d.Needed)
	}
	if d := must(b.ask(t, "EX-2", 30, "", "")); d.Needed != 1 {
		t.Errorf("an exception of a month takes %d", d.Needed)
	}
}

// One exception after another says so, and what has changed since; the
// count of them and the days in all are shown.
func TestARenewalSaysWhatChanged(t *testing.T) {
	b := newBench(t)
	b.unmet(t)
	b.agreed(t, must(b.ask(t, "EX-1", 60, "", "")))
	if _, err := b.ask(t, "EX-2", 60, "", ""); err == nil || !strings.Contains(err.Error(), "EX-1 already covers it") {
		t.Errorf("a second exception that does not name the first was answered %v", err)
	}
	if _, err := b.ask(t, "EX-1", 60, "", ""); err == nil {
		t.Error("an exception was given twice under one reference")
	}
	if _, err := b.ask(t, "EX-2", 60, "EX-1", ""); err == nil || !strings.Contains(err.Error(), "say what has changed") {
		t.Errorf("a renewal that says nothing was answered %v", err)
	}
	if _, err := b.ask(t, "EX-2", 60, "EX-1", " the old  mail server CANNOT do it."); err == nil || !strings.Contains(err.Error(), "not the reason again") {
		t.Errorf("a renewal that says the reason again was answered %v", err)
	}
	if _, err := b.ask(t, "EX-2", 60, "", "The new one is bought."); err == nil {
		t.Error("what has changed was taken with nothing it goes on after")
	}
	b.clock.forward(90 * daysLong)
	if _, err := b.ask(t, "EX-2", 60, "", ""); err == nil || !strings.Contains(err.Error(), "EX-1 covered it until") {
		t.Errorf("a month after the first ended, a second that does not name it was answered %v", err)
	}
	b.agreed(t, must(b.ask(t, "EX-2", 60, "EX-1", "The new server is bought, and arrives in March.")))
	l := exceptionLine(t, b, "EX-2")
	if l.Times != 2 || l.Days != 120 || l.Row() != "2 in a row, 120 days in all" || l.State != ExceptionRunning {
		t.Errorf("the second in a row is %+v", l)
	}
	if l := exceptionLine(t, b, "EX-1"); l.RenewedBy != "EX-2" || l.Problem != "" {
		t.Errorf("the one it goes on after is %+v", l)
	}
	if _, err := b.ask(t, "EX-3", 60, "EX-1", "Something else."); err == nil || !strings.Contains(err.Error(), "goes on after EX-2") {
		t.Errorf("a renewal of one renewed already was answered %v", err)
	}
	// Two asked for at once: the second is refused when it is approved.
	one, two := must(b.ask(t, "EX-3", 60, "EX-2", "It arrives in June.")), must(b.ask(t, "EX-4", 60, "EX-2", "It arrives in July."))
	b.agreed(t, one)
	if _, err := b.approve("lee", two.ID); err == nil || !strings.Contains(err.Error(), "goes on after EX-3") {
		t.Errorf("a second renewal of one exception was answered %v", err)
	}
	// Asked for and not decided until it would have ended.
	b.clock.forward(500 * daysLong)
	late := must(b.ask(t, "EX-5", 5, "", ""))
	b.clock.forward(6 * daysLong)
	if _, err := b.approve("lee", late.ID); err == nil || !strings.Contains(err.Error(), "before it was given") {
		t.Errorf("an exception decided after its end was answered %v", err)
	}
}

// An exception to a control takes as many people as one to the worst risk
// the control treats: the control has no impact of its own, and leaving it
// unmet leaves unmet what it was there for.
func TestAnExceptionToAControlWeighsWhatItTreats(t *testing.T) {
	b := newBench(t)
	b.unmet(t)
	if d := must(b.ask(t, "EX-1", 30, "", "")); d.Needed != 1 {
		t.Fatalf("with no risk behind it, it takes %d", d.Needed)
	}
	first(b.RaiseRisk(dana, RiskAsk{Ref: "R-1", Title: "Payroll leaks", RiskFacts: RiskFacts{Seen: "never", Data: "restricted", Controls: []string{"AC-01"}}}))
	id := must(register.IDOf(register.Exception{Ref: "EX-1"}))
	a := must(b.Approvals.Ask(id))
	if a.Needed != 2 || !strings.Contains(strings.Join(a.Over, " "), "about.impact is 4") {
		t.Errorf("over a risk of impact 4 it takes %d: %v", a.Needed, a.Over)
	}
	// One to the risk itself is the same.
	d := must(b.AskException(dana, ExceptionAsk{Ref: "EX-2", Risk: "R-1", Reason: "Until June.", Days: 30}))
	if d.Needed != 2 {
		t.Errorf("one to the risk takes %d", d.Needed)
	}
	for name, ask := range map[string]ExceptionAsk{
		"neither": {Ref: "EX-3", Reason: "x", Days: 3}, "both": {Ref: "EX-3", Control: "AC-01", Risk: "R-1", Reason: "x", Days: 3},
		"no reason": {Ref: "EX-3", Risk: "R-1", Days: 3}, "no reference": {Risk: "R-1", Reason: "x", Days: 3},
	} {
		if _, err := b.AskException(dana, ask); !errors.Is(err, register.ErrInvalid) {
			t.Errorf("an exception to %s was answered %v", name, err)
		}
	}
	if _, err := b.AskException(model, ExceptionAsk{Ref: "EX-3", Risk: "R-1", Owner: dana.Subject, Reason: "x", Days: 3}); err == nil {
		t.Error("a model asked for an exception")
	}
}

// decided is a decision dana records, approved by lee.
func (b *bench) decides(t testing.TB, ask DecisionAsk) Decided {
	t.Helper()
	return b.agreed(t, must(b.RecordDecision(dana, ask)))
}

// A decision a board minuted is recorded with the minute's reference and
// its signed extract, kept beside the register under the digest the record
// holds; without either it is refused, and so is a minute on any other.
func TestMinutedDecisionNeedsMinuteRefAndHash(t *testing.T) {
	b := newBench(t)
	paper := []byte("%PDF-1.7 the board resolved, signed A. Chair")
	ask := DecisionAsk{Ref: "D-1", Title: "Accept the supplier's risk", Authority: "minuted", Minute: "Board 2026-11, item 4", Extract: paper}
	for name, change := range map[string]func(*DecisionAsk){
		"no minute":                 func(a *DecisionAsk) { a.Minute = " " },
		"no extract":                func(a *DecisionAsk) { a.Extract = nil },
		"a minute it cannot have":   func(a *DecisionAsk) { a.Authority = "management" },
		"an authority nobody knows": func(a *DecisionAsk) { a.Authority, a.Minute, a.Extract = "divine", "", nil },
		"a day that has not come":   func(a *DecisionAsk) { a.Decided = b.now().Add(time.Hour) },
		"no reference":              func(a *DecisionAsk) { a.Ref = "" },
		"an extract too large":      func(a *DecisionAsk) { a.Extract = make([]byte, MaxExtract+1) },
	} {
		bad := ask
		change(&bad)
		if _, err := b.RecordDecision(dana, bad); err == nil {
			t.Errorf("a minuted decision with %s was taken", name)
		}
	}
	if waits := must(b.Reg.Proposals()); len(waits) != 0 {
		t.Fatalf("%d refused decisions wait", len(waits))
	}
	b.decides(t, ask)
	l := first(b.DecisionNamed("D-1"))
	if l.Decision.Minute != "Board 2026-11, item 4" || l.Decision.Extract == "" || l.Decision.Approval == nil {
		t.Fatalf("the decision is %+v", l.Decision)
	}
	if held := b.Reg.RawOf(l.Decision.Extract); held.State != register.TextHeld {
		t.Errorf("the extract is not kept: %+v", held)
	}
	if got := AuthorityWords(l.Decision, ""); got != "minuted, Board 2026-11, item 4" {
		t.Errorf("its authority reads %q", got)
	}
}

// A decision is never changed: another reverses it, once, and both stay.
func TestDecisionImmutable(t *testing.T) {
	b := newBench(t)
	b.decides(t, DecisionAsk{Ref: "D-1", Title: "No personal devices", Authority: "management", Words: "None, from June."})
	if _, err := b.RecordDecision(dana, DecisionAsk{Ref: "D-1", Title: "Personal devices", Authority: "management"}); err == nil ||
		!strings.Contains(err.Error(), "never changed") {
		t.Errorf("a decision recorded again was answered %v", err)
	}
	e := must(b.Reg.Get(mustID(t, register.Decision{Ref: "D-1"})))
	changed := e.Record.(register.Decision)
	changed.Title, changed.Approval = "Personal devices", nil
	changed.Approval = b.byHand(t, changed)
	if _, err := b.Reg.Put(dana, "by hand", changed); err == nil {
		t.Error("a decision was changed")
	}
	b.decides(t, DecisionAsk{Ref: "D-2", Title: "Personal devices, managed", Authority: "management", Reverses: "D-1"})
	if l := first(b.DecisionNamed("D-1")); l.ReversedBy != "D-2" || l.Decision.Title != "No personal devices" {
		t.Errorf("the reversed decision is %+v", l)
	}
	if l := first(b.DecisionNamed("D-2")); l.Reverses != "D-1" {
		t.Errorf("the one that reversed it is %+v", l)
	}
	if _, err := b.RecordDecision(dana, DecisionAsk{Ref: "D-3", Title: "T", Authority: "management", Reverses: "D-1"}); err == nil {
		t.Error("one decision was reversed twice")
	}
	if _, err := b.RecordDecision(dana, DecisionAsk{Ref: "D-3", Title: "T", Authority: "management", About: []register.ID{acct(7)}}); !errors.Is(err, register.ErrNotFound) {
		t.Errorf("a decision about nothing the register holds was answered %v", err)
	}
}

// A decision on a delegated power names who gave it, and falls with it.
func TestADelegatedDecisionNamesItsDelegation(t *testing.T) {
	b := newBench(t)
	if _, err := b.RecordDecision(dana, DecisionAsk{Ref: "D-2", Title: "T", Authority: "delegated"}); !errors.Is(err, register.ErrInvalid) {
		t.Errorf("a delegated decision naming no delegation was answered %v", err)
	}
	b.decides(t, DecisionAsk{Ref: "D-1", Title: "The CISO accepts risks to impact 3", Authority: "minuted", Minute: "Board 4", Extract: []byte("signed")})
	b.decides(t, DecisionAsk{Ref: "D-2", Title: "Accept R-1", Authority: "delegated", Under: "D-1"})
	if l := first(b.DecisionNamed("D-2")); l.Under != "D-1" || AuthorityWords(l.Decision, l.Under) != "on a power delegated by D-1" {
		t.Errorf("the delegated decision is %+v", l)
	}
	waiting := must(b.RecordDecision(dana, DecisionAsk{Ref: "D-3", Title: "Accept R-2", Authority: "delegated", Under: "D-1"}))
	b.decides(t, DecisionAsk{Ref: "D-4", Title: "The delegation ends", Authority: "management", Reverses: "D-1"})
	if _, err := b.approve("lee", waiting.ID); err == nil || !strings.Contains(err.Error(), "reversed by D-4") {
		t.Errorf("a decision on a power taken back was answered %v", err)
	}
	if _, err := b.RecordDecision(dana, DecisionAsk{Ref: "D-5", Title: "T", Authority: "delegated", Under: "D-1"}); err == nil {
		t.Error("a decision was recorded on a power taken back")
	}
}

// Only somebody who may record minutes records what a board decided. A
// person who may approve every other decision may not.
func TestOnlyRecordMinuteAtomRecordsMinutes(t *testing.T) {
	pol := approval.Default()
	minuted, _ := pol.RuleFor(register.Decision{Authority: "minuted"})
	other, _ := pol.RuleFor(register.Decision{Authority: "management"})
	if minuted.Atom != auth.ActRecordMinute || other.Atom != auth.ActApprove {
		t.Fatalf("minutes are recorded by %s and other decisions approved by %s", minuted.Atom, other.Atom)
	}
	b := newBench(t)
	b.knows(t, auth.Binding{Permission: auth.ActApprove}, auth.Binding{Role: auth.RoleReader})
	d := must(b.RecordDecision(dana, DecisionAsk{Ref: "D-1", Title: "T", Authority: "minuted", Minute: "Board 4", Extract: []byte("signed")}))
	if _, err := b.approve("kim", d.ID); err == nil {
		t.Error("a person who may approve, and not record minutes, recorded one")
	}
	must(b.approve("lee", d.ID))
	d = must(b.RecordDecision(dana, DecisionAsk{Ref: "D-2", Title: "T", Authority: "management"}))
	if _, err := b.approve("kim", d.ID); err != nil {
		t.Errorf("the same person could not approve another decision: %v", err)
	}
}
