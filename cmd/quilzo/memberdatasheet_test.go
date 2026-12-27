// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/webauthn"
)

// withRepairs is a store where a trade's people keep repairs, each with a
// picture and an invoice staff put in, and two of its people.
func withRepairs(t *testing.T) (root, token, ana, bo string) {
	t.Helper()
	root, token = accessStore(t)
	writes, two := []string{"what", "due", "cost", "photo"}, 2
	c := memberdata.Collection{Name: "repairs", Title: "Repairs", Notice: "Your team sees what you add.",
		Purpose: "to plan the work", Basis: "contract", UntilErased: true,
		Fields: []form.Field{
			{Name: "what", Label: "What needs doing", Kind: form.Line, Required: true},
			{Name: "due", Label: "Due", Kind: form.Date},
			{Name: "cost", Label: "Cost", Kind: form.Number},
			{Name: "photo", Label: "Picture", Kind: form.File, Accept: []string{"image"}},
			{Name: "state", Label: "State", Kind: form.Choice, Choices: []string{"New", "Booked"}},
			{Name: "invoice", Label: "Invoice", Kind: form.File, Accept: []string{"document"}},
			{Name: "score", Label: "Score", Kind: form.Number},
			{Name: "taxed", Label: "With tax", Kind: form.Formula, Formula: "cost * 1.2", Unit: "£", Decimals: &two},
		},
		Rules: []memberdata.Rule{
			{Who: memberdata.Owner, May: memberdata.Read, Fields: []string{"what", "due", "cost", "photo", "state", "invoice", "score", "taxed"}},
			{Who: memberdata.Owner, May: memberdata.Create, Fields: writes},
			{Who: memberdata.Owner, May: memberdata.Delete},
			{Who: memberdata.Staff, May: memberdata.Read, Fields: []string{"what", "photo", "state", "invoice"}},
			{Who: memberdata.Staff, May: memberdata.Change, Fields: []string{"state", "invoice"}},
		}}
	if err := memberdata.Save(root, &memberdata.Set{Collections: []memberdata.Collection{c}}); err != nil {
		t.Fatal(err)
	}
	members, err := openMembers(root)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, name := range []string{"Ana Reyes", "Bo Lind", "Sam", "Sam"} {
		m, _, err := members.Create(name, webauthn.Credential{ID: []byte(name + string(rune('a'+len(ids)))), PublicKey: []byte("key"), Algorithm: -7})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, m.ID)
	}
	return root, token, ids[0], ids[1]
}

func repairsKept(t *testing.T, root string) []memberdata.Record {
	t.Helper()
	st, err := openMemberData(root)
	if err != nil {
		t.Fatal(err)
	}
	recs, err := st.All("repairs")
	if err != nil {
		t.Fatal(err)
	}
	return recs
}

func logged(t *testing.T, root, action string) []audit.Event {
	t.Helper()
	events, err := audit.Read(auditPath(root))
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(events, func(e audit.Event) bool { return e.Action != action })
}

const repairsCSV = "What needs doing,Due,Cost,Account,Picture,Score,Colour,With tax\n" +
	"Gutter,14/11/2026,\"£1,250.00\",Ana Reyes,gutter.jpg,9,red,£3\n" +
	"Boiler,15/11/2026,lots,Bo Lind,,,\n" +
	"Window,16/11/2026,40,Nobody Here,,,\n" +
	",17/11/2026,40,Ana Reyes,,,\n" +
	"Door,18/11/2026,40,sam,,,\n"

// A dry look says what would be added and which rows are wrong and why, and
// changes nothing. Nothing is added while a row is wrong, unless the rest
// are asked for without it; and the same file again adds nothing.
func TestASpreadsheetIsLookedAtBeforeItIsBroughtIn(t *testing.T) {
	root, token, ana, _ := withRepairs(t)
	file := filepath.Join(t.TempDir(), "jobs.csv")
	if err := os.WriteFile(file, []byte(repairsCSV), 0o600); err != nil {
		t.Fatal(err)
	}
	before := len(logged(t, root, "memberdata.import"))
	o, e, code := cliRun(t, root, token, "memberdata", "import", "repairs", file, "--dry-run")
	if code != 0 {
		t.Fatalf("the look: %d %s", code, e)
	}
	for _, want := range []string{"→ account", "a spreadsheet holds no files", "neither whoever keeps a record nor staff write this", "Colour",
		"this is worked out from the other fields, so nobody fills it in",
		`line 3: Cost: "lots" is not a number`, `line 4: nobody with an account is called "Nobody Here"`, "line 5: What needs doing is required",
		`line 6: 2 accounts are called "sam"`, "1 record of jobs.csv would be added to repairs, for 1 account", "nothing was written", "--skip-bad"} {
		if !strings.Contains(o, want) {
			t.Errorf("the look does not say %q:\n%s", want, o)
		}
	}
	if n := len(repairsKept(t, root)); n != 0 || len(logged(t, root, "memberdata.import")) != before {
		t.Fatalf("looking added %d", n)
	}
	if _, e, code = cliRun(t, root, token, "memberdata", "import", "repairs", file); code == 0 || !strings.Contains(e, "nothing was added, because 4 rows cannot be") {
		t.Errorf("bringing in a file with wrong rows: %d %s", code, e)
	}
	if n := len(repairsKept(t, root)); n != 0 {
		t.Fatalf("%d were added beside the wrong ones", n)
	}
	if o, e, code = cliRun(t, root, token, "memberdata", "import", "repairs", file, "--skip-bad"); code != 0 || !strings.Contains(o, "1 record of jobs.csv added") {
		t.Fatalf("the rest without them: %d %s %s", code, o, e)
	}
	recs := repairsKept(t, root)
	if len(recs) != 1 || recs[0].Owner != ana || recs[0].Values["what"] != "Gutter" || recs[0].Values["due"] != "2026-11-14" ||
		recs[0].Values["cost"] != "1250" || recs[0].Values["score"] != "" || recs[0].Values["taxed"] != "" {
		t.Errorf("what was added: %+v", recs)
	}
	if l := logged(t, root, "memberdata.import"); len(l) != 1 || l[0].Detail["records"] != "1" || l[0].Kind != audit.KindHuman ||
		strings.Contains(strings.Join([]string{l[0].Resource, l[0].Detail["accounts"]}, " "), "Gutter") {
		t.Errorf("on the record: %+v", l)
	}
	if o, _, code = cliRun(t, root, token, "memberdata", "import", "repairs", file, "--skip-bad"); code != 0 || !strings.Contains(o, "1 row there already") ||
		len(repairsKept(t, root)) != 1 {
		t.Errorf("the same file again: %d %s", code, o)
	}
	// Undone in one step, on the record, and once.
	if o, e, code = cliRun(t, root, token, "memberdata", "import", "repairs", "--undo"); code != 0 || !strings.Contains(o, "1 record taken away from repairs") ||
		len(repairsKept(t, root)) != 0 {
		t.Errorf("undoing it: %d %s %s", code, o, e)
	}
	if l := logged(t, root, "memberdata.import.undo"); len(l) != 1 || l[0].Detail["records"] != "1" || l[0].Detail["kept"] != "0" {
		t.Errorf("on the record: %+v", l)
	}
	if _, e, code = cliRun(t, root, token, "memberdata", "import", "repairs", "--undo"); code == 0 || !strings.Contains(e, "no record in repairs came from a spreadsheet") {
		t.Errorf("undoing nothing: %d %s", code, e)
	}
	if _, _, code = cliRun(t, root, token, "memberdata", "import", "repairs", file, "--undo"); code == 0 {
		t.Error("a file was brought in and undone in one breath")
	}
	// The column of accounts is one too, and may be left out by hand.
	b, err := importMembersRecords(root, "repairs", "jobs.csv", []byte("Job,Account\nDoor,Nobody Here\n"),
		importOptions{owner: "Bo Lind", dryRun: true, mapping: map[string]string{"Job": "what", "Account": ""}}, asAdmin("owner"))
	if err != nil || b.New != 1 || len(b.Problems) != 0 || b.Columns[1].Field != "" {
		t.Errorf("with the accounts left out: %+v %v", b, err)
	}
}

// Rows that do not say whose they are are one person's, when somebody says
// which, and are refused when nobody does. Whoever may not erase people's
// records does not add any in their name.
func TestWhoseABroughtInRecordIsAndWhoBringsIt(t *testing.T) {
	root, token, _, bo := withRepairs(t)
	file := filepath.Join(t.TempDir(), "jobs.csv")
	if err := os.WriteFile(file, []byte("Job,Due\nGutter,2026-11-14\nGutter,2026-11-14\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, e, code := cliRun(t, root, token, "memberdata", "import", "repairs", file, "--map", "Job=what"); code == 0 || !strings.Contains(e, "say whose these records are") {
		t.Errorf("records of nobody: %d %s", code, e)
	}
	writer := issueAs(t, root, token, "wren", "--principal", "wren")
	grantRole(t, root, token, "wren", "author")
	if _, _, code := cliRun(t, root, writer, "memberdata", "import", "repairs", file, "--owner", bo, "--map", "Job=what"); code != 3 {
		t.Errorf("somebody who may not grant brought records in: %d", code)
	}
	if o, e, code := cliRun(t, root, token, "--json", "memberdata", "import", "repairs", file, "--owner", "bo lind", "--map", "Job=what"); code != 0 {
		t.Fatalf("%d %s", code, e)
	} else {
		var got struct{ Imported importedRecords }
		if err := json.Unmarshal([]byte(o), &got); err != nil || got.Imported.New != 2 || got.Imported.People != 1 {
			t.Errorf("it says %s (%v)", o, err)
		}
	}
	// Two rows alike are two jobs.
	if recs := repairsKept(t, root); len(recs) != 2 || recs[0].Owner != bo || recs[1].Owner != bo {
		t.Errorf("what was added: %+v", recs)
	}
}

// The screen looks first through the same function, and staff read a file a
// record holds, and put one in, where the rules let them, on the record.
func TestStaffWorkWithTheFilesARecordHolds(t *testing.T) {
	root, token, ana, _ := withRepairs(t)
	h := memberRecordsHooks(root)
	owner := admin.Actor{Name: "owner", Role: auth.RoleAdmin, Scope: "/"}
	coll, people, err := h.People("repairs", owner)
	if err != nil || coll.Title != "Repairs" || strings.Join(people, ", ") != "Ana Reyes, Bo Lind, Sam" {
		t.Errorf("who there is: %+v %v %v", coll, people, err)
	}
	look, err := h.Bring("repairs", "jobs.csv", []byte(repairsCSV), admin.MemberBring{DryRun: true}, owner)
	if err != nil || look.New != 1 || len(look.Problems) != 4 || len(look.First) != 1 || look.First[0].OwnerName != "Ana Reyes" ||
		look.First[0].Shown[0].Value != "Gutter" || len(look.Fields) != 4 || len(repairsKept(t, root)) != 0 {
		t.Fatalf("the look: %+v %v", look, err)
	}

	st, err := openMemberData(root)
	if err != nil {
		t.Fatal(err)
	}
	set, _ := memberdata.Load(root)
	c, _ := set.Get("repairs")
	var pic bytes.Buffer
	if err := jpeg.Encode(&pic, image.NewGray(image.Rect(0, 0, 900, 600)), nil); err != nil {
		t.Fatal(err)
	}
	taken, err := c.Take([]string{"what", "photo"}, memberdata.Sent{Values: map[string]string{"what": "Gutter"},
		Files: map[string]form.Upload{"photo": {Name: "gutter.jpg", Data: pic.Bytes()}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := st.Add(c, ana, taken)
	if err != nil {
		t.Fatal(err)
	}
	grantRole(t, root, token, "desk", "author")
	grantRole(t, root, token, "reader", "reader")
	desk, reader := admin.Actor{Name: "desk", Role: auth.RoleAuthor, Scope: "/"}, admin.Actor{Name: "reader", Role: auth.RoleReader, Scope: "/"}
	_, shown, err := h.Record("repairs", rec.ID, desk)
	if err != nil || shown.Shown[1].File == nil || shown.Shown[1].File.Name != "gutter.jpg" {
		t.Fatalf("the record: %+v %v", shown, err)
	}
	if _, data, err := h.File("repairs", rec.ID, "photo", true, desk); err != nil || len(data) == 0 {
		t.Errorf("the picture: %d bytes, %v", len(data), err)
	}
	if l := logged(t, root, "memberdata.file.read"); len(l) != 1 || l[0].Detail["field"] != "photo" || l[0].Detail["id"] != rec.ID {
		t.Errorf("reading it is on the record as %+v", l)
	}
	if _, _, err := h.File("repairs", rec.ID, "photo", false, reader); err == nil {
		t.Error("a reader of the site read a picture in somebody's record")
	}
	if _, _, err := h.File("repairs", rec.ID, "invoice", false, desk); !errors.Is(err, memberdata.ErrNotFound) {
		t.Errorf("a file that is not there: %v", err)
	}

	paper := form.Upload{Name: "invoice 7.pdf", Data: []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\ntrailer\n<< /Root 1 0 R >>\n%%EOF\n")}
	if _, err := h.Decide("repairs", rec.ID, memberdata.Sent{Files: map[string]form.Upload{"photo": {Name: "x.jpg", Data: pic.Bytes()}}}, desk); err == nil {
		t.Error("staff put another picture in what only its owner writes")
	}
	named, err := h.Decide("repairs", rec.ID, memberdata.Sent{Values: map[string]string{"state": "Booked"}, Files: map[string]form.Upload{"invoice": paper}}, desk)
	if err != nil || strings.Join(named, ",") != "state,invoice" {
		t.Fatalf("putting an invoice in: %v %v", named, err)
	}
	if k, data, err := h.File("repairs", rec.ID, "invoice", false, desk); err != nil || !bytes.Equal(data, paper.Data) || k.SaveAs() != "invoice 7.pdf" {
		t.Errorf("the invoice: %+v %v", k, err)
	}
	// The rule is asked each time: once staff may not read the picture, its
	// address has nothing at it.
	open := c.Rules
	c.Rules = slices.Clone(open)
	c.Rules[3].Fields = []string{"what", "state", "invoice"}
	if err := memberdata.Save(root, set); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.File("repairs", rec.ID, "photo", false, desk); !errors.Is(err, memberdata.ErrNotFound) {
		t.Errorf("staff read a picture the rules no longer show them: %v", err)
	}
	c.Rules = open
	if err := memberdata.Save(root, set); err != nil {
		t.Fatal(err)
	}
	if named, err = h.Decide("repairs", rec.ID, memberdata.Sent{Values: map[string]string{"invoice": ""}}, desk); err != nil || strings.Join(named, ",") != "invoice" {
		t.Errorf("taking it away: %v %v", named, err)
	}
	got := repairsKept(t, root)
	if len(got) != 1 || len(got[0].Files) != 1 || got[0].Values["state"] != "Booked" {
		t.Errorf("what is kept: %+v", got)
	}
}

// What a person's export says of a record says what is in its files.
func TestAnExportCarriesTheFilesInAPersonsRecords(t *testing.T) {
	root, token, ana, _ := withRepairs(t)
	st, err := openMemberData(root)
	if err != nil {
		t.Fatal(err)
	}
	set, _ := memberdata.Load(root)
	c, _ := set.Get("repairs")
	data := []byte("%PDF-1.4 an invoice")
	k := memberdata.Kept{FileRef: form.FileRef{Field: "invoice", Name: "invoice.pdf", Format: "pdf"}.Of(data)}
	if _, err := st.Add(c, ana, memberdata.Taken{Values: map[string]string{"what": "Gutter", "cost": "10", "invoice": "invoice.pdf"},
		Files: map[string]memberdata.File{"invoice": {Kept: k, Data: data}}}); err != nil {
		t.Fatal(err)
	}
	if _, e, code := cliRun(t, root, token, "person", "link", "ana@example.org", "--member", ana); code != 0 {
		t.Fatalf("person link: %s", e)
	}
	file := filepath.Join(t.TempDir(), "ana.json")
	if _, e, code := cliRun(t, root, token, "person", "export", "ana@example.org", "-o", file); code != 0 {
		t.Fatalf("person export: %d %s", code, e)
	}
	out, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	o := string(out)
	if !strings.Contains(o, base64.StdEncoding.EncodeToString(data)) || !strings.Contains(o, k.SHA256) {
		t.Errorf("the export does not carry the file:\n%s", firstLines(o, 60))
	}
	if !strings.Contains(o, `"taxed": "12"`) {
		t.Errorf("the export does not carry what is worked out:\n%s", firstLines(o, 60))
	}
}

// xlsxOf is a workbook of one sheet, each cell as its XML after `<c r="A1"`.
func xlsxOf(t *testing.T, rows [][]string) []byte {
	t.Helper()
	const main, rels = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"`, `http://schemas.openxmlformats.org/officeDocument/2006/relationships`
	var data strings.Builder
	for i, row := range rows {
		fmt.Fprintf(&data, `<row r="%d">`, i+1)
		for j, cell := range row {
			fmt.Fprintf(&data, `<c r="%c%d"%s</c>`, 'A'+j, i+1, cell)
		}
		data.WriteString(`</row>`)
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for name, body := range map[string]string{
		"[Content_Types].xml": `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`,
		"xl/workbook.xml":     `<workbook ` + main + ` xmlns:r="` + rels + `"><sheets><sheet name="Jobs" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="` +
			rels + `/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/worksheets/sheet1.xml": `<worksheet ` + main + `><sheetData>` + data.String() + `</sheetData></worksheet>`,
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func says(words string) string { return ` t="inlineStr"><is><t>` + words + `</t></is>` }

// An Excel workbook comes in as its CSV would, for an app's records and a
// site's alike: a formula is what it came to, and words that look like one
// are words. Two at once add its rows once.
func TestAWorkbookComesInAsRecords(t *testing.T) {
	root, _, ana, bo := withRepairs(t)
	const formula = "=cmd|' /C calc'!A0"
	body := xlsxOf(t, [][]string{{says("What needs doing"), says("Cost"), says("Account")},
		{` t="str"><f>HYPERLINK("http://x.example/","Gutter")</f><v>Gutter</v>`, `><f>[1]Prices!A1</f><v>12.5</v>`, says("Ana Reyes")},
		{says(formula), `><f>1+1</f>`, says(bo)}})
	owner := asAdmin("owner")
	var wg sync.WaitGroup
	added := make([]int, 2)
	for i := range added {
		wg.Go(func() {
			b, err := importMembersRecords(root, "repairs", "jobs.xlsx", body, importOptions{}, owner)
			if err != nil {
				t.Errorf("bringing it in: %v", err)
				return
			}
			if added[i] = b.New; b.New+b.There != 2 {
				t.Errorf("it says %+v", b)
			}
		})
	}
	wg.Wait()
	recs := repairsKept(t, root)
	if added[0]+added[1] != 2 || len(recs) != 2 {
		t.Fatalf("two at once added %v, and %d are kept", added, len(recs))
	}
	if recs[0].Owner != ana || recs[0].Values["what"] != "Gutter" || recs[0].Values["cost"] != "12.5" ||
		recs[1].Owner != bo || recs[1].Values["what"] != formula || recs[1].Values["cost"] != "" {
		t.Errorf("what was added: %+v", recs)
	}

	site, _ := siteStore(t)
	if err := eventsCmd(site, []string{"setup"}, asAdmin("dana")); err != nil {
		t.Fatal(err)
	}
	b, err := bringFile(context.Background(), site, "events", "events.xlsx",
		xlsxOf(t, [][]string{{says("Title"), says("Date")}, {says("Rye night"), says("14/11/2099")}}), bringOptions{}, asAdmin("dana"))
	if err != nil || b.New != 1 {
		t.Fatalf("a site's own records from a workbook: %+v %v", b, err)
	}
	if r := bySlug(draftRecords(t, site, "events"))["rye-night"]; r.Fields["date"] != "2099-11-14" {
		t.Errorf("the event is %+v", r.Fields)
	}
}

// More rows than there is room for are refused before any is added, and as
// many as there is room for are looked at in a moment.
func TestTenThousandRowsAreLookedAt(t *testing.T) {
	root, _, _, _ := withRepairs(t)
	var file strings.Builder
	file.WriteString("What needs doing,Cost\n")
	for i := range memberdata.MaxBrought {
		fmt.Fprintf(&file, "Job %d,%d\n", i, i)
	}
	opts := importOptions{owner: "Bo Lind", dryRun: true}
	start := time.Now()
	b, err := importMembersRecords(root, "repairs", "jobs.csv", []byte(file.String()), opts, asAdmin("owner"))
	if err != nil || b.New != memberdata.MaxBrought || len(b.Problems) != 0 {
		t.Fatalf("a look at %d rows: %v", memberdata.MaxBrought, err)
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("it took %s", took)
	}
	file.WriteString("One more,1\n")
	opts.dryRun = false
	if _, err = importMembersRecords(root, "repairs", "jobs.csv", []byte(file.String()), opts, asAdmin("owner")); err == nil ||
		!strings.Contains(err.Error(), "this would add 10001 records, and Repairs has room for 10000 more") {
		t.Errorf("one row too many: %v", err)
	}
	if n := len(repairsKept(t, root)); n != 0 {
		t.Errorf("%d were added all the same", n)
	}
}
