// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/sameorigin"
	"github.com/quilzo/quilzo/internal/throttle"
	"github.com/quilzo/quilzo/internal/webpush"
)

// Notifications (app.push): a visitor who asks is sent what the site's
// people send, by Web Push (internal/webpush).
//
// # Asking
//
// A browser shows its permission prompt when a page asks, and a page that
// asks as it opens is the one people learn to refuse. So nothing here asks
// on its own: /notifications is a page with a "Get notifications" button,
// and the prompt comes when somebody presses it. The page carries one
// script, pushJS, written here and allowed by its hash, which registers
// the site's service worker, subscribes when the button is pressed, and
// sends the subscription to /push/subscribe; pressed again, it
// says so to /push/unsubscribe, and unsubscribes when nothing else is sent
// there. No other page carries it. A page with an app that reminds people of
// a day has a button of its own (appremind.go).
//
// # What is kept
//
// The subscription: the address the browser's push service gave for this
// browser, and its keys. It is personal data, kept as members are, one
// file each beside them and not in the content store (webpush.Dir), and
// dropped when the browser unsubscribes or its push service says it is
// gone. Nothing says who it belongs to, unless they asked to be reminded of
// what is theirs, which keeps the name of the session they asked in; the audit
// log says that one was added or removed and from where, never the address.
//
// # What is checked
//
// A subscription comes from this site's own page (Sec-Fetch-Site or
// Origin, sameorigin.Check) carrying the page's signed timing stamp, as a
// form does (form.CheckHuman): a stamp a day old asks for the page to be
// reloaded. Its address must be https on a host whose every address is
// public (webpush.CheckEndpoint): a push service is any address a browser
// gives, and an address inside the network is somebody using the site to
// reach it. Subscribing is limited per address, on the forms' limiter.
//
// Sending is not here: the public site holds no private key and sends
// nothing. A person sends, from the command line or the admin.

// Push gives the public site its subscriptions. Nil means /notifications
// and /push/ answer 404.
type Push struct {
	Subs webpush.Store
	// Key is the site's VAPID public key, base64url, which a browser
	// subscribes with.
	Key string
	// Check says whether an address may be a push service's
	// (webpush.CheckEndpoint).
	Check func(ctx context.Context, endpoint string) error
	// Limit bounds subscribing per address; nil is unlimited, for a test.
	Limit *throttle.Limiter
	// Most is how many subscriptions are kept; zero is
	// webpush.MaxSubscriptions.
	Most int
	// Audit records that a subscription was added or removed, and from
	// where. Never its address.
	Audit func(action, source string, ok bool)
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

// NotificationsPath is the page with the button.
const NotificationsPath = "/notifications"

// pushJS asks for notifications when the button is pressed, and only then.
// Written here, served inline and allowed by its hash; it reads the key
// and the stamp from the button, so its bytes are the same on every site.
const pushJS = `(function(){var b=document.getElementById("qz-push"),s=document.getElementById("qz-push-state");` +
	`if(!b||!s)return;function say(t){s.textContent=t}` +
	`if(!("serviceWorker"in navigator)||!("PushManager"in window)||!("Notification"in window)){` +
	`say("This browser does not take notifications from websites.");return}` +
	`function key(t){var p=t.replace(/-/g,"+").replace(/_/g,"/"),r=atob(p+"===".slice((p.length+3)%4)),` +
	`a=new Uint8Array(r.length);for(var i=0;i!==r.length;i++)a[i]=r.charCodeAt(i);return a}` +
	`function post(u,o){return fetch(u,{method:"POST",credentials:"same-origin",` +
	`headers:{"Content-Type":"application/json"},body:JSON.stringify(o)}).then(function(r){` +
	`if(!r.ok)return r.text().then(function(t){throw new Error(t||"the site answered "+r.status)});return r})}` +
	`function held(e){return post("/push/state",{endpoint:e}).then(function(r){return r.json()})}` +
	`var on=false;function show(){b.textContent=on?"Stop notifications":"Get notifications";` +
	`say(on?"Notifications are on for this browser.":Notification.permission==="denied"?` +
	`"This browser refuses this site's notifications; that is changed in its settings.":"");b.disabled=false}` +
	`navigator.serviceWorker.register("/sw.js").then(function(r){return r.pushManager.getSubscription()})` +
	`.then(function(x){return x&&held(x.endpoint)}).then(function(h){on=!!h&&h.news;show()},function(){say("Notifications cannot be set up in this browser.")});` +
	`b.addEventListener("click",function(){b.disabled=true;navigator.serviceWorker.ready.then(function(r){` +
	`return r.pushManager.getSubscription().then(function(x){if(on&&x){var e=x.endpoint;` +
	`return post("/push/unsubscribe",{endpoint:e}).then(function(){return held(e)})` +
	`.then(function(h){on=false;return h.mine||x.unsubscribe()})}return r.pushManager.subscribe({userVisibleOnly:true,` +
	`applicationServerKey:key(b.dataset.key)}).then(function(n){var j=n.toJSON();` +
	`return post("/push/subscribe",{endpoint:j.endpoint,keys:j.keys,stamp:b.dataset.stamp})})` +
	`.then(function(){on=true})})}).then(show,function(err){b.disabled=false;` +
	`say(Notification.permission==="denied"?"Notifications were refused; that is changed in this browser's settings.":` +
	`"That did not work: "+err.message)})})})()`

// PushScript is pushJS's source expression for script-src.
var PushScript = hashSource(pushJS)

func (st *Site) pushNow() time.Time {
	if st.Push != nil && st.Push.Now != nil {
		return st.Push.Now()
	}
	return time.Now()
}

// notifications is the page with the button.
func (st *Site) notifications(w http.ResponseWriter, r *http.Request) {
	if st.Push == nil || st.Push.Subs == nil {
		st.page(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	name := escapeText(st.Name)
	sheet := ""
	if st.Stylesheet != "" {
		sheet = `<link rel="stylesheet" href="/site.css">` + "\n"
	}
	page := `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Notifications — ` + name + `</title>
<link rel="manifest" href="/manifest.webmanifest">
` + sheet + `</head>
<body><main>
<h1>Notifications from ` + name + `</h1>
<p>Press the button and your browser asks whether this site may send you
notifications. It is sent only what the site's people write and send
themselves, a few a day at most, each opening a page of this site.</p>
<p><button type="button" id="qz-push" data-key="` + escape(st.Push.Key) + `" data-stamp="` +
		escape(st.stamp("/push/subscribe", st.pushNow())) + `" disabled>Get notifications</button></p>
<p id="qz-push-state" role="status" aria-live="polite"></p>
<p>What the site keeps is the address your browser's push service gave
for this browser, and its keys, until you press the button again or turn
notifications off in the browser's settings. Nothing in it says who you
are.</p>
<p><a href="/">Back to ` + name + `</a></p>
</main>
` + "<script>" + pushJS + "</script>\n" + `</body>
</html>
`
	h := w.Header()
	allowWorker(h, PushScript)
	h.Set("Content-Type", "text/html; charset=utf-8")
	// The stamp is this visit's, and the page is nobody else's.
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(st.native(r, page, NotificationsPath, st.ownTabs(w, r))))
}

// pushRequest is what the script sends.
type pushRequest struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
	Stamp string `json:"stamp"`
	// Mine is about being reminded of what is theirs in an app
	// (appremind.go), and not about what a person sends everybody.
	Mine bool `json:"mine"`
}

// pushSubscribe keeps a subscription; pushUnsubscribe drops one.
func (st *Site) pushSubscribe(w http.ResponseWriter, r *http.Request)   { st.pushChange(w, r, true) }
func (st *Site) pushUnsubscribe(w http.ResponseWriter, r *http.Request) { st.pushChange(w, r, false) }

func (st *Site) pushChange(w http.ResponseWriter, r *http.Request, subscribe bool) {
	p := st.Push
	if p == nil || p.Subs == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	action := "push.unsubscribe"
	if subscribe {
		action = "push.subscribe"
	}
	source := sourceOf(r)
	refuse := func(code int, why string) {
		if p.Audit != nil {
			p.Audit(action, source, false)
		}
		http.Error(w, why, code)
	}
	if !sameorigin.Check(r, st.BaseURL, sameorigin.Policy{}) {
		refuse(http.StatusForbidden, "notifications are asked for from this site's own page")
		return
	}
	var in pushRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&in); err != nil || in.Endpoint == "" {
		refuse(http.StatusBadRequest, "that could not be read")
		return
	}
	session := ""
	if in.Mine && subscribe {
		if session = st.sessionName(r); session == "" {
			refuse(http.StatusUnauthorized, "you are signed out; sign in and press the button again")
			return
		}
	}
	// Stopping is never refused, and somebody signed in is counted as
	// themselves: a whole office may ask from one address.
	if p.Limit != nil && subscribe {
		subject := throttle.Subject{Source: source}
		if session != "" {
			subject = throttle.Subject{Principal: "push " + session}
		}
		if d := p.Limit.Take(subject); !d.Allowed {
			refuse(http.StatusTooManyRequests, "too many from here; try again shortly")
			return
		}
	}
	if !subscribe {
		if err := p.Subs.Change(in.Endpoint, func(had *webpush.Subscription) *webpush.Subscription {
			switch {
			case had == nil || !in.Mine && had.Session == "":
				return nil
			case in.Mine:
				return had.Without()
			}
			had.Only = true
			return had
		}); err != nil {
			refuse(http.StatusInternalServerError, "that could not be removed")
			return
		}
		if p.Audit != nil {
			p.Audit(action, source, true)
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	// Somebody signed in is known by that; anybody else by the page's stamp.
	if err := form.CheckHuman("/push/subscribe", "", in.Stamp, st.stampKey(), st.pushNow(), form.OldestPage); err != nil && session == "" {
		if errors.Is(err, form.ErrOld) {
			refuse(http.StatusBadRequest, "this page was opened a while ago; reload it and press the button again")
			return
		}
		refuse(http.StatusBadRequest, "this was not accepted; reload the page and press the button again")
		return
	}
	sub := webpush.Subscription{Endpoint: in.Endpoint, P256dh: in.Keys.P256dh, Auth: in.Keys.Auth, Since: st.pushNow().UTC()}
	if err := sub.Check(); err != nil {
		refuse(http.StatusBadRequest, forVisitor(err))
		return
	}
	if p.Check == nil {
		refuse(http.StatusInternalServerError, "no rule says which push services are taken")
		return
	}
	if err := p.Check(r.Context(), sub.Endpoint); err != nil {
		refuse(http.StatusBadRequest, forVisitor(err))
		return
	}
	// Past the most a site keeps, only a browser already subscribed renews.
	// The count and the add are not one step, so a burst at the edge may
	// pass it by a few: it bounds a disk, not a number anybody is promised.
	n, err := p.Subs.Count()
	if err != nil {
		refuse(http.StatusInternalServerError, "that could not be kept")
		return
	}
	if n >= p.most() {
		held, err := p.Subs.Has(sub.Endpoint)
		if err != nil {
			refuse(http.StatusInternalServerError, "that could not be kept")
			return
		}
		if !held {
			refuse(http.StatusServiceUnavailable, "this site takes no more notifications for now")
			return
		}
	}
	if err := p.Subs.Change(sub.Endpoint, func(had *webpush.Subscription) *webpush.Subscription {
		// One browser has one address for both, so asking for one leaves
		// the other as it was.
		sub.Session, sub.Only = session, in.Mine
		if had != nil && in.Mine {
			sub.Only = had.Only
		} else if had != nil {
			sub.Session = had.Session
		}
		return &sub
	}); err != nil {
		refuse(http.StatusInternalServerError, "that could not be kept")
		return
	}
	if p.Audit != nil {
		p.Audit(action, source, true)
	}
	w.WriteHeader(http.StatusNoContent)
}

// pushWorker is the part of the service worker that shows a notification
// and opens its page. The message is JSON (webpush.Message); a page that
// is not this site's opens the site's front page instead.
func (st *Site) pushWorker() string {
	// The site's name and its icons' addresses go in as JSON values, as the
	// offline forms' part takes its own: a name is the site's people's to
	// write, and a JSON string is a JavaScript string whatever it holds.
	name, _ := json.Marshal(st.Name)
	// The icon beside the words, and the shape in the status bar.
	pictures := map[string]string{}
	for _, ic := range madeIcons {
		if ic.Path == iconPath(IconSizes[0]) && st.makes(ic) {
			pictures["icon"] = ic.Path
		} else if ic.purpose == iconMonochrome && st.makes(ic) {
			pictures["badge"] = ic.Path
		}
	}
	icons, _ := json.Marshal(pictures)
	return strings.NewReplacer("PUSH_NAME", string(name), "PUSH_ICONS", string(icons),
		"PUSH_COUNTS", strconv.FormatBool(st.isApp())).Replace(pushWorkerJS)
}

const pushWorkerJS = `
// Notifications (app.push): what one of the site's people sent, shown as
// it came. The message is JSON: a title, a line, and a page of this site.
self.addEventListener('push', (e) => {
  let m = {};
  try { m = e.data ? e.data.json() : {}; } catch (_) { m = {}; }
  const title = typeof m.title === 'string' && m.title ? m.title : PUSH_NAME;
  const opts = { ...PUSH_ICONS, body: typeof m.body === 'string' ? m.body : '', data: { url: typeof m.url === 'string' ? m.url : '/' } };
  e.waitUntil(self.registration.showNotification(title, opts).then(count));
});

// The number on an app's icon, where the platform shows one: what waits on
// this device to be read. Opening the app clears it (native.js).
const count = () => PUSH_COUNTS && navigator.setAppBadge ? self.registration.getNotifications()
  .then((all) => navigator.setAppBadge(all.length)).catch(() => {}) : undefined;
self.addEventListener('notificationclose', (e) => e.waitUntil(Promise.resolve(count())));

self.addEventListener('notificationclick', (e) => {
  e.notification.close();
  let to = '/';
  try {
    const u = new URL(e.notification.data.url, self.location.origin);
    if (u.origin === self.location.origin) to = u.pathname + u.search;
  } catch (_) {}
  e.waitUntil(Promise.all([self.clients.openWindow(to), count()]));
});
`

// most is how many subscriptions the site keeps.
func (p *Push) most() int {
	if p.Most > 0 {
		return p.Most
	}
	return webpush.MaxSubscriptions
}
