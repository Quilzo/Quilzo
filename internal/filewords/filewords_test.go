// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package filewords

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
	"time"
)

func pack(t testing.TB, parts ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for i := 0; i < len(parts); i += 2 {
		w, err := z.Create(parts[i])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(parts[i+1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func read(name string, b []byte) string { return Read(name, bytes.NewReader(b), int64(len(b))) }

func TestWordsOfEachKind(t *testing.T) {
	word := pack(t, "word/document.xml", `<w:document xmlns:w="x"><w:body><w:p><w:r><w:t>Inv</w:t></w:r><w:r><w:t>oice</w:t></w:r></w:p>`+
		`<w:p><w:r><w:instrText>HYPERLINK secret</w:instrText><w:t>Amount</w:t><w:tab/><w:t>due</w:t></w:r></w:p></w:body></w:document>`)
	slides := pack(t, "ppt/slides/slide10.xml", `<a:p><a:t>last</a:t></a:p>`, "ppt/slides/slide2.xml", `<a:p><a:t>first</a:t></a:p>`,
		"ppt/slides/_rels/slide2.xml.rels", `<t>no</t>`)
	table := pack(t, "xl/sharedStrings.xml", `<sst><si><t>Opening balance</t></si><si><r><t>Closing </t></r><r><t>balance</t></r></si></sst>`)
	open := pack(t, "content.xml", `<office:text><text:h>Title</text:h><text:p>Words<text:s/>here</text:p></office:text>`)
	for _, c := range []struct {
		name string
		body []byte
		want string
	}{
		{"a.docx", word, "Invoice Amount due"},
		{"a.pptx", slides, "first last"},
		{"a.XLSX", table, "Opening balance Closing balance"},
		{"a.odt", open, "Title Words here"},
		{"a.txt", []byte("plain बिल"), "plain बिल"},
		{"a.txt", []byte("\xff\xfeh\x00i\x00"), "hi"},
		{"a.csv", []byte("caf\xe9;1"), "caf ;1"},
		{"a.txt", []byte("a\x00b"), ""},
		{"a.docx", []byte("not a zip"), ""},
		{"a.pdf", []byte("not a pdf"), ""},
		{"a.jpg", []byte("words"), ""},
		{"a.pdf", nil, ""},
	} {
		if got := strings.Join(strings.Fields(read(c.name, c.body)), " "); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// TestAFileMadeToBurst is a small file that unpacks to a very large one.
func TestAFileMadeToBurst(t *testing.T) {
	for _, body := range []string{
		"<w:p><w:t>" + strings.Repeat("a", 64<<20),
		strings.Repeat("<w:p>", 12<<20),
		"<w:t>" + strings.Repeat("&amp;", 6<<20),
	} {
		b := pack(t, "word/document.xml", body)
		start := time.Now()
		got := read("a.docx", b)
		if len(got) > Most || time.Since(start) > 5*time.Second {
			t.Errorf("%d bytes of text in %v from %d", len(got), time.Since(start), len(b))
		}
	}
}

func FuzzRead(f *testing.F) {
	f.Add("a.docx", pack(f, "word/document.xml", `<w:p><w:t>x</w:t></w:p>`))
	f.Add("a.pdf", []byte("%PDF-1.4\n1 0 obj\n<<>>\nstream\nBT (x) Tj ET\nendstream"))
	f.Add("a.txt", []byte("\xff\xfeh"))
	f.Fuzz(func(t *testing.T, name string, b []byte) {
		if got := read(name, b); len(got) > Most {
			t.Fatalf("%d bytes", len(got))
		}
	})
}
