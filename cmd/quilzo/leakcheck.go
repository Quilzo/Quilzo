// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quilzo/quilzo/internal/art"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/gate"
	"github.com/quilzo/quilzo/internal/member"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/search"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/webauthn"
)

// The leak check: before anything is published, the site that would be
// served is asked, at every address it has, whether it shows a member's
// record to somebody who is not that member.
//
// A member's records are each a file under their account, read on the
// site from that account's own directory (internal/public/memberdata.go),
// and nothing that reads the content store can reach them. That is the
// design, and a design is what a later change breaks without anybody
// noticing: a listing given a new source, a page that draws "your
// records", a search that indexes one more directory. So the claim is
// tested on the site itself, every time.
//
// An app shows some of what its people keep to each other, by a rule that
// says which fields and to whom. So each field is planted with a word for
// who may see it: what is for its writer and the staff is looked for in
// every answer, what is for people with an account is looked for in what
// nobody is answered, and what anybody may see is not looked for. A record
// waiting for a person to look at it, and one written before anything was
// shown to others, are planted beside it, and nothing of either is for
// anybody else, whatever the rules say today.
//
// The site is built from the commit being published, with every writer
// swapped for a throwaway directory as `site try` swaps them (tryable).
// Into that copy go two members nobody has: one who owns records in every
// collection kept for members, each field of them a canary, words made at
// random for this run, and another, signed in. Then every address the site
// serves is asked twice, by nobody and by the other member, and any answer
// that carries a canary it should not, in its body or its headers, refuses the publish
// and names the address. What each chatbot answers from is read as well.
//
// The addresses come from the site's own route table (public.Site.Patterns),
// the one its mux is built from, and leakAsks says how to ask each pattern
// with what it serves: every page, record page and generated document of
// it (public.Site.Addresses), every Markdown copy, every form, chatbot and
// collection, search for the canary, and the member's own record by its
// id. A pattern with no entry refuses the publish too, as one that would go
// unasked: an address added to the site is asked here, or nothing is
// published until it is.
//
// A site that keeps no collection for members has nothing to plant, and
// the check says so and passes at once.

// leakWords makes the words planted: the one the check asks with, which a
// search is given, and the one it looks for, which is never in a request,
// so an answer that only says back what it was asked (the search page
// does) is not taken for a leak. Random for each run, so nothing the site
// holds can be them by chance; a test fixes them, to plant them where a
// leak would be.
var leakWords = func() (ask, secret string) {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return "qzcanary" + hex.EncodeToString(b[:12]), "qzsecret" + hex.EncodeToString(b[12:])
}

// leakSeen is how much of the start of the secret word gives a leak away:
// an answer that cuts a value short still shows one.
const leakSeen = 20

// leakFound is an address that answered with the canary.
type leakFound struct {
	Address string `json:"address"`
	// As is who asked: nobody, or another member.
	As     string `json:"as"`
	Status int    `json:"status"`
	// Shows is what of the record it answered with.
	Shows string `json:"shows"`
}

// What a leak shows.
const (
	leakPrivate = "a record kept for somebody else"
	leakMembers = "what only people with an account may see"
	leakFigure  = "a figure worked out from a record kept for somebody else"
)

// leakShared is the word planted in what people with an account see of each
// other's, made from the secret so a test that fixes one fixes both.
func leakShared(secret string) string {
	sum := sha256.Sum256([]byte("shared " + secret))
	return "qzmember" + hex.EncodeToString(sum[:12])
}

// leakReport is what the check found.
type leakReport struct {
	// Collections are those kept for members, each planted with a record.
	Collections []string `json:"collections"`
	// Asked is how many requests were made.
	Asked int         `json:"asked"`
	Leaks []leakFound `json:"leaks"`
	// Unasked are patterns the site serves that the check does not know
	// how to ask.
	Unasked []string `json:"unasked"`
	// Skipped says why nothing was asked, when nothing was.
	Skipped string `json:"skipped,omitempty"`
}

// Refused is whether the report refuses a publish.
func (r *leakReport) Refused() bool { return len(r.Leaks) > 0 || len(r.Unasked) > 0 }

// leakAsk is one request of the check.
type leakAsk struct {
	Method, Path, Type, Body string
	// Stream is a response that does not end by itself (a live board),
	// read for a moment and then stopped.
	Stream bool
}

func leakGet(paths ...string) []leakAsk {
	var out []leakAsk
	for _, p := range paths {
		out = append(out, leakAsk{Method: http.MethodGet, Path: p})
	}
	return out
}

func leakPost(path, ctype, body string) leakAsk {
	return leakAsk{Method: http.MethodPost, Path: path, Type: ctype, Body: body}
}

const formType = "application/x-www-form-urlencoded"

// leakJSON is a request's body, as JSON.
func leakJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// leakEnv is what the asks are made from.
type leakEnv struct {
	// canary is the word asked with; what is looked for is beside it in
	// every field planted, and never asked.
	canary string
	// addresses are every page, record page and generated document.
	addresses []string
	pages     []string
	forms     []string
	chatbots  []string
	boards    []string
	// owned is each collection kept for members and the canary records' ids.
	owned map[string][]string
	// files are the fields of each that hold a file.
	files map[string][]string
	// apps is where pages show what an app's people keep.
	apps []leakApp
}

// leakApp is a part of a page that shows a collection.
type leakApp struct {
	page string
	public.AppOn
}

// each asks for every canary record, and with none planted for one that is
// not there.
func (e *leakEnv) each(ask func(coll, id string) []leakAsk) []leakAsk {
	var out []leakAsk
	for c, ids := range e.owned {
		for _, id := range ids {
			out = append(out, ask(c, id)...)
		}
	}
	return out
}

// sent is what a page's form for a collection sends, from this page.
func (a leakApp) sent(more ...string) string {
	v := url.Values{public.AppPage: {a.page}, public.AppKey: {a.Key}}
	for i := 0; i+1 < len(more); i += 2 {
		v.Set(more[i], more[i+1])
	}
	return v.Encode()
}

// leakAsks is how to ask each pattern the site serves, keyed as the mux
// has it. A test fails when the site serves one that is not here
// (TestEveryPatternTheSiteServesIsAskedByTheLeakCheck), and the check
// refuses to pass a site that does.
var leakAsks = map[string]func(e *leakEnv) []leakAsk{
	// Every page, and what a page is asked under: its Markdown copy, a
	// record's detail page, a component's frame, and an address no page
	// has, which the site's own 404 answers.
	"/": func(e *leakEnv) []leakAsk {
		out := leakGet(e.addresses...)
		// Each page by its name as well: a page for members only is in no
		// list of the site's addresses, and it is the page most likely to
		// draw something of a member's.
		for _, p := range e.pages {
			out = append(out, leakGet("/"+p, "/"+p+".md")...)
		}
		// And what an app shows on it, searched, and opened at each record.
		for _, a := range e.apps {
			at := public.PagePath(a.page) + "?"
			out = append(out, leakGet(at+url.Values{a.Key + "-q": {e.canary}}.Encode())...)
			for _, id := range e.owned[a.Collection] {
				out = append(out, leakGet(at+url.Values{a.Key: {id}}.Encode())...)
			}
		}
		out = append(out, leakGet("/"+e.canary, "/my/", "/my/nosuch")...)
		return out
	},
	"/manifest.webmanifest": oneAddress, "/sw.js": oneAddress, "/offline": oneAddress,
	public.NotificationsPath: oneAddress,
	"/push/subscribe": func(*leakEnv) []leakAsk {
		return []leakAsk{leakPost("/push/subscribe", "application/json", "{}")}
	},
	"/push/state": func(*leakEnv) []leakAsk {
		return []leakAsk{leakPost("/push/state", "application/json", "{}")}
	},
	"/push/unsubscribe": func(*leakEnv) []leakAsk {
		return []leakAsk{leakPost("/push/unsubscribe", "application/json", "{}")}
	},
	"/sitemap.xml": oneAddress, "/license.xml": oneAddress, public.SecurityTxtPath: oneAddress,
	"/.well-known/tdmrep.json": oneAddress, public.AssetLinksPath: oneAddress, public.ProofPath: oneAddress,
	"/.well-known/agent-card.json": oneAddress,
	"/.well-known/webfinger": func(e *leakEnv) []leakAsk {
		return leakGet("/.well-known/webfinger", "/.well-known/webfinger?"+url.Values{"resource": {"acct:" + e.canary + "@example.org"}}.Encode())
	},
	"/@": oneAddress, "/@/outbox": oneAddress, "/@/followers": oneAddress,
	"/@/inbox": func(*leakEnv) []leakAsk {
		return append(leakGet("/@/inbox"), leakPost("/@/inbox", "application/activity+json", "{}"))
	},
	"/search.json": func(e *leakEnv) []leakAsk {
		return leakGet("/search.json", "/search.json?q="+e.canary, "/search.json?q=claim")
	},
	"/search": func(e *leakEnv) []leakAsk { return leakGet("/search", "/search?q="+e.canary) },
	"/catalogue.json": func(e *leakEnv) []leakAsk {
		return leakGet("/catalogue.json", "/catalogue.json?q="+e.canary)
	},
	public.ProductsPath: oneAddress, public.ProductLinesPath: oneAddress,
	"/.well-known/ucp": oneAddress,
	"/ucp/": func(e *leakEnv) []leakAsk {
		return leakGet("/ucp/", "/ucp/catalog/search?query="+e.canary)
	},
	"/feed.xml": oneAddress, "/feed.json": oneAddress, "/site.css": oneAddress,
	"/fonts/":     func(e *leakEnv) []leakAsk { return leakGet("/fonts/" + e.canary + ".woff2") },
	art.Prefix:    func(e *leakEnv) []leakAsk { return leakGet(art.Prefix+e.canary+".jpg", art.Prefix+"blocks-640.jpg") },
	"/robots.txt": oneAddress, public.SpeculationPath: oneAddress, "/llms.txt": oneAddress,
	"/media/":  func(e *leakEnv) []leakAsk { return leakGet("/media/" + e.canary) },
	"/shared/": func(e *leakEnv) []leakAsk { return leakGet("/shared/" + strings.Repeat("0", 32)) },
	public.ReportsPath: func(*leakEnv) []leakAsk {
		return []leakAsk{leakPost(public.ReportsPath, "application/reports+json", "[]")}
	},
	"/favicon.ico": oneAddress, "/icon-192.png": oneAddress, "/icon-512.png": oneAddress,
	"/icon-maskable-192.png": oneAddress, "/icon-maskable-512.png": oneAddress, "/icon-monochrome-512.png": oneAddress,
	"/apple-touch-icon.png": oneAddress, public.NativeCSSPath: oneAddress,
	// Every form, its page and what sending it nothing answers.
	"/form/": func(e *leakEnv) []leakAsk {
		out := leakGet("/form/" + e.canary)
		for _, f := range e.forms {
			out = append(out, leakGet("/form/"+f, "/form/"+f+".css")...)
			out = append(out, leakPost("/form/"+f, formType, ""))
		}
		return out
	},
	// Every chatbot's page and what it answers from. Not a question: that
	// asks a model, which says nothing it was not given, and what it is
	// given is read whole (public.Site.AssistantKnowledge).
	"/ask/": func(e *leakEnv) []leakAsk {
		var out []leakAsk
		for _, a := range e.chatbots {
			out = append(out, leakGet("/ask/"+a, "/ask/"+a+"/knowledge.json")...)
		}
		return out
	},
	// The site asked as data, in the mode that lists the pages and
	// answers nothing a model wrote.
	"GET /ask": func(e *leakEnv) []leakAsk {
		return leakGet("/ask?query=" + e.canary + "&mode=list&streaming=false")
	},
	"POST /ask": func(e *leakEnv) []leakAsk {
		return []leakAsk{leakPost("/ask", "application/json",
			leakJSON(map[string]any{"query": e.canary, "mode": "list", "streaming": false}))}
	},
	"OPTIONS /ask": func(*leakEnv) []leakAsk { return []leakAsk{{Method: http.MethodOptions, Path: "/ask"}} },
	"/mcp": func(e *leakEnv) []leakAsk {
		out := leakGet("/mcp")
		for name, args := range map[string]map[string]any{"ask": {"query": e.canary, "mode": "list"}, "products": {"query": e.canary}, "free_times": {}, "business_details": {}} {
			out = append(out, leakPost("/mcp", "application/json", leakJSON(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
				"params": map[string]any{"name": name, "arguments": args}})))
		}
		return out
	},
	"/ask.css": oneAddress, "/agent.css": oneAddress, "/ask-live.js": oneAddress,
	// A component's frame is among the addresses of the page it is on.
	"GET /_component/{script}/{n}/{page...}": func(e *leakEnv) []leakAsk {
		return leakGet("/_component/" + e.canary + "/0/index")
	},
	"/_consent": oneAddress, "GET /consent.css": oneAddress,
	"/share": func(*leakEnv) []leakAsk { return []leakAsk{leakPost("/share", formType, "")} },
	// The account page lists the collections a member keeps records in,
	// and the other member is signed in to theirs.
	"/account": oneAddress,
	"/account/": func(*leakEnv) []leakAsk {
		return append(leakGet("/account/", "/account/recover"), leakPost("/account/signin/start", "application/json", "{}"))
	},
	"/account.js": oneAddress,
	// A page may have the name one of the site's own begins with.
	"/fonts": oneAddress, "/art": oneAddress, "/media": oneAddress, "/shared": oneAddress, "/form": oneAddress, "/board": oneAddress,
	"/live/app": oneAddress, "/live/board": oneAddress,
	"/board/": func(e *leakEnv) []leakAsk {
		out := []leakAsk{}
		for _, b := range e.boards {
			out = append(out, leakPost("/board/"+b, formType, ""))
		}
		return out
	},
	// A member's own records: each collection's list, and the canary's
	// record by its id, which only its owner may open.
	"GET /my/{collection}": func(e *leakEnv) []leakAsk {
		var out []leakAsk
		for c := range e.owned {
			out = append(out, leakGet("/my/"+c)...)
		}
		return out
	},
	"POST /my/{collection}": func(e *leakEnv) []leakAsk {
		var out []leakAsk
		for c := range e.owned {
			out = append(out, leakPost("/my/"+c, formType, ""))
		}
		return out
	},
	"GET /my/{collection}/{id}": func(e *leakEnv) []leakAsk {
		return e.each(func(c, id string) []leakAsk { return leakGet("/my/" + c + "/" + id) })
	},
	"POST /my/{collection}/{id}": func(e *leakEnv) []leakAsk {
		return e.each(func(c, id string) []leakAsk {
			return []leakAsk{leakPost("/my/"+c+"/"+id, formType, url.Values{"details": {e.canary}}.Encode())}
		})
	},
	// What an app's people keep, written to from the page that shows it:
	// nothing added, which draws the page again with what is wrong, and a
	// change made from what the record no longer says, which draws it with
	// the record. Neither changes what the other asks look for.
	"POST /app/{collection}": func(e *leakEnv) []leakAsk {
		out := []leakAsk{leakPost("/app/"+e.canary, formType, "")}
		for _, a := range e.apps {
			out = append(out, leakPost("/app/"+a.Collection, formType, a.sent()))
		}
		return out
	},
	"POST /app/{collection}/{id}": func(e *leakEnv) []leakAsk {
		out := []leakAsk{leakPost("/app/"+e.canary+"/"+strings.Repeat("0", 32), formType, "")}
		for _, a := range e.apps {
			for _, id := range e.owned[a.Collection] {
				out = append(out, leakPost("/app/"+a.Collection+"/"+id, formType, a.sent(public.AppWas, "0")),
					leakPost("/app/"+a.Collection+"/"+id, formType, a.sent(public.AppDo, "delete")))
			}
		}
		return out
	},
	// A file in what they keep, at its own address, whole and small.
	"GET /app/{collection}/{id}/{field}": func(e *leakEnv) []leakAsk {
		out := leakGet("/app/" + e.canary + "/" + strings.Repeat("0", 32) + "/file")
		return append(out, e.each(func(c, id string) []leakAsk {
			var asks []leakAsk
			for _, f := range e.files[c] {
				at := "/app/" + c + "/" + id + "/" + f
				asks = append(asks, leakGet(at, at+"?small=1")...)
			}
			return asks
		})...)
	},
	"GET /app.css": oneAddress,
	// Its live updates, read for a moment.
	"/live/app/": func(e *leakEnv) []leakAsk {
		out := leakGet("/live/app/" + e.canary + "/index")
		for _, a := range e.apps {
			out = append(out, leakAsk{Method: http.MethodGet, Path: "/live/app/" + a.Collection + "/" + a.page, Stream: true})
		}
		return out
	},
	// A link to print, the way to a checkout, and the page that asks how it
	// was, each asked for one there is not: what they open is asked above.
	"GET /go/{name}": func(e *leakEnv) []leakAsk { return leakGet("/go/" + e.canary) },
	"GET /buy/{end}": func(e *leakEnv) []leakAsk { return leakGet("/buy/" + e.canary) },
	"GET /how-was-it/{id}/{token}": func(e *leakEnv) []leakAsk {
		return leakGet(public.SaidPath + strings.Repeat("0", 32) + "/" + e.canary)
	},
	"POST /how-was-it/{id}/{token}": func(e *leakEnv) []leakAsk {
		return []leakAsk{leakPost(public.SaidPath+strings.Repeat("0", 32)+"/"+e.canary, formType, "stars=5")}
	},
	"POST /book/{service}": func(*leakEnv) []leakAsk { return []leakAsk{leakPost("/book/visit", formType, "")} },
	"GET /book/{file}":     func(*leakEnv) []leakAsk { return leakGet("/book/x.ics") },
	"GET /book/feed/{file}": func(*leakEnv) []leakAsk {
		return leakGet("/book/feed/" + strings.Repeat("0", 32) + ".ics")
	},
	"GET /events.ics": oneAddress,
	"POST /newsletter/subscribe": func(*leakEnv) []leakAsk {
		return []leakAsk{leakPost("/newsletter/subscribe", formType, "")}
	},
	"GET /newsletter/confirm":  func(*leakEnv) []leakAsk { return leakGet("/newsletter/confirm?t=x") },
	"POST /newsletter/confirm": func(*leakEnv) []leakAsk { return []leakAsk{leakPost("/newsletter/confirm", formType, "t=x")} },
	"GET /newsletter/leave":    func(*leakEnv) []leakAsk { return leakGet("/newsletter/leave?t=x") },
	"POST /newsletter/leave":   func(*leakEnv) []leakAsk { return []leakAsk{leakPost("/newsletter/leave", formType, "t=x")} },
	// A board's live updates on each page that shows one, read for a
	// moment.
	"/live/board/": func(e *leakEnv) []leakAsk {
		var out []leakAsk
		for _, b := range e.boards {
			for _, p := range e.pages {
				out = append(out, leakAsk{Method: http.MethodGet, Path: "/live/board/" + b + "/" + p, Stream: true})
			}
		}
		return out
	},
}

// oneAddress is a pattern that is one address, asked as itself.
func oneAddress(*leakEnv) []leakAsk { return nil }

// leakAsksFor is how the check asks a pattern, and false for one it does not
// know.
func leakAsksFor(pattern string, e *leakEnv) ([]leakAsk, bool) {
	ask, ok := leakAsks[pattern]
	if !ok {
		return nil, false
	}
	out := ask(e)
	if out == nil {
		// A pattern that is one address: the pattern without its method.
		path := pattern
		if _, p, found := strings.Cut(pattern, " "); found {
			path = p
		}
		out = leakGet(path)
	}
	return out, true
}

// checkLeaks runs the leak check on commit: the one about to be published,
// or, empty, the draft's.
func checkLeaks(root, commit, tplDir string) (*leakReport, error) {
	rep := &leakReport{Collections: []string{}, Leaks: []leakFound{}, Unasked: []string{}}
	set, err := memberdata.Load(root)
	if err != nil {
		return nil, err
	}
	if len(set.Collections) == 0 {
		rep.Skipped = "no collection is kept for members, so there is no member's record to leak"
		return rep, nil
	}
	rep.Collections = set.Names()
	s, err := open(root)
	if err != nil {
		return nil, err
	}
	if commit == "" {
		if commit = s.GetRef(site.RefDraft); commit == "" {
			commit = s.GetRef(site.RefLive)
		}
	}
	if commit == "" {
		rep.Skipped = "nothing is written yet, so there is no site to ask"
		return rep, nil
	}
	design, err := loadDesign(tplDir)
	if err != nil {
		return nil, fmt.Errorf("nothing to render against: %w", err)
	}
	st, err := siteFor(root, design, siteOpts{Commit: commit})
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "quilzo-leak-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if err := tryable(root, st, dir, &tryLog{}, time.Now); err != nil {
		return nil, err
	}
	if st.MemberData == nil || st.MemberData.Store == nil {
		return nil, errors.New("the collections kept for members could not be opened, so the site cannot be asked about them")
	}
	pages, err := site.PagesAt(s, commit)
	if err != nil {
		return nil, err
	}
	st.Search = search.Build(commit, site.WithBlocks(pages))
	if st.Redirects, err = servedRedirects(root, ""); err != nil {
		return nil, err
	}

	// Two members nobody has: the canary's owner, and another, signed in.
	// Into the site's own store of accounts, which tryable made empty; on a
	// site with no accounts, one of the check's own, which the site does
	// not read, so the other member asks as nobody does.
	canary, secret := leakWords()
	shared := leakShared(secret)
	// numbers are those of the planted records that whoever asks may not see,
	// in a figure or a chart (leakfigures.go).
	numbers := map[string][][]byte{}
	// leaks is what an answer shows that it should not, and nothing.
	leaks := func(answer []byte, as string) string {
		answer = bytes.ToLower(answer)
		has := func(word string) bool { return bytes.Contains(answer, []byte(word[:min(leakSeen, len(word))])) }
		switch {
		case has(secret):
			return leakPrivate
		case as != leakOther && has(shared):
			return leakMembers
		}
		if as != leakOther {
			as = leakAnybody
		}
		for _, n := range numbers[as] {
			if bytes.Contains(answer, n) {
				return leakFigure
			}
		}
		return ""
	}
	accounts := (*member.Store)(nil)
	if st.Members != nil {
		accounts = st.Members.Store
	} else if accounts, err = member.Open(dir + "/accounts"); err != nil {
		return nil, err
	}
	// Named plainly: a site may show a member's name beside what they
	// wrote on a board, and that is not one of their records.
	owner, _, err := accounts.Create("A made-up member", webauthn.Credential{ID: []byte("leak-owner"),
		PublicKey: []byte("leak-owner"), Algorithm: webauthn.AlgES256})
	if err != nil {
		return nil, err
	}
	other, _, err := accounts.Create("Another member", webauthn.Credential{ID: []byte("leak-other"),
		PublicKey: []byte("leak-other"), Algorithm: webauthn.AlgES256})
	if err != nil {
		return nil, err
	}
	session, err := accounts.StartSession(other.ID)
	if err != nil {
		return nil, err
	}
	env := &leakEnv{canary: canary, owned: map[string][]string{}, files: map[string][]string{}}
	for _, c := range leakOrder(set) {
		ids, err := plantRecords(st.MemberData.Store, c, owner.ID, canary, secret, shared, env.owned)
		if err != nil {
			return nil, err
		}
		env.owned[c.Name] = ids
		recs, err := st.MemberData.Store.All(c.Name)
		if err != nil {
			return nil, err
		}
		recs = c.WorkedAll(recs, time.Now())
		numbers[leakAnybody] = append(numbers[leakAnybody], leakNumbers(c, recs, memberdata.Visitor)...)
		numbers[leakOther] = append(numbers[leakOther], leakNumbers(c, recs, memberdata.Reader{ID: other.ID})...)
		for _, f := range c.Fields {
			if f.Kind == form.File {
				env.files[c.Name] = append(env.files[c.Name], f.Name)
			}
		}
	}
	if env.addresses, err = st.Addresses(); err != nil {
		return nil, err
	}
	for name, body := range pages {
		env.pages = append(env.pages, name)
		for _, a := range public.AppsOn(body) {
			if len(env.owned[a.Collection]) > 0 {
				env.apps = append(env.apps, leakApp{name, a})
			}
		}
	}
	sort.Strings(env.pages)
	sort.SliceStable(env.apps, func(i, j int) bool { return env.apps[i].page < env.apps[j].page })
	if forms, err := loadForms(root); err == nil {
		env.forms = forms.Names()
	}
	knowledge, err := st.AssistantKnowledge()
	if err != nil {
		return nil, err
	}
	for name, body := range knowledge {
		env.chatbots = append(env.chatbots, name)
		if shows := leaks(body, leakAnybody); shows != "" {
			rep.Leaks = append(rep.Leaks, leakFound{Address: "what the chatbot " + name + " answers from", As: leakAnybody, Shows: shows})
		}
	}
	sort.Strings(env.chatbots)
	if st.Boards != nil && st.Boards.Set != nil {
		if bs, err := st.Boards.Set(); err == nil && bs != nil {
			for _, b := range bs.Boards {
				env.boards = append(env.boards, b.Name)
			}
		}
	}

	h := st.Handler()
	host := "leak.invalid"
	if b, err := url.Parse(st.BaseURL); err == nil && b.Host != "" {
		host = b.Host
	}
	type asking struct {
		leakAsk
		as, leaked string
		status     int
	}
	var all []asking
	seen := map[string]bool{}
	for _, p := range st.Patterns() {
		asks, known := leakAsksFor(p.Pattern, env)
		if !known {
			rep.Unasked = append(rep.Unasked, p.Pattern)
			continue
		}
		for _, a := range asks {
			for _, as := range []string{"nobody", leakOther} {
				key := a.Method + " " + a.Path + " " + as + " " + a.Body
				if seen[key] {
					continue
				}
				seen[key] = true
				all = append(all, asking{leakAsk: a, as: as})
			}
		}
	}
	// Several at once, since a large site has thousands of addresses and a
	// publish waits for every one; what is found is named in their order.
	var next atomic.Int64
	var asked sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), 8) {
		asked.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= len(all) {
					return
				}
				a, cookie := &all[i], ""
				if a.as == leakOther {
					cookie = session
				}
				status, answer := leakFetch(h, host, i, a.leakAsk, cookie)
				a.status, a.leaked = status, leaks(answer, a.as)
			}
		})
	}
	asked.Wait()
	rep.Asked = len(all)
	for _, a := range all {
		if a.leaked != "" {
			rep.Leaks = append(rep.Leaks, leakFound{Address: a.Method + " " + a.Path, As: a.as, Status: a.status, Shows: a.leaked})
		}
	}
	return rep, nil
}

// Who asks, beside nobody.
const (
	leakOther   = "another member"
	leakAnybody = "anybody"
)

// leakOrder is a site's collections with each after those its records belong
// to, as far as there is such an order.
func leakOrder(set *memberdata.Set) []*memberdata.Collection {
	var out []*memberdata.Collection
	done := map[string]bool{}
	var add func(c *memberdata.Collection)
	add = func(c *memberdata.Collection) {
		if done[c.Name] {
			return
		}
		done[c.Name] = true
		for _, fl := range c.Links() {
			if to, ok := set.Get(fl.In); ok {
				add(to)
			}
		}
		out = append(out, c)
	}
	for i := range set.Collections {
		add(&set.Collections[i])
	}
	return out
}

// only is what was taken of the fields named.
func only(t memberdata.Taken, may []string) memberdata.Taken {
	t.Fields = slices.DeleteFunc(slices.Clone(t.Fields), func(f string) bool { return !slices.Contains(may, f) })
	return t
}

// plantRecords puts the canary's records in a collection: one as its rules
// show it now, one that waits for a person where the collection asks for
// that, and one written before anything of it was shown to others. Its
// owner is told who sees a record when they write it, so of the last two
// nobody else is shown anything.
func plantRecords(st *memberdata.Store, c *memberdata.Collection, owner, canary, secret, shared string, there map[string][]string) ([]string, error) {
	members, anyone := c.Shared(true), c.Shared(false)
	// However few a person may keep, these are kept.
	many := *c
	many.PerMember = memberdata.MaxPerMember
	c = &many
	words := func(private bool) memberdata.Taken {
		t := memberdata.Taken{Values: map[string]string{}, Files: map[string]memberdata.File{}}
		for _, f := range c.Fields {
			word := secret
			switch {
			case private:
			case slices.Contains(anyone, f.Name):
				word = "qzopen"
			case slices.Contains(members, f.Name):
				word = shared
			}
			// What is looked for first, so an answer that shows only the
			// start of a value shows it.
			says := word + " " + canary + " " + f.Name
			switch t.Values[f.Name] = says; f.Kind {
			case form.Record:
				// It belongs to one planted before it, whose name is one of
				// the words looked for.
				delete(t.Values, f.Name)
				if ids := there[f.In]; len(ids) > 0 {
					t.Values[f.Name] = ids[0]
				}
			case form.Number:
				t.Values[f.Name] = leakNumber(word, f.Name)
			case form.File:
				// In what is in the file and in its name, and as a picture,
				// which has a small copy too.
				k := memberdata.Kept{FileRef: form.FileRef{Field: f.Name, Name: says, Format: "png"}.Of([]byte(says)), Small: true}
				t.Files[f.Name] = memberdata.File{Kept: k, Data: []byte(says), SmallData: []byte(says)}
			}
		}
		return t
	}
	r, err := st.Add(c, owner, words(false))
	if err != nil {
		return nil, err
	}
	ids := []string{r.ID}
	if r.Held {
		if _, err := st.Let(c.Name, r.ID); err != nil {
			return nil, err
		}
		if r, err = st.Add(c, owner, words(true)); err != nil {
			return nil, err
		}
		ids = append(ids, r.ID)
	}
	if len(c.Others()) > 0 {
		before := *c
		before.Review = false
		before.Rules = slices.DeleteFunc(slices.Clone(c.Rules), func(r memberdata.Rule) bool {
			return r.Who == memberdata.Member || r.Who == memberdata.Anyone || strings.HasPrefix(r.Who, memberdata.Role+":")
		})
		if r, err = st.Add(&before, owner, words(true)); err != nil {
			return nil, err
		}
		ids = append(ids, r.ID)
		// What it said while nobody else was shown it is in its history, and
		// it is shown to others from here on.
		if c.Keeps() {
			now := words(false)
			for _, f := range c.Fields {
				if _, ok := now.Values[f.Name]; ok {
					now.Fields = append(now.Fields, f.Name)
				}
			}
			if _, err = st.Put(c, r, memberdata.Reader{ID: owner}, only(now, c.Changes(r, memberdata.Reader{ID: owner})), ""); err != nil {
				return nil, err
			}
		}
	}
	return ids, nil
}

// leakFetch asks the site once, as a browser on the site would, and
// answers the status and everything that came back: the headers and the
// body. The nth is asked from an address of its own: what the site limits
// for each caller would otherwise answer the later ones, and say nothing
// of what the address shows.
func leakFetch(h http.Handler, host string, n int, a leakAsk, cookie string) (int, []byte) {
	ctx := context.Background()
	if a.Stream {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 300*time.Millisecond)
		defer cancel()
	}
	var body io.Reader = http.NoBody
	if a.Body != "" {
		body = strings.NewReader(a.Body)
	}
	req := httptest.NewRequestWithContext(ctx, a.Method, a.Path, body)
	req.Host = host
	req.RemoteAddr = fmt.Sprintf("[2001:db8:%x:%x::1]:4000", n>>16&0xffff, n&0xffff)
	req.Header.Set("User-Agent", "quilzo-leak-check")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Origin", "https://"+host)
	req.Header.Set("Accept", "text/html,application/json;q=0.9,*/*;q=0.8")
	if a.Type != "" {
		req.Header.Set("Content-Type", a.Type)
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: public.MemberCookie, Value: cookie})
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var all bytes.Buffer
	_ = rec.Result().Header.Write(&all)
	all.Write(rec.Body.Bytes())
	return rec.Code, all.Bytes()
}

// leakGate is the check as a gate of every publish (contentGates).
func leakGate(root, tplDir string, at func() string) gate.Check {
	return gate.Check{
		Name: "member data",
		Refusal: func(n int) string {
			return fmt.Sprintf("%s would show a member's record to somebody who is not that member, or "+
				"could not be asked, so nothing was published.\n  Each is named above: an address that "+
				"answered with a made-up member's record when asked by nobody or by another member", count(n, "address"))
		},
		Run: func() (blocking, advisory []gate.Finding, err error) {
			rep, err := checkLeaks(root, at(), tplDir)
			if err != nil {
				return nil, nil, err
			}
			for _, l := range rep.Leaks {
				blocking = append(blocking, gate.Finding{Page: l.Address, Detail: "answered " + l.As + " with " + l.Shows})
			}
			for _, p := range rep.Unasked {
				blocking = append(blocking, gate.Finding{Page: p,
					Detail: "the site serves this and the leak check does not know how to ask it"})
			}
			return blocking, nil, nil
		},
	}
}
