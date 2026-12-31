// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package pdftext

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

// pdfWith builds a minimal PDF whose page content is the given stream.
func pdfWith(content []byte, flate bool) []byte {
	var body []byte
	dict := fmt.Sprintf("<< /Length %d >>", len(content))
	body = content
	if flate {
		var b bytes.Buffer
		zw := zlib.NewWriter(&b)
		zw.Write(content)
		zw.Close()
		body = b.Bytes()
		dict = fmt.Sprintf("<< /Length %d /Filter /FlateDecode >>", len(body))
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n1 0 obj\n<< /Type /Catalog >>\nendobj\n")
	fmt.Fprintf(&out, "4 0 obj\n%s\nstream\n", dict)
	out.Write(body)
	out.WriteString("\nendstream\nendobj\n%%EOF\n")
	return out.Bytes()
}

const policy = `BT /F1 12 Tf 72 712 Td (Returns Policy) Tj ET
BT /F1 10 Tf 72 690 Td (Unopened items can be returned within 30 days.) Tj
/F2 10 Tf
0 -14 Td [(Opened ink) -250 (cannot be returned \(sorry\).)] TJ
T* (Refunds take 5 working days.) Tj ET`

func TestTextComesOutOfAPDF(t *testing.T) {
	for _, flate := range []bool{false, true} {
		got, err := Text(pdfWith([]byte(policy), flate))
		if err != nil {
			t.Fatalf("flate=%v: %v", flate, err)
		}
		for _, want := range []string{"Returns Policy",
			"Unopened items can be returned within 30 days.",
			"Opened ink cannot be returned (sorry).",
			"Refunds take 5 working days."} {
			if !strings.Contains(got, want) {
				t.Errorf("flate=%v: %q not in\n%s", flate, want, got)
			}
		}
	}
}

// TestAFontChangeDoesNotLoseTheLine — the first version's bug.
func TestAFontChangeDoesNotLoseTheLine(t *testing.T) {
	got, err := Text(pdfWith([]byte(
		`BT /F1 10 Tf 72 700 Td (The shop is open daily from nine.) Tj /F2 9 Tf ( Closed Sundays and holidays.) Tj ET`), true))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "open daily from nine") || !strings.Contains(got, "Closed Sundays") {
		t.Fatalf("got %q", got)
	}
}

// TestTheStartOfAPDF reads a page and leaves the rest.
func TestTheStartOfAPDF(t *testing.T) {
	page := pdfWith([]byte("BT (An invoice for the garden work) Tj ET"), true)
	book := append(append([]byte(nil), page...), pdfWith([]byte("BT (The second page of it) Tj ET"), true)...)
	got, err := Start(book, 10)
	if err != nil || !strings.Contains(got, "invoice") || strings.Contains(got, "second") {
		t.Fatalf("%q %v", got, err)
	}
	if got, err = Text(book); err != nil || !strings.Contains(got, "second") {
		t.Fatalf("%q %v", got, err)
	}
}

func TestAScannedPDFSaysSo(t *testing.T) {
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n5 0 obj\n<< /Type /XObject /Subtype /Image /Filter /DCTDecode /Length 4 >>\nstream\n\xff\xd8\xff\xe0\nendstream\nendobj\n")
	_, err := Text(out.Bytes())
	if !errors.Is(err, ErrNoText) || !strings.Contains(err.Error(), "scanned") {
		t.Fatalf("err = %v", err)
	}
}

func TestGlyphNumbersAreNotIndexedAsText(t *testing.T) {
	// Identity-encoded fonts show two-byte glyph ids, which decode as noise.
	_, err := Text(pdfWith([]byte(`BT /F1 12 Tf 72 700 Td <0024005100470003002C0051004E> Tj ET`), true))
	if !errors.Is(err, ErrNoText) {
		t.Fatalf("noise was accepted as text: %v", err)
	}
}

func TestAFlateBombStopsAtTheLimit(t *testing.T) {
	var b bytes.Buffer
	zw := zlib.NewWriter(&b)
	chunk := bytes.Repeat([]byte("(a) Tj "), 1<<16)
	for i := 0; i < 400; i++ { // ~180 MB inflated
		zw.Write(chunk)
	}
	zw.Close()
	pdf := []byte(fmt.Sprintf("%%PDF-1.7\n1 0 obj\n<< /Length %d /Filter /FlateDecode >>\nstream\n", b.Len()))
	pdf = append(pdf, b.Bytes()...)
	pdf = append(pdf, []byte("\nendstream\nendobj\n")...)

	start := time.Now()
	text, _ := Text(pdf)
	if len(text) > maxPDFText+maxInflate {
		t.Fatalf("%d bytes of text from a bomb", len(text))
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("a bomb took too long")
	}
}

// TestManySmallBombsStopAtTheDocumentsLimit — the audit's case: each stream
// stopped at maxInflate, and nothing stopped the document, so 2000 streams
// of 8 KB that each inflate to 8 MiB of digits (no text, so maxPDFText never
// fills) cost minutes and tens of gigabytes on a chatbot's question. A
// hundred of them is enough to see it; the text before them still counts.
func TestManySmallBombsStopAtTheDocumentsLimit(t *testing.T) {
	compress := func(p []byte) []byte {
		var b bytes.Buffer
		zw := zlib.NewWriter(&b)
		zw.Write(p)
		zw.Close()
		return b.Bytes()
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	stream := func(n int, body []byte) {
		fmt.Fprintf(&out, "%d 0 obj\n<< /Length %d /Filter /FlateDecode >>\nstream\n", n, len(body))
		out.Write(body)
		out.WriteString("\nendstream\nendobj\n")
	}
	stream(1, compress([]byte(policy)))
	bomb := compress(bytes.Repeat([]byte("1"), maxInflate))
	for i := 0; i < 100; i++ {
		stream(i+2, bomb)
	}

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	text, err := Text(out.Bytes())
	runtime.ReadMemStats(&after)
	if err != nil || !strings.Contains(text, "Refunds take 5 working days.") {
		t.Fatalf("the text before the bombs was lost: %v %q", err, text)
	}
	if spent := after.TotalAlloc - before.TotalAlloc; spent > 1<<30 {
		t.Fatalf("a %d KB PDF cost %d MB to read", out.Len()>>10, spent>>20)
	}
}

// TestWhatTheBudgetLetsThroughIsCheapToRead — maxInflated bounds what is
// inflated, and what is inflated must then be cheap to read. Eight streams
// of 8 MiB, 128 KB of PDF between them, of empty strings that wait for an
// operator that never comes, or of operators each parsed as a number
// first, cost seconds and over 2 GB of slices and errors.
func TestWhatTheBudgetLetsThroughIsCheapToRead(t *testing.T) {
	compress := func(p []byte) []byte {
		var b bytes.Buffer
		zw := zlib.NewWriter(&b)
		zw.Write(p)
		zw.Close()
		return b.Bytes()
	}
	for _, filler := range []string{"()", "<>", "ab "} {
		var out bytes.Buffer
		out.WriteString("%PDF-1.7\n")
		stream := func(n int, body []byte) {
			fmt.Fprintf(&out, "%d 0 obj\n<< /Length %d /Filter /FlateDecode >>\nstream\n", n, len(body))
			out.Write(body)
			out.WriteString("\nendstream\nendobj\n")
		}
		stream(1, compress([]byte(policy)))
		costly := compress(bytes.Repeat([]byte(filler), maxInflate/len(filler)))
		for i := 0; i < maxInflated/maxInflate; i++ {
			stream(i+2, costly)
		}

		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		text, err := Text(out.Bytes())
		runtime.ReadMemStats(&after)
		if err != nil || !strings.Contains(text, "Refunds take 5 working days.") {
			t.Fatalf("%q: the text before it was lost: %v %q", filler, err, text)
		}
		if spent := after.TotalAlloc - before.TotalAlloc; spent > 512<<20 {
			t.Errorf("%q: a %d KB PDF cost %d MB to read", filler, out.Len()>>10, spent>>20)
		}
	}
}

func TestNotAPDF(t *testing.T) {
	if _, err := Text([]byte("hello")); err == nil {
		t.Fatal("accepted")
	}
}
