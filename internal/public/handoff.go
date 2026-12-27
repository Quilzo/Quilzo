// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/handoff"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// Talking to a person.
//
// An assistant that declared Handoff offers, under each answer, to pass the
// conversation to somebody at the business. Choosing it is the visitor's
// decision and the first point at which anything they say is kept: the offer
// says so, and how long for, before they send.
//
// The visitor is then sent to their conversation's own address, which
// carries the secret that reaches it. That address is the only way back, so
// the page tells them to keep it, and everything about the page is set so
// it does not leak: no referrer, no caching, no indexing.
//
// The page works with no script: a person's reply appears when the page is
// loaded again, and there is a button for that. With the small first-party
// script the site serves at /ask-live.js, replies appear on their own. The
// script writes text with textContent and never markup, so a reply cannot
// become part of the page.

// handoffRoute answers /ask/NAME/handoff and /ask/NAME/c/SECRET. It reports
// whether the path was one of them.
func (st *Site) handoffRoute(w http.ResponseWriter, r *http.Request,
	a assistant.Assistant, rest string) bool {

	switch {
	case rest == "handoff":
		st.handoffOpen(w, r, a)
		return true
	case strings.HasPrefix(rest, "c/"):
		st.handoffConversation(w, r, a, strings.TrimPrefix(rest, "c/"))
		return true
	}
	return false
}

// handoffStore is where a new conversation with a is kept, for a chatbot
// that offers a person.
func (st *Site) handoffStore(a assistant.Assistant) (handoff.Store, bool) {
	if !a.Handoff {
		return handoff.Store{}, false
	}
	return st.conversationStore()
}

// conversationStore is where conversations already started are, whether or
// not their chatbot still offers a person. Withdrawing the offer stops new
// conversations; it does not end the open ones. It did: their address
// answered 404 while the Inbox still listed them as waiting and a reply
// was reported sent, although the visitor had been told the conversation
// is kept for the chatbot's days and that the address is the way back.
func (st *Site) conversationStore() (handoff.Store, bool) {
	if st.Assistants == nil || st.Assistants.Handoff == nil {
		return handoff.Store{}, false
	}
	return *st.Assistants.Handoff, true
}

// handoffAllowed spends from the same allowance as asking a question, so
// talking to a person is not a way round the rate limit.
func (st *Site) handoffAllowed(w http.ResponseWriter, r *http.Request) bool {
	ok, wait := st.questionAllowed(r)
	if !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		http.Error(w, "You have sent a lot in a short time. You can send again "+
			inAbout(wait)+".", http.StatusTooManyRequests)
		return false
	}
	return true
}

func (st *Site) handoffOpen(w http.ResponseWriter, r *http.Request, a assistant.Assistant) {
	store, ok := st.handoffStore(a)
	if !ok {
		st.notFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "use the form", http.StatusMethodNotAllowed)
		return
	}
	if !st.handoffAllowed(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, handoffForm)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "that could not be read", http.StatusBadRequest)
		return
	}
	secret, id, err := handoff.NewSecret()
	if err != nil {
		http.Error(w, "a conversation could not be started", http.StatusInternalServerError)
		return
	}
	if _, err := store.Open(a.Name, id, r.PostFormValue("q"),
		r.PostFormValue("message"), time.Now()); err != nil {
		http.Error(w, forVisitor(err), http.StatusUnprocessableEntity)
		return
	}
	if st.Assistants.HandoffEvent != nil {
		st.Assistants.HandoffEvent("handoff.open", a.Name, id, sourceOf(r))
	}
	to := "/ask/" + a.Name + "/c/" + secret
	if e, panel := embedMode(r.PostFormValue("embed")); e {
		to += "?embed=" + map[bool]string{true: "panel", false: "1"}[panel]
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// validSecret reports whether s can be a conversation's secret: URL-safe
// base64 of 24 bytes.
func validSecret(s string) bool {
	return len(s) == 32 && strings.Trim(s,
		"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_") == ""
}

// conversationView is what the visitor's page shows.
type conversationView struct {
	Assistant assistant.Assistant
	Self      string
	Messages  []handoff.Message
	Closed    bool
	Embedded  bool
	Panel     bool
	Problem   string
	Days      int
	Count     int
	// Nonce lets this page's one script run under a policy that otherwise
	// runs none.
	Nonce string
}

func (st *Site) handoffConversation(w http.ResponseWriter, r *http.Request,
	a assistant.Assistant, secret string) {

	store, ok := st.conversationStore()
	// Anything that is not a secret is answered exactly as a wrong secret is.
	if !ok || !validSecret(secret) {
		st.notFound(w, r)
		return
	}
	id := handoff.IDFor(secret)
	c, err := store.Get(a.Name, id)
	if err != nil {
		// Only a conversation that is not there is a guess; one that could
		// not be read is this server's trouble, not the visitor's doing.
		if !errors.Is(err, handoff.ErrNotFound) {
			http.Error(w, "this conversation could not be read just now", http.StatusServiceUnavailable)
			return
		}
		// About which address, by the digest the store files it under and
		// never the secret: one stale link asked for again is one wrong
		// address, and the shield counts different ones. Told the chatbot's
		// name alone, every address was the same, and a visitor reloading
		// their own expired conversation was slowed as somebody guessing.
		st.signal(ConversationGuess, a.Name+" "+id[:16], r)
		st.notFound(w, r)
		return
	}
	h := w.Header()
	// The address is the key. It must not travel to another site in a
	// Referer, sit in a cache, or be indexed.
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("X-Content-Type-Options", "nosniff")

	self := "/ask/" + a.Name + "/c/" + secret
	embedded, panel := embedMode(r.URL.Query().Get("embed"))
	view := conversationView{Assistant: a, Self: self, Embedded: embedded, Panel: panel,
		Days: a.Keep()}

	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if r.URL.Query().Get("format") == "json" {
			after, _ := strconv.Atoi(r.URL.Query().Get("after"))
			writeConversationJSON(w, c, after)
			return
		}
	case http.MethodPost:
		if !st.handoffAllowed(w, r) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, handoffForm)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "that could not be read", http.StatusBadRequest)
			return
		}
		embedded, panel = embedMode(r.PostFormValue("embed"))
		back := self
		if embedded {
			back += "?embed=" + map[bool]string{true: "panel", false: "1"}[panel]
		}
		if r.PostFormValue("end") != "" {
			if err := store.Close(a.Name, id, "", time.Now()); err != nil {
				st.notFound(w, r)
				return
			}
			if st.Assistants.HandoffEvent != nil {
				st.Assistants.HandoffEvent("handoff.close", a.Name, id, sourceOf(r))
			}
			http.Redirect(w, r, back, http.StatusSeeOther)
			return
		}
		if _, err := store.Say(a.Name, id, handoff.Visitor, "",
			r.PostFormValue("message"), time.Now()); err != nil {
			view.Problem = forVisitor(err)
			break
		}
		if st.Assistants.HandoffEvent != nil {
			st.Assistants.HandoffEvent("handoff.say", a.Name, id, sourceOf(r))
		}
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "use GET or POST", http.StatusMethodNotAllowed)
		return
	}
	if c2, err := store.Get(a.Name, id); err == nil {
		c = c2
	}
	view.Messages, view.Closed, view.Count = c.Messages, c.Closed, len(c.Messages)
	view.Embedded, view.Panel = embedded, panel
	h.Set("Content-Type", "text/html; charset=utf-8")
	allowFraming(h, a.Embed, view.Panel)
	if n, err := newNonce(); err == nil {
		view.Nonce = n
		allowLiveScript(h, n)
	}
	status := http.StatusOK
	if view.Problem != "" {
		status = http.StatusUnprocessableEntity
	}
	at := r.URL.Path
	if embedded {
		at = ""
	}
	st.writeNative(w, status, at, false, conversationTemplate, view)
}

// writeConversationJSON is what the page's script asks for: what is new
// since the n-th message. Who answered is not included; a visitor is
// answered by the business, and the name of the person at it is theirs.
func writeConversationJSON(w http.ResponseWriter, c handoff.Conversation, after int) {
	type msg struct {
		N    int    `json:"n"`
		From string `json:"from"`
		Text string `json:"text"`
		At   string `json:"at"`
	}
	out := struct {
		Messages []msg `json:"messages"`
		Closed   bool  `json:"closed"`
	}{Messages: []msg{}, Closed: c.Closed}
	for _, m := range c.After(after) {
		out.Messages = append(out.Messages, msg{N: m.N, From: m.From,
			Text: m.Text, At: m.At.Format(time.RFC3339)})
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(out)
}

// handoffOffer is the form under an answer.
func handoffAction(a assistant.Assistant) string {
	return "/ask/" + url.PathEscape(a.Name) + "/handoff"
}

var conversationTemplate = template.Must(template.New("conversation").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex, nofollow">
<title>{{.Assistant.Title}}: talking to a person</title>
<link rel="stylesheet" href="/site.css">
<link rel="stylesheet" href="/ask.css">
{{if .Nonce}}<script src="/ask-live.js" nonce="{{.Nonce}}" defer></script>{{end}}
</head>
<body class="qz-ask{{if .Embedded}} qz-embed{{end}}"><main>
{{if .Embedded}}<p class="qz-embed-title">{{.Assistant.Title}}</p>{{else}}<h1>{{.Assistant.Title}}</h1>{{end}}
<p class="qz-small"><strong>Keep this page's address</strong> to come back to
  this conversation; it is the only way back. It is kept for {{.Days}} days
  after it last moves, then deleted.</p>
<ol class="qz-thread" data-live="{{.Self}}?format=json" data-after="{{.Count}}" aria-live="polite" aria-label="Conversation">
{{range .Messages}}<li class="qz-msg qz-{{.From}}"><span class="qz-who">{{if eq .From "visitor"}}You{{else}}{{$.Assistant.Title}} team{{end}}</span><span class="qz-text">{{.Text}}</span></li>
{{end}}</ol>
{{if .Closed}}<p class="qz-greeting" data-ended>This conversation has ended.</p>
{{else}}
<p class="qz-waiting qz-small" data-waiting>Somebody will reply here. You can leave this page and come back to it.</p>
{{if .Problem}}<p class="qz-problem" role="alert">{{.Problem}}</p>{{end}}
<form method="post" action="{{.Self}}" class="qz-ask-form">
  {{if .Embedded}}<input type="hidden" name="embed" value="{{if .Panel}}panel{{else}}1{{end}}">{{end}}
  <label for="message">Add to the conversation</label>
  <textarea id="message" name="message" rows="3" maxlength="2000" required></textarea>
  <button type="submit">Send</button>
</form>
<p class="qz-actions"><a class="qz-button-quiet" href="{{.Self}}{{if .Embedded}}?embed={{if .Panel}}panel{{else}}1{{end}}{{end}}">Check for a reply</a></p>
<form method="post" action="{{.Self}}" class="qz-end">
  {{if .Embedded}}<input type="hidden" name="embed" value="{{if .Panel}}panel{{else}}1{{end}}">{{end}}
  <button type="submit" name="end" value="1" class="qz-button-quiet">End this conversation</button>
</form>
{{end}}
</main></body></html>`))

// askLiveJS asks for new messages while the page is open and visible, and
// adds them as text. First-party, no dependencies, and nothing here can turn
// a message into markup: every value goes in through textContent.
const askLiveJS = `(function () {
  "use strict";
  var list = document.querySelector("[data-live]");
  if (!list || !window.fetch) return;
  var src = list.getAttribute("data-live");
  var after = parseInt(list.getAttribute("data-after"), 10) || 0;
  var team = (document.querySelector(".qz-embed-title, h1") || {}).textContent || "";
  var started = Date.now(), timer = null, ended = false;
  function add(m) {
    var li = document.createElement("li");
    li.className = "qz-msg qz-" + (m.from === "visitor" ? "visitor" : "person");
    var who = document.createElement("span");
    who.className = "qz-who";
    who.textContent = m.from === "visitor" ? "You" : team + " team";
    var text = document.createElement("span");
    text.className = "qz-text";
    text.textContent = m.text;
    li.appendChild(who);
    li.appendChild(text);
    list.appendChild(li);
  }
  function end() {
    ended = true;
    var w = document.querySelector("[data-waiting]");
    if (w) w.textContent = "This conversation has ended.";
    document.querySelectorAll("form textarea, form button").forEach(function (e) { e.disabled = true; });
  }
  function poll() {
    timer = null;
    if (ended || document.hidden) return;
    // Thirty minutes of waiting with the page open is long enough; after
    // that the button on the page still works.
    if (Date.now() - started > 30 * 60 * 1000) return;
    fetch(src + "&after=" + after, { credentials: "omit", cache: "no-store" })
      .then(function (r) {
        // Not there any more: it expired or was removed while the page was
        // open. Asking again for an address that is not there is what
        // somebody guessing does, and the shield counts it so.
        if (r.status === 404) { end(); return null; }
        return r.ok ? r.json() : null;
      })
      .then(function (d) {
        if (!d) return;
        (d.messages || []).forEach(function (m) {
          if (typeof m.n === "number" && m.n > after && typeof m.text === "string") {
            add(m);
            after = m.n;
          }
        });
        if (d.closed) end();
      })
      .catch(function () {})
      .then(function () { if (!ended) timer = setTimeout(poll, 5000); });
  }
  document.addEventListener("visibilitychange", function () {
    if (!document.hidden && !timer && !ended) poll();
  });
  timer = setTimeout(poll, 5000);
})();
`

func (st *Site) askLiveScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write([]byte(askLiveJS))
}

// newNonce is a value for one response's script-src.
func newNonce() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	// URL-safe, so the value is the same in the header and in the
	// attribute, where html/template would escape a "+" or a "/".
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

var (
	reScriptSrc  = lazyre.New(`script-src[^;]*`)
	reConnectSrc = lazyre.New(`connect-src[^;]*`)
)

// allowLiveScript lets the conversation page run its one script, and fetch
// from this site, whatever the site's policy says about scripts elsewhere.
//
// By nonce rather than by opening script-src to 'self': this response
// allows the script tag it carries and nothing else, so a site that runs no
// script anywhere still runs none on any other page, and none on this one
// that it did not write. Like allowFraming, it rewrites only the directives
// it needs, in whichever policy header the site sends.
func allowLiveScript(h http.Header, nonce string) {
	allowScript(h, "'nonce-"+nonce+"'")
}
