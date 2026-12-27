
// What is added to an app without a connection. A page with what its people
// keep is asked for with an empty form in place of the records, and that is
// what this device keeps. What they write is sent as it is written, and
// waits here when it cannot be. Written up in appaway.go.
const AWAY_PAGES = AWAY_PAGES_LIST;
const AWAY_TAKEN = AWAY_TAKEN_LIST;
const AWAY_MOST = 50;
const AWAY_ROOM = 100 << 20;
const AWAY_DAYS = 30;

function awayDo(mode, f) {
  return new Promise((ok, fail) => {
    const r = indexedDB.open('quilzo-apps', 1);
    r.onupgradeneeded = () => r.result.createObjectStore('waiting', { keyPath: 'once' });
    r.onerror = () => fail(r.error);
    r.onsuccess = () => {
      const t = r.result.transaction('waiting', mode);
      const req = f(t.objectStore('waiting'));
      t.oncomplete = () => { r.result.close(); ok(req.result); };
      t.onerror = t.onabort = () => { r.result.close(); fail(t.error); };
    };
  });
}

// awayAll is what waits, the first written first. What has waited too long
// is not left on the device.
async function awayAll() {
  const all = await awayDo('readonly', (s) => s.getAll());
  const old = Date.now() - AWAY_DAYS * 86400e3;
  for (const w of all) if (w.at < old) await awayDrop(w.once);
  return all.filter((w) => w.at >= old).sort((a, b) => a.at - b.at);
}
const awayDrop = (once) => awayDo('readwrite', (s) => s.delete(once));

// awayPost sends one. It gives up when nothing comes back in the time a poor
// connection would take: sent again, it is still kept once.
async function awayPost(w, headers, redirect) {
  let body = new URLSearchParams(), size = 0;
  if (w.files) body = new FormData();
  for (const [k, v] of w.sent) {
    body.append(k, v);
    size += v.size || v.length;
  }
  const stop = new AbortController();
  const late = setTimeout(() => stop.abort(), 20e3 + size / 30);
  try {
    return await fetch(w.path, { method: 'POST', body, headers, redirect, credentials: 'same-origin', signal: stop.signal });
  } finally {
    clearTimeout(late);
  }
}

async function awayAdd(r, url) {
  const asked = r.clone();
  let sent;
  try {
    sent = Array.from((await r.formData()).entries());
  } catch (_) {
    return fetch(asked);
  }
  const of = (k) => (sent.find((p) => p[0] === k) || [])[1] || '';
  const again = of('app-again'), name = of('app-name'), once = self.crypto.randomUUID();
  sent = sent.filter(([k, v]) => k !== 'app-once' && k !== 'app-again' && !(v instanceof File && !v.size));
  const w = { once, who: of('app-who'), path: url.pathname, page: of('app-page'), key: of('app-key'), at: Date.now(), refused: '',
    called: String(of(name)).trim().slice(0, 80), sent: sent.concat([['app-once', once]]),
    files: /^multipart/i.test(r.headers.get('Content-Type') || '') };
  try {
    const res = await awayPost(w, { Accept: r.headers.get('Accept') || '*/*' }, r.redirect === 'manual' ? 'manual' : 'follow');
    if (again && (res.ok || res.type === 'opaqueredirect')) await awayDrop(again);
    return res;
  } catch (_) {
    const why = await awayKeep(w);
    if (!why && again) await awayDrop(again);
    if (r.mode === 'navigate') {
      return why ? awaySays('Not kept', why + ' Go back to the form and send it again when there is a connection.')
        : awaySays('Kept on this device', 'There is no connection, so this waits here and is sent when there is one.');
    }
    return new Response(why, { status: why ? 507 : 202, headers: { 'Quilzo-Away': why ? 'refused' : 'kept' } });
  }
}

// awayKeep keeps one to send later, or answers why not.
async function awayKeep(w) {
  if (!w.who) return 'There is no connection, and this page was opened before you signed in.';
  try {
    const all = await awayAll();
    const size = (x) => x.sent.reduce((n, [, v]) => n + (v.size || v.length), 0);
    if (all.length >= AWAY_MOST) return AWAY_MOST + ' already wait on this device, which is the most it keeps.';
    if (all.reduce((n, x) => n + size(x), size(w)) > AWAY_ROOM) return 'What waits on this device is already as much as it keeps.';
    await awayDo('readwrite', (s) => s.add(w));
  } catch (_) {
    return 'There is no connection, and this device has no room to keep it.';
  }
  if (self.registration.sync) await self.registration.sync.register('quilzo-apps').catch(() => {});
  return '';
}

// awaySend sends what waits, in the order it was written, and answers how
// that went. One the site will not have stays, with why.
let awaySending = null;
function awaySend() {
  if (!awaySending) awaySending = awaySendAll().finally(() => { awaySending = null; });
  return awaySending;
}
async function awaySendAll() {
  const out = { sent: 0, stop: '' };
  for (const w of await awayAll()) {
    if (w.refused) continue;
    let res, said;
    try {
      res = await awayPost(w, { 'Quilzo-Away': 'send' }, 'error');
      said = res.status === 200 ? await res.json() : await res.text();
    } catch (_) {
      out.stop = 'away';
      break;
    }
    if (res.status === 200 && said.done) {
      await awayDrop(w.once);
      out.sent++;
    } else if (res.status === 401) {
      out.stop = 'signin';
      break;
    } else if (res.status === 409) {
      continue; // Written by somebody else who used this device.
    } else if ([200, 408, 425, 429].includes(res.status) || res.status >= 500) {
      out.stop = 'busy';
      break;
    } else {
      w.refused = said.trim().slice(0, 300) || 'It was not taken.';
      await awayDo('readwrite', (s) => s.put(w));
    }
  }
  return out;
}

// awayPages keeps each such page as this device may, for whoever is signed
// in, and lets go of it when nobody is.
async function awayPages(who) {
  const c = await caches.open(MINE);
  for (const p of AWAY_PAGES) {
    const had = await c.match(p, { ignoreVary: true });
    if (had && had.headers.get('Quilzo-Who') === who && Date.now() - Date.parse(had.headers.get('Date')) < 60e3) continue;
    try {
      const res = await fetch(p, { headers: { 'Quilzo-Away': 'page' }, credentials: 'same-origin', cache: 'no-store' });
      if (res.ok && !res.redirected && res.headers.get('Quilzo-Who')) await c.put(p, res);
      else if (res.status < 500) await c.delete(p, { ignoreVary: true });
    } catch (_) {
      return;
    }
  }
}
lost = (url) => caches.open(MINE).then((c) => c.match(url.pathname, { ignoreSearch: true, ignoreVary: true }));

// awayTell says to a page what waits of whoever it is for, and only how many
// of anybody else's.
async function awayTell(client, who, went) {
  const all = await awayAll();
  client.postMessage({ qz: 'away', who, sent: went.sent, stop: went.stop, others: all.filter((w) => w.who !== who).length,
    items: all.filter((w) => w.who === who).map((w) => ({ once: w.once, path: w.path, called: w.called, at: w.at, refused: w.refused })) });
}

function awaySays(title, text, more) {
  return new Response('<!doctype html><html lang="en"><head><meta charset="utf-8">' +
    '<meta name="viewport" content="width=device-width, initial-scale=1"><title>' + title + '</title>' +
    '<link rel="stylesheet" href="/site.css"></head><body><main class="wrap section"><h1>' + title + '</h1><p>' + text + '</p>' +
    (more || '') + '<p><a href="/">Back to the app</a></p></main></body></html>',
    { status: 200, headers: { 'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-store',
      'Content-Security-Policy': "default-src 'none'; style-src 'self'; font-src 'self'; form-action 'self'" } });
}

// awayLeave signs somebody out. What waits is sent first, and what cannot be
// is theirs to give up or not.
async function awayLeave(r, url) {
  const asked = r.clone();
  const form = await r.formData().catch(() => new FormData());
  const c = await caches.open(MINE);
  const page = (await c.matchAll())[0];
  const who = page ? page.headers.get('Quilzo-Who') : '';
  const mine = async () => who ? (await awayAll()).filter((w) => w.who === who) : [];
  if (url.pathname !== '/account/delete' && !form.has('app-drop') && (await mine()).length) {
    await awaySend();
    const n = (await mine()).length;
    if (n) {
      return awaySays('Not signed out yet', (n === 1 ? 'One thing you added is' : n + ' things you added are') + ' still on this device ' +
        'and not sent. Signing out removes ' + (n === 1 ? 'it' : 'them') + ' from it.',
        '<form method="post" action="' + url.pathname + '"><input type="hidden" name="app-drop" value="yes">' +
        '<p><button class="btn">Sign out and lose ' + (n === 1 ? 'it' : 'them') + '</button></p></form>');
    }
  }
  const res = await fetch(asked);
  if (res.ok || res.type === 'opaqueredirect') {
    for (const w of await mine()) await awayDrop(w.once);
    await caches.delete(MINE);
  }
  return res;
}

self.addEventListener('fetch', (e) => {
  const url = new URL(e.request.url);
  if (e.request.method !== 'POST' || url.origin !== self.location.origin) return;
  if (AWAY_TAKEN.includes(url.pathname)) e.respondWith(awayAdd(e.request, url));
  if (['/account/signout', '/account/signout-all', '/account/delete'].includes(url.pathname)) e.respondWith(awayLeave(e.request, url));
});

// A sync that leaves one waiting fails, so the browser tries again.
self.addEventListener('sync', (e) => {
  if (e.tag !== 'quilzo-apps') return;
  e.waitUntil(awaySend().then(async (went) => {
    for (const c of await self.clients.matchAll({ type: 'window' })) c.postMessage({ qz: 'away-ask' });
    if (went.stop === 'away' || went.stop === 'busy') throw new Error('one still waits');
  }));
});

self.addEventListener('message', (e) => {
  const d = e.data || {}, page = e.source;
  if (!page || typeof d.qz !== 'string' || !d.qz.startsWith('away')) return;
  const who = String(d.who || '');
  const mine = (f) => awayAll().then((all) => all.find((w) => w.once === d.once && w.who === who)).then((w) => w && f(w));
  if (d.qz === 'away') e.waitUntil(awaySend().then((went) => awayTell(page, who, went)).then(() => awayPages(who)));
  if (d.qz === 'away-drop') e.waitUntil(Promise.resolve(mine((w) => awayDrop(w.once))).then(() => awayTell(page, who, { sent: 0, stop: '' })));
  if (d.qz === 'away-open') e.waitUntil(mine((w) => page.postMessage({ qz: 'away-open', once: w.once, path: w.path, sent: w.sent })));
});
