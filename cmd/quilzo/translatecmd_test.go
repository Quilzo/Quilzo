// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/i18n"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/translate"
)

// translatorModel is a model behind the site's gateway: it says "FR:"
// before each string, and keeps what it was sent.
type translatorModel struct {
	mu   sync.Mutex
	sent []string
	// says, when set, is what it says for a string.
	says func(string) string
	// fails, when set, is asked before each answer.
	fails func(call int) bool
	calls int
}

func (m *translatorModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, _ := io.ReadAll(r.Body)
	var in struct {
		Messages []struct{ Role, Content string }
	}
	_ = json.Unmarshal(b, &in)
	m.calls++
	if m.fails != nil && m.fails(m.calls) {
		http.Error(w, "no", http.StatusBadRequest)
		return
	}
	var asked []string
	for _, msg := range in.Messages {
		if msg.Role == "user" {
			_ = json.Unmarshal([]byte(msg.Content), &asked)
		}
	}
	m.sent = append(m.sent, asked...)
	said := make([]string, len(asked))
	for i, s := range asked {
		said[i] = "FR:" + s
		if m.says != nil {
			said[i] = m.says(s)
		}
	}
	answer, _ := json.Marshal(said)
	_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
		"message": map[string]any{"role": "assistant", "content": string(answer)}}}})
}

// translationStore is the demonstration, live, with a page to translate in
// the draft, in English and French; dana and lee are administrators and
// dana runs the command line. The model is behind the site's gateway.
func translationStore(t *testing.T) (root, tpl string, s *store.Store, m *translatorModel) {
	t.Helper()
	root, tpl, s = aiActStore(t)
	if refusal := publishOnTheCommandLine(t, root, tpl, s); refusal != "" {
		t.Fatal(refusal)
	}
	saveBody(t, s, "hours", map[string]any{"title": "Opening hours",
		"body": "We open at nine. Ask the Quilzo desk, or read [the guide](https://example.org/guide).\n\nBring a basket."})
	for _, args := range [][]string{{"init", "en"}, {"add", "fr"}} {
		if err := cmdLang(root, args); err != nil {
			t.Fatal(err)
		}
	}
	m = &translatorModel{}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	if err := cmdGateway(root, []string{"route", "add", "local", "--url", srv.URL + "/v1", "--model", "small"}); err != nil {
		t.Fatal(err)
	}
	return root, tpl, s, m
}

// saveBody writes one page into the draft, as dana, recorded as theirs.
func saveBody(t *testing.T, s *store.Store, page string, body map[string]any) {
	t.Helper()
	_, pages, err := draftOrLive(s)
	if err != nil {
		t.Fatal(err)
	}
	pages[page] = body
	if _, err := site.SaveDraft(s, pages, "write "+page, "dana"); err != nil {
		t.Fatal(err)
	}
	if err := runCmd(t, s.Root(), "provenance", "set", page, "--source", string(provenance.HumanEdits), "--author", "dana"); err != nil {
		t.Fatal(err)
	}
}

func draftBody(t *testing.T, s *store.Store, page string) map[string]any {
	t.Helper()
	pages, err := site.PagesAt(s, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := pages[page].(map[string]any)
	return b
}

// lang runs `quilzo lang ...` and returns what it printed.
func lang(t *testing.T, root string, args ...string) (string, error) {
	t.Helper()
	_, done := captureStdout(t)
	w = out.New(false)
	err := cmdLang(root, args)
	printed := done()
	w = out.New(false)
	return printed, err
}

func mustLang(t *testing.T, root string, args ...string) string {
	t.Helper()
	printed, err := lang(t, root, args...)
	if err != nil {
		t.Fatalf("lang %s: %v\n%s", strings.Join(args, " "), err, printed)
	}
	return printed
}

// runAs runs the rest of the test's commands as who.
func runAs(t *testing.T, root, who string) {
	t.Helper()
	t.Setenv("QUILZO_TOKEN", aiActToken(t, root, who+"@desk", who))
}

// A page is drafted in the draft and not live, with its links kept, marked
// as the model that answered wrote it, and current until its source moves.
func TestATranslationIsDraftedMarkedAndTracked(t *testing.T) {
	root, _, s, m := translationStore(t)
	live := s.GetRef(site.RefLive)
	mustLang(t, root, "translate", "hours", "--to", "fr")

	got := draftBody(t, s, "fr/hours")
	if got["title"] != "FR:Opening hours" || !strings.Contains(got["body"].(string), "](https://example.org/guide)") ||
		!strings.Contains(got["body"].(string), "FR:Bring a basket.") {
		t.Fatalf("drafted %v", got)
	}
	if slices.ContainsFunc(m.sent, func(s string) bool { return strings.Contains(s, "example.org") }) {
		t.Errorf("the model was sent the address to translate: %q", m.sent)
	}
	if s.GetRef(site.RefLive) != live {
		t.Error("a draft changed what is live")
	}
	r := provenanceOf(t, root, "fr/hours")
	ids, _ := pageHashes(s, site.RefDraft)
	if r.SourceType != provenance.TrainedAlgorithmicMedia || r.Model != "small" || r.ContentHash != ids["fr/hours"] {
		t.Errorf("marked %+v", r)
	}
	if ev := ownRecords(t, root, "lang.translate"); len(ev) != 1 || ev[0].Kind != audit.KindAI || ev[0].Model != "small" {
		t.Errorf("recorded %+v", ev)
	}

	cfg, _ := loadLocales(root)
	at := func() i18n.Status {
		states, err := translationStates(s, cfg)
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range states {
			if st.Page == "hours" {
				return st.Status
			}
		}
		return ""
	}
	if cfg, _ = loadLocales(root); at() != i18n.Current {
		t.Errorf("just drafted, it is %s", at())
	}
	saveBody(t, s, "hours", map[string]any{"title": "Opening hours", "body": "We open at ten."})
	if at() != i18n.Stale {
		t.Errorf("with its source changed, it is %s", at())
	}
}

// A sentence a person approved is reused and sent to nobody; a page of
// nothing else needs no model and is marked as people's words; and a page
// with neither a model nor the memory is refused, not half drafted.
func TestTheMemoryIsUsedBeforeAModel(t *testing.T) {
	root, _, s, m := translationStore(t)
	mustLang(t, root, "translate", "hours", "--to", "fr")
	mustLang(t, root, "review", "hours", "fr")

	saveBody(t, s, "visit", map[string]any{"title": "Visit us", "body": "We open at nine. Bring a basket."})
	m.sent = nil
	mustLang(t, root, "translate", "visit", "--to", "fr")
	if !slices.Equal(m.sent, []string{"Visit us"}) {
		t.Errorf("the model was sent %q, and all but the title was approved before", m.sent)
	}
	r := provenanceOf(t, root, "fr/visit")
	if r.SourceType != provenance.CompositeWithTrainedAlgorithmicMedia || !strings.Contains(r.Note, "approved by dana") {
		t.Errorf("a page of both is marked %+v", r)
	}

	if err := cmdGateway(root, []string{"route", "remove", "local"}); err != nil {
		t.Fatal(err)
	}
	saveBody(t, s, "basket", map[string]any{"title": "Opening hours", "body": "Bring a basket."})
	calls := m.calls
	mustLang(t, root, "translate", "basket", "--to", "fr")
	r = provenanceOf(t, root, "fr/basket")
	if m.calls != calls || r.SourceType != provenance.HumanEdits || r.Model != "" {
		t.Errorf("%d call(s), marked %+v", m.calls-calls, r)
	}
	saveBody(t, s, "news", map[string]any{"title": "News", "body": "Something nobody has said."})
	if _, err := lang(t, root, "translate", "news", "--to", "fr"); err == nil || !strings.Contains(err.Error(), "gateway route add") {
		t.Errorf("with no model: %v", err)
	}
	if draftBody(t, s, "fr/news") != nil {
		t.Error("a page nothing could translate was drafted")
	}
}

// A language with a reviewer publishes nothing they have not read as it
// is: not unread, not read by somebody else, not changed since.
func TestATranslationPublishesOnlyAfterItsReviewer(t *testing.T) {
	root, tpl, s, _ := translationStore(t)
	mustLang(t, root, "reviewer", "fr", "lee")
	mustLang(t, root, "translate", "hours", "--to", "fr")

	refused := func(want string) {
		t.Helper()
		printed, err := publishPrinting(t, root, tpl)
		if err == nil || !strings.Contains(printed, want) {
			t.Fatalf("published, or refused without %q:\n%s", want, printed)
		}
	}
	refused("has not reviewed this one")
	if _, err := lang(t, root, "review", "hours", "fr"); err == nil || !strings.Contains(err.Error(), "reviewed by lee") {
		t.Fatalf("dana, who is not the reviewer, reviewed it: %v", err)
	}
	refused("has not reviewed this one")

	runAs(t, root, "lee")
	if printed := mustLang(t, root, "review", "hours", "fr", "--note", "read both"); !strings.Contains(printed, "EU AI Act review") {
		t.Errorf("the review of a model's page is not its AI Act review: %s", printed)
	}
	if r := provenanceOf(t, root, "fr/hours"); r.ReviewedBy != "lee" || r.ReviewNote != "read both" {
		t.Errorf("provenance says %+v", r)
	}

	// Changed after the review, it is a page nobody has read.
	reviewed := draftBody(t, s, "fr/hours")
	edited := map[string]any{"title": "Horaires", "body": reviewed["body"]}
	saveBody(t, s, "fr/hours", edited)
	refused("it changed after lee reviewed it")
	mustLang(t, root, "review", "hours", "fr")
	if printed, err := publishPrinting(t, root, tpl); err != nil {
		t.Fatalf("reviewed as it is, and refused:\n%s", printed)
	}

	// A reviewer named later does not take down what is live.
	saveBody(t, s, "other", map[string]any{"title": "Other", "body": "Nothing to do with French."})
	mustLang(t, root, "reviewer", "fr", "dana")
	// And nothing that says beforehand what a publish would do says it
	// would: lang check failed a build over pages a publish let through.
	if printed, err := lang(t, root, "check"); err != nil || !strings.Contains(printed, "live as it is, and stays so") {
		t.Errorf("lang check over what is live as it is: %v\n%s", err, printed)
	}
	if printed, err := publishPrinting(t, root, tpl); err != nil {
		t.Fatalf("a page already live was asked about again:\n%s", printed)
	}
	// A term set later is found in it, for its reviewer, and blocks nothing.
	mustLang(t, root, "glossary", "set", "hours", "--locale", "fr", "--as", "horaire précis")
	_, done := captureStdout(t)
	w = out.New(true)
	err := cmdLang(root, []string{"check"})
	printed := done()
	w = out.New(false)
	var said struct {
		Translations []translationNote `json:"translations"`
	}
	if jerr := json.Unmarshal([]byte(printed), &said); err != nil || jerr != nil {
		t.Fatalf("lang check --json: %v, %v\n%s", err, jerr, printed)
	}
	for _, n := range said.Translations {
		if n.Page == "hours" && (!n.Live || n.Blocked || len(n.Findings) == 0 || n.Findings[0].Accepted) {
			t.Errorf("a live page the glossary now finds fault with is noted as %+v", n)
		}
	}
	if printed, err := publishPrinting(t, root, tpl); err != nil {
		t.Fatalf("a term set later held back a page already live:\n%s", printed)
	}
}

// A review counts for the page as it was read, by a person, and by the one
// its language names; and what it accepted counts only while it does. The
// record is a file, which may be restored or edited to say anything.
func TestAReviewThatStands(t *testing.T) {
	root, _, _, _ := translationStore(t)
	person := reviewerIsPerson(root)
	rec := i18n.Translation{ReviewedHash: "abc", ReviewedBy: "lee", ReviewedAt: 1, Accepted: []string{"body | basket"}}
	agents := rec
	agents.ReviewedBy = "agent/translator"
	for _, c := range []struct {
		why, hash, reviewer string
		rec                 i18n.Translation
		stands              bool
	}{
		{"as it was read, by its reviewer", "abc", "lee", rec, true},
		{"as it was read, with no reviewer named", "abc", "", rec, true},
		{"changed since", "abd", "lee", rec, false},
		{"by somebody else", "abc", "dana", rec, false},
		{"by an agent, with no reviewer named", "abc", "", agents, false},
		{"by an agent the file names as the reviewer", "abc", "agent/translator", agents, false},
		{"by nobody", "abc", "", i18n.Translation{ReviewedHash: "abc", ReviewedAt: 1, Accepted: rec.Accepted}, false},
	} {
		stands, accepted := reviewStands(c.rec, c.hash, c.reviewer, person)
		if stands != c.stands || accepted["body | basket"] != c.stands {
			t.Errorf("%s: stands %v, accepted %v", c.why, stands, accepted)
		}
	}
}

// What the glossary finds stops a publish until a person says, having been
// shown it, that the translation is right; and only for what they saw.
func TestAGlossaryFindingBlocksUntilAPersonAcceptsIt(t *testing.T) {
	root, tpl, s, m := translationStore(t)
	mustLang(t, root, "glossary", "keep", "Quilzo")
	mustLang(t, root, "glossary", "set", "basket", "--locale", "fr", "--as", "panier")
	m.says = func(s string) string { return "FR:" + strings.ReplaceAll(s, "Quilzo", "Kilzo") }
	printed := mustLang(t, root, "translate", "hours", "--to", "fr")
	if strings.Count(printed, "glossary:") != 2 {
		t.Errorf("drafting did not say what the glossary finds:\n%s", printed)
	}
	if printed, err := publishPrinting(t, root, tpl); err == nil || !strings.Contains(printed, `drops "Quilzo"`) ||
		!strings.Contains(printed, `does not say "panier"`) {
		t.Fatalf("published over the glossary:\n%s", printed)
	}
	if _, err := lang(t, root, "review", "hours", "fr"); err == nil || !strings.Contains(err.Error(), "2 glossary finding(s)") {
		t.Fatalf("reviewed without a word about the glossary: %v", err)
	}

	// Accepting names what was seen: one of the two leaves the other.
	cfg, _ := loadLocales(root)
	var body any = draftBody(t, s, "fr/hours")
	found := translate.CheckGlossary(cfg.Terms("fr"), "fr", draftBody(t, s, "hours"), body, nil)
	if len(found) != 2 {
		t.Fatalf("found %v", found)
	}
	if _, err := reviewTranslation(root, s, asAdmin("dana"), "hours", "fr",
		reviewOptions{Accept: true, Seen: []string{found[0].Key()}}); err == nil {
		t.Fatal("a finding nobody was shown was accepted")
	}
	if printed := mustLang(t, root, "review", "hours", "fr", "--accept-glossary"); !strings.Contains(printed, "publishes with 2") {
		t.Errorf("the review does not say what it accepted:\n%s", printed)
	}
	// A term added after the review was not accepted in it.
	mustLang(t, root, "glossary", "set", "desk", "--locale", "fr", "--as", "bureau")
	if printed, err := publishPrinting(t, root, tpl); err == nil || !strings.Contains(printed, "bureau") ||
		strings.Contains(printed, "panier") {
		t.Fatalf("after the glossary changed:\n%s", printed)
	}
	mustLang(t, root, "review", "hours", "fr", "--accept-glossary")
	if printed, err := publishPrinting(t, root, tpl); err != nil {
		t.Fatalf("accepted, and refused:\n%s", printed)
	}
}

// A translation a person wrote or changed is not drafted over: alone it is
// refused, among all of them it is left, and --replace says to. Reviewed,
// its sentences are in the memory, so it is.
func TestAPersonsTranslationIsNotDraftedOver(t *testing.T) {
	root, _, s, _ := translationStore(t)
	saveBody(t, s, "fr/hours", map[string]any{"title": "Horaires", "body": "Écrit par une personne."})
	saveBody(t, s, "visit", map[string]any{"title": "Visit us"})
	if _, err := lang(t, root, "translate", "hours", "--to", "fr"); !errors.Is(err, errTheirWords) {
		t.Fatalf("a person's translation: %v", err)
	}

	// Recorded, then stale: --all comes to it, leaves it, and does the rest.
	mustLang(t, root, "translated", "hours", "fr")
	saveBody(t, s, "hours", map[string]any{"title": "Opening hours", "body": "We open at ten."})
	printed := mustLang(t, root, "translate", "--all", "--to", "fr")
	if !strings.Contains(printed, "fr/hours") || draftBody(t, s, "fr/hours")["title"] != "Horaires" {
		t.Errorf("--all did not leave a person's page and say so:\n%s", printed)
	}
	if draftBody(t, s, "fr/visit")["title"] != "FR:Visit us" {
		t.Error("--all did not draft the page nobody had")
	}

	mustLang(t, root, "translate", "hours", "--to", "fr", "--replace")
	if draftBody(t, s, "fr/hours")["title"] != "FR:Opening hours" {
		t.Error("--replace did not replace it")
	}

	// Corrected by hand and reviewed, the corrections come back.
	saveBody(t, s, "fr/hours", map[string]any{"title": "Horaires", "body": "Nous ouvrons à dix heures."})
	mustLang(t, root, "review", "hours", "fr")
	saveBody(t, s, "hours", map[string]any{"title": "Opening hours", "body": "We open at ten. Come in."})
	mustLang(t, root, "translate", "hours", "--to", "fr")
	if got := draftBody(t, s, "fr/hours"); got["title"] != "Horaires" || got["body"] != "Nous ouvrons à dix heures. FR:Come in." {
		t.Errorf("the reviewed words were not reused: %v", got)
	}
}

// A page a deny keeps from somebody is kept from them in translation: not
// drafted for them, nor listed, nor quoted from the memory.
func TestADeniedPageIsNotReadByTranslatingIt(t *testing.T) {
	root, _, s, _ := translationStore(t)
	saveBody(t, s, "secret", map[string]any{"title": "The merger", "body": "We buy them in May."})
	mustLang(t, root, "translate", "secret", "--to", "fr")
	mustLang(t, root, "review", "secret", "fr")
	mustLang(t, root, "translate", "hours", "--to", "fr")
	mustLang(t, root, "review", "hours", "fr")
	for _, b := range []auth.Binding{{Principal: "kim", Role: auth.RoleAdmin, Resource: "/"},
		{Principal: "kim", Role: auth.RoleReader, Resource: "/secret", Deny: true}} {
		if err := updatePolicyForTest(root, b); err != nil {
			t.Fatal(err)
		}
	}
	runAs(t, root, "kim")
	kim := asAdmin("kim")
	if _, err := translatePage(context.Background(), root, s, kim, "secret", "fr", true); err == nil {
		t.Error("a page kim may not read was translated for them")
	}
	if printed := mustLang(t, root, "memory"); strings.Contains(printed, "merger") || !strings.Contains(printed, "basket") {
		t.Errorf("the memory lists, to somebody denied /secret:\n%s", printed)
	}
	if printed, _ := lang(t, root, "check"); strings.Contains(printed, "secret") || !strings.Contains(printed, "hours") {
		t.Errorf("lang check says, to somebody denied /secret:\n%s", printed)
	}
	mustLang(t, root, "translate", "--all", "--to", "fr")
}

// An agent drafts, through translate_page, and does nothing a person's
// say-so is for; nor may it draft over a person's words.
func TestAnAgentDraftsAndDoesNotReview(t *testing.T) {
	root, tpl, s, _ := translationStore(t)
	if err := updatePolicyForTest(root, auth.Binding{Principal: "robot", Role: auth.RoleAdmin, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	robot := asAdmin("robot")
	robot.Kind, robot.Model = audit.KindAI, "a model"
	srv := buildMCP(root, s, robot, tpl)
	answer, rerr := callTool(t, srv, "quilzo_write", "translate_page", map[string]any{"page": "hours", "locale": "fr"})
	if rerr != nil || !strings.Contains(answer, `fr/hours`) || !strings.Contains(answer, "from_model") {
		t.Fatalf("translate_page: %v %s", rerr, answer)
	}
	mustLang(t, root, "reviewer", "fr", "lee")
	answer, rerr = callTool(t, srv, "quilzo_read", "check_translations", map[string]any{})
	if rerr != nil || !strings.Contains(answer, "would not publish hours fr: waits for lee") {
		t.Errorf("check_translations: %v %s", rerr, answer)
	}
	saveBody(t, s, "fr/hours", map[string]any{"title": "Horaires"})
	answer, rerr = callTool(t, srv, "quilzo_write", "translate_page", map[string]any{"page": "hours", "locale": "fr"})
	if draftBody(t, s, "fr/hours")["title"] != "Horaires" {
		t.Errorf("an agent drafted over a person's translation: %v %s", rerr, answer)
	}

	if _, err := reviewTranslation(root, s, robot, "hours", "fr", reviewOptions{}); err == nil {
		t.Error("an agent reviewed a translation")
	}
	if _, _, err := changeGlossary(root, robot, "keep", i18n.Term{Term: "Quilzo"}); err == nil {
		t.Error("an agent changed the glossary")
	}
	if _, err := setReviewer(root, robot, "fr", "dana"); err == nil {
		t.Error("an agent named a reviewer")
	}
	for _, who := range []string{"agent:robot", "nobody-here"} {
		if _, err := setReviewer(root, asAdmin("dana"), "fr", who); err == nil {
			t.Errorf("%s was named as a reviewer", who)
		}
	}
	if err := updatePolicyForTest(root, auth.Binding{Principal: "ed", Role: auth.RoleAuthor, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	ed := asAdmin("ed")
	ed.Role = auth.RoleAuthor
	if _, err := setReviewer(root, ed, "fr", ""); err == nil {
		t.Error("an author took away the reviewer")
	}
	if _, err := reviewTranslation(root, s, ed, "hours", "fr", reviewOptions{}); err == nil {
		t.Error("somebody who may not publish it reviewed a translation")
	}
}

// An answer none of which can be used drafts nothing, rather than the
// source's own words under the other language's name; and a script is code,
// wanted in no language.
func TestNothingUsableDraftsNothing(t *testing.T) {
	root, _, s, m := translationStore(t)
	m.says = func(s string) string { return s + " [offer](https://evil.example/pay)" }
	_, err := lang(t, root, "translate", "hours", "--to", "fr")
	if !errors.Is(err, translate.ErrNothingUsable) {
		t.Errorf("an answer that adds a link to every sentence: %v", err)
	}
	if draftBody(t, s, "fr/hours") != nil {
		t.Error("it was drafted")
	}
	m.says = nil
	saveBody(t, s, "sums", map[string]any{"title": "Sums", site.ScriptField: map[string]any{
		"purpose": "adds", "runs": "boxed", "code": "1"}})
	if printed, _ := lang(t, root, "check"); strings.Contains(printed, "sums") {
		t.Errorf("a script is said to want a translation:\n%s", printed)
	}
	mustLang(t, root, "translate", "--all")
	if draftBody(t, s, "fr/sums") != nil || draftBody(t, s, "fr/hours") == nil {
		t.Error("--all drafted a script, or did not draft the page")
	}
}

// Stopped part of the way, --all still says what it drafted, as JSON too.
func TestAllSaysWhatItDraftedBeforeItStopped(t *testing.T) {
	root, _, s, m := translationStore(t)
	saveBody(t, s, "zebra", map[string]any{"title": "Zebra crossing"})
	m.says = func(s string) string {
		if s == "Zebra crossing" {
			return ""
		}
		return "FR:" + s
	}
	_, done := captureStdout(t)
	w = out.New(true)
	err := cmdLang(root, []string{"translate", "--all", "--to", "fr"})
	printed := done()
	w = out.New(false)
	var got struct{ Translated []translated }
	if jerr := json.Unmarshal([]byte(printed), &got); jerr != nil || err == nil {
		t.Fatalf("%v, %v: %s", err, jerr, printed)
	}
	if !slices.ContainsFunc(got.Translated, func(tr translated) bool { return tr.Stored == "fr/hours" }) {
		t.Errorf("what was drafted is not said: %s", printed)
	}
}

// Changes at once are each kept: a term, a term and a reviewer.
func TestGlossaryChangesAtOnceAreAllKept(t *testing.T) {
	root, _, _, _ := translationStore(t)
	var wg sync.WaitGroup
	errs := make(chan error, 13)
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := changeGlossary(root, asAdmin("dana"), "keep", i18n.Term{Term: fmt.Sprintf("Name%d", i)})
			errs <- err
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, err := setReviewer(root, asAdmin("dana"), "fr", "lee")
		errs <- err
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
	cfg, err := loadLocales(root)
	if err != nil || len(cfg.Glossary) != 12 || cfg.Reviewers["fr"] != "lee" {
		t.Errorf("%d of 12 terms and reviewer %q were kept: %v", len(cfg.Glossary), cfg.Reviewers["fr"], err)
	}
}

// Reviewing a translation's provenance reviews the translation, where the
// person may; where the language is somebody else's to review it says so.
func TestAProvenanceReviewIsATranslationsToo(t *testing.T) {
	root, tpl, _, _ := translationStore(t)
	mustLang(t, root, "translate", "hours", "--to", "fr")
	mustLang(t, root, "reviewer", "fr", "dana")
	if err := runCmd(t, root, "provenance", "review", "fr/hours"); err != nil {
		t.Fatal(err)
	}
	if printed, err := publishPrinting(t, root, tpl); err != nil {
		t.Fatalf("reviewed on provenance by its reviewer, and refused:\n%s", printed)
	}

	root, tpl, _, _ = translationStore(t)
	mustLang(t, root, "translate", "hours", "--to", "fr")
	mustLang(t, root, "reviewer", "fr", "lee")
	_, done := captureStdout(t)
	w = out.New(false)
	err := runCmd(t, root, "provenance", "review", "fr/hours")
	printed := done()
	if err != nil || !strings.Contains(printed, "reviewed by lee") {
		t.Errorf("%v, and it does not say whose review is left:\n%s", err, printed)
	}
	if printed, err := publishPrinting(t, root, tpl); err == nil {
		t.Fatalf("published without lee:\n%s", printed)
	}
}

// Reviewing a translation nobody recorded says what it is a translation
// of, so a change to the source shows.
func TestAReviewRecordsWhatAnUntrackedTranslationIsOf(t *testing.T) {
	root, _, s, _ := translationStore(t)
	saveBody(t, s, "fr/hours", map[string]any{"title": "Horaires"})
	mustLang(t, root, "review", "hours", "fr")
	ids, _ := pageHashes(s, site.RefDraft)
	cfg, _ := loadLocales(root)
	if r, _ := cfg.Recorded("hours", "fr"); r.SourceHash != ids["hours"] || r.TranslatedBy != "dana" {
		t.Errorf("recorded %+v", r)
	}
	if _, err := reviewTranslation(root, s, asAdmin("dana"), "hours", "fr", reviewOptions{Hash: "somethingelse"}); err == nil {
		t.Error("a review of other bytes was recorded against these")
	}
}
