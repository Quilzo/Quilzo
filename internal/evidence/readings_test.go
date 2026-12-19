// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package evidence

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/claim"
	"github.com/quilzo/quilzo/internal/register"
)

// aReport is a document a person reads: an auditor's report.
const aReport = "Independent auditor's report\n\nThe period audited ended on 2026-03-31.\n" +
	"In our opinion the controls operated effectively throughout the period, and 14 exceptions were noted.\n"

// pdfOf is a PDF whose one page shows the lines given.
func pdfOf(lines ...string) []byte {
	var content bytes.Buffer
	for i, l := range lines {
		fmt.Fprintf(&content, "BT /F1 12 Tf 72 %d Td (%s) Tj ET\n", 712-14*i, l)
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n1 0 obj\n<< /Type /Catalog >>\nendobj\n")
	fmt.Fprintf(&out, "4 0 obj\n<< /Length %d >>\nstream\n", content.Len())
	out.Write(content.Bytes())
	out.WriteString("\nendstream\nendobj\n%%EOF\n")
	return out.Bytes()
}

// A document's text is its bytes when they are text, or the text in a
// PDF; a picture, a binary or a PDF with no words in it has none, and is
// not sealed as a document, since no reader could quote it.
func TestADocumentIsTextAReaderCanQuote(t *testing.T) {
	if got, err := Text([]byte(aReport)); err != nil || got != aReport {
		t.Errorf("plain text: %q, %v", got, err)
	}
	got, err := Text(pdfOf("Independent auditor's report", "The period audited ended on 2026-03-31."))
	if err != nil || !strings.Contains(got, "The period audited ended on 2026-03-31.") {
		t.Errorf("a PDF's text: %q, %v", got, err)
	}
	for name, body := range map[string][]byte{
		"a binary":         {0x89, 'P', 'N', 'G', 0, 0, 0, 0x0d},
		"words with a NUL": []byte("words\x00and more"),
		"blank":            []byte(" \n\t\n"),
		"a PDF of nothing": []byte("%PDF-1.7\n1 0 obj\n<< /Type /Catalog >>\nendobj\n%%EOF\n"),
	} {
		if _, err := Text(body); !errors.Is(err, ErrNoText) {
			t.Errorf("%s was read as text: %v", name, err)
		}
	}
	// What draws nothing is taken out, as a reader is shown it.
	if got, _ := Text([]byte("ended​ on 2026-03-31")); strings.Contains(got, "​") {
		t.Errorf("an invisible character was kept: %q", got)
	}

	w := newWorld(t, false)
	res := w.ingest(t, person, Input{Format: FormatDocument, Body: []byte(aReport)})
	if res.Batch.Format != FormatDocument || res.Sealed.Digest == "" {
		t.Fatalf("a document was not sealed: %+v", res.Batch)
	}
	if _, err := w.g.Ingest(person, "", Input{Format: FormatDocument, Body: []byte{0x89, 'P', 'N', 'G', 0, 1}}); !errors.Is(err, ErrUnreadable) {
		t.Errorf("a picture was sealed as a document: %v", err)
	}
	f, text, err := w.g.FileText(string(res.Sealed.Digest))
	if err != nil || text != aReport || f.Record.Digest != res.Sealed.Digest {
		t.Errorf("the sealed file's text: %q, %v", text, err)
	}
}

// sealedReport seals the auditor's report, and is its digest.
func sealedReport(t *testing.T, w *world) register.Digest {
	t.Helper()
	return w.ingest(t, person, Input{Format: FormatDocument, Body: []byte(aReport)}).Sealed.Digest
}

func readingOf(file register.Digest, field string, typ claim.Type, value, quote string, checker register.Verdict) Reading {
	return Reading{File: file, Field: field, Type: typ, Value: value, Quote: quote,
		Start: strings.Index(aReport, quote), Route: "Local (small-model)", Checker: checker}
}

// What a run read is found again in the sealed bytes before it is kept,
// by the evidence clerk: a quote at its place with the value in it is
// verified; one that is not, refuted. The same readings again write
// nothing, and the file is held for as long as they are.
func TestReadingsAreFoundAgainInTheSealedFile(t *testing.T) {
	w := newWorld(t, false)
	d := sealedReport(t, w)
	rs := []Reading{
		readingOf(d, "period-end", claim.TypeDate, "2026-03-31", "The period audited ended on 2026-03-31.", Verified),
		readingOf(d, "exceptions", claim.TypeCount, "14", "14 exceptions were noted", Unchecked),
		// Its place is wrong: the run said the words began elsewhere.
		{File: d, Field: "opinion", Type: claim.TypeText, Value: "operated effectively",
			Quote: "the controls operated effectively", Start: 3, Route: "local", Checker: Verified},
		// Its words are at their place, and do not state its value.
		readingOf(d, "period-start", claim.TypeDate, "2025-04-01", "The period audited ended on 2026-03-31.", Verified),
	}
	kept, err := w.g.KeepReadings(person, "readings of a run", rs)
	if err != nil || len(kept.Written) != 4 {
		t.Fatalf("kept %+v, %v", kept, err)
	}
	got, total, err := w.g.Readings(string(d), 0, 10)
	if err != nil || total != 4 {
		t.Fatalf("listed %d, %v", total, err)
	}
	by := map[string]ReadingEntry{}
	for _, e := range got {
		by[e.Reading.Field] = e
	}
	p := by["period-end"]
	if p.Reading.Span != Verified || p.Reading.Checker != Verified || !p.Promoted || p.Reading.Route != "local" ||
		p.Words.Words != "The period audited ended on 2026-03-31." || p.Reading.Value.String() != "2026-03-31" {
		t.Errorf("the period's reading: %+v, %+v", p.Reading, p.Words)
	}
	if aReport[p.Reading.Start:p.Reading.End] != p.Words.Words {
		t.Errorf("its place is not where its words are: %d to %d", p.Reading.Start, p.Reading.End)
	}
	if e := by["exceptions"]; e.Reading.Span != Verified || e.Promoted || e.Reading.Value.Value() != float64(14) {
		t.Errorf("an unchecked count: %+v", e.Reading)
	}
	if o := by["opinion"]; o.Reading.Span != Refuted || o.Promoted {
		t.Errorf("a quote not at its place: %+v", o.Reading)
	}
	if s := by["period-start"]; s.Reading.Span != Refuted || s.Promoted {
		t.Errorf("a value its words do not state: %+v", s.Reading)
	}
	clerk := 0
	for _, rec := range w.audited {
		if rec.Principal == Clerk && rec.Kind == audit.KindService && rec.Outcome == audit.Success {
			clerk++
		}
	}
	if clerk == 0 {
		t.Error("nothing was written by the evidence clerk")
	}
	again, err := w.g.KeepReadings(person, "readings of the run again", rs)
	if err != nil || len(again.Written) != 0 || again.Same != 4 {
		t.Errorf("the same readings again: %+v, %v", again, err)
	}
	if m, err := w.g.Raw.Meta(d); err != nil || !m.Held() || m.Until.Before(day0.Add(register.RetentionOf(register.KindExtracted))) {
		t.Errorf("the file is not held for as long as its readings: %+v, %v", m, err)
	}
}

// A reading a person confirmed stays as they confirmed it: a run that read
// the field another way is said, and changes nothing.
func TestAConfirmedReadingIsNotReadOver(t *testing.T) {
	w := newWorld(t, false)
	d := sealedReport(t, w)
	r := readingOf(d, "period-end", claim.TypeDate, "2026-03-31", "The period audited ended on 2026-03-31.", Unchecked)
	kept, err := w.g.KeepReadings(person, "readings", []Reading{r})
	if err != nil || len(kept.Written) != 1 {
		t.Fatal(kept, err)
	}
	e, err := w.reg.Get(kept.Written[0])
	if err != nil {
		t.Fatal(err)
	}
	x := e.Record.(register.Extracted)
	surface, err := w.reg.Surface(x, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	x.Confirmed = &register.Approval{Atom: "read-evidence", Rule: "confirmed-reading", Needed: 1, Of: 2,
		Surface: surface, Raised: person.Subject, Signers: []register.Signer{{Subject: "d0000000000000000000000000000002",
			At: register.TimeOf(day0), Assertion: register.Digest("sha256:" + strings.Repeat("1", 64))}}}
	if _, err := w.reg.Put(person, "confirmed", x); err != nil {
		t.Fatal(err)
	}
	other := readingOf(d, "period-end", claim.TypeText, "the period audited", "The period audited ended", Verified)
	kept, err = w.g.KeepReadings(person, "readings", []Reading{other})
	if err != nil || len(kept.Written) != 0 || len(kept.Notes) != 1 || !strings.Contains(kept.Notes[0], "confirmed") {
		t.Errorf("a confirmed reading read over: %+v, %v", kept, err)
	}
	// Read the same way again, it is the same reading, and stays confirmed.
	kept, err = w.g.KeepReadings(person, "readings", []Reading{r})
	if got, _ := w.reg.Get(e.ID); err != nil || kept.Same != 1 || got.Record.(register.Extracted).Confirmed == nil {
		t.Errorf("read again: %+v, %v", kept, err)
	}
}

// A model's reading is not a model's to keep: only code keeps one, writing
// as a service, and a person's part is to confirm one.
func TestAReadingIsKeptByCodeAndConfirmedByAPerson(t *testing.T) {
	w := newWorld(t, false)
	d := sealedReport(t, w)
	x := register.Extracted{Raw: d, Field: "period-end", Value: register.TextValue("2026-03-31"),
		Quote: register.Text("sha256:" + strings.Repeat("2", 64)), Start: 0, End: 10, Route: "local", Span: Verified, Checker: Verified}
	if _, err := w.reg.Put(person, "a reading I made up", x); !errors.Is(err, register.ErrInvalid) {
		t.Errorf("a person wrote a reading nobody's model made: %v", err)
	}
	model := register.Actor{Name: "reader", Kind: audit.KindAI, May: allow}
	if _, err := w.g.KeepReadings(model, "readings", []Reading{readingOf(d, "period-end", claim.TypeDate, "2026-03-31",
		"The period audited ended on 2026-03-31.", Verified)}); err != nil {
		t.Errorf("code kept no reading of a run a model made: %v", err)
	}
	if _, err := w.reg.Put(service, "a service's reading", x); err != nil {
		t.Errorf("a service was refused: %v", err)
	}
}
