// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package browser

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/cdp"
)

// The browser's actions, performed for a run.
//
// Each is one step of the run: the session has already checked that the
// declaration holds it, the breaker has had its say, and a click that
// commits to something has already been seen by a person (Weighs). What is
// left is to do it, on the one browser this run has, and to say what
// happened in words the model can use.
//
// Opening a page and pressing something on it answer with the page's
// outline as it is afterwards, so the model sees where it landed without
// spending a step to read it.

// Driver performs the browser's actions for one run.
type Driver struct {
	Session *agent.Session
	// Launch starts the browser, on first use: in the agent's box.
	Launch func(ctx context.Context) (*cdp.Browser, error)
	// Rule is what every request a page makes is held to; the
	// declaration's hosts when nil.
	Rule Rule
	// ProxyUser and ProxyPass answer the box's proxy.
	ProxyUser, ProxyPass string
	// Secret reads a sealed credential by name.
	Secret func(name string) (string, error)
	// Frames keeps a picture of the page after each action, and of what a
	// person is asked about, for the run's record. Nil keeps none.
	Frames func(Frame)
	// Live is handed what the page shows now, at most once a second while
	// it changes, for a person watching the run. Nil sends nothing.
	Live func(jpeg []byte)
	// Picture hands a screenshot to a model that reads pictures. Nil means
	// this run's model reads text only.
	Picture func(png []byte)
	// Own is the host of the owner's own site, where a button outside a
	// form is pressed without asking unless its name says what it does.
	Own string
	// Refused is told about each request the rule refused.
	Refused func(Refusal)
	// Plain allows http, for tests on loopback only.
	Plain bool
	// Files is the run's workspace, for saving a page or a download into
	// and putting a file into a page from. Nil when the agent has none.
	Files Files
	// Downloads is a folder the browser may write a download into while
	// browser_download waits for one; empty allows none.
	Downloads string

	mu      sync.Mutex
	browser *cdp.Browser
	page    *cdp.Page
	stops   []func()
	outline Outline
	read    bool
	// focus is the outline reference last pressed, kept for a model that
	// types where it last pressed rather than naming a field. It is this
	// program's own notion, cleared when a page is opened, and a type still
	// re-checks the element it names before anything is typed.
	focus string

	// What happened on the page between actions: dialogs it showed and
	// requests the rule refused. Its own lock, since the page does these
	// while an action holds mu.
	nmu     sync.Mutex
	said    []string
	refused map[string]int
	// console is what the page logged since browser_console last read it,
	// and consoleLost how much more there was than is kept.
	console     []consoleLine
	consoleLost int
	// secrets are the credentials this run has typed, as they could
	// appear in text; nothing the driver says or keeps carries them.
	secrets []string
}

// Frame is a picture of the page.
type Frame struct {
	Op string
	// At is the page's address.
	At   string
	JPEG []byte
	// Asking is why a person is being asked, with the element outlined in
	// red on the picture; empty for a picture after an action.
	Asking string
}

// Performs reports whether the driver performs an action.
func Performs(a agent.Action) bool { return a.Tool == "" && a.Delegate == "" && agent.IsBrowser(a.Op) }

// Perform wraps a run's performer: the browser's actions here, the rest
// passed on. Nothing it says carries a credential the run signed in with:
// every answer and error is redacted on the way out (redact).
func (d *Driver) Perform(next func(context.Context, agent.Action) (string, error)) func(context.Context, agent.Action) (string, error) {
	return func(ctx context.Context, a agent.Action) (string, error) {
		if !Performs(a) {
			return next(ctx, a)
		}
		if err := d.Session.Check(a.Op); err != nil {
			return "", err
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		out, err := d.perform(ctx, a)
		if d.page != nil && a.Op != "browser_read" {
			d.frame(ctx, a.Op, "", 0)
		}
		if extra := d.happened(); extra != "" {
			if err != nil {
				err = fmt.Errorf("%w\n%s", err, extra)
			} else {
				out += "\n" + extra
			}
		}
		if err != nil {
			return "", redacted{err, d.redact(err.Error())}
		}
		return d.redact(out), nil
	}
}

// redacted is an error with the run's credentials taken out of what it
// says, still matching what it wraps.
type redacted struct {
	err error
	msg string
}

func (r redacted) Error() string { return r.msg }
func (r redacted) Unwrap() error { return r.err }

// redact takes every credential this run has typed out of text, in the
// forms an address would carry it as well as plain.
func (d *Driver) redact(s string) string {
	d.nmu.Lock()
	defer d.nmu.Unlock()
	for _, v := range d.secrets {
		s = strings.ReplaceAll(s, v, "[credential]")
	}
	return s
}

// keepSecret remembers a credential's value so nothing says it.
func (d *Driver) keepSecret(v string) {
	if len(v) < 3 {
		// Too short to take out of text without taking out words.
		return
	}
	d.nmu.Lock()
	defer d.nmu.Unlock()
	for _, f := range []string{v, url.QueryEscape(v), url.PathEscape(v), strings.ReplaceAll(url.QueryEscape(v), "+", "%20")} {
		if !slices.Contains(d.secrets, f) {
			d.secrets = append(d.secrets, f)
		}
	}
}

// Weighs says why an action commits to something a person should see
// first, and keeps a picture of it with the element outlined. What it
// cannot weigh (no page, an undeclared credential, a reference not on the
// outline) it leaves to the action, which refuses it without asking.
func (d *Driver) Weighs(a agent.Action) string {
	if !Performs(a) {
		return ""
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.page == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	switch a.Op {
	case "browser_key":
		return d.weighKey(ctx, a)
	case "browser_upload":
		return d.weighUpload(ctx, a)
	case "browser_download":
		e, ok := d.outline.Elements[str(a, "ref")]
		if !d.read || !ok {
			return ""
		}
		why := d.weigh(ctx, "browser_click", e)
		if why != "" {
			why = d.redact(why)
			d.frame(ctx, a.Op, why, e.Backend)
		}
		return why
	case "browser_sign_in":
		name := str(a, "credential")
		cred, ok := d.decl().CredentialFor(name)
		if !ok || d.host(ctx) != cred.Host {
			return ""
		}
		why := fmt.Sprintf("it signs in to %s with %s", cred.Host, name)
		pw, _ := d.passwordField(ctx)
		d.frame(ctx, a.Op, why, pw)
		return why
	case "browser_click", "browser_choose":
		if !d.read {
			return ""
		}
		var e Element
		var ok bool
		if a.Op == "browser_click" && str(a, "ref") == "" {
			// A point, from a vendor's adapter: weighed as the element it
			// names, so what a person is shown is what will be pressed.
			if x, y, is := at(a); !is {
				return ""
			} else if _, el, err := d.elementAt(ctx, x, y); err != nil {
				return ""
			} else {
				e = el
			}
		} else if e, ok = d.outline.Elements[str(a, "ref")]; !ok {
			return ""
		}
		why := d.weigh(ctx, a.Op, e)
		if why != "" {
			why = d.redact(why)
			d.frame(ctx, a.Op, why, e.Backend)
		}
		return why
	}
	return ""
}

// weigh is why pressing or choosing in an element commits to something:
// what it is called, what the page says it does, and, once the run holds
// something private, whether it leads to another host.
func (d *Driver) weigh(ctx context.Context, op string, e Element) string {
	here := d.host(ctx)
	what := fmt.Sprintf("it presses %s %q on %s, and ", e.Role, e.Name, here)
	if op == "browser_choose" {
		what = fmt.Sprintf("it chooses in %s %q on %s, and ", e.Role, e.Name, here)
	}
	facts, ferr := d.page.Facts(ctx, e.Backend)
	switch {
	// What it does, said first, whatever language its name is in.
	case op == "browser_click" && ferr == nil && facts.Method != "":
		return what + fmt.Sprintf("the page says that it makes a %s request, which would send something", strings.ToUpper(facts.Method))
	case op == "browser_click" && ferr == nil && facts.Submits && facts.FormMethod == "post":
		return what + "it submits a form, which would send what is in it"
	case op == "browser_click" && e.Consequential != "":
		return what + e.Consequential
	case op == "browser_click" && ferr == nil && facts.Submits:
		return what + "it submits a form"
	case op == "browser_choose" && ferr == nil && (facts.FormMethod == "post" || facts.OnChange):
		return what + "the list belongs to a form that sends, or acts as soon as it changes"
	case op == "browser_click" && d.scripted(e, facts, ferr) && d.mayBeSentTo(here):
		return what + byScript
	}
	// A link elsewhere carries the model's choice of it to that host.
	if op == "browser_click" && ferr == nil && facts.Href != "" {
		if u, err := url.Parse(facts.Href); err == nil && u.Hostname() != "" && !strings.EqualFold(u.Hostname(), here) {
			if why, breaks := d.Session.BreaksTo(strings.ToLower(u.Hostname())); breaks {
				return what + "it leads to " + u.Hostname() + "; " + why
			}
		}
	}
	return ""
}

// byScript is why a press is asked about when only the page's script knows
// what it does.
const byScript = "only the page's own script says what that does: it may send something"

// scripted says whether what pressing an element does is up to the page's
// script: a button outside a form, a menu's entry, a link that goes nowhere.
// Not a tab or what opens a part of the page, which are how a page is read,
// and not a field, unless the page says it acts as it changes. An element
// that could not be read is taken to be one.
func (d *Driver) scripted(e Element, facts cdp.Facts, ferr error) bool {
	switch {
	case entered[e.Role] || e.Role == "tab" || e.Role == "option":
		return false
	case ferr != nil:
		return true
	case e.Role == "checkbox" || e.Role == "radio":
		return facts.OnChange
	}
	return facts.Href == "" && !facts.Opens
}

// mayBeSentTo says whether a script on a page at here could send anything
// to a site that is not the owner's own. It could from any page once the
// agent may send to one such site, since a page may send to another host;
// an agent that may send to none has nothing to be asked about.
func (d *Driver) mayBeSentTo(here string) bool {
	own := strings.ToLower(d.Own)
	return here != own && slices.ContainsFunc(d.decl().Write, func(h string) bool { return h != own })
}

// Close ends the browser.
func (d *Driver) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, stop := range d.stops {
		stop()
	}
	d.stops = nil
	if d.browser != nil {
		_ = d.browser.Close()
		d.browser, d.page = nil, nil
	}
}

func str(a agent.Action, k string) string {
	v, _ := a.Input[k].(string)
	return strings.TrimSpace(v)
}

func (d *Driver) decl() *agent.Browser { return d.Session.Manifest().Browser }

func (d *Driver) perform(ctx context.Context, a agent.Action) (string, error) {
	if a.Op == "browser_open" {
		return d.open(ctx, str(a, "url"))
	}
	if d.page == nil {
		return "", errors.New("no page is open yet: browser_open one first")
	}
	switch a.Op {
	case "browser_read":
		return d.readPage(ctx, "")
	case "browser_look":
		return d.look(ctx)
	case "browser_type":
		text, _ := a.Input["text"].(string)
		ref := str(a, "ref")
		if ref == "" {
			// A model that types where it last pressed, not into a field it
			// named: the focus is the element last pressed, re-checked as
			// any reference is before anything is typed.
			ref = d.focusAt()
			if ref == "" {
				return "", errors.New("no field is focused: name it by its reference, or press it first")
			}
		}
		return d.typeInto(ctx, ref, text)
	case "browser_choose":
		return d.choose(ctx, str(a, "ref"), str(a, "option"))
	case "browser_click":
		if ref := str(a, "ref"); ref != "" {
			return d.click(ctx, ref)
		}
		if x, y, ok := at(a); ok {
			return d.clickAt(ctx, x, y)
		}
		return d.click(ctx, "")
	case "browser_sign_in":
		return d.signIn(ctx, str(a, "credential"))
	case "browser_scroll":
		return d.scroll(ctx, a)
	case "browser_key":
		return d.key(ctx, str(a, "key"))
	case "browser_navigate":
		return d.navigate(ctx, str(a, "to"))
	case "browser_wait":
		return d.wait(ctx, a)
	case "browser_hover":
		return d.hover(ctx, str(a, "ref"))
	case "browser_emulate":
		return d.emulate(ctx, a)
	case "browser_console":
		return d.readConsole(ctx)
	case "browser_check":
		return d.check(ctx, str(a, "what"))
	case "browser_save":
		return d.save(ctx, a)
	case "browser_download":
		return d.download(ctx, a)
	case "browser_upload":
		return d.upload(ctx, a)
	}
	return "", fmt.Errorf("%q is not one of the browser's actions", a.Op)
}

// start launches the browser and opens its one page, held to the rule.
func (d *Driver) start(ctx context.Context) error {
	if d.page != nil {
		return nil
	}
	decl := d.decl()
	if decl == nil {
		return errors.New("this agent declares no browser")
	}
	if d.Launch == nil {
		return ErrNoBox
	}
	b, err := d.Launch(ctx)
	if err != nil {
		return err
	}
	fail := func(err error) error {
		for _, stop := range d.stops {
			stop()
		}
		d.stops = nil
		b.Close()
		return err
	}
	// Nothing is saved to disk from a page: a download is somebody else's
	// file in the box, and nothing here asked for one.
	if err := b.Call(ctx, "", "Browser.setDownloadBehavior", map[string]any{"behavior": "deny"}, nil); err != nil {
		return fail(err)
	}
	p, err := b.NewPage(ctx)
	if err != nil {
		return fail(err)
	}
	rule := d.Rule
	if rule == nil {
		rule = Hosts{Read: decl.Read, Write: decl.Write, Plain: d.Plain}.Rule()
	}
	stop, err := Guard(ctx, b, p, rule, d.ProxyUser, d.ProxyPass, d.refusal)
	if err != nil {
		return fail(err)
	}
	d.stops = append(d.stops, stop)
	d.stops = append(d.stops, d.answerDialogs(b, p))
	// What the page logs is kept only for an agent that may read it.
	if slices.Contains(d.Session.Manifest().Capabilities, "browser_console") {
		stop, err := d.watchConsole(ctx, b, p)
		if err != nil {
			return fail(err)
		}
		d.stops = append(d.stops, stop)
	}
	if d.Live != nil {
		if stop, err := d.screencast(ctx, b, p); err == nil {
			d.stops = append(d.stops, stop)
		}
	}
	d.browser, d.page = b, p
	return nil
}

// screencast hands Live what the page shows as it changes, at most once a
// second: the browser sends a frame when the page repaints, and each is
// acknowledged so it sends the next.
func (d *Driver) screencast(ctx context.Context, b *cdp.Browser, p *cdp.Page) (func(), error) {
	evs, cancel := b.Subscribe(func(e cdp.Event) bool {
		return e.SessionID == p.Session && e.Method == "Page.screencastFrame"
	})
	if err := p.Call(ctx, "Page.startScreencast", map[string]any{"format": "jpeg", "quality": 50,
		"maxWidth": 1280, "maxHeight": 800, "everyNthFrame": 1}, nil); err != nil {
		cancel()
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		var last time.Time
		for e := range evs {
			var f struct {
				Data      string `json:"data"`
				SessionID int64  `json:"sessionId"`
			}
			if json.Unmarshal(e.Params, &f) != nil {
				continue
			}
			actx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			_ = p.Call(actx, "Page.screencastFrameAck", map[string]any{"sessionId": f.SessionID}, nil)
			stop()
			if time.Since(last) < time.Second {
				continue
			}
			if jpg, err := base64.StdEncoding.DecodeString(f.Data); err == nil {
				last = time.Now()
				d.Live(jpg)
			}
		}
	}()
	return func() { cancel(); <-done }, nil
}

// answerDialogs answers what a page asks in a dialog, which would
// otherwise stop it until somebody did: an alert is acknowledged, leaving
// the page is allowed, and a question (confirm, prompt) is declined, since
// nobody asked the model. The model is told what the page said.
func (d *Driver) answerDialogs(b *cdp.Browser, p *cdp.Page) func() {
	evs, cancel := b.Subscribe(func(e cdp.Event) bool {
		return e.SessionID == p.Session && e.Method == "Page.javascriptDialogOpening"
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for e := range evs {
			var dlg struct {
				Message string `json:"message"`
				Type    string `json:"type"`
			}
			if json.Unmarshal(e.Params, &dlg) != nil {
				continue
			}
			accept := dlg.Type == "alert" || dlg.Type == "beforeunload"
			ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			_ = p.Call(ctx, "Page.handleJavaScriptDialog", map[string]any{"accept": accept}, nil)
			stop()
			how := "declined"
			if accept {
				how = "acknowledged"
			}
			d.nmu.Lock()
			if len(d.said) < 8 {
				d.said = append(d.said, fmt.Sprintf("the page showed a dialog (%s) saying %q, and it was %s", dlg.Type, clean(dlg.Message), how))
			}
			d.nmu.Unlock()
		}
	}()
	return func() { cancel(); <-done }
}

func (d *Driver) refusal(r Refusal) {
	r.Why = d.redact(r.Why)
	host := ""
	if r.Request.URL != nil {
		host = r.Request.URL.Hostname()
	}
	d.nmu.Lock()
	if d.refused == nil {
		d.refused = map[string]int{}
	}
	if len(d.refused) < 16 {
		d.refused[host]++
	}
	d.nmu.Unlock()
	if d.Refused != nil {
		d.Refused(r)
	}
}

// happened is what the page did since the last action that the model
// should know: what it said in dialogs, and where it was not let reach.
func (d *Driver) happened() string {
	d.nmu.Lock()
	defer d.nmu.Unlock()
	var lines []string
	lines = append(lines, d.said...)
	if len(d.refused) > 0 {
		var hosts []string
		for h, n := range d.refused {
			hosts = append(hosts, fmt.Sprintf("%s (%d)", h, n))
		}
		sort.Strings(hosts)
		lines = append(lines, "requests the page made that this agent may not make were refused: "+strings.Join(hosts, ", "))
	}
	d.said, d.refused = nil, nil
	return strings.Join(lines, "\n")
}

func (d *Driver) open(ctx context.Context, raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("%q is not an address to open", raw)
	}
	if u.Scheme != "https" && !(d.Plain && u.Scheme == "http") {
		return "", fmt.Errorf("%s: an agent's browser opens https addresses only", u.Redacted())
	}
	if u.Host == "" {
		return "", fmt.Errorf("%q is not an address to open", raw)
	}
	if host := strings.ToLower(u.Hostname()); !d.decl().Reads(host) {
		return "", fmt.Errorf("%s is not a host this agent may reach", host)
	}
	if err := d.start(ctx); err != nil {
		return "", err
	}
	d.focus = ""
	nctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	note := ""
	if err := d.page.Navigate(nctx, u.String()); err != nil {
		if !strings.Contains(err.Error(), "did not finish loading") {
			return "", err
		}
		// Still loading something is still a page: read what is there.
		note = "it has not finished loading; "
	}
	return d.readPage(ctx, "opened "+note)
}

// where is the page's title and address now.
func (d *Driver) where(ctx context.Context) (string, string) {
	var info struct {
		TargetInfo struct {
			Title string `json:"title"`
			URL   string `json:"url"`
		} `json:"targetInfo"`
	}
	_ = d.browser.Call(ctx, "", "Target.getTargetInfo", map[string]any{"targetId": d.page.Target}, &info)
	return clean(info.TargetInfo.Title), info.TargetInfo.URL
}

func (d *Driver) host(ctx context.Context) string {
	if d.page == nil {
		return "the page"
	}
	_, at := d.where(ctx)
	if u, err := url.Parse(at); err == nil && u.Hostname() != "" {
		return strings.ToLower(u.Hostname())
	}
	return "the page"
}

// readPage builds the page's outline and says what it is, after what.
func (d *Driver) readPage(ctx context.Context, what string) (string, error) {
	nodes, err := d.page.AXTree(ctx)
	if err != nil {
		return "", err
	}
	d.outline, d.read = Build(nodes), true
	title, at := d.where(ctx)
	if u, err := url.Parse(at); err == nil && u.Hostname() != "" {
		d.Session.ReadWeb(strings.ToLower(u.Hostname()), d.redact(at))
	}
	return fmt.Sprintf("%s%q at %s\n%s", what, title, at, d.outline.Text), nil
}

func (d *Driver) look(ctx context.Context) (string, error) {
	if decl := d.decl(); decl == nil || !decl.Pictures {
		return "", errors.New("this agent's browser does not allow pictures")
	}
	if d.Picture == nil {
		return "", errors.New("this run's model reads text only; browser_read gives the page's outline")
	}
	png, err := d.page.Screenshot(ctx)
	if err != nil {
		return "", err
	}
	d.Picture(png)
	_, at := d.where(ctx)
	return "a screenshot of " + at + " is with this message", nil
}

// element is what a reference names on the outline last read, if the page
// still shows it as it was read: a reference the page has since changed
// under is refused, rather than acting on something nobody read.
func (d *Driver) element(ctx context.Context, ref string, roles ...string) (Element, error) {
	if !d.read {
		return Element{}, errors.New("read the page first (browser_read): a reference names an element of the outline read last")
	}
	e, ok := d.outline.Elements[ref]
	if !ok {
		return Element{}, fmt.Errorf("%q is not on the outline read last; read the page again", ref)
	}
	if len(roles) > 0 {
		fits := false
		for _, r := range roles {
			fits = fits || e.Role == r
		}
		if !fits {
			return Element{}, fmt.Errorf("%s is a %s, and this takes %s", ref, e.Role, strings.Join(roles, " or "))
		}
	}
	now, err := d.page.Node(ctx, e.Backend)
	if err != nil {
		d.read = false
		return Element{}, fmt.Errorf("%s is no longer on the page; read it again", ref)
	}
	if now.Role.String() != e.Role || clean(now.Name.String()) != e.Name {
		d.read = false
		return Element{}, fmt.Errorf("the page changed since it was read: %s was %s %q and is now %s %q; read it again",
			ref, e.Role, e.Name, now.Role.String(), clean(now.Name.String()))
	}
	return e, nil
}

func (d *Driver) typeInto(ctx context.Context, ref, text string) (string, error) {
	e, err := d.element(ctx, ref, "textbox", "searchbox", "combobox", "spinbutton")
	if err != nil {
		return "", err
	}
	if len(text) > 4000 {
		return "", errors.New("at most 4000 characters are typed at once")
	}
	// Put in from a world of Quilzo's own where the field allows, so the
	// text goes into this field and nowhere the page moves focus to; by
	// keystrokes where it does not (a rich editor).
	err = d.page.Fill(ctx, e.Backend, text, d.host(ctx), d.Plain)
	if errors.Is(err, cdp.ErrNotHere) {
		return "", fmt.Errorf("%s is not in the page itself; nothing was typed", ref)
	}
	if err != nil {
		if err := d.page.Type(ctx, e.Backend, text); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("typed into %s %q", ref, e.Name), nil
}

func (d *Driver) choose(ctx context.Context, ref, option string) (string, error) {
	e, err := d.element(ctx, ref, "combobox", "listbox")
	if err != nil {
		return "", err
	}
	world, err := d.page.Isolated(ctx)
	if err != nil {
		return "", err
	}
	obj, err := d.page.Resolve(ctx, e.Backend, world)
	if err != nil {
		return "", err
	}
	// The option is chosen by its label, as a person picking from the list
	// would, and the page told it changed. The function is this program's,
	// run in a world the page's script cannot reach; nothing of the
	// model's is evaluated.
	var res struct {
		Result struct {
			Value bool `json:"value"`
		} `json:"result"`
	}
	fn := `function(label){if(!(this instanceof HTMLSelectElement))return false;` +
		`for(const o of this.options){if(o.label.trim()===label||o.text.trim()===label){this.value=o.value;` +
		`this.dispatchEvent(new Event('input',{bubbles:true}));this.dispatchEvent(new Event('change',{bubbles:true}));return true}}return false}`
	settled := d.settling()
	if err := d.page.Call(ctx, "Runtime.callFunctionOn", map[string]any{"objectId": obj,
		"functionDeclaration": fn, "arguments": []map[string]any{{"value": option}}, "returnByValue": true}, &res); err != nil {
		settled(ctx)
		return "", err
	}
	settled(ctx)
	if !res.Result.Value {
		return "", fmt.Errorf("%s %q has no option called %q", ref, e.Name, option)
	}
	d.read = false
	return fmt.Sprintf("chose %q in %s %q", option, ref, e.Name), nil
}

func (d *Driver) click(ctx context.Context, ref string) (string, error) {
	e, err := d.element(ctx, ref)
	if err != nil {
		return "", err
	}
	settled := d.settling()
	if err := d.page.Click(ctx, e.Backend); err != nil {
		settled(context.Background())
		if errors.Is(err, cdp.ErrCovered) {
			return "", fmt.Errorf("%s %q was not pressed: %v", e.Role, e.Name, err)
		}
		return "", err
	}
	settled(ctx)
	d.focus = ref
	return d.readPage(ctx, fmt.Sprintf("pressed %s %q; the page is now ", e.Role, e.Name))
}

// settling watches for the page to start going somewhere, and returns a
// wait for it to get there: a press that navigates is let land, so what
// comes back is the page it led to; one that does not is not waited on.
func (d *Driver) settling() func(context.Context) {
	evs, cancel := d.browser.Subscribe(func(e cdp.Event) bool {
		if e.SessionID != d.page.Session {
			return false
		}
		switch e.Method {
		case "Page.loadEventFired":
			return true
		case "Page.frameRequestedNavigation", "Page.frameStartedLoading", "Page.frameStartedNavigating":
			var f struct {
				FrameID string `json:"frameId"`
			}
			return json.Unmarshal(e.Params, &f) == nil && f.FrameID == d.page.Target
		}
		return false
	})
	return func(ctx context.Context) {
		defer cancel()
		quiet := time.NewTimer(600 * time.Millisecond)
		defer quiet.Stop()
		started := false
		for {
			select {
			case e, ok := <-evs:
				if !ok || e.Method == "Page.loadEventFired" {
					return
				}
				if !started {
					started = true
					quiet.Reset(20 * time.Second)
				}
			case <-quiet.C:
				return
			case <-ctx.Done():
				return
			}
		}
	}
}

func (d *Driver) signIn(ctx context.Context, name string) (string, error) {
	cred, ok := d.decl().CredentialFor(name)
	if !ok {
		return "", fmt.Errorf("%q is not a credential this agent declares", name)
	}
	_, at := d.where(ctx)
	u, err := url.Parse(at)
	if err != nil || strings.ToLower(u.Hostname()) != cred.Host || (u.Scheme != "https" && !(d.Plain && u.Scheme == "http")) {
		return "", fmt.Errorf("%s is typed only into https://%s, and the page is %s", name, cred.Host, at)
	}
	if d.Secret == nil {
		return "", errors.New("this run has no credentials to sign in with")
	}
	value, err := d.Secret(name)
	if err != nil {
		return "", err
	}
	// A credential is the password alone, or the user name on its first
	// line and the password on the rest.
	user, pass := "", value
	if i := strings.IndexByte(value, '\n'); i >= 0 {
		user, pass = strings.TrimSpace(value[:i]), strings.TrimRight(value[i+1:], "\r\n")
	}
	d.keepSecret(pass)
	pw, err := d.passwordField(ctx)
	if err != nil {
		return "", err
	}
	// Each value goes in from Quilzo's own world, with the page's address
	// checked in the same step: no keystroke, so nothing the page moves
	// focus to receives it, and nothing if the page has moved off the host.
	fill := func(field int64, v string) error {
		if err := d.page.Fill(ctx, field, v, cred.Host, d.Plain); err != nil {
			if errors.Is(err, cdp.ErrNotHere) {
				return fmt.Errorf("%s is typed only into https://%s, and the page has moved", name, cred.Host)
			}
			return err
		}
		return nil
	}
	if user != "" {
		field, err := d.page.UserField(ctx, pw)
		if err != nil {
			return "", err
		}
		if field == 0 {
			return "", errors.New("the page has a password field and no field for the user name with it")
		}
		if err := fill(field, user); err != nil {
			return "", err
		}
	}
	if err := fill(pw, pass); err != nil {
		return "", err
	}
	// From here what the run reads is what this host shows somebody signed
	// in, which is somebody's own: the breaker knows.
	d.Session.HoldsPrivate("what " + cred.Host + " shows once signed in")
	// Sent as Enter in the password field would send it: by the form's
	// own button. A field in no form is sent with Enter itself, which
	// carries nothing secret.
	settled := d.settling()
	sent, err := d.page.Send(ctx, pw)
	if err == nil && !sent {
		if err = d.page.Call(ctx, "DOM.focus", map[string]any{"backendNodeId": pw}, nil); err == nil {
			err = d.page.Press(ctx, "Enter")
		}
	}
	if err != nil {
		settled(context.Background())
		return "", err
	}
	settled(ctx)
	// A page that is still there (a wrong code, a second step) keeps no
	// password to show anybody, nor a "show password" button to show it.
	_ = d.page.Clear(ctx, pw)
	return d.readPage(ctx, fmt.Sprintf("[sent the sign-in to %s with %s] the page is now ", cred.Host, name))
}

// passwordField is the page's password field, by the document itself
// rather than the outline, which does not say which field is a password.
func (d *Driver) passwordField(ctx context.Context) (int64, error) {
	var doc struct {
		Root struct {
			NodeID int64 `json:"nodeId"`
		} `json:"root"`
	}
	if err := d.page.Call(ctx, "DOM.getDocument", map[string]any{"depth": 0}, &doc); err != nil {
		return 0, err
	}
	var r struct {
		NodeID int64 `json:"nodeId"`
	}
	if err := d.page.Call(ctx, "DOM.querySelector", map[string]any{"nodeId": doc.Root.NodeID, "selector": "input[type=password]"}, &r); err != nil || r.NodeID == 0 {
		return 0, errors.New("the page has no password field")
	}
	var desc struct {
		Node struct {
			Backend int64 `json:"backendNodeId"`
		} `json:"node"`
	}
	if err := d.page.Call(ctx, "DOM.describeNode", map[string]any{"nodeId": r.NodeID}, &desc); err != nil {
		return 0, err
	}
	return desc.Node.Backend, nil
}

// frame keeps a small picture of the page, with one element outlined when
// a person is being asked about it.
func (d *Driver) frame(ctx context.Context, op, asking string, outline int64) {
	if d.Frames == nil || d.page == nil {
		return
	}
	fctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var box [4]float64
	if outline != 0 {
		x0, y0, x1, y1, err := d.page.Box(fctx, outline)
		if err == nil {
			box = [4]float64{x0, y0, x1, y1}
		}
	}
	var r struct {
		Data string `json:"data"`
	}
	if err := d.page.Call(fctx, "Page.captureScreenshot", map[string]any{"format": "jpeg", "quality": 60}, &r); err != nil {
		return
	}
	b, err := base64.StdEncoding.DecodeString(r.Data)
	if err != nil {
		return
	}
	if box != [4]float64{} {
		b = outlined(b, box)
	}
	// Kept with the run's record: where the page was, without what an
	// address can carry after it (a query, a fragment), which can be a
	// code or a token.
	_, at := d.where(fctx)
	if u, err := url.Parse(at); err == nil {
		u.RawQuery, u.Fragment, u.User = "", "", nil
		at = u.String()
	}
	d.Frames(Frame{Op: op, At: d.redact(at), JPEG: b, Asking: d.redact(asking)})
}

// outlined draws a box round part of a picture, in red, thick enough to
// see at a glance.
func outlined(jpg []byte, box [4]float64) []byte {
	src, err := jpeg.Decode(bytes.NewReader(jpg))
	if err != nil {
		return jpg
	}
	img := image.NewRGBA(src.Bounds())
	draw.Draw(img, img.Bounds(), src, image.Point{}, draw.Src)
	red := image.NewUniform(color.RGBA{0xd9, 0x1e, 0x36, 0xff})
	const w = 4
	r := image.Rect(int(box[0])-w, int(box[1])-w, int(box[2])+w, int(box[3])+w).Intersect(img.Bounds())
	for _, edge := range []image.Rectangle{
		{r.Min, image.Pt(r.Max.X, r.Min.Y+w)}, {image.Pt(r.Min.X, r.Max.Y-w), r.Max},
		{r.Min, image.Pt(r.Min.X+w, r.Max.Y)}, {image.Pt(r.Max.X-w, r.Min.Y), r.Max},
	} {
		draw.Draw(img, edge.Intersect(img.Bounds()), red, image.Point{}, draw.Src)
	}
	var out bytes.Buffer
	if jpeg.Encode(&out, img, &jpeg.Options{Quality: 70}) != nil {
		return jpg
	}
	return out.Bytes()
}
