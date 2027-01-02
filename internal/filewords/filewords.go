// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package filewords reads the words a file starts with, to tell what it is.
//
// The files are whatever somebody was sent, so nothing in one is trusted:
// no other program is started, nothing in a file is run or fetched, every
// size is bounded before it is believed, and a file this cannot read has no
// words. The words are for comparing. They are not a faithful copy.
package filewords

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"io"
	"path"
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/pdftext"
)

const (
	// Most is how much text is read of one file, in bytes.
	Most = 48 << 10
	// maxXML bounds what one part of an Office file is unpacked to, and
	// maxParts how many of them are opened.
	maxXML   = 4 << 20
	maxParts = 12
	maxNames = 20_000
	// maxList is how much of a zip is read to know what is in it.
	maxList = 4 << 20
)

// Read gives the words a file starts with, or "" for one it cannot read.
func Read(name string, r io.ReaderAt, size int64) (text string) {
	// A reader that trips over one file must not stop the sorting of the
	// others.
	defer func() {
		if recover() != nil {
			text = ""
		}
	}()
	switch strings.ToLower(path.Ext(name)) {
	case ".pdf":
		b := make([]byte, size)
		if n, err := r.ReadAt(b, 0); err != nil && err != io.EOF {
			return ""
		} else {
			b = b[:n]
		}
		t, err := pdftext.Start(b, Most)
		if err != nil {
			return ""
		}
		return short(t)
	case ".docx", ".docm", ".dotx":
		return office(r, size, "word/document.xml", "")
	case ".pptx", ".pptm", ".ppsx":
		return office(r, size, "ppt/slides/slide", ".xml")
	case ".xlsx", ".xlsm":
		return office(r, size, "xl/sharedStrings.xml", "")
	case ".odt", ".ods", ".odp":
		return office(r, size, "content.xml", "")
	case ".txt", ".md", ".csv", ".tsv", ".tex":
		b := make([]byte, min(size, Most))
		n, err := r.ReadAt(b, 0)
		if err != nil && err != io.EOF {
			return ""
		}
		return plain(b[:n])
	}
	return ""
}

// short cuts text at Most bytes, between two letters.
func short(s string) string {
	if len(s) <= Most {
		return s
	}
	s = s[:Most]
	for len(s) > 0 {
		if r, n := utf8.DecodeLastRuneInString(s); r != utf8.RuneError || n != 1 {
			break
		}
		s = s[:len(s)-1]
	}
	return s
}

// plain takes a text file as Windows writes one: UTF-8, or UTF-16 with its
// mark in front. A file with zeros in it is not text.
func plain(b []byte) string {
	if len(b) >= 2 && (b[0] == 0xff && b[1] == 0xfe || b[0] == 0xfe && b[1] == 0xff) {
		u := make([]uint16, 0, len(b)/2)
		for i := 2; i+1 < len(b); i += 2 {
			if b[0] == 0xff {
				u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
			} else {
				u = append(u, uint16(b[i+1])|uint16(b[i])<<8)
			}
		}
		return short(string(utf16.Decode(u)))
	}
	s := string(b)
	if strings.ContainsRune(s, 0) {
		return ""
	}
	return short(strings.ToValidUTF8(s, " "))
}

// office reads the text of the parts of an Office file whose names start
// and end so, in the order a person meets them.
func office(r io.ReaderAt, size int64, start, end string) string {
	few := &purse{r, maxList}
	z, err := zip.NewReader(few, size)
	if err != nil || len(z.File) > maxNames {
		return ""
	}
	few.left = size + maxXML // the parts have limits of their own
	var parts []*zip.File
	for _, f := range z.File {
		if f.Name == start || end != "" && strings.HasPrefix(f.Name, start) && strings.HasSuffix(f.Name, end) {
			parts = append(parts, f)
		}
	}
	// slide2 comes before slide10.
	sort.SliceStable(parts, func(i, j int) bool {
		a, b := parts[i].Name, parts[j].Name
		return len(a) < len(b) || len(a) == len(b) && a < b
	})
	var out strings.Builder
	for _, f := range parts[:min(len(parts), maxParts)] {
		if out.Len() >= Most {
			break
		}
		p, err := f.Open()
		if err != nil {
			continue
		}
		xmlText(io.LimitReader(p, maxXML), &out, start == "content.xml")
		p.Close()
	}
	return short(out.String())
}

// purse gives as much of a file as is left in it. The list a zip ends with is
// read whole before anybody can count it, and one with a million names in it
// takes ten times its own size of memory.
type purse struct {
	io.ReaderAt
	left int64
}

func (p *purse) ReadAt(b []byte, at int64) (int, error) {
	if p.left -= int64(len(b)); p.left < 0 {
		return 0, errors.New("too much of this is a list of names")
	}
	return p.ReaderAt.ReadAt(b, at)
}

// xmlText adds the text of one part. In Word, Excel and PowerPoint it
// stands in elements called t, and one word may be cut over several of
// them; in an OpenDocument it stands anywhere.
func xmlText(r io.Reader, out *strings.Builder, anywhere bool) {
	d := xml.NewDecoder(r)
	d.Strict = false
	// Every part says it is UTF-8. One that says otherwise is read as if
	// it were: its plain letters are the same.
	d.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
	in := 0
	for out.Len() < Most {
		t, err := d.RawToken()
		if err != nil {
			return
		}
		switch t := t.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "t":
				in++
			case "tab", "br", "s", "line-break":
				out.WriteByte(' ')
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				in = max(0, in-1)
			case "p", "h", "si", "tr":
				out.WriteByte('\n')
			}
		case xml.CharData:
			if in > 0 || anywhere {
				out.Write(t)
			}
		}
	}
}
