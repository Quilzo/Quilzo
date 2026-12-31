// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"bytes"
	"image"
	"image/png"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/render"
)

// repairs is what a trade's people report: everybody signed in sees a
// repair and its picture, and the invoice is between whoever wrote it and
// the staff.
func repairs() memberdata.Collection {
	owner := []string{"photo", "what", "invoice"}
	return memberdata.Collection{Name: "repairs", Title: "Repairs", Notice: "Your team sees what you add.",
		Purpose: "to plan the work", Basis: "contract", UntilErased: true,
		Fields: []form.Field{
			{Name: "photo", Label: "Picture", Kind: form.File, Accept: []string{"image"}},
			{Name: "what", Label: "What", Kind: form.Line, Required: true},
			{Name: "invoice", Label: "Invoice", Kind: form.File, Accept: []string{"document"}},
		},
		Rules: []memberdata.Rule{
			{Who: memberdata.Owner, May: memberdata.Read, Fields: owner},
			{Who: memberdata.Owner, May: memberdata.Create, Fields: owner},
			{Who: memberdata.Owner, May: memberdata.Change, Fields: owner},
			{Who: memberdata.Owner, May: memberdata.Delete},
			{Who: memberdata.Member, May: memberdata.Read, Fields: []string{"photo", "what"}},
		}}
}

var invoice = []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\ntrailer\n<< /Root 1 0 R >>\n%%EOF\n")

func picture(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func repairSite(t *testing.T, view string) (*Site, *memberdata.Store, *visitor, *visitor) {
	t.Helper()
	_, members := memberSite(t, "open")
	st := published(t, map[string]any{
		"index": map[string]any{"title": "Home"},
		"jobs": map[string]any{"title": "Jobs", "sections": []any{
			map[string]any{"app_data": map[string]any{"name": "repairs", "view": view}}}},
	})
	st.Layouts = render.OneLayout(appLayout)
	st.Members = &Members{Store: members, Mode: "open", Party: memberSiteParty}
	store, err := memberdata.Open(filepath.Join(t.TempDir(), "memberdata"))
	if err != nil {
		t.Fatal(err)
	}
	set := &memberdata.Set{Collections: []memberdata.Collection{repairs()}}
	if err := set.Collections[0].Validate(); err != nil {
		t.Fatal(err)
	}
	st.MemberData = &MemberData{Set: func() (*memberdata.Set, error) { return set, nil }, Store: store}
	ana, bo := &visitor{t: t, st: st, site: "same-origin"}, &visitor{t: t, st: st, site: "same-origin"}
	for v, name := range map[*visitor]string{ana: "Ana", bo: "Bo"} {
		if w, out := signUp(t, v, newDevice(t), name, ""); w.Code != 200 {
			t.Fatalf("%s signs up: %d %v", name, w.Code, out)
		}
	}
	return st, store, ana, bo
}

// sendFiles sends a form with files in it, as a browser does.
func sendFiles(v *visitor, action string, values url.Values, files map[string][]byte) *httptest.ResponseRecorder {
	v.t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for k := range values {
		_ = mw.WriteField(k, values.Get(k))
	}
	for f, data := range files {
		part, err := mw.CreateFormFile(f, "a “"+f+"” of it.png")
		if err != nil {
			v.t.Fatal(err)
		}
		_, _ = part.Write(data)
	}
	_ = mw.Close()
	return v.do(http.MethodPost, action, b.Bytes(), mw.FormDataContentType())
}

func fromJobs(values url.Values) url.Values {
	values.Set(AppPage, "jobs")
	values.Set(AppKey, "repairs")
	return values
}

var reFileAt = regexp.MustCompile(`/app/repairs/[0-9a-f]{32}/[a-z]+\?v=[0-9a-f]{12}(&amp;small=1)?`)

func fileAt(t *testing.T, page, field string, small bool) string {
	t.Helper()
	for _, at := range reFileAt.FindAllString(page, -1) {
		if strings.Contains(at, "/"+field+"?") && strings.HasSuffix(at, "small=1") == small {
			return strings.ReplaceAll(at, "&amp;", "&")
		}
	}
	t.Fatalf("no address of a %s (small: %v) in:\n%s", field, small, page)
	return ""
}

// A file is read by whoever its field is shown to and by nobody else, at an
// address no cache keeps, and is gone with its record.
func TestAFileIsReadByWhoeverItsFieldIsShownTo(t *testing.T) {
	st, store, ana, bo := repairSite(t, "cards")
	page := ana.do(http.MethodGet, "/jobs", nil, "").Body.String()
	holdsAll(t, "the page", page, `enctype="multipart/form-data"`, `type="file" accept="image/*"`, "A picture, up to 10 MB")
	w := sendFiles(ana, "/app/repairs", fromJobs(url.Values{"what": {"Gutter"}}),
		map[string][]byte{"photo": picture(t, 900, 600), "invoice": invoice})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("sending it: %d %s", w.Code, w.Body)
	}
	mine := ana.do(http.MethodGet, "/jobs", nil, "").Body.String()
	pic, small, paper := "", fileAt(t, mine, "photo", true), fileAt(t, mine, "invoice", false)
	recs, _ := store.All("repairs")
	if len(recs) != 1 {
		t.Fatalf("%d records", len(recs))
	}
	pic = fileAt(t, ana.do(http.MethodGet, "/jobs?repairs="+recs[0].ID, nil, "").Body.String(), "photo", false)
	holdsAll(t, "the card", mine, ">Gutter</a>", `alt="Picture"`)

	got := ana.do(http.MethodGet, pic, nil, "")
	if got.Code != 200 || got.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("Ana's picture: %d %v", got.Code, got.Header())
	}
	for h, want := range map[string]string{"Cache-Control": "no-store", "X-Content-Type-Options": "nosniff",
		"Content-Security-Policy": "default-src 'none'; sandbox", "Cross-Origin-Resource-Policy": "same-origin"} {
		if got.Header().Get(h) != want {
			t.Errorf("a picture's %s is %q", h, got.Header().Get(h))
		}
	}
	if d := got.Header().Get("Content-Disposition"); !strings.HasPrefix(d, "inline") {
		t.Errorf("a picture is sent as %q", d)
	}
	if cfg, _, err := image.DecodeConfig(ana.do(http.MethodGet, small, nil, "").Body); err != nil || cfg.Width != memberdata.SmallSide {
		t.Errorf("the small one is %d wide: %v", cfg.Width, err)
	}
	got = ana.do(http.MethodGet, paper, nil, "")
	if body, _ := io.ReadAll(got.Body); !bytes.Equal(body, invoice) || !strings.HasPrefix(got.Header().Get("Content-Disposition"), "attachment") {
		t.Errorf("the invoice came as %v", got.Header())
	}

	// Bo is shown the picture and not the invoice, on the page and by its
	// address alike, and somebody signed out neither.
	theirs := bo.do(http.MethodGet, "/jobs", nil, "").Body.String()
	holdsAll(t, "Bo's page", theirs, "/photo?")
	holdsNone(t, "Bo's page", theirs, "/invoice?", "Invoice:")
	nobody := &visitor{t: t, st: st, site: "same-origin"}
	gone := bo.do(http.MethodGet, "/app/repairs/"+strings.Repeat("0", 32)+"/photo", nil, "")
	for _, x := range []struct {
		who  string
		v    *visitor
		at   string
		want int
	}{
		{"Bo, the picture", bo, pic, 200}, {"Bo, the invoice", bo, paper, 404},
		{"Bo, the invoice with no version", bo, strings.SplitN(paper, "?", 2)[0], 404},
		{"nobody, the picture", nobody, pic, 404}, {"nobody, the small one", nobody, small, 404}, {"nobody, the invoice", nobody, paper, 404},
		{"Ana, a field that is words", ana, strings.Replace(pic, "/photo?", "/what?", 1), 404},
	} {
		w := x.v.do(http.MethodGet, x.at, nil, "")
		if w.Code != x.want {
			t.Errorf("%s: %d, not %d", x.who, w.Code, x.want)
		}
		if w.Code == 404 && (w.Body.String() != gone.Body.String() || w.Header().Get("Cache-Control") != "no-store") {
			t.Errorf("%s is told more than that there is nothing there", x.who)
		}
	}

	// Deleted, and there is nothing at the address or on the disk.
	at := "/app/repairs/" + recs[0].ID
	if w := ana.form(at, fromJobs(url.Values{AppDo: {"delete"}})); w.Code != http.StatusSeeOther {
		t.Fatalf("deleting it: %d", w.Code)
	}
	if w := ana.do(http.MethodGet, pic, nil, ""); w.Code != 404 {
		t.Errorf("a deleted record's picture is still served: %d", w.Code)
	}
	if left, _ := filepath.Glob(filepath.Join(store.Dir, "repairs", "*", "*")); len(left) != 0 {
		t.Errorf("deleted, and these are left: %v", left)
	}
}

// What cannot be taken says why, keeps the words, and keeps no file; what is
// there already stays until another is put in its place or it is taken away.
func TestAFileIsChangedWithItsRecord(t *testing.T) {
	_, store, ana, _ := repairSite(t, "table")
	w := sendFiles(ana, "/app/repairs", fromJobs(url.Values{"what": {"A long story"}}), map[string][]byte{"photo": invoice})
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a paper for a picture: %d", w.Code)
	}
	holdsAll(t, "the answer", w.Body.String(), "takes a picture, and this is a PDF", "Choose the file again", `value="A long story"`)
	w = sendFiles(ana, "/app/repairs", fromJobs(url.Values{"what": {"x"}}), map[string][]byte{"photo": []byte("<html><script>alert(1)</script>")})
	holdsAll(t, "a page for a picture", w.Body.String(), "Picture takes a picture, and this file is not one. Choose the file again")
	w = sendFiles(ana, "/app/repairs", fromJobs(url.Values{"what": {"x"}}), map[string][]byte{"photo": make([]byte, form.MaxFileBytes+1)})
	holdsAll(t, "a file too big", w.Body.String(), "is over 10 MB")
	if n := len(must(store.All("repairs"))); n != 0 {
		t.Fatalf("%d records are kept of what was refused", n)
	}

	if w = sendFiles(ana, "/app/repairs", fromJobs(url.Values{"what": {"Gutter"}}), map[string][]byte{"photo": picture(t, 30, 20)}); w.Code != http.StatusSeeOther {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	rec := must(store.All("repairs"))[0]
	at := "/app/repairs/" + rec.ID
	// Each row begins with what the record is called, and so do the headings,
	// though the picture is asked for first.
	table := ana.do(http.MethodGet, "/jobs", nil, "").Body.String()
	holdsAll(t, "the table", table, `<thead><tr><th scope="col">What</th><th scope="col">Picture</th><th scope="col">Invoice</th>`, `data-app-go>Gutter</a></th><td><a `)
	one := ana.do(http.MethodGet, "/jobs?repairs="+rec.ID, nil, "").Body.String()
	holdsAll(t, "the record", one, "Take it away", "Choosing one puts it in place of this one", "/photo?")
	was := regexp.MustCompile(`name="app-was" value="([0-9a-f]+)"`).FindStringSubmatch(one)[1]
	if w = sendFiles(ana, at, fromJobs(url.Values{"what": {"Gutter, back"}, AppWas: {was}}), nil); w.Code != http.StatusSeeOther {
		t.Fatalf("changing a word: %d %s", w.Code, w.Body)
	}
	if rec = must(store.All("repairs"))[0]; len(rec.Files) != 1 || rec.Values["what"] != "Gutter, back" {
		t.Errorf("a change of words left %+v", rec)
	}
	// Another picture while this page was open: what is sent from it does
	// not go over the top.
	if w = sendFiles(ana, at, fromJobs(url.Values{"what": {"Gutter, back"}}), map[string][]byte{"photo": picture(t, 40, 20)}); w.Code != http.StatusSeeOther {
		t.Fatalf("another picture: %d", w.Code)
	}
	w = sendFiles(ana, at, fromJobs(url.Values{"what": {"Gutter, back"}, AppWas: {was}}), nil)
	holdsAll(t, "sent from the page as it was", w.Body.String(), "Somebody changed this while you were writing")
	if w = sendFiles(ana, at, fromJobs(url.Values{"what": {"Gutter"}, "photo-gone": {"yes"}}), nil); w.Code != http.StatusSeeOther {
		t.Fatalf("taking it away: %d", w.Code)
	}
	if rec = must(store.All("repairs"))[0]; len(rec.Files) != 0 {
		t.Errorf("taken away, and %+v is there", rec.Files)
	}
}

func must(recs []memberdata.Record, err error) []memberdata.Record {
	if err != nil {
		panic(err)
	}
	return recs
}

// The plain pages of a person's own records take and show files too.
func TestAPersonsOwnPagesTakeFiles(t *testing.T) {
	_, _, ana, bo := repairSite(t, "list")
	page := ana.do(http.MethodGet, "/my/repairs", nil, "").Body.String()
	holdsAll(t, "the page", page, `enctype="multipart/form-data"`, `type="file"`)
	stamp := regexp.MustCompile(`name="form_started" value="([^"]+)"`).FindStringSubmatch(page)[1]
	if w := sendFiles(ana, "/my/repairs", url.Values{"what": {"x"}, "form_started": {stamp}}, map[string][]byte{"photo": picture(t, 9, 9)}); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("sent the moment it was served: %d", w.Code)
	}
	w := sendFiles(ana, "/my/repairs", url.Values{"what": {"Gutter"}, "form_started": {earlier(ana, "/my/repairs")}},
		map[string][]byte{"photo": picture(t, 9, 9), "invoice": invoice})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	at := strings.SplitN(w.Header().Get("Location"), "?", 2)[0]
	one := ana.do(http.MethodGet, at, nil, "").Body.String()
	holdsAll(t, "the record", one, "/photo?", "/invoice?", "Take it away")
	if w := bo.do(http.MethodGet, fileAt(t, one, "invoice", false), nil, ""); w.Code != 404 {
		t.Errorf("Bo reads Ana's invoice: %d", w.Code)
	}
	holdsAll(t, "the list", ana.do(http.MethodGet, "/my/repairs", nil, "").Body.String(), ">Gutter</a>")
}

func TestAMadeUpRowHasAMadeUpPicture(t *testing.T) {
	st, _, _, _ := repairSite(t, "cards")
	for _, view := range []string{"cards", "table", "list"} {
		got := string(st.appDataSample(map[string]any{"name": "repairs", "view": view}, 1, "jobs", nil))
		holdsAll(t, view, got, `role="img" aria-label="Picture"`, "example.pdf", "What 1")
		holdsNone(t, view, got, `src="`, `href="/app/`)
	}
}

// earlier is a stamp of a page drawn ten seconds ago.
func earlier(v *visitor, what string) string {
	return form.Stamp(v.st.stampKey(), what, time.Now().Add(-10*time.Second))
}

// The rule is asked again each time a file is: hidden, waiting for somebody
// to look at it, or under other rules, its address answers as its record
// does.
func TestAFilesAddressAsksTheRuleEachTime(t *testing.T) {
	st, store, ana, bo := repairSite(t, "cards")
	nobody := &visitor{t: t, st: st, site: "same-origin"}
	if w := sendFiles(ana, "/app/repairs", fromJobs(url.Values{"what": {"Gutter"}}), map[string][]byte{"photo": picture(t, 900, 600)}); w.Code != http.StatusSeeOther {
		t.Fatalf("sending it: %d %s", w.Code, w.Body)
	}
	rec := must(store.All("repairs"))[0]
	pic := fileAt(t, ana.do(http.MethodGet, "/jobs?repairs="+rec.ID, nil, "").Body.String(), "photo", false)
	asked := func(when string, anas, bos, nobodys int) {
		t.Helper()
		for _, small := range []string{"", "&small=1"} {
			for _, x := range []struct {
				who  string
				v    *visitor
				want int
			}{{"Ana", ana, anas}, {"Bo", bo, bos}, {"nobody", nobody, nobodys}} {
				w := x.v.do(http.MethodGet, pic+small, nil, "")
				if w.Code != x.want || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("ETag")+w.Header().Get("Last-Modified") != "" {
					t.Errorf("%s: %s%s is told %d, not %d, with %v", when, x.who, small, w.Code, x.want, w.Header())
				}
			}
		}
	}
	asked("as sent", 200, 200, 404)

	// Another process hides it, as the admin does, and no look is waited for.
	desk, err := memberdata.Open(store.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := desk.Hold("repairs", rec.ID); err != nil {
		t.Fatal(err)
	}
	asked("hidden", 200, 404, 404)
	if _, err := desk.Let("repairs", rec.ID); err != nil {
		t.Fatal(err)
	}
	asked("shown again", 200, 200, 404)

	set, _ := st.MemberData.Set()
	c := &set.Collections[0]
	was := c.Rules
	c.Rules = append(was[:len(was):len(was)], memberdata.Rule{Who: memberdata.Anyone, May: memberdata.Read, Fields: []string{"what", "photo"}})
	asked("open to anybody since, and Ana was never told so", 200, 200, 404)
	c.Rules = was[:len(was)-1]
	asked("between Ana and the staff", 200, 404, 404)
	c.Rules = append(c.Rules[:len(c.Rules):len(c.Rules)], memberdata.Rule{Who: memberdata.Member, May: memberdata.Read, Fields: []string{"what"}})
	asked("the words alone", 200, 404, 404)
	c.Rules = was

	// Looked at first: what is sent while it waits is between them as well.
	c.Review = true
	if w := sendFiles(ana, "/app/repairs/"+rec.ID, fromJobs(url.Values{"what": {"Gutter"}}), map[string][]byte{"photo": picture(t, 800, 600)}); w.Code != http.StatusSeeOther {
		t.Fatalf("another picture: %d %s", w.Code, w.Body)
	}
	asked("waiting to be looked at", 200, 404, 404)
	if _, err := desk.Let("repairs", rec.ID); err != nil {
		t.Fatal(err)
	}
	asked("looked at", 200, 200, 404)

	if _, err := desk.Erase(must(desk.All("repairs"))); err != nil {
		t.Fatal(err)
	}
	asked("erased by the staff", 404, 404, 404)
}

// Whatever a file was called or has in it, its address says what it is, and
// the name is a name.
func TestAFileIsServedAsWhatItIs(t *testing.T) {
	_, store, ana, _ := repairSite(t, "cards")
	const page = "<html><script>alert(1)</script>"
	c := repairs()
	taken, err := c.Take([]string{"what", "photo", "invoice"}, memberdata.Sent{Values: map[string]string{"what": "<b>x</b>"},
		Files: map[string]form.Upload{
			"photo":   {Name: "../..\\up\r\nSet-Cookie: a=b\"; filename=\"<i>é.png", Data: append(picture(t, 9, 9), page...)},
			"invoice": {Name: "invoice.jpg", Data: invoice}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := store.Add(&c, ana.memberID(t), taken)
	if err != nil {
		t.Fatal(err)
	}
	one := ana.do(http.MethodGet, "/jobs?repairs="+rec.ID, nil, "").Body.String()
	holdsNone(t, "the page", one, "<i>", "<b>x", "Set-Cookie: a=b\"")
	got := ana.do(http.MethodGet, fileAt(t, one, "photo", false), nil, "")
	if got.Header().Get("Content-Type") != "image/png" || got.Header().Get("Set-Cookie") != "" || strings.Contains(got.Body.String(), "script") {
		t.Errorf("a picture that is a page is sent with %v", got.Header())
	}
	if how, with, err := mime.ParseMediaType(got.Header().Get("Content-Disposition")); err != nil || how != "inline" || len(with) != 1 ||
		strings.ContainsAny(with["filename"], "/\\\r\n") || !strings.HasSuffix(with["filename"], ".png") {
		t.Errorf("its name is sent as %q (%v)", got.Header().Get("Content-Disposition"), err)
	}
	got = ana.do(http.MethodGet, fileAt(t, one, "invoice", false), nil, "")
	if got.Header().Get("Content-Type") != "application/pdf" || got.Header().Get("Content-Disposition") != `attachment; filename=invoice.pdf` {
		t.Errorf("a PDF called a picture is sent with %v", got.Header())
	}
}
