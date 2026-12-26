// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"maps"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/a11y"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/memberdata"
)

// wireMemberFiles gives the claims a picture and a paper, and the screen
// that brings more in. brought is each spreadsheet it was asked about.
func wireMemberFiles(k *keptForMembers, srv *Server) (brought *[]MemberBring) {
	brought = &[]MemberBring{}
	kept := func(field, name, format string) *memberdata.Kept {
		return &memberdata.Kept{FileRef: form.FileRef{Field: field, Name: name, Format: format}.Of([]byte(field))}
	}
	pic, paper := kept("photo", "gutter.jpg", "jpeg"), kept("invoice", "a \"b\"\r\nX: y.pdf", "pdf")
	r := &k.records[0]
	r.Shown = append(r.Shown, MemberField{Name: "photo", Label: "Picture", Kind: "file", Value: pic.Name, File: pic, Href: memberFileHref("claims", r.ID, "photo")},
		MemberField{Name: "invoice", Label: "Invoice", Kind: "file", Value: paper.Name, File: paper, Href: memberFileHref("claims", r.ID, "invoice")})
	r.Ask = append(r.Ask, MemberField{Name: "invoice", Label: "Invoice", Kind: "file", File: paper, Accept: "application/pdf", Takes: "A PDF, up to 10 MB"})
	srv.MemberRecords.File = func(name, id, field string, small bool, by Actor) (memberdata.Kept, []byte, error) {
		k.asked = append(k.asked, "file "+name+" "+id+" "+field)
		for _, f := range []*memberdata.Kept{pic, paper} {
			if f.Field == field && id == r.ID {
				return *f, []byte(field), nil
			}
		}
		return memberdata.Kept{}, nil, memberdata.ErrNotFound
	}
	srv.MemberRecords.People = func(name string, by Actor) (MemberCollection, []string, error) {
		return *k.coll, []string{"Ada Lovelace", "Bo <b>"}, k.refuse
	}
	k.coll.Last.ID, k.coll.Last.When, k.coll.Last.Left = strings.Repeat("b", 32), r.Created, 40
	srv.MemberRecords.UndoBring = func(name, id string, by Actor) error {
		k.asked = append(k.asked, "undo "+name+" "+id)
		return nil
	}
	srv.MemberRecords.Bring = func(name, file string, body []byte, opts MemberBring, by Actor) (*MemberBrought, error) {
		*brought = append(*brought, opts)
		if bytes.Contains(body, []byte("nobody")) {
			return &MemberBrought{Rows: 1}, errors.New("say whose these records are")
		}
		out := &MemberBrought{Rows: 3, New: 1, There: 1, People: 1, SeenBy: "Anybody signed in sees it.",
			Fields:  []MemberField{{Name: "subject", Label: "What it is about", Kind: "line"}},
			Columns: []MemberColumn{{Heading: "What it is about", Field: "subject"}, {Heading: "Colour <i>", Note: "no field is called that"}},
			First: []MemberRecord{{ID: "2", OwnerName: "Ada Lovelace",
				Shown: []MemberField{{Name: "subject", Label: "What it is about", Kind: "line", Value: `=HYPERLINK("http://x.example","<img src=x>")`}}}}}
		if !opts.SkipBad {
			out.Problems = []string{`line 3: Cost: "lots" is not a number`}
		}
		return out, nil
	}
	return brought
}

// sendSheet sends a form with one file in it, as a browser does.
func sendSheet(t *testing.T, srv *Server, path, token, field, name, body string, values url.Values) *httptest.ResponseRecorder {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for k, vs := range values {
		for _, v := range vs {
			_ = mw.WriteField(k, v)
		}
	}
	if body != "" {
		f, err := mw.CreateFormFile(field, name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(body))
	}
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, path, &b)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	return w
}

// Staff see a record's picture and take its papers away as files, each
// served as what it is and kept by nothing on the way.
func TestStaffReadTheFilesARecordHolds(t *testing.T) {
	srv, token := setup(t)
	k := wireMemberRecords(srv)
	wireMemberFiles(k, srv)
	id := k.records[0].ID
	path := "/member-records/in/claims/" + id
	page := get(t, srv, path, token).Body.String()
	for _, want := range []string{`<img `, "/member-records/file?collection=claims", `type="file"`, `accept="application/pdf"`, "A PDF, up to 10 MB", `enctype="multipart/form-data"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the record's page lacks %s", want)
		}
	}
	for _, f := range a11y.Check(path, page).Findings {
		if f.Severity == a11y.Blocking {
			t.Errorf("%s (%s): %s", f.Rule, f.Criterion, f.Detail)
		}
	}
	for field, want := range map[string][2]string{"photo": {"image/jpeg", "inline; filename=gutter.jpg"}, "invoice": {"application/pdf", "attachment; "}} {
		w := get(t, srv, memberFileHref("claims", id, field), token)
		h := w.Header()
		if w.Code != http.StatusOK || w.Body.String() != field || h.Get("Content-Type") != want[0] || !strings.HasPrefix(h.Get("Content-Disposition"), want[1]) ||
			h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Cache-Control") != "no-store" || h.Get("Content-Security-Policy") != "default-src 'none'; sandbox" ||
			strings.ContainsAny(h.Get("Content-Disposition"), "\r\n") || h.Get("X") != "" {
			t.Errorf("%s: %d %v", field, w.Code, h)
		}
	}
	if w := get(t, srv, memberFileHref("claims", id, "nothing"), token); w.Code != http.StatusNotFound {
		t.Errorf("a file that is not there: %d", w.Code)
	}
	w := sendSheet(t, srv, "/member-records/decide", token, "f.invoice", "invoice 7.pdf", "%PDF-1.4", url.Values{"collection": {"claims"}, "id": {id}, "files": {"invoice"}})
	if w.Code != http.StatusSeeOther || !k.did("decide claims "+id+" invoice holds 8 bytes") {
		t.Errorf("putting a paper in: %d %v", w.Code, k.asked)
	}
}

// The screen says what a spreadsheet would do before it does it, column by
// column and with what is wrong, and adds it only when asked to.
func TestBringingASpreadsheetInAsksFirst(t *testing.T) {
	srv, token := setup(t)
	k := wireMemberRecords(srv)
	brought := wireMemberFiles(k, srv)
	const path = "/member-records/import"
	list := get(t, srv, "/member-records/in/claims", token).Body.String()
	if !strings.Contains(list, path+"?collection=claims") || !strings.Contains(list, "40 records came from a spreadsheet on ") || !strings.Contains(list, "Undo takes all 40 away") {
		t.Error("the list does not lead to it, or to undoing the last")
	}
	check := func(what, page string) {
		t.Helper()
		for _, f := range a11y.Check(what, page).Findings {
			if f.Severity == a11y.Blocking {
				t.Errorf("%s: %s (%s): %s", what, f.Rule, f.Criterion, f.Detail)
			}
		}
		for _, no := range []string{"<img src=x", "<i>", "<b>"} {
			if strings.Contains(page, no) {
				t.Errorf("%s holds %s as it was sent", what, no)
			}
		}
	}
	page := get(t, srv, path+"?collection=claims", token).Body.String()
	check("the screen", page)
	if !strings.Contains(page, "See what would be added") || strings.Contains(page, `value="add"`) || len(*brought) != 0 {
		t.Error("it offers to add what nobody has sent")
	}

	const sheet = "What it is about,Colour <i>\nGutter,red\n"
	w := sendSheet(t, srv, path, token, "file", "../jobs<i>.csv", sheet, url.Values{"collection": {"claims"}, "do": {"look"}, "owner": {" Ada "}, "dates": {"nonsense"}})
	page = w.Body.String()
	check("the look", page)
	for _, want := range []string{"Nothing is added yet", "1 record", "1 row says", "Line 3: Cost:", "No field is called that.", `value="rest"`,
		"=HYPERLINK(&#34;http://x.example&#34;", `name="kept" value="` + base64.StdEncoding.EncodeToString([]byte(sheet)), "Anybody signed in sees it."} {
		if !strings.Contains(html.UnescapeString(page), html.UnescapeString(want)) {
			t.Errorf("the look does not say %q", want)
		}
	}
	if w.Code != http.StatusOK || len(*brought) != 1 || !(*brought)[0].DryRun || (*brought)[0].Owner != "Ada" || (*brought)[0].Dates != "" {
		t.Fatalf("the look: %d %+v", w.Code, *brought)
	}

	// The answer brings the file back with it, how it was read and the word
	// for both. With any of them changed since, it is looked at again.
	_, saw, _ := strings.Cut(page, `name="saw" value="`)
	saw, _, _ = strings.Cut(saw, `"`)
	answer := func(changed url.Values) url.Values {
		v := url.Values{"collection": {"claims"}, "do": {"rest"}, "name": {"jobs.csv"}, "kept": {base64.StdEncoding.EncodeToString([]byte(sheet))}, "owner": {"Ada"},
			"saw": {saw}, "head.0": {"What it is about"}, "fills.0": {"subject"}, "head.1": {"Colour <i>"}, "fills.1": {""}}
		maps.Copy(v, changed)
		return v
	}
	for what, changed := range map[string]url.Values{"a column": {"fills.1": {"account"}}, "whose": {"owner": {"Bo"}}, "the dates": {"dates": {"mdy"}},
		"the file": {"kept": {base64.StdEncoding.EncodeToString([]byte("What it is about\nDoor\n"))}}, "nothing seen": {"saw": {""}}} {
		*brought = nil
		w = sendSheet(t, srv, path, token, "", "", "", answer(changed))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "look again first") || len(*brought) != 1 || !(*brought)[0].DryRun {
			t.Errorf("%s changed since the look: %d %+v", what, w.Code, *brought)
		}
	}
	// A browser writes a line break its own way, and it is the same heading.
	was, now := MemberBring{}, MemberBring{}
	was.fill("What it\nis about", "subject")
	now.fill("What it\r\nis about", "subject")
	if was.saw(nil) != now.saw(nil) {
		t.Error("a heading on two lines is another one when it comes back")
	}
	*brought = nil
	w = sendSheet(t, srv, path, token, "", "", "", answer(nil))
	if w.Code != http.StatusSeeOther || !strings.HasSuffix(w.Header().Get("Location"), "/member-records/in/claims?said=brought") || len(*brought) != 1 {
		t.Fatalf("adding the rest: %d %s", w.Code, w.Header().Get("Location"))
	}
	if b := (*brought)[0]; b.DryRun || !b.SkipBad || fmt.Sprint(b.Map) != fmt.Sprint(map[string]string{"What it is about": "subject", "Colour <i>": ""}) {
		t.Errorf("it was asked for %+v", b)
	}

	// Undone from the list, in one press, and the file is not asked for.
	last := k.coll.Last.ID
	w = sendSheet(t, srv, path, token, "", "", "", url.Values{"collection": {"claims"}, "undo": {last}})
	if w.Code != http.StatusSeeOther || !strings.HasSuffix(w.Header().Get("Location"), "?said=undone") || !k.did("undo claims "+last) || len(*brought) != 1 {
		t.Errorf("undoing it: %d %v", w.Code, k.asked)
	}

	// What is refused says why and adds nothing.
	for what, x := range map[string]struct {
		body string
		says string
	}{"nothing chosen": {"", "Choose a file to bring in."}, "too large": {strings.Repeat("x", MaxMemberSheet+1), "larger than 4 MB"},
		"nobody's": {"nobody", "Say whose these records are."}} {
		w := sendSheet(t, srv, path, token, "file", "jobs.csv", x.body, url.Values{"collection": {"claims"}, "do": {"add"}})
		if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), x.says) {
			t.Errorf("%s: %d, and it does not say %q", what, w.Code, x.says)
		}
		check(what, w.Body.String())
	}
}

// A file is read by whoever works on that data, and a spreadsheet brought
// in, in other people's names, by whoever may grant on it.
func TestWhoReadsFilesAndBringsRecordsIn(t *testing.T) {
	const path = "/member-records/import?collection=claims"
	id := aClaim(2, "", "").ID
	photo := memberFileHref("claims", id, "photo")
	const file = "a,b\n1,2\n"
	bring := func(srv *Server, token string) int {
		return sendSheet(t, srv, "/member-records/import", token, "file", "jobs.csv", file,
			url.Values{"collection": {"claims"}, "do": {"rest"}, "saw": {MemberBring{}.saw([]byte(file))}}).Code
	}
	claims := auth.DataResource("claims")
	for _, x := range []struct {
		who           string
		limits        auth.Scope
		binding       auth.Binding
		reads, brings bool
	}{
		{"a reader of the site", auth.Scope{}, auth.Binding{Role: auth.RoleReader, Resource: "/"}, false, false},
		{"somebody who works on claims", auth.Scope{}, auth.Binding{Role: auth.RoleAuthor, Resource: claims}, true, false},
		{"somebody who works on refunds", auth.Scope{}, auth.Binding{Role: auth.RoleAdmin, Resource: auth.DataResource("refunds")}, false, false},
		{"whoever runs the claims", auth.Scope{}, auth.Binding{Role: auth.RoleAdmin, Resource: claims}, true, true},
	} {
		srv, token, k := memberWorker(t, x.limits, x.binding)
		brought := wireMemberFiles(k, srv)
		if got := get(t, srv, photo, token).Code == http.StatusOK; got != x.reads || k.did("file") != x.reads {
			t.Errorf("%s reads the picture: %v", x.who, got)
		}
		if got := get(t, srv, path, token).Code == http.StatusOK; got != x.brings {
			t.Errorf("%s opens the screen: %v", x.who, got)
		}
		if got := bring(srv, token) == http.StatusSeeOther; got != x.brings || len(*brought) > 0 != x.brings {
			t.Errorf("%s brought records in: %v", x.who, got)
		}
		sendSheet(t, srv, "/member-records/import", token, "", "", "", url.Values{"collection": {"claims"}, "undo": {k.coll.Last.ID}})
		if k.did("undo") != x.brings {
			t.Errorf("%s undid a spreadsheet: %v", x.who, !x.brings)
		}
	}
	srv, token, k := memberWorker(t, auth.Scope{ReadOnly: true}, auth.Binding{Role: auth.RoleAdmin, Resource: "/"})
	if brought := wireMemberFiles(k, srv); bring(srv, token) == http.StatusSeeOther || len(*brought) != 0 {
		t.Error("a read-only session brought records in")
	}
	if w := get(t, srv, photo, ""); w.Code == http.StatusOK || k.did("file") {
		t.Errorf("somebody signed out read a picture: %d", w.Code)
	}
}
