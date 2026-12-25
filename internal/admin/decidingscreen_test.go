// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"bytes"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/a11y"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/programme"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/waiting"
)

// decidingBench is a programme and the people who decide about it, each
// signed in with a passkey of their own.
type decidingBench struct {
	t       *testing.T
	srv     *Server
	raiser  string
	signers []decidingSigner
}

type decidingSigner struct {
	token string
	key   *fakeAuthenticator
}

func newDecidingBench(t *testing.T) *decidingBench {
	t.Helper()
	srv, _ := setup(t)
	srv.Audit = func(string, string, map[string]string) {}
	withProgramme(t, srv)
	b := &decidingBench{t: t, srv: srv}
	b.raiser, _ = withPasskey(t, srv, "ana")
	for _, name := range []string{"bo", "cy"} {
		token, key := withPasskey(t, srv, name)
		b.signers = append(b.signers, decidingSigner{token, key})
	}
	return b
}

// sends posts a form as the person who raises things, and answers what
// came back.
func (b *decidingBench) sends(path string, v url.Values) *httptest.ResponseRecorder {
	b.t.Helper()
	return postForm(b.t, b.srv, path, b.raiser, v.Encode())
}

// raises posts a form that has to be taken.
func (b *decidingBench) raises(path string, v url.Values, next string) {
	b.t.Helper()
	w := b.sends(path, v)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != next {
		b.t.Fatalf("%s answered %d to %q, not a redirect to %s\n%s", path, w.Code, w.Header().Get("Location"), next, formProblems(w.Body.String()))
	}
}

// approves has the first n of the people who did not raise it approve what
// waits.
func (b *decidingBench) approves(n int, kind register.Kind, tenant, key string) register.ID {
	b.t.Helper()
	id, err := register.DeriveID(kind, tenant, key)
	if err != nil {
		b.t.Fatal(err)
	}
	for _, s := range b.signers[:n] {
		if w := signOff(b.t, b.srv, s.token, s.key, id); w.Code != http.StatusOK {
			b.t.Fatalf("approving the %s %s answered %d %s", kind, key, w.Code, w.Body)
		}
	}
	return id
}

func (b *decidingBench) page(path string) string {
	b.t.Helper()
	w := get(b.t, b.srv, path, b.raiser)
	if w.Code != http.StatusOK {
		b.t.Fatalf("%s answered %d\n%s", path, w.Code, firstLines(w.Body.String(), 30))
	}
	checkScreen(b.t, path, w.Body.String())
	return w.Body.String()
}

// checkScreen holds a page to what every screen is held to: it is whole,
// has one h1, and nothing on it blocks somebody.
func checkScreen(t *testing.T, what, body string) {
	t.Helper()
	if strings.Contains(body, "<!-- render error:") || !strings.Contains(body, "</html>") {
		t.Errorf("%s did not render whole", what)
	}
	if n := strings.Count(body, "<h1"); n != 1 {
		t.Errorf("%s puts %d h1 on the page; a page has one", what, n)
	}
	for _, f := range a11y.Check(what, body).Findings {
		if f.Severity == a11y.Blocking {
			t.Errorf("%s: %s (%s): %s", what, f.Rule, f.Criterion, f.Detail)
		}
	}
}

func has(t *testing.T, what, body string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(body, want) {
			t.Errorf("%s does not show %q\n%s", what, want, pageWords(body))
		}
	}
}

var reTags = regexp.MustCompile(`(?s)<style.*?</style>|<script.*?</script>|<svg.*?</svg>|<nav.*?</nav>|<[^>]*>`)

// pageWords is a page's words, for a failure somebody has to read.
func pageWords(body string) string {
	words := screenText(body)
	return words[:min(len(words), 1800)]
}

func formProblems(body string) string {
	i := strings.Index(body, `class="kit-errors"`)
	if i < 0 {
		return firstLines(body, 30)
	}
	return pageWords(body[i:])
}

// freshFacts is what the metric counts, read a moment ago: one of the two
// accounts has a second factor, and not the one that had it before, so both
// facts are written.
func (b *decidingBench) freshFacts() {
	b.t.Helper()
	r, by := writerOn(b.t, b.srv)
	src, err := register.DeriveID(register.KindSource, register.Local, "entra")
	if err != nil {
		b.t.Fatal(err)
	}
	var recs []register.Record
	for i, enrolled := range []bool{false, true} {
		recs = append(recs, register.Observation{Source: src, About: register.ID(strings.Repeat("0", 31) + string(rune('1'+i))),
			Fact: "mfa.registered", Value: register.BoolValue(enrolled), Grade: register.GradeConnector})
	}
	if _, err := r.Put(by, "facts", recs...); err != nil {
		b.t.Fatal(err)
	}
}

// A risk goes the whole way on the screens: raised by a form that works
// its numbers out, asked to be accepted, approved by somebody else with a
// passkey, and shown with what the approval rests on. An exception to it,
// and one that goes on after it, go the same way.
func TestARiskIsDecidedOnTheScreens(t *testing.T) {
	b := newDecidingBench(t)
	form := b.page("/programme/risks/raise")
	has(t, "the form", form, `<label for="f-ref">`, `name="seen"`, "The controls that treat it", `value="AC-01"`)
	b.raises("/programme/risks/raise", url.Values{"ref": {"R-1"}, "title": {"Shared accounts"}, "about": {"Two teams share one."},
		"seen": {"here"}, "outside": {"yes"}, "data": {"confidential"}, "controls": {"AC-01"}},
		"/programme/risks/item/"+mustID(t, register.KindRisk, "R-1")+"?said=raised")
	item := "/programme/risks/item/" + mustID(t, register.KindRisk, "R-1")
	raised := b.page(item + "?said=raised")
	has(t, "the risk", raised, "The risk is in the register, and open.", "Being treated", "Two teams share one.", "ana",
		"How its numbers were worked out", "AC-01", `href="/programme/risks/accept/`)
	if strings.Contains(raised, "Approval with authentication evidence") {
		t.Error("a risk nobody approved shows an approval")
	}

	// Nothing is taken without a reason, and what was typed stays.
	w := b.sends("/programme/risks/accept/"+mustID(t, register.KindRisk, "R-1"), url.Values{"why": {"  "}})
	if w.Code != http.StatusUnprocessableEntity {
		t.Errorf("accepting with no reason answered %d", w.Code)
	}
	has(t, "the refused form", w.Body.String(), `href="#f-why"`, `id="f-why-error"`, `aria-describedby="f-why-error f-why-hint"`, `aria-invalid="true"`)
	checkScreen(t, "the refused form", w.Body.String())

	b.raises("/programme/risks/accept/"+mustID(t, register.KindRisk, "R-1"), url.Values{"why": {"Few of them are left."}}, "/programme/risks?said=waits")
	waits := b.page("/programme/risks?said=waits")
	has(t, "the risks", waits, "It waits on Sign-off", "Accept the risk R-1", "Waiting for a decision")
	b.approves(1, register.KindRisk, register.Local, "R-1")
	accepted := b.page(item)
	has(t, "the accepted risk", accepted, "Accepted", "Few of them are left.", "Approval with authentication evidence", "Approved by bo with their passkey on", "It counts until")

	// An exception to the risk, chosen already for somebody who came from it.
	ask := b.page("/programme/exceptions/ask?risk=" + mustID(t, register.KindRisk, "R-1"))
	has(t, "the exception form", ask, `<option value="risk R-1" selected>`, `<option value="control AC-01">`)
	if w := b.sends("/programme/exceptions/ask", url.Values{"ref": {"EX-1"}, "to": {"risk R-1"}, "days": {"1000"}, "why": {"Later."}}); w.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(w.Body.String(), `href="#f-days"`) || !strings.Contains(w.Body.String(), `value="EX-1"`) {
		t.Errorf("an exception for 1000 days answered %d\n%s", w.Code, formProblems(w.Body.String()))
	}
	b.raises("/programme/exceptions/ask", url.Values{"ref": {"EX-1"}, "to": {"control AC-01"}, "days": {"30"}, "why": {"The keys are on their way."}}, "/programme/exceptions?said=waits")
	b.approves(1, register.KindException, register.Local, "EX-1")
	ex := "/programme/exceptions/item/" + mustID(t, register.KindException, "EX-1")
	has(t, "the exception", b.page(ex), "Running", "The keys are on their way.", "Second factor for every account", "Approved by bo")
	renew := "/programme/exceptions/ask?renews=" + mustID(t, register.KindException, "EX-1")
	again := b.page(renew)
	has(t, "the form for one after it", again, "What has changed since EX-1 was given")
	if strings.Contains(again, `id="f-to"`) {
		t.Error("one that goes on after another asks again what it is to")
	}
	if w := b.sends(renew, url.Values{"ref": {"EX-2"}, "days": {"30"}, "why": {"Again."}}); w.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(w.Body.String(), `href="#f-changed"`) {
		t.Errorf("going on with nothing changed answered %d\n%s", w.Code, formProblems(w.Body.String()))
	}
	b.raises(renew, url.Values{"ref": {"EX-2"}, "days": {"30"}, "why": {"Still waiting."}, "changed": {"Half of the keys came."}}, "/programme/exceptions?said=waits")

	// Its facts said again open the risk.
	b.raises("/programme/risks/revise/"+mustID(t, register.KindRisk, "R-1"), url.Values{"seen": {"often"}, "controls": {"AC-01"}, "why": {"Twice more this year."}}, item+"?said=revised")
	has(t, "the revised risk", b.page(item), "Being treated", "Twice more this year.")
}

func mustID(t *testing.T, kind register.Kind, key string) string {
	t.Helper()
	id, err := register.DeriveID(kind, register.Local, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(id)
}

// A decision is recorded with the signed extract of its minute, which is
// kept whole, handed out as a file and never as a page, and only to who
// may read evidence.
func TestADecisionIsRecordedWithItsExtract(t *testing.T) {
	b := newDecidingBench(t)
	extract := []byte("%PDF-1.7 <script>alert(1)</script>")
	record := func(fields map[string]string, file []byte) *httptest.ResponseRecorder {
		var body bytes.Buffer
		m := multipart.NewWriter(&body)
		for k, v := range fields {
			_ = m.WriteField(k, v)
		}
		if file != nil {
			part, _ := m.CreateFormFile("extract", "minute.pdf")
			_, _ = part.Write(file)
		}
		_ = m.Close()
		req := httptest.NewRequest(http.MethodPost, "/programme/decisions/record", &body)
		req.Header.Set("Content-Type", m.FormDataContentType())
		req.Header.Set("Authorization", "Bearer "+b.raiser)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		w := httptest.NewRecorder()
		b.srv.Handler().ServeHTTP(w, req)
		return w
	}
	b.page("/programme/decisions/record")
	minuted := map[string]string{"ref": "D-1", "title": "Buy the keys", "words": "Keys for everybody.", "authority": "minuted", "minute": "M-7"}
	if w := record(minuted, nil); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), `href="#f-extract"`) ||
		!strings.Contains(w.Body.String(), "Keys for everybody.") {
		t.Fatalf("a minuted decision with no extract answered %d\n%s", w.Code, formProblems(w.Body.String()))
	}
	if w := record(map[string]string{"ref": "D-9", "title": "x", "authority": "board"}, nil); w.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(w.Body.String(), `<a href="#f-authority">On whose authority: choose one of those offered</a>`) {
		t.Errorf("an authority nobody offered answered %d\n%s", w.Code, formProblems(w.Body.String()))
	}
	if w := record(minuted, extract); w.Code != http.StatusSeeOther {
		t.Fatalf("recording it answered %d\n%s", w.Code, formProblems(w.Body.String()))
	}
	b.approves(1, register.KindDecision, register.Local, "D-1")
	item := "/programme/decisions/item/" + mustID(t, register.KindDecision, "D-1")
	has(t, "the decision", b.page(item), "Keys for everybody.", "M-7", "Download the signed extract", "Approved by bo")
	has(t, "the decisions", b.page("/programme/decisions"), "Buy the keys", "Stands")

	file := "/programme/decisions/extract/" + mustID(t, register.KindDecision, "D-1")
	w := get(t, b.srv, file, b.raiser)
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), extract) || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") ||
		w.Header().Get("Content-Type") != "application/octet-stream" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("the extract came as %d %v", w.Code, w.Header())
	}
}

// somebody is signed in, holding only what is granted here on the register.
func (b *decidingBench) somebody(name string, as ...auth.Binding) string {
	b.t.Helper()
	for _, g := range as {
		g.Principal, g.Resource = name, auth.AreaCompliance
		if err := b.srv.Policy.Grant(g); err != nil {
			b.t.Fatal(err)
		}
	}
	token, _, err := b.srv.Tokens.IssueSession(name, name, auth.RoleReader, "/", time.Hour, auth.RoleReader, auth.MethodPasskey)
	if err != nil {
		b.t.Fatal(err)
	}
	return token
}

// Whoever may only read the programme reads it, and is offered no form and
// given none; a decision's extract is evidence, for whoever may read
// evidence, and each time it is read is on the log.
func TestAReaderOfTheProgrammeIsOfferedNoForm(t *testing.T) {
	b := newDecidingBench(t)
	r, by := writerOn(t, b.srv)
	p := &programme.Programme{Reg: r}
	if _, _, err := p.RaiseRisk(by, programme.RiskAsk{Ref: "R-1", Title: "Shared accounts", RiskFacts: programme.RiskFacts{Seen: "here"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.RecordDecision(by, programme.DecisionAsk{Ref: "D-1", Title: "Buy the keys", Authority: "minuted", Minute: "M-7",
		Extract: []byte("%PDF-1.7 the extract")}); err != nil {
		t.Fatal(err)
	}
	b.approves(1, register.KindDecision, register.Local, "D-1")
	auditor, looks := b.somebody("rae", auth.Binding{Role: auth.RoleReader}), b.somebody("sam", auth.Binding{Role: auth.RoleReader}, auth.Binding{Permission: auth.ActReadEvidence, Deny: true})
	head := r.Head()

	forms := []string{"/programme/risks/raise", "/programme/risks/accept/", "/programme/risks/close/", "/programme/risks/revise/",
		"/programme/exceptions/ask", "/programme/decisions/record", "/programme/metrics/propose", "/programme/metrics/appetite"}
	risk := mustID(t, register.KindRisk, "R-1")
	for _, page := range []string{"/programme/posture", "/programme/risks", "/programme/risks/item/" + risk, "/programme/exceptions",
		"/programme/decisions", "/programme/metrics"} {
		w := get(t, b.srv, page, auditor)
		if w.Code != http.StatusOK {
			t.Errorf("an auditor asking for %s is answered %d", page, w.Code)
		}
		for _, form := range forms {
			if strings.Contains(w.Body.String(), `href="`+form) {
				t.Errorf("%s offers an auditor %s, which they would be refused", page, form)
			}
		}
	}
	for _, form := range forms {
		if strings.HasSuffix(form, "/") {
			form += risk
		}
		if w := get(t, b.srv, form, auditor); w.Code != http.StatusForbidden {
			t.Errorf("an auditor asking for the form %s is answered %d", form, w.Code)
		}
		if w := postForm(t, b.srv, form, auditor, "ref=X-1&title=x&why=x&days=1&name=x&seen=here"); w.Code != http.StatusForbidden {
			t.Errorf("an auditor's form at %s was answered %d", form, w.Code)
		}
	}
	if r.Head() != head {
		t.Error("an auditor wrote to the register")
	}

	var read []string
	b.srv.Audit = func(action, resource string, _ map[string]string) {
		if action == "register.extract" {
			read = append(read, resource)
		}
	}
	id := mustID(t, register.KindDecision, "D-1")
	if w := get(t, b.srv, "/programme/decisions/extract/"+id, looks); w.Code != http.StatusForbidden || len(read) != 0 {
		t.Errorf("somebody who may not read evidence asked for the extract and was answered %d, logged %v", w.Code, read)
	}
	if w := get(t, b.srv, "/programme/decisions/item/"+id, looks); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "/programme/decisions/extract/") {
		t.Errorf("somebody who may not read evidence is offered it: %d", w.Code)
	}
	if w := get(t, b.srv, "/programme/decisions/extract/"+id, auditor); w.Code != http.StatusOK || len(read) != 1 || read[0] != id {
		t.Errorf("an auditor reading the extract was answered %d, logged %v", w.Code, read)
	}
}

// A metric is proposed from a form, counted once somebody else approved
// it, and held to an appetite two people approved; what falls outside it is
// a decision on the posture, on Today and on Approvals.
func TestAMetricOutsideTheAppetiteIsADecisionEverywhere(t *testing.T) {
	b := newDecidingBench(t)
	b.freshFacts()
	has(t, "the appetite with no metric", b.page("/programme/metrics/appetite"), "There is no metric to set an appetite for yet")
	has(t, "the metric form", b.page("/programme/metrics/propose"), `<option value="accounts">Accounts</option>`, "Fetched by a connector")
	mfa := url.Values{"name": {"mfa"}, "title": {"Accounts with a second factor"}, "population": {"accounts"}, "fact": {"mfa.registered"},
		"direction": {"at-least"}, "target": {"95"}}
	bad := url.Values{}
	for k, v := range mfa {
		bad[k] = v
	}
	bad.Set("target", "lots")
	if w := b.sends("/programme/metrics/propose", bad); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), `href="#f-target"`) {
		t.Errorf("a target that is no number answered %d\n%s", w.Code, formProblems(w.Body.String()))
	}
	b.raises("/programme/metrics/propose", mfa, "/programme/metrics?said=waits")
	id := b.approves(1, register.KindMetric, register.Local, "mfa")
	r, _ := writerOn(t, b.srv)
	if _, err := (&programme.Programme{Reg: r}).MeasureMetric(programme.Scheduler(), id); err != nil {
		t.Fatal(err)
	}
	has(t, "the metric", b.page("/programme/metrics/item/"+string(id)), `<span class="kit-n">1</span>`, `<span class="kit-of">2</span>`, "Not met", "at least 95 in every 100", "Entra ID")
	has(t, "a change to it", b.page("/programme/metrics/propose?again="+string(id)), `value="mfa"`, `value="95"`, `<option value="accounts" selected>`, "This proposes a change to")

	if w := b.sends("/programme/metrics/appetite", url.Values{"name": {"2027"}}); w.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(w.Body.String(), `href="#f-allow-mfa"`) {
		t.Errorf("an appetite that allows nothing in particular answered %d\n%s", w.Code, formProblems(w.Body.String()))
	}
	b.raises("/programme/metrics/appetite", url.Values{"name": {"a2027"}, "words": {"Four in five, for now."}, "allow-mfa": {"80"}}, "/programme/metrics?said=waits")
	b.approves(1, register.KindRiskAppetite, register.Local, "a2027")
	if body := b.page("/programme/metrics"); !strings.Contains(body, "No appetite is set") {
		t.Error("an appetite one of two people approved is in force")
	}
	apID, _ := register.DeriveID(register.KindRiskAppetite, register.Local, "a2027")
	if w := signOff(t, b.srv, b.signers[1].token, b.signers[1].key, apID); w.Code != http.StatusOK {
		t.Fatalf("the second approval answered %d %s", w.Code, w.Body)
	}
	has(t, "the metrics", b.page("/programme/metrics"), "Outside the appetite", "Outside it", "Four in five, for now.", "Approved by cy with their passkey")
	has(t, "the posture", b.page("/programme/posture"), "1 of 1 metric outside the appetite a2027.", `href="/programme/metrics/item/`+string(id)+`"`,
		"Accounts with a second factor", "Identity", "Approved alone")
	for _, path := range []string{"/today", "/approvals"} {
		body := get(t, b.srv, path, b.raiser).Body.String()
		has(t, path, body, "Decide about the metric mfa", `href="/programme/metrics/item/`+string(id)+`"`)
	}
	has(t, "Today", get(t, b.srv, "/today", b.raiser).Body.String(), "Control failing", `href="/programme/posture"`)
}

// What a form raises is written only when the audit log can take it, as an
// approval is: with the log not writable nothing reaches the register.
func TestNothingIsRaisedThatCannotBeAudited(t *testing.T) {
	b := newDecidingBench(t)
	r, _ := writerOn(t, b.srv)
	before := r.Head()
	b.srv.AuditReady = func() error { return errors.New("the audit log is on a full disk") }
	w := b.sends("/programme/risks/raise", url.Values{"ref": {"R-1"}, "title": {"Shared accounts"}, "seen": {"here"}})
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("raising a risk with no audit log answered %d\n%s", w.Code, formProblems(w.Body.String()))
	}
	if r.Head() != before {
		t.Error("a record was written that the audit log could not take")
	}
}

// Every one of these screens explains itself with nothing in the register,
// and an address that names nothing is not found.
func TestTheDecidingScreensWithNothingInThem(t *testing.T) {
	srv, token := setup(t)
	for _, path := range []string{"/programme/posture", "/programme/risks", "/programme/risks/raise", "/programme/exceptions", "/programme/exceptions/ask",
		"/programme/decisions", "/programme/decisions/record", "/programme/metrics", "/programme/metrics/propose", "/programme/metrics/appetite"} {
		w := get(t, srv, path, token)
		if w.Code != http.StatusOK {
			t.Errorf("an empty %s answered %d", path, w.Code)
			continue
		}
		checkScreen(t, "an empty "+path, w.Body.String())
	}
	none := strings.Repeat("0", 32)
	for _, path := range []string{"/programme/risks/item/", "/programme/risks/revise/", "/programme/risks/accept/", "/programme/risks/close/",
		"/programme/exceptions/item/", "/programme/exceptions/ask?renews=", "/programme/decisions/item/", "/programme/decisions/extract/", "/programme/metrics/item/"} {
		if w := get(t, srv, path+none, token); w.Code != http.StatusNotFound {
			t.Errorf("%s of nothing answered %d", path, w.Code)
		}
	}
}

// Reviews of what one person approved alone are one line on Today and
// Approvals, however many there are, and one of them links to itself.
func TestTheReviewsOwedAreOneLine(t *testing.T) {
	srv, token := setup(t)
	review := waiting.Item{Source: "programme", Kind: "review", ID: "a", What: "Review what one person approved alone: the scope",
		Commits: "writes", Href: "/register/approvals/held/a", Since: time.Now().Add(-time.Hour)}
	list := []waiting.Item{review}
	srv.Waiting = func(Actor, time.Time) ([]waiting.Item, error) { return list, nil }
	for _, path := range []string{"/today", "/approvals"} {
		has(t, path, get(t, srv, path, token).Body.String(), "alone: the scope", `href="/register/approvals/held/a"`)
	}
	list = append(list, review, review)
	for _, path := range []string{"/today", "/approvals"} {
		body := get(t, srv, path, token).Body.String()
		has(t, path, body, "Review 3 decisions one person approved alone", `href="/register/approvals"`)
		if strings.Contains(body, "alone: the scope") {
			t.Errorf("%s lists each review too", path)
		}
	}
}

// Each list links the forms that add to it, for somebody who may.
func TestEachListLinksItsForm(t *testing.T) {
	b := newDecidingBench(t)
	r, by := writerOn(t, b.srv)
	d, err := (&programme.Programme{Reg: r}).ProposeMetric(by, programme.MetricDraft{Name: "mfa", Title: "Second factors", Population: "accounts",
		Target: register.Target{Direction: "at-least", InHundred: 95}, Query: programme.DraftQuery{Of: "Observation", Member: "about"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	if w := signOff(t, b.srv, b.signers[0].token, b.signers[0].key, d.ID); w.Code != http.StatusOK {
		t.Fatalf("approving the metric answered %d %s", w.Code, w.Body)
	}
	for list, forms := range map[string][]string{"/programme/risks": {"/programme/risks/raise"}, "/programme/exceptions": {"/programme/exceptions/ask"},
		"/programme/decisions": {"/programme/decisions/record"}, "/programme/metrics": {"/programme/metrics/propose", "/programme/metrics/appetite"}} {
		body := b.page(list)
		for _, form := range forms {
			if !regexp.MustCompile(`<a class="btn[^"]*" href="` + form + `">`).MatchString(body) {
				t.Errorf("%s does not offer %s as a button", list, form)
			}
			has(t, form, b.page(form), `id="programme-form"`)
		}
	}
}

// Everything a screen of the programme offers to do is drawn as a button,
// and what only leads elsewhere is not.
func TestWhatAScreenDoesIsAButton(t *testing.T) {
	b := filled(t)
	r, _ := writerOn(t, b.srv)
	list, _, err := (&programme.Programme{Reg: r}).Risks()
	if err != nil || len(list) == 0 {
		t.Fatalf("no risk to open: %v", err)
	}
	at := "/programme/risks/item/" + string(list[0].ID)
	body := b.page(at)
	for _, does := range []string{"/programme/risks/revise/", "/programme/exceptions/ask"} {
		if !strings.Contains(body, `<a class="btn btn-tonal" href="`+does) {
			t.Errorf("%s does not offer %s as a button", at, does)
		}
	}
	if strings.Contains(body, `<a class="btn btn-tonal" href="/programme/risks">`) {
		t.Errorf("%s draws the way back to the list as something it does", at)
	}
}

// The programme's posture is the screen its subject is named after, and no
// two screens of the menu have one name.
func TestTheProgrammeOpensOnItsPosture(t *testing.T) {
	first, named := "", map[string]string{}
	for _, sub := range subjectsOf(destinations) {
		if sub.Key == programmeHead {
			first = sub.Screens[0].Path
		}
	}
	for _, d := range destinations {
		if was := named[d.Label]; was != "" {
			t.Errorf("the menu has two entries called %q: %s and %s", d.Label, was, d.Path)
		}
		named[d.Label] = d.Path
	}
	if first != "/programme/posture" {
		t.Errorf("the programme opens on %q", first)
	}
}

// filled is a programme with one of everything in it, waiting and decided.
func filled(t *testing.T) *decidingBench {
	t.Helper()
	b := newDecidingBench(t)
	b.freshFacts()
	r, by := writerOn(t, b.srv)
	p := &programme.Programme{Reg: r}
	signed := func(n int, d programme.Decided, err error) register.ID {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range b.signers[:n] {
			if w := signOff(t, b.srv, s.token, s.key, d.ID); w.Code != http.StatusOK {
				t.Fatalf("approving %s answered %d %s", d.ID, w.Code, w.Body)
			}
		}
		return d.ID
	}
	if _, _, err := p.RaiseRisk(by, programme.RiskAsk{Ref: "R-1", Title: "Shared accounts", RiskFacts: programme.RiskFacts{Seen: "here", Controls: []string{"AC-01"}}}); err != nil {
		t.Fatal(err)
	}
	d, err := p.AcceptRisk(by, "R-1", "Few of them.")
	signed(1, d, err)
	d, err = p.AskException(by, programme.ExceptionAsk{Ref: "EX-1", Control: "AC-01", Days: 30, Reason: "Late."})
	signed(1, d, err)
	d, err = p.AskException(by, programme.ExceptionAsk{Ref: "EX-2", Risk: "R-1", Days: 30, Reason: "Late."})
	signed(0, d, err)
	d, err = p.RecordDecision(by, programme.DecisionAsk{Ref: "D-1", Title: "Buy the keys", Authority: "management"})
	signed(1, d, err)
	m, err := p.ProposeMetric(by, programme.MetricDraft{Name: "mfa", Title: "Second factors", Population: "accounts",
		Target: register.Target{Direction: "at-least", InHundred: 95}, Query: programme.DraftQuery{Of: "Observation", Member: "about",
			Terms: []register.Term{{Field: "value", Op: register.OpEquals, Values: []register.Scalar{register.BoolValue(true)}}}}}, "")
	id := signed(1, programme.Decided{ID: m.ID}, err)
	if _, err := p.MeasureMetric(programme.Scheduler(), id); err != nil {
		t.Fatal(err)
	}
	d, err = p.SetAppetite(by, programme.AppetiteAsk{Name: "a2027", Tolerances: map[string]register.Target{"mfa": {Direction: "at-least", InHundred: 80}}})
	signed(2, d, err)
	return b
}

// assurancePages is every screen the programme's modules serve, with each
// record of a filled programme its own page.
func assurancePages(t *testing.T, b *decidingBench) map[string]string {
	t.Helper()
	skip := map[string]string{"/register/privacy": "", "/register/export/": "a file", "/programme/soa-csv/": "a file", "/programme/decisions/extract/": "a file"}
	paths := map[string]bool{}
	r, _ := writerOn(t, b.srv)
	for _, m := range moduleScreens {
		for _, route := range m.routes {
			if _, file := skip[route.path]; file {
				continue
			}
			if !strings.HasSuffix(route.path, "/") {
				paths[route.path] = true
				continue
			}
			for _, kind := range register.Kinds() {
				entries, _, err := r.List(kind.Kind, 0, 0)
				if err != nil {
					t.Fatal(err)
				}
				for i, e := range entries {
					if i < 3 {
						paths[route.path+string(e.ID)] = true
					}
				}
			}
		}
	}
	out := map[string]string{}
	for path := range paths {
		if w := get(t, b.srv, path, b.raiser); w.Code == http.StatusOK && strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
			out[path] = w.Body.String()
		}
	}
	if len(out) < 35 {
		t.Fatalf("only %d pages of the programme were drawn", len(out))
	}
	return out
}

var (
	reScore  = regexp.MustCompile(`(?i)\b(score[sd]?|percent(age)?s?|rating|maturity level)\b|\d\s?%`)
	reFigure = regexp.MustCompile(`(?s)<details class="kit-prov">\s*<summary><span class="kit-count">.*?</details>`)
	reFacts  = regexp.MustCompile(`(?s)<dt>([^<]*)</dt><dd>(.*?)</dd>`)
)

// No screen of the programme shows a score or a percentage, and every
// figure on them says where it came from, when the facts behind it were
// read, how old they are, how they reached the record and their hash.
// Every page is drawn, of every record there is.
func TestNoScoreOnAnySurface(t *testing.T) {
	b := filled(t)
	figures := 0
	for path, body := range assurancePages(t, b) {
		if found := reScore.FindString(screenText(body)); found != "" {
			t.Errorf("%s says %q", path, found)
		}
		all := reFigure.FindAllString(body, -1)
		if n := strings.Count(body, `class="kit-n"`); n != len(all) {
			t.Errorf("%s shows %d numbers and says where %d of them came from", path, n, len(all))
		}
		for _, f := range all {
			figures++
			facts := map[string]string{}
			for _, m := range reFacts.FindAllStringSubmatch(f, -1) {
				facts[m[1]] = strings.TrimSpace(reTags.ReplaceAllString(m[2], ""))
			}
			for _, name := range []string{"From", "Facts as of", "Grade", "Hash"} {
				// The register's count of its own records rests on nothing
				// that reached it from elsewhere, so it has no grade.
				if facts[name] == "" && !(name == "Grade" && facts["From"] == "The register") {
					t.Errorf("%s: a figure does not say its %s: %s", path, name, pageWords(f))
				}
			}
			if !strings.Contains(facts["Facts as of"], " old when this page was drawn") {
				t.Errorf("%s: a figure does not say how old its facts are: %q", path, facts["Facts as of"])
			}
		}
	}
	if figures < 5 {
		t.Errorf("only %d figures were found, so this tested nothing", figures)
	}
}

func screenText(body string) string {
	if i := strings.Index(body, `class="kit-header"`); i > 0 {
		body = body[i:]
	}
	return strings.Join(strings.Fields(reTags.ReplaceAllString(body, " ")), " ")
}

// An approval is somebody showing with their passkey, again, that it is
// them, over the hash of what they were shown. It is not offered as an
// electronic signature, which is a claim with a law of its own, so no
// template that draws one calls it a signature or says it was signed.
func TestNoSignatureWordingOnPasskeyApprovals(t *testing.T) {
	claims := regexp.MustCompile(`(?i)\b(e-?sign\w*|signatures?|signator\w+|signed|electronically)\b`)
	code := regexp.MustCompile(`(?s)<script.*?</script>|\{\{.*?\}\}`)
	entries, err := assets.ReadDir("assets")
	if err != nil {
		t.Fatal(err)
	}
	read := 0
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "record_approval") && !strings.HasPrefix(name, "programme") && name != "approvals.html" && name != "seckit.html" {
			continue
		}
		b, err := assets.ReadFile("assets/" + name)
		if err != nil {
			t.Fatal(err)
		}
		read++
		for _, found := range claims.FindAllString(code.ReplaceAllString(string(b), ""), -1) {
			t.Errorf("%s says %q of an approval; it is approval with authentication evidence", name, found)
		}
	}
	if read < 8 {
		t.Errorf("only %d templates were read", read)
	}
}
