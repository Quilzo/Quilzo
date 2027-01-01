// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package filewords

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand"
	"runtime"
	"strings"
	"testing"
	"time"
)

// sparse is a file as large as it says, made only where it is looked at.
type sparse struct {
	size int64
	head []byte
	fill byte
	tail []byte
}

func (s sparse) ReadAt(b []byte, at int64) (int, error) {
	if at >= s.size {
		return 0, io.EOF
	}
	n := int(min(int64(len(b)), s.size-at))
	for i := range b[:n] {
		switch p := at + int64(i); {
		case p < int64(len(s.head)):
			b[i] = s.head[p]
		case p >= s.size-int64(len(s.tail)):
			b[i] = s.tail[p-(s.size-int64(len(s.tail)))]
		default:
			b[i] = s.fill
		}
	}
	if n < len(b) {
		return n, io.EOF
	}
	return n, nil
}

// cost is how long reading a file takes, and how much memory it asks for in
// all.
func cost(name string, r io.ReaderAt, size int64) (text string, took time.Duration, asked int64) {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	start := time.Now()
	text = Read(name, r, size)
	took = time.Since(start)
	runtime.ReadMemStats(&after)
	return text, took, int64(after.TotalAlloc - before.TotalAlloc)
}

// names is a zip that holds no files and the names of n of them.
func names(n int) []byte {
	entry := make([]byte, 46+1)
	copy(entry, "PK\x01\x02")
	binary.LittleEndian.PutUint16(entry[28:], 1) // one letter
	entry[46] = 'a'
	b := bytes.Repeat(entry, n)
	size := len(b)
	end := make([]byte, 22)
	copy(end, "PK\x05\x06")
	binary.LittleEndian.PutUint16(end[8:], uint16(n))
	binary.LittleEndian.PutUint16(end[10:], uint16(n))
	binary.LittleEndian.PutUint32(end[12:], uint32(size))
	return append(b, end...)
}

// TestFilesMadeToCost are files nobody writes by accident. Each is as large as
// one that is read may be, and holds little that is true. A look at a folder
// reads such one after another, so each has a bound in time and in memory.
func TestFilesMadeToCost(t *testing.T) {
	const largest = 40 << 20 // as much as a look reads, tidy.MaxInside
	many := func(s string, n int) string { return strings.Repeat(s, n) }
	stream := "1 0 obj\n<<>>\nstream\n"
	flate := "1 0 obj\n<</Filter/FlateDecode>>\nstream\n"
	var zeros bytes.Buffer
	z := zip.NewWriter(&zeros)
	w, _ := z.Create("word/document.xml")
	_, _ = io.CopyN(w, sparse{size: 1 << 30, fill: ' '}.reader(), 1<<30) // a gigabyte, in a megabyte
	_ = z.Close()
	for name, c := range map[string]struct {
		name string
		body []byte
	}{
		"a million names":           {"a.docx", names(largest / 47)},
		"names in a sheet":          {"a.xlsx", names(200_000)},
		"a gigabyte of nothing":     {"a.docx", zeros.Bytes()},
		"one tag of many words":     {"a.docx", pack(t, "word/document.xml", "<w:t "+many("a='1' ", 700_000)+">x</w:t>")},
		"one word without an end":   {"a.docx", pack(t, "word/document.xml", "<w:t a='"+many("a", 8<<20))},
		"tags in tags":              {"a.odt", pack(t, "content.xml", many("<p>", 2<<20))},
		"a comment without an end":  {"a.pptx", pack(t, "ppt/slides/slide1.xml", "<!--"+many("-", 8<<20))},
		"words that stand for more": {"a.docx", pack(t, "word/document.xml", `<!DOCTYPE x [<!ENTITY a "`+many("a", 1<<20)+`">]><w:t>`+many("&a;", 1<<20)+`</w:t>`)},
		"a thousand slides":         {"a.pptx", slides(t, 1000)},
		"a PDF without an end":      {"a.pdf", []byte("%PDF-1.7\n" + stream + many("(a) Tj ", largest/7-10))},
		"a PDF of beginnings":       {"a.pdf", []byte("%PDF-1.7\n" + many(stream, largest/len(stream)-10))},
		"a PDF of ends":             {"a.pdf", []byte("%PDF-1.7\n" + many("endstream\n", largest/10-10))},
		"a PDF of open words":       {"a.pdf", []byte("%PDF-1.7\n" + stream + many("(", largest-100) + "endstream")},
		"a PDF of small streams":    {"a.pdf", []byte("%PDF-1.7\n" + many(flate+"x\nendstream\n", largest/80))},
		"text without a line":       {"a.txt", bytes.Repeat([]byte("a"), largest)},
		"text of halves":            {"a.txt", append([]byte("\xff\xfe"), bytes.Repeat([]byte("\x00\xd8"), largest/2)...)},
	} {
		text, took, asked := cost(c.name, bytes.NewReader(c.body), int64(len(c.body)))
		t.Logf("%s: %d KB of file, %d KB of text, %v, %d MB", name, len(c.body)>>10, len(text)>>10, took.Round(time.Millisecond), asked>>20)
		most := int64(256 << 20)
		switch name {
		case "a PDF of open words":
			most = 640 << 20 // the word grows by doubling, and a fifth of this is there at a time
		case "a million names", "names in a sheet":
			most = 40 << 20 // where nobody stops them, they take 225 and 51
		}
		if len(text) > Most || took > 8*time.Second || asked > most {
			t.Errorf("%s: %d bytes of text in %v with %d MB", name, len(text), took, asked>>20)
		}
	}
	// A sheet of 300 MB, for whoever asks without looking at the size first.
	if _, took, asked := cost("a.xlsx", sparse{size: 300 << 20, head: []byte("PK\x03\x04"), tail: names(3)[3*47:]}, 300<<20); took > 2*time.Second || asked > 64<<20 {
		t.Errorf("300 MB: %v with %d MB", took, asked>>20)
	}
}

func (s sparse) reader() io.Reader { return io.NewSectionReader(s, 0, s.size) }

func slides(t *testing.T, n int) []byte {
	var parts []string
	for i := range n {
		parts = append(parts, fmt.Sprintf("ppt/slides/slide%d.xml", i+1), "<a:t>"+strings.Repeat("a", 1000)+"</a:t>")
	}
	return pack(t, parts...)
}

// TestAFileThatIsNotWhatItSays is one kind of file under the name of another.
// It has no words, or its own, and nothing falls over.
func TestAFileThatIsNotWhatItSays(t *testing.T) {
	word := pack(t, "word/document.xml", "<w:t>secret words</w:t>")
	bodies := map[string][]byte{
		"a program": append([]byte("MZ\x90\x00"), make([]byte, 4096)...), "a picture": []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), "a page": []byte("<!doctype html><script>alert(1)</script>"),
		"a letter": word, "a PDF": []byte("%PDF-1.4\n1 0 obj\n<<>>\nstream\nBT (words) Tj ET\nendstream"), "a zip in a zip": pack(t, "word/document.xml", string(word)), "nothing": nil, "a line": []byte("words"),
	}
	exts := []string{".pdf", ".docx", ".pptx", ".ppsx", ".xlsx", ".xlsm", ".odt", ".ods", ".odp", ".txt", ".md", ".csv", ".tsv", ".tex", ".jpg", ".exe", ""}
	for what, b := range bodies {
		for _, ext := range exts {
			got := read("x"+ext, b)
			if strings.ContainsRune(got, 0) || len(got) > Most {
				t.Errorf("%s as %q: %.40q", what, ext, got)
			}
			if (ext == ".jpg" || ext == ".exe" || ext == "") && got != "" {
				t.Errorf("%s as %q is read: %.40q", what, ext, got)
			}
		}
	}
}

// TestEveryKindBroken cuts each kind of file at many places, and changes
// letters in it, as a download that broke off and a disk that goes bad do.
func TestEveryKindBroken(t *testing.T) {
	rnd := rand.New(rand.NewSource(3))
	for name, b := range map[string][]byte{
		"a.docx": pack(t, "word/document.xml", "<w:p><w:t>words &amp; more</w:t></w:p>"),
		"a.pdf":  []byte("%PDF-1.4\n1 0 obj\n<</Length 20>>\nstream\nBT [(wo) -3 (rds)] TJ (a\\)b\\050) Tj ET\nendstream\nendobj"),
		"a.odt":  pack(t, "content.xml", "<p>words</p>"),
	} {
		for i := range b {
			read(name, b[:i])
		}
		for range 2000 {
			c := bytes.Clone(b)
			for range 1 + rnd.Intn(4) {
				c[rnd.Intn(len(c))] = byte(rnd.Intn(256))
			}
			if got := read(name, c); len(got) > Most {
				t.Fatalf("%s: %d bytes", name, len(got))
			}
		}
	}
}
