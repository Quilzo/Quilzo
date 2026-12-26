// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package evidence

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/untrusted"
)

// A document is a file a person reads rather than a list of facts: an
// auditor's report, a certificate, a penetration test's findings, a
// signed letter. It is sealed as any file is, and yields no fact by
// itself. What it says is read out of it by a pipeline's reader, which
// quotes it, and code finds each quote again in the sealed bytes before
// the reading is kept (register.Extracted). Nothing read that way is
// evidence until code and a checker, or a person, have held it to the
// words.

// FormatDocument is a document: a PDF with text in it, or plain text.
const FormatDocument Format = "document"

// ErrNoText is a sealed file with no text a reader can quote: a picture, a
// workbook, a PDF of scanned pages.
var ErrNoText = errors.New("it has no text a reader can quote")

func declareDocument() { readers[FormatDocument] = readDocument }

// readDocument reads no facts out of a document; it only holds that the
// document has text, so one a reader could never quote is not sealed for
// one to read.
func readDocument(rd *reader) error {
	if _, err := Text(rd.in.Body); err != nil {
		return fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	return nil
}

// Text is a sealed file's text, as a pipeline's reader is shown it and
// quotes it, and as code finds a quote in it again: the file's own bytes
// when they are UTF-8 text, or the text in a PDF, with what draws nothing
// taken out and look-alike fence marks folded (untrusted.Clean). The same
// bytes always give the same text, so a place in it a reading names is a
// place in the file anybody can find again.
func Text(body []byte) (string, error) {
	var t string
	switch {
	case bytes.HasPrefix(body, []byte("%PDF-")):
		pdf, err := assistant.PDFText(body)
		if err != nil {
			return "", fmt.Errorf("%w: the PDF's text could not be read: %v", ErrNoText, err)
		}
		t = pdf
	case utf8.Valid(body) && bytes.IndexByte(body, 0) < 0:
		t = string(body)
	default:
		return "", fmt.Errorf("%w: it is neither text nor a PDF with text in it", ErrNoText)
	}
	t = untrusted.Clean(t)
	if strings.TrimSpace(t) == "" {
		return "", fmt.Errorf("%w: it holds no words", ErrNoText)
	}
	return t, nil
}

// FileText is a sealed file by its digest or identifier, with its text
// (Text). A file whose bytes were erased when their time was up has none.
func (g *Ingester) FileText(name string) (File, string, error) {
	f, err := g.FileNamed(name)
	if err != nil {
		return File{}, "", err
	}
	body, err := g.Raw.Open(f.Record.Digest)
	if err != nil {
		return f, "", err
	}
	t, err := Text(body)
	return f, t, err
}
