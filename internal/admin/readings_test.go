// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/claim"
	"github.com/quilzo/quilzo/internal/evidence"
	"github.com/quilzo/quilzo/internal/register"
)

// What pipelines read out of a sealed file is on the file's page, with the
// words each quotes for somebody who may read evidence and whether a test
// counts it; somebody who may also write asks for one to be confirmed
// there, and whoever approves it on Sign-off is shown the words they
// confirm.
func TestReadingsOnTheFilePageAndOnSignOff(t *testing.T) {
	b := newApprovalBench(t)
	recording(t)
	reg := register.Open(b.srv.Store)
	reg.Audit = func(audit.Record) error { return nil }
	g := evidence.New(reg)
	allow := func(auth.Action, string) error { return nil }
	editor := register.Actor{Name: "editor", Kind: audit.KindHuman, Verified: true, May: allow}
	const doc = "Independent auditor's report\n\nThe period audited ended on 2026-03-31.\n"
	res, err := g.Ingest(editor, "", evidence.Input{Format: evidence.FormatDocument, Body: []byte(doc), By: audit.KindHuman})
	if err != nil {
		t.Fatal(err)
	}
	quote := "The period audited ended on 2026-03-31."
	kept, err := g.KeepReadings(editor, "readings of a run", []evidence.Reading{{File: res.Sealed.Digest, Field: "period-end",
		Type: claim.TypeDate, Value: "2026-03-31", Quote: quote, Start: strings.Index(doc, quote), Route: "local", Checker: evidence.Unchecked}})
	if err != nil || len(kept.Written) != 1 {
		t.Fatalf("kept %+v, %v", kept, err)
	}
	rid := kept.Written[0]
	token, _, err := b.srv.Tokens.IssueSession("test", "editor", auth.RoleAdmin, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	path := "/evidence/file/" + string(res.Batch.RawID)
	page := get(t, b.srv, path, token)
	body := page.Body.String()
	for _, want := range []string{"What pipelines read from it: 1 readings", quote, "Not counted", `name="reading"`, string(rid)} {
		if !strings.Contains(body, want) {
			t.Errorf("the file's page does not show %q\n%s", want, firstLines(body, 80))
		}
	}
	accessible(t, path, body)
	// A reader of the record sees the words, and does not ask.
	if seen := get(t, b.srv, path, b.token).Body.String(); !strings.Contains(seen, quote) || strings.Contains(seen, `name="reading"`) {
		t.Errorf("a reader was not shown the words, or was offered to ask:\n%s", firstLines(seen, 80))
	}

	asked := postForm(t, b.srv, path, token, url.Values{"reading": {string(rid)}}.Encode())
	if asked.Code != http.StatusSeeOther || !strings.Contains(asked.Header().Get("Location"), "asked=1") {
		t.Fatalf("asking answered %d to %q\n%s", asked.Code, asked.Header().Get("Location"), firstLines(asked.Body.String(), 20))
	}
	waiting, err := reg.Proposals()
	found := false
	for _, w := range waiting {
		found = found || w.Kind == register.KindExtracted && w.ID == rid
	}
	if err != nil || !found {
		t.Fatalf("the reading does not wait to be confirmed: %+v, %v", waiting, err)
	}
	if again := get(t, b.srv, asked.Header().Get("Location"), token).Body.String(); !strings.Contains(again, "Asked for the reading to be confirmed") {
		t.Errorf("the page does not say it asked:\n%s", firstLines(again, 40))
	}
	// Another file's page does not ask about this file's reading.
	other, err := g.Ingest(editor, "", evidence.Input{Format: evidence.FormatDocument, Body: []byte("another report"), By: audit.KindHuman})
	if err != nil {
		t.Fatal(err)
	}
	if w := postForm(t, b.srv, "/evidence/file/"+string(other.Batch.RawID), token, url.Values{"reading": {string(rid)}}.Encode()); w.Code != http.StatusNotFound {
		t.Errorf("a reading of another file was asked about from this one: %d", w.Code)
	}

	signoff := get(t, b.srv, "/register/approvals/item/"+string(rid), b.token)
	if signoff.Code != http.StatusOK || !strings.Contains(signoff.Body.String(), "The words it rests on") ||
		!strings.Contains(signoff.Body.String(), quote) {
		t.Fatalf("Sign-off answered %d without the words\n%s", signoff.Code, firstLines(signoff.Body.String(), 60))
	}
	accessible(t, "/register/approvals/item (a reading)", signoff.Body.String())
}
