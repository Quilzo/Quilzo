# Dismissed code-scanning alerts, and why

A dismissed alert is a security decision with no diff. Nothing in the code
changes, the alert stops appearing, and six months later the only record is a
280-character field in a web UI that nobody reviewing this repository will
think to open. So the reasoning lives here, in the tree, where it is versioned
alongside the code it is about and where being wrong about it is findable.

One entry per dismissal. Each states the rule, the flow, why the rule's claim
does not hold, and what would have to change for the dismissal to stop being
correct — because that last part is the one that decides whether this file is
worth keeping.

---

## Closed in code and by one more model, 2 January 2027

Twenty-one alerts on the pull request for 0.5.0, none dismissed.

- **Nine `go/reflected-xss`, one cause.** `tmpl.RenderTraced` draws the page
  that is changed by touching it. It is the same walk with the same escaping
  as `Render` and was missing beside it in the model. The row is there now,
  and `TestTracedIsEscapedAsRenderIs` holds what it claims: with the comments
  taken out, the traced page is the page `Render` draws, whatever the words
  on it are. It stops being true when a comment holds a value.
- **Nine `go/bad-redirect-check`.** A place on the site was told from another
  site's address by its first slash alone, here and there. `sameorigin.Path`
  asks for the second one and for a backslash too, which a browser reads as a
  slash. Two of them mattered a little: a menu entry or a product's address
  that began with `//` or `/\` was written as one of the site's own.
- **Two `go/unsafe-quoting`.** Both were escaped; they are written piece by
  piece now, as the rule can read.
- **One `go/cookie-secure-not-set`,** #59, under its own heading below.

---

## Closed by the project's own models, 25 October 2026

Every `go/reflected-xss` alert below, and every `go/cookie-secure-not-set`
alert but #59, stopped being produced. Those two rules gave twenty-two alerts
on `main`. With the changes below, the whole `security-extended` suite gives
one. None was dismissed. What changed is what the analyser knows, in a file in
this tree, and three small edits to the code. A model is a claim in the same
sense a dismissal is: it removes findings because somebody said a function is
safe. It is kept here, with what would make it wrong, for the same reason.

What forced it is the same thing that froze four files in September. A pull
request too large for the analyser to tell which lines it changed is judged
on every alert in the files it touches. The split of the security team's
tools out of Quilzo touched 413 files, and the required check failed on alerts
that `main` had carried, identically, for weeks.

### The models: `.github/codeql/extensions/quilzo-go`

Two barriers for `html-injection`, the kind the cross-site scripting queries
read. The workflow passes the pack to the analysis by name, because the action
does not load a model pack from the repository by itself.

- **`tmpl.Render`'s result.** `internal/tmpl` escapes every interpolated value
  for the place it lands, as `html/template` does, and the analyser models
  `html/template` and not this. The case for it is #64 below, and it is tested
  rather than argued there. Literal text in a template is markup its author
  wrote, which is #32's case. With the barrier, every flow through a rendered
  page stops at the render: the search box, the chatbot's question, the page
  name.
- **`tmpl.RenderMarked`'s result**, added 26 December 2026. It is what `Render`
  calls, with one thing more: a marker may write comments around the items of
  a loop, so that a preview knows which section drew what somebody points at.
  Those comments are not escaped. The one marker there is, `markSections` in
  `internal/admin/talk.go`, writes the section's place on the page as a number
  and nothing from the page. Until it was named here, the preview was reported
  as cross-site scripting at the wrapper that compresses it.
- **`scim.reply`'s value.** A SCIM reply is JSON under
  `application/scim+json`, and the admin sends `nosniff` on every response.
  The analyser lost the content type at the wrappers the bytes pass through
  and reported provisioning requests as cross-site scripting at `compress`.

### The code

- **The preview panel's escapers are functions with names.** `esc` was a local
  variable holding `html.EscapeString`, which escapes exactly the same and
  which the analyser cannot see through. The links used `url.QueryEscape` and
  nothing else. They now go through `urlArg`, which query-escapes for the URL
  and then escapes the result for the attribute it sits in. The second step
  changes nothing the first produces. Each layer escaping for its own place is
  also what the analyser can follow.
- **`behindTLSProxy` has no `return false`.** The section on cookies below says
  the rule "wants a constant". That was the wrong reading, and so was the fix
  it describes as not working. The rule reports a cookie when a `false` written
  in the source can reach `Secure`, or when no boolean reaches it at all. The
  two early returns for "no settings" were such a `false`, and they reached
  every cookie through the `||`. The function now answers
  `cfg != nil && cfg.Bool(...)`, which is the same answer for every input. All
  thirteen conditional cookies stopped being reported. Nothing about when
  `Secure` is set has changed, and the argument below for why it stays
  conditional still stands.

### What would make these models wrong

- **A second way to make a `tmpl.Markup`**, or `walk` writing a value
  unescaped anywhere else. That would make `Render`'s output unsafe, and the
  barrier would hide it. `TestWhatAVisitorTypesIsEscapedInTheOwnersOwnPageToo`
  is what catches the first; the barrier makes it the only thing.
- **A marker given to `tmpl.RenderMarked` that writes anything from a page.**
  `TestAMarkedPageEscapesWhatItSays` holds the one there is to numbers.
- **A template rendered from a source that is not gated on `edit-draft`**:
  the condition already written under #32.
- **`scim.reply` writing anything but JSON**, or `nosniff` leaving the admin's
  security headers.
- **Any new entry in the pack without a paragraph here.** A barrier with no
  reason is a dismissal with no record, which is what this file exists to
  prevent.

---

## `go/reflected-xss` — alerts #32, #33, #34, #40

> **25 October 2026:** no longer produced. See *Closed by the project's own
> models* above. The argument below is what the `tmpl.Render` barrier rests on.

> **September 2026, later:** these were written up as dismissed and were still
> open on GitHub. The repository requires a second person to approve a
> dismissal, and the requests had never been filed. Alert #32 has also been
> renumbered #63 by a change to the file it is in; it is the same sink. The
> requests for #33, #34, #40 and #63 were filed on 30 September 2026 with this
> section as the reason.

> **9 October 2026:** the requests are still waiting. Nobody but the one
> maintainer can approve them, and GitHub does not let a requester approve
> their own. Read again against the SARIF of `main` (analysis 1914260928),
> each alert has four flows, not one: the proposal (`assist.go`, the
> `proposal` field), the instruction and the fix note on the same screen,
> and one per sink from the request itself (the page name from the path in
> `public.go`, the search query in `searchpage.go`, the preview name and the
> request body in `server.go`). The last kind reaches the data, where
> `internal/tmpl` escapes it, the case #64 below sets out. So no change to
> the assist route alone can close them; the analyser does not model this
> program's template engine as escaping, and they stay open until the
> requests are approved or the repository stops requiring a second person.
>
> Reading the flow again did find something, about the route rather than
> the rule. The proposal and the model's name came back from the browser
> unchecked, and the accepted pages are recorded as generated by that
> model: anybody who could edit could have their own words recorded as a
> model's, under any model's name. The accept form now carries a seal, an
> HMAC over who asked, the model and the proposal under the server's
> per-process key, and `TestOnlyTheProposalTheAssistantWroteIsAccepted`
> refuses an unsealed one, another model's name, changed pages and somebody
> else's.

> **24 December 2026:** the route is gone, and the first two of the four
> flows with it. The Assistant screen is a conversation now: a model's answer
> is kept on the server, and a button sends the number of the turn it is
> about. Nothing a model wrote comes back from a browser, so there is no
> proposal to seal and the seal went too. What follows is kept as the reason
> the alerts were dismissed when they were. `quilzo assist` still reads a
> proposal, from the model and not from a request.

**Dismissed** September 2026 as *false positive*.

| alert | sink |
|---|---|
| #32 | `internal/admin/server.go` — `w.Write` of rendered admin page |
| #33 | `internal/public/detail.go` — `w.Write` of rendered detail route |
| #34 | `internal/public/public.go` — `w.Write` of rendered page |
| #40 | `internal/public/searchpage.go` — `w.Write` of rendered search page |

### The flow, from the SARIF rather than from a guess

All four share a single source: `r.FormValue("proposal")` at
`internal/admin/assist.go:178`. The 40-odd step path runs
`assist.ParseProposal` → `Proposal.Templates` → `tmpl.Parse` → literal text
nodes → `tmpl.Render` → `w.Write`.

The step that matters is which half of the template it reaches. **It does not
reach the data.** `internal/tmpl` escapes interpolated values with
`html.EscapeString`, and `escapeURL` replaces a scheme that can execute with
`#unsafe-url` rather than emitting it. It reaches the **template source**, and
comes out as literal text, which a template engine emits verbatim because
literal text in a template is markup.

So CodeQL traced something real. Reading it is what found the gap that
[#90](https://github.com/Quilzo/Quilzo/pull/90) closed. The dismissal is about
the rule's conclusion, not its dataflow.

### Why the rule's claim does not hold

**It is not reflected.** The value is written to templates in the store and
rendered on later requests. Nothing is echoed into the response of the request
that carried it. `go/reflected-xss` is the wrong rule for a stored flow, and
the stored version of the question is answered below.

**No privilege boundary is crossed.** The route is gated on
`auth.ActEditDraft`. That is the same action gating the direct template editor
— `internal/admin/design.go:77` and `internal/admin/nav.go:77`, where the
Design screen is declared with `auth.ActEditDraft`. `internal/auth` defines six
actions (`view`, `edit-draft`, `publish`, `rollback`, `grant`,
`manage-tokens`) and none is template-specific, so template authoring is
`edit-draft` everywhere. Any principal who can reach `/assist` can already
hand-write the same HTML in the template editor. An editor emitting markup they
chose is the feature, not the finding.

**Model-proposed source cannot carry executable markup.** `assist.Validate`
refuses `{% raw %}` escaping opt-outs, and since #90 also refuses `<script>`
elements, script references, inline event handlers and `javascript:`,
`vbscript:` and `data:` URLs (`internal/assist/executable.go`), with a test of
each way such markup can be written.

**Public responses carry `script-src 'none'`.** Asserted by tests in
`internal/csp` and `internal/public`. Listed last deliberately: it is the
second line, and a dismissal that leaned on it would be arguing the browser
declines to run script this program emitted, which is a weaker claim than not
emitting it.

### What would make this dismissal wrong

Written down because a dismissal with no expiry condition is a decision nobody
can revisit.

- **A template-authoring privilege separate from `edit-draft`.** If a role is
  ever able to edit drafts but not templates, the assist route stops matching
  the template editor and becomes an escalation. Adding an action to
  `internal/auth` is the signal to re-read this.
- **`assist.Validate` losing the executable-markup refusal.** The tests in
  `internal/assist/executable_test.go` are what hold this, and deleting them is
  the event to watch for rather than the check itself changing.
- **A route rendering a template from a source that is not gated on
  `edit-draft`** — anything accepting template markup from an unauthenticated
  request, or from content rather than from an editor.

### The thing this dismissal also fixed, which is not a reason for it

These four alerts froze `internal/public/public.go`,
`internal/public/detail.go`, `internal/public/searchpage.go` and
`internal/admin/server.go`. CodeQL reports pre-existing alerts in *changed*
code as new, and `CodeQL` is a required check on `main`, so any edit to those
four files failed it — which is how
[#89](https://github.com/Quilzo/Quilzo/pull/89) came to be merged with
`--admin` after the SPDX header pass moved every line in the repository by
three.

That is a reason to resolve these alerts honestly. It is not a reason to call
them false, and it is recorded here in that order so nobody later reads the
convenience as the motive.

---

## `go/reflected-xss` — alerts #64, #65

> **25 October 2026:** no longer produced, by the same barrier. The test
> named below is now the check the barrier depends on.

**Dismissed** 30 September 2026 as *false positive*.

| alert | sink |
|---|---|
| #64 | `internal/public/ask.go` — `w.Write` of the conversation, drawn through the owner's own "ask" page |
| #65 | `internal/public/counted.go` — `statusWriter.Write`, a response wrapper |

### #64: the flow, and why the claim does not hold

Here the value **does** reach the data, which is what separates this from the
four above. What a visitor types in the question box (`r.FormValue("q")`) is
put in the template context as `ask.question` and rendered by `internal/tmpl`
on the same request. That is a reflected flow, and the rule is right to look.

It is not a vulnerability because `internal/tmpl` escapes every interpolated
value for the place it lands: `html.EscapeString` in an element and in an
attribute, `escapeBare` in an unquoted one, and `escapeURL` in a link, which
replaces a scheme that can execute with `#unsafe-url`. The layout is the
owner's, and the value is never part of the template source.

**This is tested rather than argued.**
`TestWhatAVisitorTypesIsEscapedInTheOwnersOwnPageToo` publishes an "ask" page,
gives it a layout that puts the question in an element, an attribute and an
`href`, and posts a script tag, an attribute break-out, a `javascript:` URL and
an event handler, with a script in the query string as well. It fails if any of
them arrives as markup, and it was confirmed to fail when the engine's
attribute escaping is removed. The built-in page, which uses `html/template`,
has `TestWhatAVisitorTypesIsEscaped`.

### #65: why the claim does not hold

`statusWriter` wraps the response so the site can tell whether a page was
served. Its `Write` passes the bytes it is given to the writer underneath and
adds nothing. It sits in front of every handler, so every flow CodeQL follows
into any handler's response also passes through it, and the alert is those
flows reported a second time at the wrapper. Each handler's own sink is the
place to judge them, and each has its own alert or its own entry here.

### What would make these wrong

- A second way to make a `tmpl.Markup`, the one type `internal/tmpl` writes
  out as it is. Today only `tmpl.Prose` returns one, and it escapes what it is
  given before adding its own fixed tags. A constructor that did not would
  make #64 real the moment a visitor's input reached it.
- `statusWriter.Write` changing what it writes, rather than passing it on.

---

## `go/reflected-xss` — alerts #60, #61

> **25 October 2026:** no longer produced. Every flow that reached these
> wrappers is stopped by a model or closed in the preview panel.

**Dismissal requested** as *false positive*.

| alert | sink |
|---|---|
| #60 | `internal/compress/compress.go` — `writer.Write`, passing bytes to the gzip stream or the response |
| #61 | `internal/compress/compress.go` — `writer.start`, writing what was held while deciding whether to compress |

`compress.writer` wraps the response to decide whether a body is worth
compressing. It holds the first bytes, then writes exactly what it was given,
compressed or not. It adds nothing and changes nothing but the encoding. Like
`statusWriter` in #65, it sits in front of every handler, so every flow the
analyser follows into any response is reported again here. Each handler's own
sink is where the question is answered.

What would make this wrong: the wrapper writing anything it was not handed —
an error page of its own that included part of the request, for instance.

---

## `go/cookie-secure-not-set` — alerts #42–#50, #59, #66

> **25 October 2026:** all but #59 closed in code; see above. #59, the
> studio's cookie, sets no `Secure` at all and stays as written here.
>
> **2 January 2027:** #59 closed in code too. The studio's cookie is `Secure`
> now. Chromium and Firefox keep one from loopback; what does not is Safari,
> and there is no Quilzo for a Mac any more.

**Dismissed** September 2026 as *won't fix*.

> **September 2026, later:** as with the alerts above, these were never
> dismissed on GitHub because the requests were not filed. They were filed on
> 30 September 2026, together with two that have appeared since: #66, a second
> number for the sign-in cookie in `internal/admin/server.go`, and #59, the
> cookie in `internal/studio/studio.go`. #59 is a stronger case of the same
> argument: that server only ever listens on loopback, so it sets no `Secure`
> attribute at all and says so in a comment.

Nine alerts, one per place this program sets a cookie:
`internal/admin/oidcauth.go`, `nav.go` (two), `passkeys.go`, `sidebar.go`,
`start.go`, `server.go` (two), `theme.go`.

### What the rule wants

*"Cookie 'Secure' attribute is not set to true."* It wants the literal `true`.
Every one of these sets it conditionally:

```go
Secure: r.TLS != nil || s.behindTLSProxy(),
```

So the rule is correct on its own terms — the attribute is not set to `true`,
it is set to an expression that is sometimes false — and it is unsatisfiable
here without changing behaviour for the worse.

> **9 October 2026, corrected.** The reason below was true when written and
> is now true of one browser. Tested that day: Chromium 149 keeps a `Secure`
> cookie set over plain HTTP from `http://127.0.0.1` and from
> `http://localhost`, and drops it from a LAN address. Firefox has done the
> same since version 75 and Chromium since 89 (MDN, *Set-Cookie*, `Secure`).
> Safari refuses a `Secure` cookie from `http://localhost` (the latest reports
> are from 2024, [WebKit bug 232088](https://bugs.webkit.org/show_bug.cgi?id=232088);
> not tested here, as no WebKit was at hand), so
> `Secure: true` would leave a Mac user of `quilzo serve` on its default
> address unable to sign in. That, and not every browser, is why these stay
> conditional. Three more appeared since and are the same call: #79 and #80
> (the agent interface's sign-in, `internal/admin/agentinterface.go`) and #81
> (signing out an idle session, `internal/admin/idle.go`). If Safari changes,
> make `Secure` unconditional and close all of them in code.

### Why it is not being fixed

**A Secure cookie over plain HTTP is dropped by the browser.** The admin binds
to loopback by default, deliberately; the comment on the sign-in cookie has
said the consequence for as long as the cookie has existed:

> or the cookie is refused on a loopback deployment and nobody can sign in at
> all — which is how a security attribute gets removed permanently by whoever
> is trying to get their work done.

Setting `Secure: true` unconditionally would make `quilzo serve` unable to sign
anybody in on its default configuration. The realistic outcome of that is not a
more secure deployment; it is an operator deleting the attribute.

**The condition is the control, not the absence of one.** `Secure` is set
whenever the connection is TLS, and whenever the deployment declares that TLS
is terminated in front of it (`admin.behind_tls_proxy`). What is left
uncovered is plain HTTP with no such declaration, which is loopback — where
there is no network path for the cookie to leak over.

**The rest of the hardening does not depend on this.** These cookies are
`HttpOnly` and `SameSite=Strict`, the site serves `script-src 'none'`, and the
session cookie is refused from a query parameter so it never reaches a log or
a referrer.

### An attempt that did not work, recorded because it did not

These first appeared when the eight call sites moved from
`Secure: r.TLS != nil` to `Secure: s.secureCookie(r)`, so the initial reading
was that the analysis had lost track of a method call. #108 put the comparison
back at each call site for that reason. **It did not close the alerts** — the
analysis had never been following the comparison; it wants a constant.

That change is kept, because a security decision written where it is made is
easier to review than one behind a call, but it should not be described as
having fixed anything.

### What would make this dismissal wrong

- **The admin defaulting to a non-loopback address.** The whole argument rests
  on the uncovered case being loopback. If `serve` ever binds more widely by
  default, `Secure` needs to be unconditional and sign-in needs another way to
  work.
- **`admin.behind_tls_proxy` being removed**, or defaulting to something other
  than off, which would change what the uncovered case is.
- **`SameSite=Strict` or `HttpOnly` going away** from any of these nine. They
  are what makes a medium finding a medium finding rather than a high one.

---

## `go/url-redirection-from-remote-source` — the note handlers

**Fixed in code, and closed by the analyser** on 30 September 2026. Seven alerts by the end of
September 2026 (#51–#56 and #58): the two note handlers, `/sidebar`, `/theme`,
two in `checked.go` and one in `mediafocus.go`, all the same call.

What this section says below is still true of `backTo`. What changed is that
the redirect no longer relies on it alone. All seven now go through `goBack`,
which asks `isLocalURL` about the destination at the redirect itself and sends
the browser to `/` if the answer is no. `isLocalURL` does not rebuild anything:
it accepts a rooted path with one slash, no backslash, no control character and
nothing a parser reads as a scheme or a host, and
`TestOnlyAPlaceOnThisServerIsSomewhereToGoBackTo` pins that. The point is a
check that sits beside the sink and can be read on its own, which is also the
shape the analyser follows.

The original entry, kept:

Recorded here because the alerts are open, the code is believed correct, and
the belief needs to be checkable by somebody who did not write it.

| alert | sink |
|---|---|
| — | `internal/admin/notes.go:157` — `http.Redirect(w, r, backTo(r), …)` |
| — | `internal/admin/notes.go:177` — the same, on the resolve handler |

### The flow

`backTo` reads `r.FormValue("back")` — a hidden field every screen renders so
that a form post returns to the screen it was made from. It has to be a form
field rather than the `Referer` header, because every admin response sets
`Referrer-Policy: no-referrer`; that is the bug fixed in "Hiding the menu
leaves you on the screen you were reading", and the field is the fix.

The value goes through `safeLocalPath` before it is used. The analyser does not
follow that, so it sees a request value reaching a redirect.

### Why these two and not the others

`/sidebar` and `/theme` have had the identical call since the field existed.
They are not flagged because they are not changed code, and CodeQL reports
alerts in what a pull request touches. Fixing the flow would clear all four;
dismissing these two would leave the other two unflagged and unexamined, which
is the worse of the two shapes.

### What was checked, by hand, against a running server

Every hostile value stays on this origin:

| `back=` | `Location` |
|---|---|
| `https://evil.test/x` | `/` |
| `//evil.test/x` | `/` |
| `http://evil.test` | `/` |
| `javascript:alert(1)` | `/` |
| `\\evil.test\x` | `/` |
| `/%2F%2Fevil.test` | `/` |
| `/../../etc/passwd` | `/` |

`TestTheReturnFieldCannotLeaveThisServer` asserts the shape rather than a
hostname: rooted, single slash, no scheme, no authority. Asserting on a
hostname would pass for the wrong reason the day somebody picks a different
example domain.

### The thing the alert found, which is a reason to keep the rule on

`safeLocalPath` used to normalise. `/../../etc/passwd` became `/etc/passwd` and
a redirect was issued to it — local, so never the open redirect this rule is
about, and still the wrong answer. No screen here produces a path with `..` in
it, so one that arrives was tampered with or mangled, and repairing it and
sending somebody to the repaired version is a guess. It now returns `/`.

So the rule was right that the value was unverified even though the outcome was
safe, which is the case worth writing down: an alert that is a false positive
about its own claim can still be pointing at something.

### What would make this wrong

- `safeLocalPath` gaining a branch that returns anything other than its input
  or a constant. That is the property a reader can check by looking at it, and
  it is what the two tests above pin.
- A caller using `r.FormValue("back")` directly rather than through `backTo`.
- The `Referrer-Policy` header being relaxed, which would make the Referer
  branch of `backTo` reachable again and put a second source into the same
  sink.

---

## `go/log-injection` — alerts #37, #38, #62

**Fixed in code**, not dismissed.

> **9 October 2026:** #62 was still open, and rightly. The finding's excerpt,
> printed on the line under it, went through `forTerminal`, which keeps a
> line break on purpose, so an excerpt could still start a line that read
> as the program speaking. It now goes through `onOneLine`, as `quilzo scan`'s
> excerpt line does too.

Three places in `cmd/quilzo/main.go` printed a value to the terminal inside a
line of this program's own output: the commit that was published, the file a
preview was written to, and the rule, criterion and detail of an accessibility
finding. The third is the real one. A finding's detail is built from page
content, and page content is written by whoever can edit a page; a line break
in it starts a new line that reads as the program speaking, and an escape
sequence can rewrite lines already printed. The excerpt beside it was already
passed through `forTerminal`; the detail was not.

All three now go through `onOneLine`, which applies `forTerminal` and then
replaces line breaks. The order matters: the first version replaced the breaks
first, and the analyser closed one alert and kept two, because `forTerminal`
deliberately keeps a newline and so ran after the step that removed them.

#38 was not the file name. It was the rendered page itself, printed by
`quilzo render`. That output is the page, so it cannot be put on one line; it
now goes through `writeRendered`, which writes it exactly to a file or a pipe
and makes control characters visible only when a person is reading it in a
terminal. An escape sequence in a page somebody else wrote was otherwise able
to act on the terminal of whoever previewed it. The first two could not have carried anything — one is
a hash and the other is the operator's own argument — and are changed anyway,
because a rule that every value printed inside a line is cleaned is easier to
keep than a list of the ones that did not need it.

---

## `go/clear-text-logging` — `cmd/quilzo/agentcmd.go:651` (628 when first reported) and `cmd/quilzo/agentearned.go:282`

**Resolved in code, 18 November 2026.** Dismissing these did not last: each
merge moved the lines the path runs through, and the scanner raised the same
finding again as a new alert. The driving model is now named from its
configuration (`assist.ConfiguredModel`, which reads `QUILZO_MODEL`), not
asked of the model that also holds the key, so no path from the key reaches
either line. `TestTheDrivingModelIsNamedFromItsConfiguration` holds that.
What follows is the analysis that showed the finding was false, kept as the
record of why.

### The flow, from the SARIF

The CodeQL job prints every result with its whole path ("List the results"),
so this is read, not guessed. Both alerts share one source and most of one
path:

- **Source** `internal/assist/assist.go:603`: `APIKey: key`, the model's key
  written into the `HTTPModel` the direct, non-gateway model is built as.
  `APIKey` is a field name the rule treats as a password.
- **The step that matters** `cmd/quilzo/agentearned.go:84`:
  `evals.Served{Model: m.Name()}` in `servedBy`. `HTTPModel.Name` returns
  `h.Model`, the model's name. Go's taint tracking takes a read of any field
  of a struct that holds a tainted field as tainted, so the name is reported
  as if it were the key.
- **Sinks**: `internal/evals/earned.go:115` puts the name in "evaluated on
  X; Y is driving", and the two lines print that reason: `quilzo agent run`'s
  note that an evaluation no longer earns anything, and `quilzo agent earned`.

### Why the rule's claim does not hold

What reaches the terminal is the name of the model and of the route, the
same text `quilzo agent show` and the Evaluations screen print. No step on
the path reads `APIKey`; the only read of it in the program is
`HTTPModel.prepare`, which puts it in a request's `Authorization` header and
nowhere else.

### Why it is not changed in code

The path can be cut only by not asking the model object its name: building
the driving model's identity from configuration instead of from the model
`agentRunModel` makes. That identity is what earned autonomy compares with the
model an evaluation measured, and the two agreeing is the point of the
comparison (see `drivingModel` and the gateway's `Serves`). A second way of
working out "which model drives this agent" is a second thing that can
disagree with the first, in a check whose failure grants autonomy nobody
measured. Renaming the field so the rule no longer recognises a key was
considered and refused: it would hide the next real flow from the same rule.

### What would make this dismissal wrong

Any code that formats a whole `HTTPModel`, a `gateway.Guarded` or an
`assist.Model` with `%v` or `%+v`, or that reads `APIKey` anywhere but
`prepare`. Either would put the key itself on this path. The check is a grep
for `APIKey` in non-test code: today it finds the field, the two places that
write it (`assist.NewHTTPModelAt` and the gateway's routes in
`cmd/quilzo/gatewaycmd.go`) and the reads in `prepare`, and nothing else.
