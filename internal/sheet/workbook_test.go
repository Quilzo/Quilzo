// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package sheet

import (
	"archive/zip"
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/schema"
)

// aWorkbook is a workbook as a spreadsheet program saves one, a sheet for
// each of data: its name, hidden or not, and its rows. Style 1 is a date
// and 2 a time of day.
func aWorkbook(t testing.TB, sheets ...[3]string) []byte {
	t.Helper()
	return zipped(t, workbookParts(sheets...))
}

func workbookParts(sheets ...[3]string) map[string]string {
	const (
		main = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"`
		rels = `http://schemas.openxmlformats.org/officeDocument/2006/relationships`
	)
	var list, links strings.Builder
	parts := map[string]string{
		"xl/styles.xml": `<styleSheet ` + main + `><cellXfs count="3"><xf numFmtId="0"/><xf numFmtId="14"/><xf numFmtId="20"/></cellXfs></styleSheet>`,
	}
	for i, s := range sheets {
		n := i + 1
		fmt.Fprintf(&list, `<sheet name="%s" sheetId="%d" state="%s" r:id="rId%d"/>`, s[0], n, s[1], n)
		fmt.Fprintf(&links, `<Relationship Id="rId%d" Type="%s/worksheet" Target="worksheets/sheet%d.xml"/>`, n, rels, n)
		parts[fmt.Sprintf("xl/worksheets/sheet%d.xml", n)] = `<worksheet ` + main + `><sheetData>` + s[2] + `</sheetData></worksheet>`
	}
	fmt.Fprintf(&links, `<Relationship Id="rIdS" Type="%s/styles" Target="styles.xml"/>`, rels)
	parts["xl/workbook.xml"] = `<workbook ` + main + ` xmlns:r="` + rels + `"><sheets>` + list.String() + `</sheets></workbook>`
	parts["xl/_rels/workbook.xml.rels"] = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + links.String() + `</Relationships>`
	parts["[Content_Types].xml"] = `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`
	return parts
}

func zipped(t testing.TB, parts map[string]string) []byte {
	t.Helper()
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for name, body := range parts {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(`<?xml version="1.0"?>` + body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func words(ref, says string) string {
	return `<c r="` + ref + `" t="inlineStr"><is><t>` + says + `</t></is></c>`
}

// A workbook is read as the CSV of its first sheet would be, and better: a
// date is the day it is, whichever way round this computer writes one.
func TestAWorkbookIsReadAsItsCells(t *testing.T) {
	body := aWorkbook(t,
		[3]string{"Lists", "hidden", `<row r="1">` + words("A1", "not this") + `</row>`},
		[3]string{"Jobs", "visible", `<row r="2">` + words("A2", "What") + words("B2", "Due") + words("C2", "Cost") + words("E2", "At") + `</row>` +
			`<row r="3">` + words("A3", "Gutter") + `<c r="B3" s="1"><v>46116</v></c><c r="C3"><v>1250.5</v></c><c r="E3" s="2"><v>0.40625</v></c></row>` +
			`<row r="4"><c r="A4"/></row>` +
			`<row r="6" hidden="1">` + words("A6", "Boiler") + words("C6", "lots") + `</row>`},
		[3]string{"Notes", "visible", `<row r="1">` + words("A1", "nor this") + `</row>`})
	typ := &schema.Type{Name: "job", Fields: []schema.Field{{Name: "what", Kind: schema.Text}, {Name: "due", Kind: schema.Date},
		{Name: "cost", Kind: schema.Number}, {Name: "at", Kind: schema.Time}}}
	sh, err := Read(body, Options{Type: typ})
	if err != nil {
		t.Fatal(err)
	}
	if len(sh.Rows) != 2 {
		t.Fatalf("%d rows: %+v", len(sh.Rows), sh.Rows)
	}
	if want := map[string]any{"what": "Gutter", "due": "2026-04-04", "cost": 1250.5, "at": "09:45"}; !reflect.DeepEqual(sh.Rows[0].Fields, want) || sh.Rows[0].Line != 3 {
		t.Errorf("the first row is %+v", sh.Rows[0])
	}
	if r := sh.Rows[1]; r.Line != 6 || len(r.Problems) != 1 || !strings.Contains(r.Problems[0], `"lots" is not a number`) {
		t.Errorf("the second is %+v", r)
	}
	if got := strings.Join(sh.Notes, "; "); !strings.Contains(got, `"Jobs"`) || !strings.Contains(got, "1 of its rows are hidden") {
		t.Errorf("it says %q", got)
	}
	for name, bad := range map[string][]byte{
		"no sheet to see": aWorkbook(t, [3]string{"Lists", "hidden", ""}),
		"an empty sheet":  aWorkbook(t, [3]string{"Jobs", "visible", ""}),
		"half a workbook": body[:len(body)/2],
	} {
		if _, err := Read(bad, Options{Type: typ}); err == nil {
			t.Errorf("%s was read", name)
		}
	}
}

// A cell is what it says and does nothing: a formula is what it last came
// to, one never worked out is empty, and a link to somewhere else is not
// followed.
func TestAWorkbooksFormulasAndLinksDoNothing(t *testing.T) {
	asked := make(chan string, 10)
	elsewhere := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { asked <- r.URL.Path }))
	defer elsewhere.Close()
	parts := workbookParts([3]string{"Jobs", "visible", `<row r="1">` + words("A1", "What") + words("B1", "Cost") + `</row>` +
		`<row r="2"><c r="A2" t="str"><f>HYPERLINK("` + elsewhere.URL + `/a","Gutter")</f><v>Gutter</v></c><c r="B2"><f>[1]Prices!A1*2</f><v>12</v></c></row>` +
		`<row r="3">` + words("A3", "=cmd|' /C calc'!A0") + `<c r="B3"><f>1+1</f></c></row>` +
		`<row r="4">` + words("A4", "&lt;img src=x onerror=alert(1)&gt;") + `<c r="B4" t="e"><f>[1]Gone!A1</f><v>#REF!</v></c></row>`})
	link := `<Relationship Id="rIdX" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/%s" Target="` + elsewhere.URL + `/%s" TargetMode="External"/>`
	parts["xl/externalLinks/externalLink1.xml"] = `<externalLink xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"/>`
	parts["xl/externalLinks/_rels/externalLink1.xml.rels"] = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
		fmt.Sprintf(link, "externalLinkPath", "prices.xlsx") + `</Relationships>`
	parts["xl/worksheets/_rels/sheet1.xml.rels"] = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
		fmt.Sprintf(link, "hyperlink", "b") + `</Relationships>`
	typ := &schema.Type{Name: "job", Fields: []schema.Field{{Name: "what", Kind: schema.Text}, {Name: "cost", Kind: schema.Number}}}
	sh, err := Read(zipped(t, parts), Options{Type: typ})
	if err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	for _, r := range sh.Rows {
		got = append(got, r.Fields)
	}
	if want := []map[string]any{{"what": "Gutter", "cost": 12.0}, {"what": "=cmd|' /C calc'!A0"}, {"what": "<img src=x onerror=alert(1)>"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("it is read as %v", got)
	}
	if said := strings.Join(sh.Notes, "; "); !strings.Contains(said, "1 of its formulas have no answer") || !strings.Contains(said, "1 of its cells show an error") ||
		len(sh.Rows[2].Problems) != 1 {
		t.Errorf("it says %q, and of the last row %q", said, sh.Rows[2].Problems)
	}
	select {
	case at := <-asked:
		t.Errorf("reading it asked for %s", at)
	default:
	}
}

// A small file that opens out to a great deal is refused before it does,
// and so is one that is not what it says.
func TestAWorkbookThatIsATrapIsRefused(t *testing.T) {
	typ := &schema.Type{Name: "job", Fields: []schema.Field{{Name: "what", Kind: schema.Text}}}
	row := `<row r="1">` + words("A1", "What") + `</row>`
	bomb := workbookParts([3]string{"Jobs", "visible", row + strings.Repeat(" ", 100<<20)})
	many := workbookParts([3]string{"Jobs", "visible", row})
	for i := range 10_001 {
		many[fmt.Sprintf("x/%d", i)] = ""
	}
	entities := workbookParts([3]string{"Jobs", "visible", row + `<row r="2">` + words("A2", "&b;") + `</row>`})
	entities["xl/worksheets/sheet1.xml"] = `<!DOCTYPE x [<!ENTITY a "aaaaaaaaaa"><!ENTITY b "&a;&a;&a;&a;">]>` + entities["xl/worksheets/sheet1.xml"]
	outside := workbookParts([3]string{"Jobs", "visible", row})
	outside["xl/_rels/workbook.xml.rels"] = strings.Replace(outside["xl/_rels/workbook.xml.rels"], "worksheets/sheet1.xml", "../../../../etc/passwd", 1)
	for name, x := range map[string]struct {
		body []byte
		says string
	}{
		"a bomb":              {zipped(t, bomb), "zip bomb"},
		"ten thousand parts":  {zipped(t, many), "entries"},
		"words made of words": {zipped(t, entities), ""},
		"a part outside it":   {zipped(t, outside), "outside"},
		"a zip of a page":     {zipped(t, map[string]string{"index.html": "<html>"}), "no workbook in it"},
		"four bytes":          {[]byte("PK\x03\x04"), "workbook"},
	} {
		start := time.Now()
		if _, err := Read(x.body, Options{Type: typ}); err == nil || !strings.Contains(err.Error(), x.says) {
			t.Errorf("%s of %d kB: want a refusal saying %q, got %v", name, len(x.body)>>10, x.says, err)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("%s took %s to refuse", name, took)
		}
	}
}

// Headings and choices are told apart in any script, and by nothing when
// they have no letters.
func TestAnyScriptIsRead(t *testing.T) {
	typ := &schema.Type{Name: "job", Fields: []schema.Field{{Name: "what", Label: "काम", Kind: schema.Text}, {Name: "place", Label: "Где", Kind: schema.Text},
		{Name: "state", Label: "État", Kind: schema.Choice, Choices: []string{"Новая", "Готово", "To-do", "To do", "★", "★★"}}}}
	sh, err := Read([]byte("काम,ГДЕ,état\nढोका,Мост,готово\nx,y,★★\nx,y,To do\n"), Options{Type: typ})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]any{"what": "ढोका", "place": "Мост", "state": "Готово"}; !reflect.DeepEqual(sh.Rows[0].Fields, want) {
		t.Errorf("it is read as %v", sh.Rows[0].Fields)
	}
	if a, b := sh.Rows[1].Fields["state"], sh.Rows[2].Fields["state"]; a != "★★" || b != "To do" {
		t.Errorf("choices are read as %v and %v", a, b)
	}
	sh, err = Read([]byte("имя,дата\nx,y\n"), Options{Type: typ, Map: map[string]string{"имя": "what", "дата": "place"}})
	if err != nil || sh.Rows[0].Fields["what"] != "x" || sh.Rows[0].Fields["place"] != "y" {
		t.Errorf("matched by hand: %+v %v", sh, err)
	}
	// Headings told apart by a sign alone are matched each by itself, and
	// one broken over two lines is matched however the break is written.
	sh, err = Read([]byte(",Price £,Price $,#,\"Where\nit is\"\nz,1,2,3,4\n"), Options{Type: typ,
		Map: map[string]string{"": "", "Price £": "", "Price $": "what", "#": "state", "Where\r\nit is": "place"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]any{"what": "2", "state": "3", "place": "4"}; !reflect.DeepEqual(sh.Rows[0].Fields, want) {
		t.Errorf("matched each by itself: %v", sh.Rows[0].Fields)
	}
}

// Whatever a workbook's sheet says, it is read as rows no longer than its
// headings and no more than there may be, or refused.
func FuzzWorkbookRead(f *testing.F) {
	f.Add(`<row r="1">` + words("A1", "Name") + words("B1", "Price") + `</row><row r="2">` + words("A2", "Loaf") + `<c r="B2"><v>4.5</v></c></row>`)
	f.Add(`<row r="1">` + words("A1", "Day") + `</row><row r="2"><c r="A2" s="1"><v>46000.75</v></c></row><row r="1048576"><c r="XFD1048576"><v>1e999</v></c></row>`)
	f.Add(`<row r="1">` + words("ZZZZ1", "Name") + `</row><row r="-3"><c r="A0"><f>1/0</f></c><c t="s"><v>-1</v></c></row>`)
	f.Fuzz(func(t *testing.T, rows string) {
		sh, err := Read(aWorkbook(t, [3]string{"One", "visible", rows}), Options{})
		if err != nil {
			return
		}
		if len(sh.Rows) > MaxRows {
			t.Fatalf("%d rows", len(sh.Rows))
		}
		for _, r := range sh.Rows {
			if len(r.Fields) > len(sh.Columns) {
				t.Fatalf("a row of %d values under %d headings", len(r.Fields), len(sh.Columns))
			}
		}
	})
}

// Money in a workbook is read as its cell shows it, sign and all: the file
// holds 12 and says how to draw it.
func TestAWorkbooksMoneyIsReadAsItIsShown(t *testing.T) {
	for _, c := range []struct {
		n            float64
		format, want string
	}{
		{12, `"£"#,##0.00`, "£12.00"}, {12.5, `[$£-809]#,##0.00;[Red]-[$£-809]#,##0.00`, "£12.50"}, {9, `_-[$€-2]\ * #,##0.00_-`, "€9.00"},
		{12, `\$#,##0`, "$12"}, {1200, `[$¥-411]#,##0`, "¥1200"}, {-3, `£#,##0.00`, "-£3.00"}, {12, "#,##0.00", "12.00"}, {0.125, "£0.00", "£0.125"},
		{12, `0.00" kr"`, "12"}, {12, `#,##0.00\ [$CHF]`, "12"}, {3, `0" kg"`, "3"}, {3, `0.000`, "3"}, {3, "0%", "3"}, {3, "", "3"},
	} {
		if got := shapeOf(c.format).of(c.n); got != c.want {
			t.Errorf("%v shown by %q is read as %q, want %q", c.n, c.format, got, c.want)
		}
	}
	parts := workbookParts([3]string{"Prices", "visible", `<row r="1">` + words("A1", "Name") + words("B1", "Price") + `</row>` +
		`<row r="2">` + words("A2", "Oat shampoo") + `<c r="B2" s="3"><v>12</v></c></row>` + `<row r="3">` + words("A3", "Slicker brush") + `<c r="B3" s="4"><v>9</v></c></row>`})
	parts["xl/styles.xml"] = `<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><numFmts count="1"><numFmt numFmtId="164" formatCode="&quot;£&quot;#,##0.00"/></numFmts>` +
		`<cellXfs count="5"><xf numFmtId="0"/><xf numFmtId="14"/><xf numFmtId="20"/><xf numFmtId="164"/><xf numFmtId="44"/></cellXfs></styleSheet>`
	_, rows, _, err := Table(zipped(t, parts))
	if err != nil {
		t.Fatal(err)
	}
	if rows[0][1] != "£12.00" || rows[1][1] != "9.00" {
		t.Errorf("read as %q", rows)
	}
}
