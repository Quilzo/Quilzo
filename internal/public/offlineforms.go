// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
)

// Forms that wait offline (app.offline_forms): a form sent while the
// device has no connection is kept on it and sent when the connection
// returns, where before it was lost, and what was typed with it.
//
// # Which forms
//
// The site's own forms, posted to /form/NAME, and nothing else: each
// submission there is anonymous and only added to the form's list
// (forms.go), so one that arrives an hour late does what it would have
// done at once. A booking is never kept, since the time may be taken by
// then; nor signing in, an account, the newsletter's sign-up or leaving
// it, a board's post, a share, the assistant, an erasure, or a payment,
// which leaves the site for the provider's checkout. None of those posts
// to /form/, and the worker looks at nothing else. A form with a file is
// not kept either, since a device is to keep the least it can: the worker
// keeps only a form sent as text (application/x-www-form-urlencoded),
// which a form with a file never is. Nor is a form with a field marked
// sensitive (form.Field.Sensitive): what somebody says of their health, or
// anything else a site marks so, is not left on a device that others may
// use, in a database the browser does not encrypt, for up to a day.
// Offline, such a form is answered that it was not sent and is to be sent
// again, and nothing of it is kept. The site's forms are read as the
// worker is asked for, so one marked since is not kept from then on; when
// they cannot be read, no form is kept.
//
// The setting is the opt-in, for the whole site rather than form by form:
// a site that turns it on says its forms may arrive late, and the forms it
// covers are only the ones for which late is the same as on time.
//
// # How
//
// The service worker (/sw.js) sees the form's POST. With a connection, it
// goes to the site as ever. When it cannot be sent, the worker keeps the
// form's fields and its address in the device's IndexedDB, answers with a
// page that says it is kept and will be sent, and asks for Background Sync
// where the browser has it. It sends what it keeps when the browser says
// the connection is back (sync), and, where there is no Background Sync,
// when a page of the site opens or the device comes back online: every
// page carries one script, offlineFormsJS, written here and allowed by its
// hash, which asks the worker to send and shows what it says in a line at
// the top of the page: waiting, sent, or to be sent again. What is sent is
// removed from the device at once, and so is what the site refuses, which
// the page says.
//
// # The stamp
//
// A form carries its page's signed timing stamp (form.Stamp), which the
// site refuses once the page is more than a day old (form.OldestPage).
// The worker reads the stamp's time: a form whose page is already too old
// is not kept, and one that grows too old while it waits is not sent and
// is removed. Either way the visitor is told to open the form and send it
// again, rather than the worker sending what the site would refuse.

// offlineFormsJS asks the worker to send what it keeps, when the page
// opens and when the device comes back online, and shows what the worker
// says. Seen, a word from the worker is acknowledged, so it is said once.
// A device says it is online when it has a network, which may not yet
// reach anywhere, so while a form still waits it asks again three times,
// after 2, 10 and 30 seconds.
const offlineFormsJS = `(function(){if(!("serviceWorker"in navigator))return;var n=navigator.serviceWorker,p=null;` +
	`function say(t){if(!t)return;if(!p){p=document.createElement("p");p.id="qz-forms-state";p.setAttribute("role","status");` +
	`p.style.cssText="margin:0;padding:.6em 1em;background:#fff8d6;color:#222;border-bottom:1px solid #c9b458";` +
	`document.body.insertBefore(p,document.body.firstChild)}p.textContent=t}` +
	`function one(k,a,b){return k===1?a:k+b}` +
	`n.addEventListener("message",function(e){var d=e.data||{};if(d.qz!=="forms")return;var t=[];` +
	`if(d.sent)t.push(one(d.sent,"The form you sent while offline has now been sent."," forms you sent while offline have now been sent."));` +
	`if(d.refused)t.push(one(d.refused,"A form you sent while offline was not accepted by the site: open it and send it again."," forms you sent while offline were not accepted by the site: open them and send them again."));` +
	`if(d.expired)t.push(one(d.expired,"A form you sent while offline is more than a day old and was not sent: open it and send it again."," forms you sent while offline are more than a day old and were not sent: open them and send them again."));` +
	`if(d.waiting)t.push(one(d.waiting,"A form you sent is waiting on this device, and is sent when the connection returns."," forms you sent are waiting on this device, and are sent when the connection returns."));` +
	`say(t.join(" "));if(d.done&&d.done.length&&e.source)e.source.postMessage({qz:"forms-seen",done:d.done});` +
	`if(d.waiting&&navigator.onLine&&tries<3)setTimeout(ask,[2e3,1e4,3e4][tries++])});var tries=0;` +
	`function ask(){n.ready.then(function(r){if(r.active)r.active.postMessage({qz:"forms"})})}` +
	`n.register("/sw.js").catch(function(){}).then(ask);window.addEventListener("online",function(){tries=0;ask()})})()`

// OfflineFormsScript is offlineFormsJS's source expression for script-src.
var OfflineFormsScript = func() string {
	sum := sha256.Sum256([]byte(offlineFormsJS))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}()

// offlineFormsTag is the element a page carries when its forms wait.
const offlineFormsTag = "<script>" + offlineFormsJS + "</script>\n"

// allowOfflineForms lets a page run offlineFormsJS and register the
// site's worker.
func allowOfflineForms(h http.Header) {
	allowScript(h, OfflineFormsScript)
	for _, name := range []string{"Content-Security-Policy", "Content-Security-Policy-Report-Only"} {
		cur := h.Get(name)
		if cur == "" || strings.Contains(cur, "worker-src") {
			continue
		}
		h.Set(name, cur+"; worker-src 'self'")
	}
}

// formsWorker is the worker's part that keeps a form sent offline and
// sends it when it can. The page it answers with carries offlineFormsJS,
// under a policy that allows it by its hash and nothing else, so that page
// too says when the form has gone.
func formsWorker(never []string) string {
	tag, _ := json.Marshal(offlineFormsTag)
	policy, _ := json.Marshal("default-src 'none'; script-src " + OfflineFormsScript + "; worker-src 'self'")
	if never == nil {
		never = []string{}
	}
	paths, _ := json.Marshal(never)
	return strings.NewReplacer("FORMS_TAG", string(tag), "FORMS_POLICY", string(policy),
		"FORMS_NEVER_LIST", string(paths)).Replace(formsWorkerJS)
}

// formsNeverKept is the addresses of the forms the worker does not keep
// offline: each with a field marked sensitive, or every one ("*") when the
// site's forms cannot be read.
func (st *Site) formsNeverKept() []string {
	if st.Forms == nil || st.Forms.Set == nil {
		return nil
	}
	set, err := st.Forms.Set()
	if err != nil || set == nil {
		return []string{"*"}
	}
	var never []string
	for _, name := range set.Names() {
		f, ok := set.Get(name)
		if !ok {
			continue
		}
		for _, fd := range f.Fields {
			if fd.Sensitive {
				never = append(never, "/form/"+name)
				break
			}
		}
	}
	return never
}

const formsWorkerJS = `
// Forms that wait offline (app.offline_forms). A form posted to /form/ as
// text that cannot be sent is kept in IndexedDB with its address, and sent
// when the browser says the connection is back (Background Sync) or when a
// page of the site asks. It is removed once sent, refused, or too old to
// be sent: a form whose page is over a day old is refused by the site, so
// it is not sent, and the visitor is told to send it again.
const FORMS_DB = 'quilzo-forms';
const FORMS_NEVER = FORMS_NEVER_LIST;
const FORMS_OLDEST = 86100;

function formsDB() {
  return new Promise((ok, fail) => {
    const r = indexedDB.open(FORMS_DB, 1);
    r.onupgradeneeded = () => {
      r.result.createObjectStore('waiting', { keyPath: 'id', autoIncrement: true });
      r.result.createObjectStore('done', { keyPath: 'id', autoIncrement: true });
    };
    r.onsuccess = () => ok(r.result);
    r.onerror = () => fail(r.error);
  });
}

function formsDo(store, mode, f) {
  return formsDB().then((db) => new Promise((ok, fail) => {
    const t = db.transaction(store, mode);
    const req = f(t.objectStore(store));
    t.oncomplete = () => { db.close(); ok(req ? req.result : undefined); };
    t.onerror = () => { db.close(); fail(t.error); };
  }));
}

// formsAge is how old the form's page is, in seconds, from its signed
// stamp; 0 when it has none, and the site decides.
function formsAge(body) {
  const stamp = new URLSearchParams(body).get('form_started') || '';
  const at = parseInt(stamp.split('.')[0], 10);
  return isNaN(at) ? 0 : Date.now() / 1000 - at;
}

function formsPage(title, text) {
  return new Response('<!doctype html><html lang="en"><head><meta charset="utf-8">' +
    '<meta name="viewport" content="width=device-width, initial-scale=1"><title>' + title + '</title>' +
    '</head><body><main><h1>' + title + '</h1><p>' + text + '</p><p><a href="/">Back to the site</a></p></main>' +
    FORMS_TAG + '</body></html>',
    { status: 200, headers: { 'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-store',
      'Content-Security-Policy': FORMS_POLICY } });
}

function formsKeep(path, body) {
  if (formsAge(body) > FORMS_OLDEST) {
    return Promise.resolve(formsPage('Not sent: send it again',
      'You are offline, and this form was opened more than a day ago, so the site would not take it now. ' +
      'When the connection returns, open the form again and send it.'));
  }
  return formsDo('waiting', 'readwrite', (s) => s.add({ path, body }))
    .then(() => self.registration.sync ? self.registration.sync.register('quilzo-forms').catch(() => {}) : null)
    .then(() => formsPage('Kept until you are back online',
      'You are offline, so this form has not been sent yet. It is kept on this device and sent when the ' +
      'connection returns, and this page says when it has gone.'));
}

self.addEventListener('fetch', (e) => {
  const r = e.request;
  if (r.method !== 'POST') return;
  const url = new URL(r.url);
  const type = (r.headers.get('Content-Type') || '').toLowerCase();
  if (url.origin !== self.location.origin || !url.pathname.startsWith('/form/') ||
      !type.startsWith('application/x-www-form-urlencoded')) return;
  if (FORMS_NEVER.includes('*') || FORMS_NEVER.includes(url.pathname)) {
    e.respondWith(fetch(r).catch(() => formsPage('Not sent: send it again',
      'You are offline, so this form has not been sent. What it asks for is not kept on a device, so it ' +
      'is not kept to send later: when the connection returns, go back to the form and send it again.')));
    return;
  }
  const copy = r.clone();
  e.respondWith(fetch(r).catch(() => copy.text().then((body) => formsKeep(url.pathname, body))));
});

// formsSend sends what is kept. What the site took or refused is removed
// and noted; what did not reach it, or met a site too busy to take it,
// waits for the next try.
let formsSending = null;
function formsSend() {
  if (formsSending) return formsSending;
  const note = (w, kind) => formsDo('waiting', 'readwrite', (s) => s.delete(w.id))
    .then(() => formsDo('done', 'readwrite', (s) => s.add({ kind })));
  formsSending = formsDo('waiting', 'readonly', (s) => s.getAll()).then((all) => all.reduce((p, w) => p.then(() => {
    if (formsAge(w.body) > FORMS_OLDEST) return note(w, 'expired');
    return fetch(w.path, { method: 'POST', body: w.body, credentials: 'same-origin',
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' } })
      .then((res) => res.status === 429 || res.status >= 500 ? null : note(w, res.ok ? 'sent' : 'refused'), () => null);
  }), Promise.resolve())).finally(() => { formsSending = null; });
  return formsSending;
}

// formsTell says to the site's open pages what was sent, what was not,
// and what still waits, and answers how many wait. A page that shows it
// says so, and what it showed is forgotten.
function formsTell() {
  return Promise.all([formsDo('waiting', 'readonly', (s) => s.count()), formsDo('done', 'readonly', (s) => s.getAll())])
    .then(([waiting, done]) => {
      const n = { qz: 'forms', waiting, sent: 0, refused: 0, expired: 0, done: done.map((d) => d.id) };
      done.forEach((d) => { n[d.kind]++; });
      return self.clients.matchAll({ type: 'window' }).then((cs) => { cs.forEach((c) => c.postMessage(n)); return waiting; });
    });
}

// A sync that leaves a form waiting fails, so the browser tries again.
self.addEventListener('sync', (e) => {
  if (e.tag !== 'quilzo-forms') return;
  e.waitUntil(formsSend().then(formsTell).then((waiting) => {
    if (waiting) throw new Error('a form still waits');
  }));
});

self.addEventListener('message', (e) => {
  const d = e.data || {};
  if (d.qz === 'forms') e.waitUntil(formsSend().then(formsTell));
  if (d.qz === 'forms-seen' && Array.isArray(d.done)) {
    e.waitUntil(formsDo('done', 'readwrite', (s) => { d.done.forEach((id) => s.delete(id)); }));
  }
});
`
