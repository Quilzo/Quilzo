// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/mail"
)

// reviewRig is a site with one review link, kept in memory.
type reviewRig struct {
	st     *Site
	h      http.Handler
	link   ReviewLink
	secret string
	live   bool
	mailOn bool
	now    time.Time
	mu     sync.Mutex
	act    ReviewActivity
	mailed []mail.Message
	audits []string
}

const reviewSecret = "00112233445566778899aabbccddeeff"

// The page a link renders, as it would be published: two sections, the
// second with the site's own contact form.
const reviewHTML = `<!doctype html><html lang="en"><head><title>Offer</title></head><body class="b">` +
	`<section class="section"><h2>The offer</h2><p>Ten per cent off.</p></section>` +
	`<section class="section"><h2>Terms</h2><form class="stacked" method="post" action="/form/contact">` +
	`<input name="email"><button type="submit" formaction="/form/other">Send</button></form></section>` +
	`</body></html>`

func reviewSite(t *testing.T) *reviewRig {
	t.Helper()
	rig := &reviewRig{secret: reviewSecret, live: true, mailOn: true, now: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
	rig.link = ReviewLink{ID: "ffeeddccbbaa99887766554433221100", Pages: []string{"offer", "about"}, Commit: "c0ffee",
		For: "Ana Client", Email: "ana@client.example", FormKey: "a-key-of-the-links-own",
		Created: rig.now, Expires: rig.now.Add(7 * 24 * time.Hour)}
	st := published(t, map[string]any{"index": map[string]any{"title": "Home"}})
	st.Name = "Bakery"
	st.Review = &ReviewLinks{
		Open: func(secret string) (ReviewLink, bool) {
			if secret != rig.secret || !rig.live {
				return ReviewLink{}, false
			}
			return rig.link, true
		},
		Render: func(l ReviewLink, page string) (ReviewPage, bool) {
			return ReviewPage{HTML: reviewHTML, Sections: []ReviewSection{
				{Key: "1a2b3c4d", Label: "section 1, prose: The offer"},
				{Key: "n2", Label: "section 2, prose: Terms"},
			}}, true
		},
		Read: func(ReviewLink) (ReviewActivity, error) {
			rig.mu.Lock()
			defer rig.mu.Unlock()
			return rig.act, nil
		},
		Keep: func(_ ReviewLink, change func(*ReviewActivity) error) error {
			rig.mu.Lock()
			defer rig.mu.Unlock()
			return change(&rig.act)
		},
		Ready: func() bool { return rig.mailOn },
		Mail: func(m mail.Message) error {
			rig.mu.Lock()
			defer rig.mu.Unlock()
			rig.mailed = append(rig.mailed, m)
			return nil
		},
		Audit: func(action string, _ ReviewLink, _ string, ok bool, _ map[string]string) {
			rig.mu.Lock()
			defer rig.mu.Unlock()
			rig.audits = append(rig.audits, action+map[bool]string{true: " ok", false: " refused"}[ok])
		},
		Now: func() time.Time { return rig.now },
	}
	rig.st, rig.h = st, st.Handler()
	return rig
}

func (rig *reviewRig) get(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	rig.h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

// post sends a form as the review's own page would.
func (rig *reviewRig) post(t *testing.T, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	w := httptest.NewRecorder()
	rig.h.ServeHTTP(w, r)
	return w
}

var reviewTokenIn = regexp.MustCompile(`name="t" value="([0-9a-f]+)"`)

// token is the token the page's forms carry.
func (rig *reviewRig) token(t *testing.T) string {
	t.Helper()
	m := reviewTokenIn.FindStringSubmatch(rig.get(t, "/shared/"+rig.secret+"/offer").Body.String())
	if m == nil {
		t.Fatal("the page's forms carry no token")
	}
	return m[1]
}

func (rig *reviewRig) base() string { return "/shared/" + rig.secret + "/" }

// A review link serves the draft's pages marked not to be indexed, stored
// or referred onward, with a banner saying it is a draft, a note form
// where each section ends, and the verdict at the end.
func TestAReviewLinkServesTheDraftMarked(t *testing.T) {
	rig := reviewSite(t)
	w := rig.get(t, rig.base()+"offer")
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	for k, want := range map[string]string{"X-Robots-Tag": "noindex", "Cache-Control": "no-store", "Referrer-Policy": "no-referrer"} {
		if !strings.Contains(w.Header().Get(k), want) {
			t.Errorf("%s: %q", k, w.Header().Get(k))
		}
	}
	body := w.Body.String()
	for _, want := range []string{
		`<body class="b"><div role="note" class="shared-draft qz-review-banner">`,
		"A draft for review, not published.", "Made for Ana Client",
		"Ten per cent off.",
		`<div class="qz-review qz-review-note" id="qz-note-1a2b3c4d">`,
		`name="section" value="n2"`, `name="section" value="page"`,
		`action="` + rig.base() + `~note"`, `action="` + rig.base() + `~verdict"`,
		`value="approve"`, `value="changes"`, "a…@client.example",
		`<a href="` + rig.base() + `about">about</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the page does not have %q:\n%s", want, body)
		}
	}
	// The page is drawn as it would be published: its own sections, and no
	// other, and every note form after them, so nothing is numbered,
	// counted or laid out differently for the review.
	if n := strings.Count(body, `<section class="section">`); n != 2 {
		t.Errorf("the page has %d of its sections, not 2:\n%s", n, body)
	}
	terms := strings.Index(body, "<h2>Terms</h2>")
	for _, form := range []string{`id="qz-note-1a2b3c4d"`, `id="qz-note-n2"`} {
		if at := strings.Index(body, form); at < terms {
			t.Errorf("the note form %s is inside the page, not after it:\n%s", form, body)
		}
	}
	if strings.Contains(body, "<script") {
		t.Errorf("a review page carries a script:\n%s", body)
	}
	if strings.Count(body, "qz-review-banner\"") != 1 {
		t.Errorf("the banner is not there once:\n%s", body)
	}
	// The address without its slash goes to it, the link's own address to
	// its first page, and a page the link was not made for is not there.
	if w := rig.get(t, "/shared/"+rig.secret); w.Code != http.StatusSeeOther || w.Header().Get("Location") != rig.base() {
		t.Errorf("without the slash: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := rig.get(t, rig.base()); w.Code != http.StatusSeeOther || w.Header().Get("Location") != rig.base()+"offer" {
		t.Errorf("the link's own address: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := rig.get(t, rig.base()+"index"); w.Code != http.StatusNotFound {
		t.Errorf("a page the link was not made for answered %d", w.Code)
	}
}

// The site's own forms on a review page do nothing: each is sent to the
// link's inert address, which keeps nothing, with its fields disabled, and
// a button loses the address it named.
func TestAReviewLinksFormsAreInert(t *testing.T) {
	rig := reviewSite(t)
	body := rig.get(t, rig.base()+"offer").Body.String()
	if strings.Contains(body, "/form/contact") || strings.Contains(body, "/form/other") || strings.Contains(body, "formaction") {
		t.Fatalf("the site's form still goes where it went:\n%s", body)
	}
	if !strings.Contains(body, `<form action="`+rig.base()+`~inert" method="post" class="stacked"><fieldset class="qz-inert" disabled>`) ||
		!strings.Contains(body, `</button></fieldset></form>`) {
		t.Fatalf("the site's form is not made inert:\n%s", body)
	}
	w := rig.post(t, rig.base()+"~inert", url.Values{"email": {"x@example.com"}})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "do nothing") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if len(rig.act.Notes)+len(rig.act.Verdicts) != 0 || rig.act.Pending != nil || len(rig.mailed) != 0 {
		t.Fatalf("an inert form kept something: %+v %v", rig.act, rig.mailed)
	}
}

// A note is kept as it was typed, for its page and section, and shown
// escaped.
func TestAReviewNoteIsKeptAndEscaped(t *testing.T) {
	rig := reviewSite(t)
	tok := rig.token(t)
	typed := "<script>alert(1)</script>\r\nSay \"twenty\" & mean it."
	w := rig.post(t, rig.base()+"~note", url.Values{"t": {tok}, "page": {"offer"}, "section": {"1a2b3c4d"}, "text": {typed}})
	if w.Code != http.StatusSeeOther || !strings.Contains(w.Header().Get("Location"), "r=noted") {
		t.Fatalf("%d %q %s", w.Code, w.Header().Get("Location"), w.Body.String())
	}
	if len(rig.act.Notes) != 1 {
		t.Fatalf("%+v", rig.act)
	}
	n := rig.act.Notes[0]
	if n.Text != "<script>alert(1)</script>\nSay \"twenty\" & mean it." || n.Page != "offer" || n.Section != "1a2b3c4d" ||
		n.Label != "section 1, prose: The offer" || n.Name != "Ana Client" || n.Commit != "c0ffee" {
		t.Fatalf("%+v", n)
	}
	body := rig.get(t, rig.base()+"offer?r=noted").Body.String()
	if strings.Contains(body, "<script>alert") || !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;<br>Say &#34;twenty&#34; &amp; mean it.") {
		t.Fatalf("the note is not shown escaped:\n%s", body)
	}
	if !strings.Contains(body, "Your note is kept.") {
		t.Errorf("the page does not say the note is kept")
	}
	// A section the page does not have, an empty note and a long one keep
	// nothing.
	if w := rig.post(t, rig.base()+"~note", url.Values{"t": {tok}, "page": {"offer"}, "section": {"99999999"}, "text": {"x"}}); w.Code != http.StatusBadRequest {
		t.Errorf("a note on no section answered %d", w.Code)
	}
	if w := rig.post(t, rig.base()+"~note", url.Values{"t": {tok}, "page": {"offer"}, "section": {"page"}, "text": {"  \n "}}); !strings.Contains(w.Header().Get("Location"), "r=empty") {
		t.Errorf("an empty note: %q", w.Header().Get("Location"))
	}
	long := strings.Repeat("é", ReviewNoteMax+1)
	if w := rig.post(t, rig.base()+"~note", url.Values{"t": {tok}, "page": {"offer"}, "section": {"page"}, "text": {long}}); !strings.Contains(w.Header().Get("Location"), "r=long") {
		t.Errorf("a long note: %q", w.Header().Get("Location"))
	}
	if w := rig.post(t, rig.base()+"~note", url.Values{"t": {tok}, "page": {"index"}, "section": {"page"}, "text": {"x"}}); w.Code != http.StatusNotFound {
		t.Errorf("a note on a page the link was not made for answered %d", w.Code)
	}
	if len(rig.act.Notes) != 1 {
		t.Fatalf("a refused note was kept: %+v", rig.act.Notes)
	}
	if len(rig.audits) == 0 || rig.audits[0] != "review.link.note ok" {
		t.Errorf("the note is not in the audit log: %v", rig.audits)
	}
}

// A form without the link's own token, or sent from another site, is
// refused before anything in it is read.
func TestAReviewFormWithoutTheLinksTokenIsRefused(t *testing.T) {
	rig := reviewSite(t)
	tok := rig.token(t)
	note := url.Values{"page": {"offer"}, "section": {"page"}, "text": {"forged"}}
	if w := rig.post(t, rig.base()+"~note", note); w.Code != http.StatusForbidden {
		t.Errorf("no token: %d", w.Code)
	}
	note.Set("t", strings.Repeat("0", len(tok)))
	if w := rig.post(t, rig.base()+"~note", note); w.Code != http.StatusForbidden {
		t.Errorf("a wrong token: %d", w.Code)
	}
	note.Set("t", tok)
	r := httptest.NewRequest(http.MethodPost, rig.base()+"~note", strings.NewReader(note.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	w := httptest.NewRecorder()
	rig.h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("from another site: %d", w.Code)
	}
	verdict := url.Values{"t": {"nope"}, "page": {"offer"}, "verdict": {"approve"}, "name": {"Ana"}}
	if w := rig.post(t, rig.base()+"~verdict", verdict); w.Code != http.StatusForbidden {
		t.Errorf("a verdict with a wrong token: %d", w.Code)
	}
	if len(rig.act.Notes) != 0 || rig.act.Pending != nil || len(rig.mailed) != 0 {
		t.Fatalf("a refused form kept something: %+v %v", rig.act, rig.mailed)
	}
	if len(rig.audits) != 4 || rig.audits[0] != "review.link.note refused" {
		t.Errorf("the refusals are not in the audit log: %v", rig.audits)
	}
	// A page is never answered to a POST, nor a form to a GET.
	if w := rig.post(t, rig.base()+"offer", note); w.Code == http.StatusOK {
		t.Errorf("a POST to a page answered %d", w.Code)
	}
	if w := rig.get(t, rig.base()+"~note"); w.Code == http.StatusOK {
		t.Errorf("a GET of a form answered %d", w.Code)
	}
}

// A link that has expired or been revoked is the site's own 404, whatever
// is asked of it.
func TestAnEndedReviewLinkIsNotFound(t *testing.T) {
	rig := reviewSite(t)
	tok := rig.token(t)
	rig.live = false
	for _, path := range []string{rig.base() + "offer", rig.base(), "/shared/" + rig.secret} {
		if w := rig.get(t, path); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "Ten per cent") {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
	w := rig.post(t, rig.base()+"~note", url.Values{"t": {tok}, "page": {"offer"}, "section": {"page"}, "text": {"late"}})
	if w.Code != http.StatusNotFound || len(rig.act.Notes) != 0 {
		t.Errorf("a note on an ended link: %d %+v", w.Code, rig.act.Notes)
	}
	if w := rig.get(t, "/shared/ffffffffffffffffffffffffffffffff/offer"); w.Code != http.StatusNotFound {
		t.Errorf("a link nobody made: %d", w.Code)
	}
}

var reviewCodeIn = regexp.MustCompile(`code to confirm it is ([0-9]{6})`)

// verdict chooses a verdict and returns the code mailed for it.
func (rig *reviewRig) verdict(t *testing.T, tok, which string) string {
	t.Helper()
	before := len(rig.mailed)
	w := rig.post(t, rig.base()+"~verdict", url.Values{"t": {tok}, "page": {"offer"}, "verdict": {which},
		"name": {"Ana  Client\n"}, "note": {"Looks right."}})
	if w.Code != http.StatusSeeOther || !strings.Contains(w.Header().Get("Location"), "r=sent") {
		t.Fatalf("%d %q", w.Code, w.Header().Get("Location"))
	}
	if len(rig.mailed) != before+1 {
		t.Fatalf("no code was mailed: %v", rig.mailed)
	}
	m := rig.mailed[len(rig.mailed)-1]
	code := reviewCodeIn.FindStringSubmatch(m.Body)
	if m.To != "ana@client.example" || code == nil {
		t.Fatalf("%+v", m)
	}
	return code[1]
}

func (rig *reviewRig) confirm(t *testing.T, tok, code string) string {
	t.Helper()
	w := rig.post(t, rig.base()+"~confirm", url.Values{"t": {tok}, "page": {"offer"}, "code": {code}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	q, _ := url.Parse(w.Header().Get("Location"))
	return q.Query().Get("r")
}

func wrongCode(code string) string {
	if code == "000000" {
		return "000001"
	}
	return "000000"
}

// A verdict is recorded only once the code mailed to the link's address is
// typed back: a wrong code records nothing, the code is kept only as a
// digest, it expires, and it takes five tries.
func TestAReviewVerdictNeedsTheMailedCode(t *testing.T) {
	rig := reviewSite(t)
	tok := rig.token(t)
	code := rig.verdict(t, tok, "approve")
	if rig.act.Pending == nil || len(rig.act.Verdicts) != 0 {
		t.Fatalf("%+v", rig.act)
	}
	if strings.Contains(rig.act.Pending.Digest+rig.act.Pending.Salt, code) || rig.act.Pending.Digest == "" {
		t.Fatalf("the code is kept as it is: %+v", rig.act.Pending)
	}
	if body := rig.get(t, rig.base()+"offer").Body.String(); !strings.Contains(body, `action="`+rig.base()+`~confirm"`) ||
		!strings.Contains(body, `autocomplete="one-time-code"`) {
		t.Fatalf("the page does not ask for the code:\n%s", body)
	}
	if got := rig.confirm(t, tok, wrongCode(code)); got != "wrong" || len(rig.act.Verdicts) != 0 {
		t.Fatalf("a wrong code: %q %+v", got, rig.act.Verdicts)
	}
	if got := rig.confirm(t, tok, code); got != "confirmed" || len(rig.act.Verdicts) != 1 {
		t.Fatalf("the right code: %q %+v", got, rig.act)
	}
	v := rig.act.Verdicts[0]
	if v.Verdict != "approve" || !v.Confirmed || v.Name != "Ana Client" || v.Commit != "c0ffee" ||
		v.Email != "a…@client.example" || v.EmailDigest != ReviewEmailDigest("ana@client.example") ||
		v.Note != "Looks right." || rig.act.Pending != nil || !v.At.Equal(rig.now) {
		t.Fatalf("%+v", v)
	}
	// Used once.
	if got := rig.confirm(t, tok, code); got != "nothing" || len(rig.act.Verdicts) != 1 {
		t.Fatalf("the code again: %q", got)
	}

	// Fifteen minutes and a moment later, the right code records nothing.
	code = rig.verdict(t, tok, "changes")
	rig.now = rig.now.Add(ReviewCodeLife + time.Second)
	if got := rig.confirm(t, tok, code); got != "expired" || len(rig.act.Verdicts) != 1 || rig.act.Pending != nil {
		t.Fatalf("an expired code: %q %+v", got, rig.act)
	}

	// Five wrong codes, and the right one is no use after.
	code = rig.verdict(t, tok, "changes")
	for i := 1; i < ReviewCodeTries; i++ {
		if got := rig.confirm(t, tok, wrongCode(code)); got != "wrong" {
			t.Fatalf("try %d: %q", i, got)
		}
	}
	if got := rig.confirm(t, tok, wrongCode(code)); got != "tries" || rig.act.Pending != nil {
		t.Fatalf("the fifth wrong code: %q %+v", got, rig.act.Pending)
	}
	if got := rig.confirm(t, tok, code); got != "nothing" || len(rig.act.Verdicts) != 1 {
		t.Fatalf("the right code after five wrong: %q %+v", got, rig.act.Verdicts)
	}
	// What was recorded is listed on the page.
	if body := rig.get(t, rig.base()+"offer").Body.String(); !strings.Contains(body, "Ana Client approved") {
		t.Errorf("the page does not list the verdict:\n%s", body)
	}
}

// With no mail, the page says a verdict cannot be confirmed and offers
// none, a verdict sent anyway is not kept, and notes still are.
func TestWithNoMailAReviewTakesNoVerdict(t *testing.T) {
	rig := reviewSite(t)
	rig.mailOn = false
	tok := rig.token(t)
	body := rig.get(t, rig.base()+"offer").Body.String()
	if !strings.Contains(body, "This site cannot send mail") || strings.Contains(body, `value="approve"`) {
		t.Fatalf("%s", body)
	}
	w := rig.post(t, rig.base()+"~verdict", url.Values{"t": {tok}, "page": {"offer"}, "verdict": {"approve"}})
	if !strings.Contains(w.Header().Get("Location"), "r=nomail") || rig.act.Pending != nil || len(rig.act.Verdicts) != 0 || len(rig.mailed) != 0 {
		t.Fatalf("%q %+v", w.Header().Get("Location"), rig.act)
	}
	w = rig.post(t, rig.base()+"~note", url.Values{"t": {tok}, "page": {"offer"}, "section": {"page"}, "text": {"still here"}})
	if w.Code != http.StatusSeeOther || len(rig.act.Notes) != 1 {
		t.Fatalf("a note with no mail: %d %+v", w.Code, rig.act.Notes)
	}
}

// Codes are mailed a few an hour through one link, so it cannot be turned
// on the reviewer's mailbox.
func TestAReviewLinkMailsFewCodes(t *testing.T) {
	rig := reviewSite(t)
	tok := rig.token(t)
	sent := 0
	for i := 0; i < 10; i++ {
		w := rig.post(t, rig.base()+"~verdict", url.Values{"t": {tok}, "page": {"offer"}, "verdict": {"approve"}})
		if w.Code == http.StatusTooManyRequests {
			if w.Header().Get("Retry-After") == "" {
				t.Error("no Retry-After")
			}
			break
		}
		sent++
	}
	if sent > 3 || len(rig.mailed) != sent {
		t.Fatalf("%d codes mailed at once (%d)", sent, len(rig.mailed))
	}
}
