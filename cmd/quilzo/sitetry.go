// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/board"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/browser"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/lockout"
	"github.com/quilzo/quilzo/internal/mail"
	"github.com/quilzo/quilzo/internal/member"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/newsletter"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/search"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/throttle"
	"github.com/quilzo/quilzo/internal/webauthn"
)

// `quilzo site try`, and site_try over MCP: a page tried as a visitor
// would, with a browser that runs no scripts, as the site needs none. A
// field is filled, a button pressed or a link followed, by its reference
// or its name, and the page that comes back is outlined.
//
// # A copy that is thrown away
//
// What the site writes, a try writes to a copy made for it, in a
// directory removed when it ends: the submissions, the calendar, the
// newsletter's list, the members and the boards. What the site would
// send, the webhooks, the mail and the log's lines, is listed as what
// would have been sent and sent nowhere. It is not a copy of the store:
// a copy of the store would carry the webhooks' addresses, the vault and
// the log's writer with it. The site is built as it serves, and each
// writer in it is swapped (tryable); anything else that is not a read is
// refused at the door (tryDoor), so a writer added later is refused
// until it is swapped here.
//
// # Signed in
//
// What a page for members shows, and what a role may do in an app, is tried
// by somebody made up: an account in the copy, with no passkey anybody has,
// signed in there and gone with it (tryPeople).
//
// The real log gets one line for the try: who tried which page, and how
// many steps.

// tryStep is one thing done: fill a field with a value, press a button or a
// link, open a page, or go on as somebody. What is filled or pressed is a
// reference from the outline it came from, or the name of what is on the
// page. As may go with Open; alone, it opens the same page again.
type tryStep struct {
	Fill  string `json:"fill,omitempty"`
	Value string `json:"value,omitempty"`
	Press string `json:"press,omitempty"`
	Open  string `json:"open,omitempty"`
	As    string `json:"as,omitempty"`
}

// wrong is why a step is not one, or "".
func (s tryStep) wrong() string {
	n := 0
	for _, v := range []string{s.Fill, s.Press, s.Open + s.As} {
		if v != "" {
			n++
		}
	}
	if n != 1 || s.Fill == "" && s.Value != "" {
		return `a step does one thing: {"fill", "value"}, {"press"}, {"open"}, {"as"}, or {"open", "as"}`
	}
	return ""
}

// tryResult is a try, as --json and MCP give it.
type tryResult struct {
	Draft bool `json:"draft"`
	// As is who opened the first page, where it was not a visitor.
	As    string      `json:"as,omitempty"`
	Start *tryPage    `json:"start"`
	Steps []triedStep `json:"steps"`
	// WouldHaveSent is what the site would have sent, and did not.
	WouldHaveSent []string `json:"would_have_sent"`
	// Kept is what the copy took in, and what the log would have said.
	Kept []string `json:"kept"`
}

// triedStep is a step and what came of it.
type triedStep struct {
	Did string `json:"did"`
	// Refused is why it could not be done; the try stops there.
	Refused string `json:"refused,omitempty"`
	// Page is the page after a press.
	Page *tryPage `json:"page,omitempty"`
}

// tryPage is a page a try came to: where, what came back, and its
// outline with the references the next step names things by. What else
// is wrong with it is site view's to say.
type tryPage struct {
	Path     string        `json:"path"`
	Status   int           `json:"status"`
	Location string        `json:"location,omitempty"`
	Type     string        `json:"type,omitempty"`
	Why      string        `json:"why,omitempty"`
	Said     string        `json:"said,omitempty"`
	Title    string        `json:"title,omitempty"`
	Outline  string        `json:"outline,omitempty"`
	Elements []viewElement `json:"elements,omitempty"`
	// Scripts are the page's scripts, which a try does not run: a button
	// one of them answers does nothing here, or sends its form plainly.
	Scripts []public.PageScript `json:"scripts,omitempty"`

	doc *browser.Document
}

// tryLog is what the copy kept and what would have been sent.
type tryLog struct {
	mu   sync.Mutex
	sent []string
	kept []string
}

func (l *tryLog) send(f string, a ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sent = append(l.sent, fmt.Sprintf(f, a...))
}

func (l *tryLog) keep(f string, a ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.kept = append(l.kept, fmt.Sprintf(f, a...))
}

// taken is what was sent and kept so far, copied.
func (l *tryLog) taken() (sent, kept []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string{}, l.sent...), append([]string{}, l.kept...)
}

func outcome(ok bool) string {
	if ok {
		return "taken"
	}
	return "refused"
}

// tryable swaps every writer in the site for one in dir, and every sender
// for the log. A site that serves the draft is built once per try.
func tryable(root string, st *public.Site, dir string, log *tryLog, now func() time.Time) error {
	limit := func() *throttle.Limiter { return throttle.New(throttlePolicy(mustConfig(root))) }
	// A calendar and boards larger than a try copies start empty here. A
	// try refuses before it comes to this; the leak check, which every
	// publish of a site with members' records runs, only needs the pages
	// that show them to answer, and must not copy gigabytes first.
	copied := copyForTry
	if treeSize(bookingsDir(root))+treeSize(postsDir(root)) > tryMaxCopy {
		copied = func(_, to string) error { return os.MkdirAll(to, 0o700) }
	}
	if st.Forms != nil {
		fs, err := form.Open(filepath.Join(dir, "submissions"))
		if err != nil {
			return err
		}
		st.Forms.Store, st.Forms.Limit, st.Forms.Now = fs, limit(), now
		st.Forms.Notify = func(name, _ string) { log.send("the webhooks for a submission to the %s form", name) }
		st.Forms.Audit = func(name, _ string, ok bool) { log.keep("the %s form: %s", name, outcome(ok)) }
	}
	if st.Bookings != nil {
		// The calendar as it is, so a slot taken is taken in the copy.
		cal := filepath.Join(dir, "bookings")
		if err := copied(bookingsDir(root), cal); err != nil {
			return err
		}
		b, err := booking.Open(cal)
		if err != nil {
			return err
		}
		st.Bookings.Book, st.Bookings.Limit, st.Bookings.Now = b, limit(), now
		st.Bookings.Notify = func(action, service, _ string) { log.send("the webhooks for %s (%s)", action, service) }
		st.Bookings.Audit = func(action, service, _ string, ok bool) { log.keep("%s, %s: %s", action, service, outcome(ok)) }
	}
	if st.Newsletter != nil {
		// Empty: the list is the subscribers' addresses, which are not
		// copied for a try.
		key := filepath.Join(dir, "newsletter.key")
		if err := newsletter.MakeKey(key); err != nil {
			return err
		}
		l, err := newsletter.Open(filepath.Join(dir, "newsletter"), key)
		if err != nil {
			return err
		}
		st.Newsletter.List, st.Newsletter.Limit, st.Newsletter.Now = l, limit(), now
		st.Newsletter.Later = func(f func()) { f() }
		st.Newsletter.Mail = func(m mail.Message) error {
			log.send("mail to %s: %q", m.To, m.Subject)
			return nil
		}
		st.Newsletter.Notify = func(event string) { log.send("the webhooks for %s", event) }
		st.Newsletter.Audit = func(action, _ string, ok bool) { log.keep("%s: %s", action, outcome(ok)) }
	}
	if st.Members != nil {
		m, err := member.Open(filepath.Join(dir, "members"))
		if err != nil {
			return err
		}
		st.Members.Store, st.Members.Limit = m, limit()
		st.Members.Lockout = &lockout.Store{Path: filepath.Join(dir, "lockout.json")}
		st.Members.Audit = func(action, _, _ string, ok bool) { log.keep("%s: %s", action, outcome(ok)) }
	}
	if st.Boards != nil {
		posts := filepath.Join(dir, "posts")
		if err := copied(postsDir(root), posts); err != nil {
			return err
		}
		b, err := board.Open(posts)
		if err != nil {
			return err
		}
		st.Boards.Store, st.Boards.Limit = b, limit()
		st.Boards.Audit = func(action, _, name, page string, ok bool) {
			log.keep("%s on %s (%s): %s", action, page, name, outcome(ok))
		}
	}
	// Members' records: none, as there are no members but those the try
	// signs up, and what they send is kept in the throwaway directory.
	if st.MemberData != nil {
		md, err := memberdata.Open(filepath.Join(dir, "memberdata"))
		if err != nil {
			return err
		}
		st.MemberData.Store, st.MemberData.Limit = md, limit()
		st.MemberData.Notify = func(what, coll, _ string) { log.send("the app's jobs, that a record was %s in %s", what, coll) }
		st.MemberData.Audit = func(action, _, coll string, ok bool) {
			log.keep("%s in %s: %s", action, coll, outcome(ok))
		}
	}
	// Counted, watched or announced: none of it is a visitor's.
	st.Analytics, st.Signals, st.OnSignal, st.OnViolation, st.Federation = nil, nil, nil, nil, nil
	// A review link keeps notes in the real store and mails real codes,
	// and is for somebody the team sent it to, not a visitor a try plays.
	st.Review = nil
	// Notifications are asked for by a script, which a try runs none of.
	st.Push = nil
	return nil
}

// tryWrites are the requests that reach a writer tryable swapped. Any
// other request that is not a read is not tried.
var tryWrites = lazyre.New(`^POST (/form/|/share$|/book/|/newsletter/|/account|/board/|/my/|/app/)`)

// notTried is why a try does not make a request, or "" when it does.
//
// The assistant is asked by a GET as well as a POST, with the question in
// the address, and what hangs off it (acting for a visitor, handing over
// to a person, a rating) writes to the real store: of all of it a try
// opens the question page and nothing else.
func notTried(method string, u *url.URL) string {
	path := u.Path
	name, rest, _ := strings.Cut(strings.TrimPrefix(path, "/ask/"), "/")
	asks := path == "/ask" || path == "/mcp" ||
		(strings.HasPrefix(path, "/ask/") && (method != http.MethodGet || rest != "" || name == "" || u.Query().Has("q")))
	switch {
	case asks:
		return "it asks the site's assistant, whose answers are a model's, and a try asks none"
	case strings.HasPrefix(path, "/live/"):
		return "it opens a stream that does not end"
	case method == http.MethodGet || method == http.MethodHead || tryWrites.MatchString(method+" "+path):
		return ""
	}
	return "nothing the try copied takes " + method + " " + path
}

// ownAddress is where a site says it is, or an address that is nowhere.
func ownAddress(st *public.Site) *url.URL {
	if b, err := url.Parse(st.BaseURL); err == nil && b.Host != "" && (b.Scheme == "https" || b.Scheme == "http") {
		return &url.URL{Scheme: b.Scheme, Host: b.Host}
	}
	return &url.URL{Scheme: "http", Host: "try.invalid"}
}

// tryDoor holds the site to what a try may do, for a request a step did
// not ask for itself: where a redirect leads.
func tryDoor(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if why := notTried(r.Method, r.URL); why != "" {
			http.Error(w, "not tried: "+why, http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// copyForTry copies a directory of small files, or nothing when there is
// none.
func copyForTry(from, to string) error {
	return filepath.Walk(from, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) && p == from {
				return os.MkdirAll(to, 0o700)
			}
			return err
		}
		rel, _ := filepath.Rel(from, p)
		dst := filepath.Join(to, rel)
		if info.IsDir() {
			return os.MkdirAll(dst, 0o700)
		}
		if !info.Mode().IsRegular() || strings.HasSuffix(p, ".lock") {
			return nil
		}
		b, err := atomicfile.Read(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o600)
	})
}

// tryMaxSteps is the most steps a try takes.
const tryMaxSteps = 40

// tryMaxCopy is the most the calendar and the boards may hold to be
// copied for a try. A variable so a test need not write that much.
var tryMaxCopy int64 = 32 << 20

func treeSize(dir string) int64 {
	var n int64
	_ = filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() {
			n += info.Size()
		}
		return nil
	})
	return n
}

// tryBy is who tries, as the log names them.
type tryBy struct {
	Principal string
	Kind      audit.Kind
	Model     string
	Verified  bool
	Detail    map[string]string
}

// trySiteSteps runs a try on the site or its draft, by whoever by names.
func trySiteSteps(root, tplDir, path string, draft bool, steps []tryStep, by tryBy) (*tryResult, error) {
	opt := siteOpts{}
	if draft {
		opt.Ref = site.RefDraft
	}
	return trySiteAt(root, tplDir, path, opt, steps, by)
}

// trySiteAt runs a try on the site as opt has it: published, a draft, or
// one commit nothing points at.
func trySiteAt(root, tplDir, path string, opt siteOpts, steps []tryStep, by tryBy) (*tryResult, error) {
	draft := opt.Ref != "" || opt.Commit != ""
	u, err := viewPath(path)
	if err != nil {
		return nil, err
	}
	if len(steps) > tryMaxSteps {
		return nil, fmt.Errorf("a try takes at most %d steps", tryMaxSteps)
	}
	for _, s := range steps {
		if why := s.wrong(); why != "" {
			return nil, errors.New(why)
		}
	}
	if n := treeSize(bookingsDir(root)) + treeSize(postsDir(root)); n > tryMaxCopy {
		return nil, fmt.Errorf("the calendar and the boards hold %d MiB, more than a try copies (%d MiB)", n>>20, tryMaxCopy>>20)
	}
	design, err := loadDesign(tplDir)
	if err != nil {
		return nil, fmt.Errorf("nothing to render against: %w", err)
	}
	st, err := siteFor(root, design, opt)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "quilzo-try-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	log := &tryLog{}
	var mu sync.Mutex
	offset := time.Duration(0)
	now := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return time.Now().Add(offset)
	}
	if err := tryable(root, st, dir, log, now); err != nil {
		return nil, err
	}
	if st.MemberData != nil {
		st.MemberData.Tried = true
	}
	// What serving adds to the site that a visitor uses: its search, of the
	// pages the try is on, and its redirects.
	served := site.RefLive
	if opt.Ref != "" {
		served = opt.Ref
	}
	ref := opt.Commit
	if ref == "" {
		ref = st.Store.GetRef(served)
	}
	if ref != "" {
		if pages, err := site.PagesAt(st.Store, ref); err == nil {
			st.Search = search.Build(ref, site.WithBlocks(pages))
		}
	}
	if st.Redirects, err = servedRedirects(root, ""); err != nil {
		return nil, err
	}
	why := ""
	st.OnTrouble = func(err error) { why = err.Error() }
	h := tryDoor(st.Handler())
	// The site at its own address where it has one, so what checks that a
	// request came from the site's own pages (a member's forms) is told
	// what a browser on the site would tell it.
	base := ownAddress(st)
	own := base.Host

	// fetch asks the site, as the browser would, following redirects on
	// the site. from is Sec-Fetch-Site: none for an address typed in,
	// same-origin for what a page of the site led to, which is what the
	// site reads to know a member's form came from its own pages. The one
	// cookie sent is the session of whom the try is signed in as.
	people := &tryPeople{st: st, now: now}
	// The last page opened, which somebody else can open too: what a form
	// that was refused answers with is at the form's own address.
	opened := u
	fetch := func(method string, at *url.URL, body io.Reader, ctype, from string) (*url.URL, *httptest.ResponseRecorder) {
		for hops := 0; ; hops++ {
			req := httptest.NewRequest(method, "/", body)
			req.URL, req.RequestURI, req.Host = at, at.RequestURI(), base.Host
			req.Header.Set("User-Agent", "quilzo-site-try")
			req.Header.Set("Sec-Fetch-Site", from)
			req.Header.Set("Sec-Fetch-Mode", "navigate")
			req.Header.Set("Sec-Fetch-Dest", "document")
			if ctype != "" {
				req.Header.Set("Content-Type", ctype)
			}
			if people.token != "" {
				req.AddCookie(&http.Cookie{Name: public.MemberCookie, Value: people.token})
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if method == http.MethodGet {
				opened = &url.URL{Path: at.Path} // not what it was told of the one before
			}
			loc := rec.Header().Get("Location")
			if rec.Code < 300 || rec.Code >= 400 || loc == "" || hops == 5 {
				return at, rec
			}
			next, err := at.Parse(loc)
			if err != nil || (next.Host != "" && next.Host != base.Host) {
				return at, rec
			}
			next.Scheme, next.Host = "", ""
			at, method, body, ctype, from = next, http.MethodGet, nil, "", "same-origin"
		}
	}
	page := func(at *url.URL, rec *httptest.ResponseRecorder) (*tryPage, *browser.Document) {
		v := &tryPage{Path: at.RequestURI(), Status: rec.Code,
			Location: rec.Header().Get("Location"), Type: rec.Header().Get("Content-Type")}
		if !strings.HasPrefix(v.Type, "text/html") {
			v.Why = whyNot(rec, why)
			return v, nil
		}
		v.Type = ""
		doc := browser.ParseDocument(rec.Body.String(), at)
		v.doc, v.Said = doc, clip(doc.Said(), 300)
		v.Title, v.Outline, v.Scripts = doc.Title, doc.Outline.Text, public.ScriptsIn(rec.Body.String())
		for _, e := range doc.Outline.Elements {
			v.Elements = append(v.Elements, viewElement{Ref: e.Ref, Role: e.Role, Name: e.Name, Consequential: e.Consequential})
		}
		sort.Slice(v.Elements, func(i, j int) bool { return refNumber(v.Elements[i].Ref) < refNumber(v.Elements[j].Ref) })
		return v, doc
	}

	res := &tryResult{Draft: draft, Steps: []triedStep{}}
	// Who opens the first page is said before anything is done on it.
	if len(steps) > 0 && steps[0].As != "" && steps[0].Open == "" {
		if err := people.become(steps[0].As); err != nil {
			return nil, err
		}
		res.As, steps = steps[0].As, steps[1:]
	}
	at, rec := fetch(http.MethodGet, u, nil, "", "none")
	var doc *browser.Document
	res.Start, doc = page(at, rec)
	for _, s := range steps {
		offset += 10 * time.Second // a person takes a while over each
		if s.Open != "" || s.As != "" {
			to, err := opened, error(nil)
			if s.Open != "" {
				to, err = viewPath("/" + strings.TrimPrefix(s.Open, "/"))
			}
			if err == nil && s.As != "" {
				err = people.become(s.As)
			}
			if err == nil {
				if why := notTried(http.MethodGet, to); why != "" {
					err = errors.New(why)
				}
			}
			if err != nil {
				res.Steps = append(res.Steps, triedStep{Did: s.did(), Refused: err.Error()})
				break
			}
			var v *tryPage
			at, rec = fetch(http.MethodGet, to, nil, "", "none")
			v, doc = page(at, rec)
			res.Steps = append(res.Steps, triedStep{Did: s.did(), Page: v})
			continue
		}
		if doc == nil {
			res.Steps = append(res.Steps, triedStep{Did: s.did(), Refused: "there is no page to act on"})
			break
		}
		if s.Fill != "" {
			ref, err := targetOf(doc, s.Fill, true)
			if err == nil {
				err = doc.Fill(ref, s.Value)
			}
			if err != nil {
				res.Steps = append(res.Steps, triedStep{Did: s.did(), Refused: err.Error()})
				break
			}
			res.Steps = append(res.Steps, triedStep{Did: s.did() + " (" + ref + ")"})
			continue
		}
		ref, err := targetOf(doc, s.Press, false)
		var send *browser.Send
		if err == nil {
			send, err = doc.Press(ref)
		}
		if err == nil && send.URL.Host != "" && send.URL.Host != base.Host && send.URL.Host != own {
			err = fmt.Errorf("it leads off the site, to %s, which a try does not follow", send.URL.Host)
		}
		if err == nil {
			if why := notTried(send.Method, send.URL); why != "" {
				err = errors.New(why)
			}
		}
		if err != nil {
			res.Steps = append(res.Steps, triedStep{Did: s.did(), Refused: err.Error()})
			break
		}
		target := *send.URL
		target.Scheme, target.Host, target.Fragment = "", "", ""
		body, ctype := encodeSend(send)
		at, rec = fetch(send.Method, &target, body, ctype, "same-origin")
		var v *tryPage
		v, doc = page(at, rec)
		res.Steps = append(res.Steps, triedStep{Did: s.did() + " (" + ref + ")", Page: v})
	}
	res.WouldHaveSent, res.Kept = log.taken()
	detail := map[string]string{"steps": fmt.Sprint(len(steps)), "draft": fmt.Sprint(draft)}
	for k, v := range by.Detail {
		detail[k] = v
	}
	record(root, audit.Record{Action: "site.try", Resource: u.Path, Outcome: audit.Success,
		Principal: by.Principal, Kind: by.Kind, Model: by.Model, Verified: by.Verified, Detail: detail})
	return res, nil
}

func (s tryStep) did() string {
	switch {
	case s.Fill != "":
		return fmt.Sprintf("fill %s with %q", s.Fill, s.Value)
	case s.Press != "":
		return "press " + s.Press
	case s.As == "":
		return "open " + s.Open
	case s.Open == "":
		return "go on as " + tryWho(s.As)
	}
	return "open " + s.Open + " as " + tryWho(s.As)
}

// Whom a try may go on as, beside the roles the site's app has.
const (
	asVisitor = "visitor"
	asMember  = "member"
	asAnother = "another member"
)

// tryWho is one of them, in a sentence.
func tryWho(as string) string {
	switch as {
	case asVisitor:
		return "a visitor who is not signed in"
	case asMember:
		return "a member"
	case asAnother:
		return as
	}
	return "somebody with the role " + as
}

// tryPeople are the accounts made up in a try's copy, one for each name it
// goes on under, so somebody who is gone back to finds what they left.
type tryPeople struct {
	st       *public.Site
	now      func() time.Time
	sessions map[string]string
	// token is the session of whoever it is now, or "".
	token string
}

func (p *tryPeople) become(as string) error {
	if as == asVisitor {
		p.token = ""
		return nil
	}
	if p.st.Members == nil {
		return errors.New("there is nobody to go on as: accounts for the site's visitors are off, in Settings")
	}
	var roles []string
	if as != asMember && as != asAnother {
		known, err := p.roles()
		if err != nil {
			return err
		}
		if !slices.Contains(known, as) {
			return fmt.Errorf("%q is nobody here: it is %s", clip(as, 60), strings.Join(append([]string{asVisitor, asMember, asAnother}, known...), ", "))
		}
		roles = []string{as}
	}
	if token, ok := p.sessions[as]; ok {
		p.token = token
		return nil
	}
	s, name := p.st.Members.Store, "The "+as+", made up"
	switch as {
	case asMember:
		name = "A member, made up"
	case asAnother:
		name = "Another member, made up"
	}
	m, _, err := s.Create(name, webauthn.Credential{ID: []byte(as), PublicKey: []byte("nobody's"), CreatedAt: p.now().Unix()})
	if err != nil {
		return err
	}
	if len(roles) > 0 {
		if _, err := s.SetRoles(m.ID, roles); err != nil {
			return err
		}
	}
	token, err := s.StartSession(m.ID)
	if err != nil {
		return err
	}
	if p.sessions == nil {
		p.sessions = map[string]string{}
	}
	p.sessions[as], p.token = token, token
	return nil
}

// roles are the ones the app's rules name.
func (p *tryPeople) roles() ([]string, error) {
	if p.st.MemberData == nil {
		return nil, nil
	}
	set, err := p.st.MemberData.Set()
	if err != nil || set == nil {
		return nil, err
	}
	var out []string
	for i := range set.Collections {
		out = append(out, set.Collections[i].Roles()...)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// encodeSend is the body a browser would send.
func encodeSend(s *browser.Send) (io.Reader, string) {
	if s.Method == http.MethodGet {
		return nil, ""
	}
	if s.Multipart {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		for _, f := range s.Fields {
			_ = mw.WriteField(f.Name, f.Value)
		}
		_ = mw.Close()
		return &b, mw.FormDataContentType()
	}
	v := url.Values{}
	for _, f := range s.Fields {
		v.Add(f.Name, f.Value)
	}
	return strings.NewReader(v.Encode()), "application/x-www-form-urlencoded"
}

// targetOf is the reference a step names: the reference itself, or what
// on the page has that name, a field for a fill and a button or a link
// for a press.
func targetOf(d *browser.Document, name string, fill bool) (string, error) {
	if _, ok := d.Outline.Elements[name]; ok {
		return name, nil
	}
	var refs []string
	for ref, el := range d.Outline.Elements {
		if !strings.EqualFold(strings.TrimSpace(el.Name), strings.TrimSpace(name)) {
			continue
		}
		press := el.Role == "button" || el.Role == "link"
		if press != fill {
			refs = append(refs, ref)
		}
	}
	sort.Slice(refs, func(i, j int) bool { return refNumber(refs[i]) < refNumber(refs[j]) })
	if !fill && len(refs) > 1 && sameLink(d, refs) {
		// The menu's Contact and the footer's: one page, whichever is pressed.
		return refs[0], nil
	}
	switch len(refs) {
	case 1:
		return refs[0], nil
	case 0:
		what := "button or link"
		if fill {
			what = "field"
		}
		return "", fmt.Errorf("no %s on the page is called %q", what, name)
	}
	return "", fmt.Errorf("%d things are called %q (%s): name one by its reference", len(refs), name, strings.Join(refs, ", "))
}

// trySteps is --fill, --press, --open and --as, kept in the order given.
type trySteps struct {
	steps *[]tryStep
	what  string
}

func (t trySteps) String() string { return "" }

func (t trySteps) Set(v string) error {
	switch t.what {
	case "press":
		*t.steps = append(*t.steps, tryStep{Press: v})
		return nil
	case "open":
		*t.steps = append(*t.steps, tryStep{Open: v})
		return nil
	case "as":
		*t.steps = append(*t.steps, tryStep{As: v})
		return nil
	}
	name, value, ok := strings.Cut(v, "=")
	if !ok || strings.TrimSpace(name) == "" {
		return errors.New("--fill takes NAME=VALUE: a field's name or reference, and what to put in it")
	}
	*t.steps = append(*t.steps, tryStep{Fill: strings.TrimSpace(name), Value: value})
	return nil
}

const siteTryUsage = "quilzo site try [PATH] [--as WHO] [--fill NAME=VALUE]... [--press NAME]... [--open PATH]... [--draft]"

// siteTryCmd is `quilzo site try`: siteTryUsage.
func siteTryCmd(root string, args []string) error {
	fs := flag.NewFlagSet("site try", flag.ContinueOnError)
	var steps []tryStep
	fs.Var(trySteps{steps: &steps}, "fill", "fill a field: its name or reference, =, and the value (again for more)")
	fs.Var(trySteps{steps: &steps, what: "press"}, "press", "press a button or follow a link, by its name or reference")
	fs.Var(trySteps{steps: &steps, what: "open"}, "open", "open another page, in the same copy")
	fs.Var(trySteps{steps: &steps, what: "as"}, "as", "go on as somebody made up: member, another member, visitor, or a role the app has")
	draft := fs.Bool("draft", false, "try the draft as it would publish")
	tplDir := fs.String("templates", "templates", "where the layouts live")
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return errMisused{errors.New("usage: " + siteTryUsage)}
	}
	path := "/"
	if len(pos) == 1 {
		path = pos[0]
	}
	if _, err := viewPath(path); err != nil {
		return errMisused{err}
	}
	if len(steps) > tryMaxSteps {
		return errMisused{fmt.Errorf("a try takes at most %d steps", tryMaxSteps)}
	}
	if *draft {
		s, err := open(root)
		if err != nil {
			return err
		}
		if err := everyDraftPage(root, s, resolveCaller(root, flagToken)); err != nil {
			return err
		}
	}
	res, err := trySiteSteps(root, *tplDir, path, *draft, steps, tryBy{Principal: osUser(), Kind: audit.KindHuman})
	if err != nil {
		return err
	}
	if w.JSON(res) {
		return nil
	}
	printSiteTry(res)
	return nil
}

func printSiteTry(r *tryResult) {
	which := "published"
	if r.Draft {
		which = "draft"
	}
	printTryPage := func(p *tryPage) {
		w.Human("%s%s%s  %d", bold, p.Path, reset, p.Status)
		if p.Title != "" {
			w.Human(" · %s", p.Title)
		}
		if p.Said != "" {
			w.Human(" · it says %q", p.Said)
		}
		w.Human("\n")
		for _, sc := range p.Scripts {
			w.Human("     %snot run: %s (%s)%s\n", dim, sc.Does, sc.On, reset)
		}
		switch {
		case p.Location != "":
			w.Human("  sends the visitor on to %s, off the site\n", p.Location)
		case p.Type != "":
			w.Human("  not a page: %s\n", p.Type)
		}
	}
	if r.As != "" {
		which += " site, as " + tryWho(r.As)
	} else {
		which += " site"
	}
	w.Human("%stried on the %s, in a copy thrown away after%s\n\n", dim, which, reset)
	printTryPage(r.Start)
	last := r.Start
	for i, s := range r.Steps {
		w.Human("  %d. %s", i+1, s.Did)
		switch {
		case s.Refused != "":
			w.Human("\n     %snot done: %s%s\n", red, s.Refused, reset)
		case s.Page != nil:
			w.Human("\n     ")
			printTryPage(s.Page)
			last = s.Page
		default:
			w.Human("\n")
		}
	}
	if last.Outline != "" {
		w.Human("\n%s\n", strings.TrimRight(last.Outline, "\n"))
	}
	w.Human("\n%swould have sent%s  ", bold, reset)
	if len(r.WouldHaveSent) == 0 {
		w.Human("nothing\n")
	} else {
		w.Human("\n")
		for _, s := range r.WouldHaveSent {
			w.Human("  %s\n", s)
		}
	}
	w.Human("%sthe copy took%s    ", bold, reset)
	if len(r.Kept) == 0 {
		w.Human("nothing\n")
	} else {
		w.Human("\n")
		for _, s := range r.Kept {
			w.Human("  %s\n", s)
		}
	}
}

// tryStepsOf is the steps an MCP call gives, each an object that fills or
// presses and says nothing else.
func tryStepsOf(v any) ([]tryStep, error) {
	if v == nil {
		return nil, nil
	}
	list, ok := v.([]any)
	if !ok {
		return nil, errors.New("steps is a list")
	}
	if len(list) > tryMaxSteps {
		return nil, fmt.Errorf("a try takes at most %d steps", tryMaxSteps)
	}
	out := make([]tryStep, 0, len(list))
	for i, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("step %d is not an object", i+1)
		}
		var s tryStep
		for k, raw := range m {
			text, ok := raw.(string)
			if !ok {
				return nil, fmt.Errorf("step %d: %s is text", i+1, k)
			}
			switch k {
			case "fill":
				s.Fill = text
			case "value":
				s.Value = text
			case "press":
				s.Press = text
			case "open":
				s.Open = text
			case "as":
				s.As = text
			default:
				return nil, fmt.Errorf(`step %d: %q is not part of a step, which has "fill" and "value", "press", "open" or "as"`, i+1, k)
			}
		}
		if why := s.wrong(); why != "" {
			return nil, fmt.Errorf("step %d: %s", i+1, why)
		}
		out = append(out, s)
	}
	return out, nil
}

// sameLink says pressing any of refs asks for the same page: links, or
// forms sent by GET with nothing in them, to one address.
func sameLink(d *browser.Document, refs []string) bool {
	var to string
	for i, ref := range refs {
		send, err := d.Press(ref)
		if err != nil || send.Method != http.MethodGet {
			return false
		}
		page := *send.URL
		page.Fragment, page.RawFragment = "", ""
		if i == 0 {
			to = page.String()
		} else if page.String() != to {
			return false
		}
	}
	return true
}
