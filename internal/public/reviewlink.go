// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/asciifold"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/mail"
	"github.com/quilzo/quilzo/internal/rate"
)

// A draft for somebody outside to review, at /shared/SECRET/PAGE: the pages
// a review link was made for (quilzo review link), as the draft was when it
// was made, for a client, a legal reviewer or a subject expert with no
// account here.
//
// It is served as a shared draft is, never indexed, stored or referred
// onward, with a banner on every page saying it is a draft. Under each
// section is a plain form to leave a note on it, and at the end of each page
// one to approve the draft or ask for changes. There is no script: each form
// is an ordinary POST to the link's own address, and carries a token made
// from a key the link was given when it was made, which is checked before
// anything else the form says is read. The site's own forms on the page do
// nothing here: they are sent to the link's inert address, which keeps
// nothing, and their fields are disabled.
//
// A note is kept as soon as it is sent; anybody holding the link could have
// written it, and it is listed as such. A verdict is kept only once it is
// confirmed: choosing one mails a code of six digits to the address the link
// was made for, and the verdict is recorded when the code is typed back. The
// code is kept as a digest, lasts fifteen minutes and takes five tries. A
// site that cannot send mail says so on the page and records no verdict;
// notes still work.
//
// An outside reviewer's approval is recorded and shown to the team. It does
// not count toward the approvals a publish needs, which are for this store's
// own people.

// ReviewLinks serves review links. Nil means none is served.
type ReviewLinks struct {
	// Open finds the live link whose address holds secret, or says there
	// is none, or it has ended.
	Open func(secret string) (ReviewLink, bool)
	// Render renders one of the link's pages as the draft was at the
	// link's commit, as it would be published (ReviewPage).
	Render func(link ReviewLink, page string) (ReviewPage, bool)
	// Read is what has been left on a link.
	Read func(link ReviewLink) (ReviewActivity, error)
	// Keep changes what has been left on a link, in one atomic step.
	Keep func(link ReviewLink, change func(*ReviewActivity) error) error
	// Ready says whether mail can be sent now. Nil is no.
	Ready func() bool
	// Mail sends one message.
	Mail func(mail.Message) error
	// Audit records what a reviewer did: review.link.note,
	// review.link.verdict and review.link.code.
	Audit func(action string, link ReviewLink, page string, ok bool, detail map[string]string)
	// Now is the clock; nil is time.Now.
	Now func() time.Time

	once  sync.Once
	notes *rate.Limiter
	codes *rate.Limiter
}

// ReviewLink is a live link, as the site needs it.
type ReviewLink struct {
	// ID is a digest of the secret in the link's address, which opens
	// nothing.
	ID string
	// Pages are the pages it shows, in the order they were named.
	Pages []string
	// Commit is the draft commit it shows.
	Commit string
	// For is the name of whom it was made for, and Email their address,
	// where a code is mailed and which is never shown in full.
	For, Email string
	// FormKey is the link's own random key, which its forms' token is made
	// from (reviewToken).
	FormKey          string
	Created, Expires time.Time
}

// ReviewPage is one page of a link, rendered.
type ReviewPage struct {
	HTML string
	// Sections are the page's sections in order, each with a note form at
	// the end of the page. HTML is the page as it would be published.
	Sections []ReviewSection
}

// ReviewSection is one section of a page under review.
type ReviewSection struct {
	// Key names it: its id, or its place on the page when it has none.
	Key string
	// Label says which section it is, in words.
	Label string
}

// ReviewActivity is what has been left on one link.
type ReviewActivity struct {
	Notes    []ReviewNote    `json:"notes,omitempty"`
	Verdicts []ReviewVerdict `json:"verdicts,omitempty"`
	// Pending is a verdict waiting for its code.
	Pending *ReviewPending `json:"pending,omitempty"`
}

// ReviewNote is a note left on one section of one page.
type ReviewNote struct {
	At time.Time `json:"at"`
	// Page and Section say where; Section is a ReviewSection's Key, or
	// "page" for the page as a whole. Label is the section in words.
	Page    string `json:"page"`
	Section string `json:"section"`
	Label   string `json:"label,omitempty"`
	// Text is the note as it was typed, kept as plain text and escaped
	// wherever it is shown.
	Text string `json:"text"`
	// Name is whom the link was made for: a note is not confirmed, and is
	// taken from whoever holds the link.
	Name   string `json:"name"`
	Commit string `json:"commit"`
}

// ReviewVerdict is an approval, or a request for changes, confirmed with
// the code mailed to the link's address.
type ReviewVerdict struct {
	At time.Time `json:"at"`
	// Verdict is "approve" or "changes".
	Verdict string `json:"verdict"`
	Note    string `json:"note,omitempty"`
	// Name is the name the reviewer gave.
	Name string `json:"name"`
	// Email is the address the code went to, masked (MaskEmail); the
	// digest names it without saying it.
	Email       string `json:"email_masked"`
	EmailDigest string `json:"email_digest"`
	Page        string `json:"page"`
	Commit      string `json:"commit"`
	Confirmed   bool   `json:"confirmed"`
}

// ReviewPending is a verdict chosen and not yet confirmed.
type ReviewPending struct {
	Verdict string `json:"verdict"`
	Note    string `json:"note,omitempty"`
	Name    string `json:"name"`
	Page    string `json:"page"`
	// Digest is of the code mailed, with Salt; the code is kept nowhere.
	Digest  string    `json:"code_digest"`
	Salt    string    `json:"salt"`
	Sent    time.Time `json:"sent"`
	Expires time.Time `json:"expires"`
	Tries   int       `json:"tries"`
}

const (
	// ReviewNoteMax bounds a note, and a verdict's note, in characters.
	ReviewNoteMax = 4000
	// ReviewCodeLife is how long a mailed code works.
	ReviewCodeLife = 15 * time.Minute
	// ReviewCodeTries is how many codes may be typed against one mailing.
	ReviewCodeTries = 5
	// reviewNotesMax bounds the notes one link keeps.
	reviewNotesMax = 1000
	// reviewNameMax bounds the name a verdict is given under.
	reviewNameMax = 100
	// ReviewPageNote is the Section of a note on a page as a whole.
	ReviewPageNote = "page"
)

// reviewMessages are what a page can be made to say after a form, by code,
// so nothing a request sent is written back.
var reviewMessages = map[string]string{
	"noted":     "Your note is kept. The team sees it beside the draft.",
	"empty":     "The note was empty, so nothing was kept.",
	"long":      fmt.Sprintf("That note is longer than %d characters, so it was not kept. Shorten it and send it again.", ReviewNoteMax),
	"full":      "This link has taken as many notes as it can. Ask the team for a new one.",
	"sent":      "A code of six digits is on its way to the address this link was made for. Type it below to confirm.",
	"unsent":    "The code could not be sent, so nothing was recorded. Try again in a while.",
	"confirmed": "Thank you. Your verdict is recorded.",
	"wrong":     "That code is not right. Check the latest message and try again.",
	"expired":   "That code has expired. Choose again to have a new one sent.",
	"tries":     "Too many codes were wrong. Choose again to have a new one sent.",
	"nothing":   "Nothing is waiting for a code. Choose again.",
	"nomail":    "This site cannot send mail, so a verdict cannot be confirmed here. Notes still reach the team.",
	"choose":    "Choose to approve the draft or to ask for changes.",
}

func (rl *ReviewLinks) now() time.Time {
	if rl.Now != nil {
		return rl.Now()
	}
	return time.Now()
}

func (rl *ReviewLinks) limiters() {
	rl.once.Do(func() {
		// By link: whoever holds it may write a good deal, and nobody may
		// fill the store through it.
		rl.notes = rate.PerHour(120, 30)
		// And the codes, which go to one person's mailbox: a handful an
		// hour, so a link cannot be turned into a way to flood it.
		rl.codes = rate.PerHour(6, 3)
	})
}

func (rl *ReviewLinks) ready() bool { return rl.Ready != nil && rl.Mail != nil && rl.Ready() }

func (rl *ReviewLinks) audit(action string, link ReviewLink, page string, ok bool, detail map[string]string) {
	if rl.Audit != nil {
		rl.Audit(action, link, page, ok, detail)
	}
}

// reviewToken is the token a link's forms carry: an HMAC of the link's id
// under its own random key, which the site holds and a page elsewhere
// cannot make.
func reviewToken(link ReviewLink) string {
	m := hmac.New(sha256.New, []byte(link.FormKey))
	m.Write([]byte("quilzo review form\x00" + link.ID))
	return hex.EncodeToString(m.Sum(nil))
}

// reviewCodeDigest is what is kept of a mailed code.
func reviewCodeDigest(linkID, salt, code string) string {
	sum := sha256.Sum256([]byte("quilzo review code\x00" + linkID + "\x00" + salt + "\x00" + code))
	return hex.EncodeToString(sum[:])
}

// ReviewEmailDigest names an address without saying it.
func ReviewEmailDigest(addr string) string {
	sum := sha256.Sum256([]byte("quilzo review email\x00" + strings.ToLower(strings.TrimSpace(addr))))
	return hex.EncodeToString(sum[:8])
}

// MaskEmail is an address as it is shown: its first character and its
// domain, so the person it belongs to recognises it and nobody else learns
// it.
func MaskEmail(addr string) string {
	local, domain, ok := strings.Cut(strings.TrimSpace(addr), "@")
	if !ok || local == "" {
		return "…"
	}
	r, _ := utf8.DecodeRuneInString(local)
	return string(r) + "…@" + domain
}

// newReviewCode is six digits from the system's random source, each
// number as likely as any other.
func newReviewCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// reviewText is what a person typed, as it is kept: trimmed, with line
// breaks as \n, and without control characters, which no note needs and a
// terminal reading the store would act on.
func reviewText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

// reviewLink answers everything under a review link's address: its pages,
// and the forms on them. Whatever is asked, a link that is not live is the
// site's own 404, the same as one that never was.
func (st *Site) reviewLink(w http.ResponseWriter, r *http.Request, secret, sub string) {
	rl := st.Review
	if rl == nil || rl.Open == nil || rl.Render == nil {
		st.notFound(w, r)
		return
	}
	link, ok := rl.Open(secret)
	if !ok || len(link.Pages) == 0 {
		st.notFound(w, r)
		return
	}
	rl.limiters()
	h := w.Header()
	h.Set("X-Robots-Tag", "noindex, nofollow, noarchive")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	base := "/shared/" + secret + "/"
	if strings.HasPrefix(sub, "~") {
		if r.Method != http.MethodPost {
			h.Set("Allow", http.MethodPost)
			http.Error(w, "use POST", http.StatusMethodNotAllowed)
			return
		}
		switch sub {
		case "~inert":
			// The site's own forms, which do nothing on a draft. The body
			// is not read.
			h.Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("This is a draft under review, so its forms do nothing. Nothing was sent or kept.\n"))
		case "~note", "~verdict", "~confirm":
			st.reviewPost(w, r, link, base, sub)
		default:
			st.notFound(w, r)
		}
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		st.notFound(w, r)
		return
	}
	if sub == "" {
		http.Redirect(w, r, base+link.Pages[0], http.StatusSeeOther)
		return
	}
	if !slices.Contains(link.Pages, sub) {
		st.notFound(w, r)
		return
	}
	page, ok := rl.Render(link, sub)
	if !ok {
		st.notFound(w, r)
		return
	}
	act := ReviewActivity{}
	if rl.Read != nil {
		act, _ = rl.Read(link)
	}
	said := reviewMessages[r.URL.Query().Get("r")]
	h.Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(st.reviewPage(link, base, sub, page, act, said)))
}

// reviewPage is a rendered page with the banner, the site's forms made
// inert, a note form under each section, and the verdict at the end.
func (st *Site) reviewPage(link ReviewLink, base, name string, page ReviewPage, act ReviewActivity, said string) string {
	out := inertForms(page.HTML, base+"~inert")
	token := reviewToken(link)
	// The banner after the body's own opening tag, where a reader looks
	// first, and the review at the end, before the body closes.
	banner := reviewBanner(link, base, name)
	if i := asciifold.Index(out, "<body"); i >= 0 {
		if j := strings.Index(out[i:], ">"); j >= 0 {
			at := i + j + 1
			out = out[:at] + banner + out[at:]
		} else {
			out = banner + out
		}
	} else {
		out = banner + out
	}
	if i := asciifold.Index(out, "</head>"); i >= 0 {
		out = out[:i] + reviewStyle + out[i:]
	} else {
		out = reviewStyle + out
	}
	end := st.reviewEnd(link, base, token, name, page.Sections, act, said)
	if i := asciifold.LastIndex(out, "</body>"); i >= 0 {
		out = out[:i] + end + out[i:]
	} else {
		out += end
	}
	return out
}

// reviewStyle is the little the review's own parts need: the site's
// stylesheet draws everything else. The site's policy allows a style
// element, and no script is involved.
const reviewStyle = `<style>` +
	`.qz-review-banner{position:sticky;top:0;z-index:1000;margin:0;padding:.5rem 1rem;background:#fff4cc;color:#2b2000;border-bottom:2px solid #7a5c00}` +
	`.qz-review-banner a{color:inherit}` +
	`.qz-review{max-width:48rem;margin:1rem auto;padding:.75rem 1rem;border:1px dashed currentColor;border-radius:.25rem}` +
	`.qz-review textarea,.qz-review input[type=text]{display:block;width:100%;box-sizing:border-box;margin:.25rem 0}` +
	`.qz-review ul{padding-inline-start:1.25rem}` +
	`fieldset.qz-inert{border:0;margin:0;padding:0;min-width:0;display:contents}` +
	`</style>`

func reviewBanner(link ReviewLink, base, current string) string {
	var b strings.Builder
	b.WriteString(`<div role="note" class="shared-draft qz-review-banner"><p><strong>A draft for review, not published.</strong> `)
	b.WriteString(`Made for ` + html.EscapeString(link.For) + `. It shows the draft as it was when the link was made, `)
	b.WriteString(`until ` + html.EscapeString(link.Expires.UTC().Format("2 Jan 2006 15:04 MST")) + `. `)
	b.WriteString(`Forms on these pages do nothing. <a href="#review">Approve or ask for changes</a>.</p>`)
	if len(link.Pages) > 1 {
		b.WriteString(`<p>Pages in this review:`)
		for _, p := range link.Pages {
			b.WriteString(` `)
			if p == current {
				b.WriteString(`<strong aria-current="page">` + html.EscapeString(p) + `</strong>`)
				continue
			}
			b.WriteString(`<a href="` + html.EscapeString(base+p) + `">` + html.EscapeString(p) + `</a>`)
		}
		b.WriteString(`</p>`)
	}
	b.WriteString(`</div>`)
	return b.String()
}

// inertForms makes every form on a page do nothing: each is sent to the
// link's inert address, which keeps nothing, and its fields are disabled,
// so it cannot be sent at all. A button that names an address of its own
// loses it too.
var (
	formAttrs   = lazyre.New(`(?i)\s(action|method|target|enctype)\s*=\s*("[^"]*"|'[^']*'|[^\s>]+)`)
	buttonAttrs = lazyre.New(`(?i)\s(formaction|formmethod|formtarget|formenctype)\s*=\s*("[^"]*"|'[^']*'|[^\s>]+)`)
)

func inertForms(s, inert string) string {
	var b strings.Builder
	for {
		i := asciifold.Index(s, "<form")
		if i < 0 || i+5 >= len(s) {
			b.WriteString(s)
			break
		}
		if c := s[i+5]; c != '>' && c != ' ' && c != '\t' && c != '\n' && c != '\r' && c != '/' {
			b.WriteString(s[:i+5])
			s = s[i+5:]
			continue
		}
		j := strings.Index(s[i:], ">")
		if j < 0 {
			b.WriteString(s)
			break
		}
		tag := s[i+5 : i+j]
		tag = formAttrs.ReplaceAllString(tag, "")
		b.WriteString(s[:i])
		b.WriteString(`<form action="` + html.EscapeString(inert) + `" method="post"` + tag + `>`)
		b.WriteString(`<fieldset class="qz-inert" disabled>`)
		s = s[i+j+1:]
		if k := asciifold.Index(s, "</form>"); k >= 0 {
			b.WriteString(s[:k])
			b.WriteString(`</fieldset>`)
			s = s[k:]
		}
	}
	return buttonAttrs.ReplaceAllString(b.String(), "")
}

func reviewHidden(token, page string) string {
	return `<input type="hidden" name="t" value="` + html.EscapeString(token) + `">` +
		`<input type="hidden" name="page" value="` + html.EscapeString(page) + `">`
}

// reviewNoteID is an element id for a section's note form.
func reviewNoteID(key string) string { return "qz-note-" + key }

func reviewNoteForm(base, token, page string, sec ReviewSection, act ReviewActivity) string {
	var b strings.Builder
	id := reviewNoteID(sec.Key)
	b.WriteString(`<div class="qz-review qz-review-note" id="` + html.EscapeString(id) + `">`)
	b.WriteString(`<form method="post" action="` + html.EscapeString(base+"~note") + `">`)
	b.WriteString(reviewHidden(token, page))
	b.WriteString(`<input type="hidden" name="section" value="` + html.EscapeString(sec.Key) + `">`)
	what := "this section"
	if sec.Label != "" {
		what += " (" + sec.Label + ")"
	}
	b.WriteString(`<label for="` + html.EscapeString(id+"-text") + `">A note on ` + html.EscapeString(what) + `</label>`)
	b.WriteString(fmt.Sprintf(`<textarea id="%s" name="text" rows="3" maxlength="%d" required></textarea>`,
		html.EscapeString(id+"-text"), ReviewNoteMax))
	b.WriteString(`<button type="submit">Leave the note</button></form>`)
	b.WriteString(reviewNotesOn(act, page, sec.Key))
	b.WriteString(`</div>`)
	return b.String()
}

// reviewNotesOn lists the notes already left on a section, escaped.
func reviewNotesOn(act ReviewActivity, page, key string) string {
	var b strings.Builder
	for _, n := range act.Notes {
		if n.Page != page || n.Section != key {
			continue
		}
		if b.Len() == 0 {
			b.WriteString(`<ul class="qz-notes">`)
		}
		b.WriteString(`<li><strong>` + html.EscapeString(n.Name) + `</strong>, ` +
			html.EscapeString(n.At.UTC().Format("2 Jan 15:04 MST")) + `: ` + reviewEscaped(n.Text) + `</li>`)
	}
	if b.Len() > 0 {
		b.WriteString(`</ul>`)
	}
	return b.String()
}

// reviewEscaped is text a person typed, escaped, with its line breaks.
func reviewEscaped(s string) string {
	return strings.ReplaceAll(html.EscapeString(s), "\n", "<br>")
}

// reviewEnd is the review at the end of a page: a note on the page as a
// whole, one on each section, named by its place and heading, and the
// verdict. It comes after the page rather than inside it, so the page above
// is the one that would be published.
func (st *Site) reviewEnd(link ReviewLink, base, token, page string, sections []ReviewSection,
	act ReviewActivity, said string) string {
	rl := st.Review
	var b strings.Builder
	b.WriteString(`<section class="qz-review qz-review-end" id="review" aria-labelledby="qz-review-head">`)
	b.WriteString(`<h2 id="qz-review-head">Your review</h2>`)
	if said != "" {
		b.WriteString(`<p role="status"><strong>` + html.EscapeString(said) + `</strong></p>`)
	}
	b.WriteString(`<p>Notes go to the team that sent this link, with the section they are about. They are kept ` +
		`as you type them, and anybody holding the link can leave one.</p>`)
	b.WriteString(reviewNoteForm(base, token, page, ReviewSection{Key: ReviewPageNote, Label: "the page as a whole"}, act))
	for _, sec := range sections {
		b.WriteString(reviewNoteForm(base, token, page, sec, act))
	}
	b.WriteString(`<h3>Approve, or ask for changes</h3>`)
	if !rl.ready() {
		b.WriteString(`<p>This site cannot send mail, so a verdict cannot be confirmed here and none is recorded. ` +
			`Your notes still reach the team.</p>`)
	} else {
		now := rl.now()
		if p := act.Pending; p != nil && now.Before(p.Expires) {
			b.WriteString(`<form method="post" action="` + html.EscapeString(base+"~confirm") + `">`)
			b.WriteString(reviewHidden(token, page))
			b.WriteString(`<p>A code was mailed to ` + html.EscapeString(MaskEmail(link.Email)) + ` to confirm that you ` +
				html.EscapeString(verdictWords(p.Verdict)) + `. It works until ` +
				html.EscapeString(p.Expires.UTC().Format("15:04 MST")) + `.</p>`)
			b.WriteString(`<label for="qz-code">The code</label>`)
			b.WriteString(`<input type="text" id="qz-code" name="code" inputmode="numeric" pattern="[0-9]{6}" ` +
				`maxlength="6" autocomplete="one-time-code" required>`)
			b.WriteString(`<button type="submit">Confirm</button></form>`)
		}
		b.WriteString(`<form method="post" action="` + html.EscapeString(base+"~verdict") + `">`)
		b.WriteString(reviewHidden(token, page))
		b.WriteString(`<p>To confirm it is you, a code of six digits is mailed to ` + html.EscapeString(MaskEmail(link.Email)) +
			`, the address this link was made for, and your verdict is recorded once you type it back. ` +
			`It is recorded with your name, the time and the version of the draft you saw.</p>`)
		b.WriteString(`<label for="qz-name">Your name</label>`)
		b.WriteString(fmt.Sprintf(`<input type="text" id="qz-name" name="name" maxlength="%d" value="%s" required>`,
			reviewNameMax, html.EscapeString(link.For)))
		b.WriteString(`<label for="qz-why">Anything to add (optional)</label>`)
		b.WriteString(fmt.Sprintf(`<textarea id="qz-why" name="note" rows="3" maxlength="%d"></textarea>`, ReviewNoteMax))
		b.WriteString(`<button type="submit" name="verdict" value="approve">Approve this draft</button> `)
		b.WriteString(`<button type="submit" name="verdict" value="changes">Ask for changes</button></form>`)
	}
	if len(act.Verdicts) > 0 {
		b.WriteString(`<p>Recorded on this link:</p><ul>`)
		for i := len(act.Verdicts) - 1; i >= 0; i-- {
			v := act.Verdicts[i]
			b.WriteString(`<li>` + html.EscapeString(v.Name) + ` ` + html.EscapeString(verdictPast(v.Verdict)) + `, ` +
				html.EscapeString(v.At.UTC().Format("2 Jan 15:04 MST")) + `</li>`)
		}
		b.WriteString(`</ul>`)
	}
	b.WriteString(`</section>`)
	return b.String()
}

func verdictWords(v string) string {
	if v == "approve" {
		return "approve this draft"
	}
	return "ask for changes"
}

func verdictPast(v string) string {
	if v == "approve" {
		return "approved"
	}
	return "asked for changes"
}

// reviewPost takes one of a link's forms: a note, a verdict, or the code
// that confirms one.
func (st *Site) reviewPost(w http.ResponseWriter, r *http.Request, link ReviewLink, base, which string) {
	rl := st.Review
	action := map[string]string{"~note": "review.link.note", "~verdict": "review.link.verdict",
		"~confirm": "review.link.verdict"}[which]
	// A page elsewhere is refused by what the browser says of it, before
	// the body is read.
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		rl.audit(action, link, "", false, map[string]string{"refused": "cross-site"})
		http.Error(w, "a review is sent from the review's own pages", http.StatusForbidden)
		return
	}
	limiter := rl.notes
	if which == "~verdict" {
		limiter = rl.codes
	}
	if ok, wait := limiter.Allow(link.ID, rl.now()); !ok {
		w.Header().Set("Retry-After", fmt.Sprint(max(1, int(wait.Seconds()))))
		rl.audit(action, link, "", false, map[string]string{"refused": "rate"})
		http.Error(w, "too much has been sent through this link, try again shortly", http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "that form could not be read", http.StatusBadRequest)
		return
	}
	// The link's own token, compared in constant time, before anything else
	// the form says is acted on.
	if subtle.ConstantTimeCompare([]byte(r.PostForm.Get("t")), []byte(reviewToken(link))) != 1 {
		rl.audit(action, link, "", false, map[string]string{"refused": "token"})
		http.Error(w, "that form is not one this review sent; open the page again and send it from there",
			http.StatusForbidden)
		return
	}
	page := r.PostForm.Get("page")
	if !slices.Contains(link.Pages, page) {
		st.notFound(w, r)
		return
	}
	back := func(code, anchor string) {
		http.Redirect(w, r, base+page+"?"+url.Values{"r": {code}}.Encode()+"#"+anchor, http.StatusSeeOther)
	}
	if rl.Keep == nil {
		http.Error(w, "this review cannot keep anything", http.StatusInternalServerError)
		return
	}
	switch which {
	case "~note":
		st.reviewNote(w, r, link, page, back)
	case "~verdict":
		st.reviewVerdict(w, r, link, page, back)
	case "~confirm":
		st.reviewConfirm(w, r, link, page, back)
	}
}

func (st *Site) reviewNote(w http.ResponseWriter, r *http.Request, link ReviewLink, page string, back func(string, string)) {
	rl := st.Review
	key := r.PostForm.Get("section")
	label := ""
	if key == ReviewPageNote {
		label = "the page as a whole"
	} else {
		rp, ok := rl.Render(link, page)
		found := false
		if ok {
			for _, sec := range rp.Sections {
				if sec.Key == key {
					found, label = true, sec.Label
				}
			}
		}
		if !found {
			http.Error(w, "that page has no such section", http.StatusBadRequest)
			return
		}
	}
	anchor := reviewNoteID(key)
	text := reviewText(r.PostForm.Get("text"))
	switch {
	case text == "":
		back("empty", anchor)
		return
	case utf8.RuneCountInString(text) > ReviewNoteMax:
		back("long", anchor)
		return
	}
	note := ReviewNote{At: rl.now().UTC(), Page: page, Section: key, Label: label, Text: text,
		Name: link.For, Commit: link.Commit}
	errFull := errors.New("full")
	err := rl.Keep(link, func(a *ReviewActivity) error {
		if len(a.Notes) >= reviewNotesMax {
			return errFull
		}
		a.Notes = append(a.Notes, note)
		return nil
	})
	switch {
	case errors.Is(err, errFull):
		rl.audit("review.link.note", link, page, false, map[string]string{"section": key, "refused": "full"})
		back("full", anchor)
		return
	case err != nil:
		http.Error(w, "that note could not be kept", http.StatusInternalServerError)
		return
	}
	// Where and how long, never what: the note is in the review's own
	// file, and the log outlives it.
	rl.audit("review.link.note", link, page, true, map[string]string{"section": key,
		"length": fmt.Sprint(utf8.RuneCountInString(text))})
	back("noted", anchor)
}

func (st *Site) reviewVerdict(w http.ResponseWriter, r *http.Request, link ReviewLink, page string, back func(string, string)) {
	rl := st.Review
	verdict := r.PostForm.Get("verdict")
	if verdict != "approve" && verdict != "changes" {
		back("choose", "review")
		return
	}
	if !rl.ready() {
		rl.audit("review.link.verdict", link, page, false, map[string]string{"verdict": verdict, "refused": "no mail"})
		back("nomail", "review")
		return
	}
	name := strings.Join(strings.Fields(reviewText(r.PostForm.Get("name"))), " ")
	if name == "" {
		name = link.For
	}
	if utf8.RuneCountInString(name) > reviewNameMax {
		name = string([]rune(name)[:reviewNameMax])
	}
	note := reviewText(r.PostForm.Get("note"))
	if utf8.RuneCountInString(note) > ReviewNoteMax {
		back("long", "review")
		return
	}
	code, err := newReviewCode()
	if err != nil {
		http.Error(w, "a code could not be made", http.StatusInternalServerError)
		return
	}
	salt, err := randomHex(16)
	if err != nil {
		http.Error(w, "a code could not be made", http.StatusInternalServerError)
		return
	}
	now := rl.now().UTC()
	pending := &ReviewPending{Verdict: verdict, Note: note, Name: name, Page: page,
		Digest: reviewCodeDigest(link.ID, salt, code), Salt: salt, Sent: now, Expires: now.Add(ReviewCodeLife)}
	if err := rl.Keep(link, func(a *ReviewActivity) error { a.Pending = pending; return nil }); err != nil {
		http.Error(w, "that could not be kept", http.StatusInternalServerError)
		return
	}
	site := st.siteLabel()
	body := "Somebody using the review link made for " + link.For + " asked to record that they " +
		verdictWords(verdict) + " on " + site + ".\n\n" +
		"The code to confirm it is " + code + ". It works for 15 minutes.\n\n" +
		"If it was not you, do not pass the code on, and tell the team that sent you the link: " +
		"they can end it.\n"
	if err := rl.Mail(mail.Message{To: link.Email, FromName: site,
		Subject: "Your code to confirm a review of " + site, Body: body}); err != nil {
		_ = rl.Keep(link, func(a *ReviewActivity) error {
			if a.Pending != nil && a.Pending.Salt == salt {
				a.Pending = nil
			}
			return nil
		})
		rl.audit("review.link.code", link, page, false, map[string]string{"verdict": verdict, "refused": "unsent"})
		back("unsent", "review")
		return
	}
	rl.audit("review.link.code", link, page, true, map[string]string{"verdict": verdict,
		"address": MaskEmail(link.Email)})
	back("sent", "review")
}

func (st *Site) reviewConfirm(w http.ResponseWriter, r *http.Request, link ReviewLink, page string, back func(string, string)) {
	rl := st.Review
	typed := strings.TrimSpace(r.PostForm.Get("code"))
	now := rl.now().UTC()
	outcome := ""
	var kept ReviewVerdict
	err := rl.Keep(link, func(a *ReviewActivity) error {
		p := a.Pending
		switch {
		case p == nil:
			outcome = "nothing"
			return nil
		case !now.Before(p.Expires):
			a.Pending, outcome = nil, "expired"
			return nil
		}
		p.Tries++
		if len(typed) == 6 && subtle.ConstantTimeCompare([]byte(reviewCodeDigest(link.ID, p.Salt, typed)),
			[]byte(p.Digest)) == 1 {
			kept = ReviewVerdict{At: now, Verdict: p.Verdict, Note: p.Note, Name: p.Name,
				Email: MaskEmail(link.Email), EmailDigest: ReviewEmailDigest(link.Email),
				Page: p.Page, Commit: link.Commit, Confirmed: true}
			a.Verdicts = append(a.Verdicts, kept)
			a.Pending, outcome = nil, "confirmed"
			return nil
		}
		if p.Tries >= ReviewCodeTries {
			a.Pending, outcome = nil, "tries"
			return nil
		}
		outcome = "wrong"
		return nil
	})
	if err != nil {
		http.Error(w, "that could not be checked", http.StatusInternalServerError)
		return
	}
	if outcome == "confirmed" {
		rl.audit("review.link.verdict", link, page, true, map[string]string{"verdict": kept.Verdict,
			"confirmed": "emailed code", "address": kept.Email, "commit": short12(link.Commit)})
	} else {
		rl.audit("review.link.verdict", link, page, false, map[string]string{"refused": outcome})
	}
	back(outcome, "review")
}

func short12(s string) string { return s[:min(12, len(s))] }
