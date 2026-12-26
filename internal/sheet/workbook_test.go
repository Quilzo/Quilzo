// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package sheet

import (
	"archive/zip"
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/schema"
)

// aWorkbook is a workbook as a spreadsheet program saves one, a sheet for
// each of data: its name, hidden or not, and its rows. Style 1 is a date
// and 2 a time of day.
func aWorkbook(t *testing.T, sheets ...[3]string) []byte {
	t.Helper()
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
