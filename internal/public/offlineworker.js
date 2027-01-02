// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// quilzo service worker. The network comes first: what is published shows at
// once, and what is kept here is for when there is no network (site.offline).
//
// What is kept is one set: the answers of one version of the site, which each
// of them names (X-Build). When another version answers, all of it is asked
// for anew and takes the place of the old set once it is whole. So nobody is
// shown a page of one version in the look of another.
//
// What belongs to one visitor or one moment is never kept: what the site marks
// no-store or private, an address with a question in it, and NEVER, the pages
// that open with a secret behind the #.
const KEPT = 'quilzo-v3 ';
const OFFLINE = '/offline';
// What an app keeps for one person (appaway.go), and the page of it there is
// for an address when the network is gone.
const MINE = 'quilzo-mine';
const FIRST = KEEP_FIRST;
const NEVER = KEEP_NEVER;
const MOST = 60;
let lost = () => undefined;
let renewing, set;
// The version each open page came in. Its look and its letters are the same in
// the set of that version, so they are there at once, without asking: a page
// then waits for one answer and not for two.
const came = new Map();

const build = (res) => res.headers.get('X-Build') || '';
const bare = (path) => path.replace(/\/+$/, '') || '/';
const rule = (res) => (res.headers.get('Cache-Control') || '').toLowerCase();

const keeps = (res, url) => {
  const cc = rule(res);
  return res.status === 200 && !res.redirected && !cc.includes('no-store') && !cc.includes('private') &&
    url.search === '' && !NEVER.includes(bare(url.pathname)) && !/^(audio|video)\//.test(res.headers.get('Content-Type') || '');
};

const ours = async () => (await caches.keys()).filter((k) => k.startsWith('quilzo-') && k !== MINE);

// whole is the set of a version, or the newest of any. The page for no
// connection goes into one last, so a set that has it has all the others.
async function whole(is) {
  if (set && (is === undefined || set.is === is)) return set.cache;
  for (const k of (await ours()).reverse()) {
    if (!k.startsWith(KEPT) || (is !== undefined && k !== KEPT + is)) continue;
    const cache = await caches.open(k);
    if (await cache.match(OFFLINE)) {
      set = { is: k.slice(KEPT.length), cache };
      return cache;
    }
  }
}

// renew asks for a whole set: the pages FIRST names, those that are open, and
// what was kept before. It asks as nobody, so a page that is one person's is
// not among them, and only whether a thing has changed.
async function renew() {
  const old = await whole(), had = old ? (await old.keys()).map((r) => new URL(r.url).pathname) : [];
  const fixed = had.filter((a) => a.startsWith('/media/')), other = had.filter((a) => !a.startsWith('/media/'));
  const open = (await self.clients.matchAll({ type: 'window', includeUncontrolled: true }))
    .map((c) => new URL(c.url).pathname).filter((at) => !NEVER.includes(bare(at)));
  const got = new Map();
  await Promise.all([...new Set([OFFLINE, ...FIRST, ...open, ...other.slice(-MOST)])].map(async (at) => {
    const res = await fetch(at, { credentials: 'omit', cache: 'no-cache', priority: 'low' });
    if (keeps(res, new URL(at, self.location.origin))) got.set(at, res);
  }));
  const last = got.get(OFFLINE), is = last && build(last);
  // Where another version came in between, the next page begins again.
  if (!last || [...got.values()].some((res) => build(res) !== is)) return;
  const cache = await caches.open(KEPT + is);
  for (const at of fixed.slice(-4 * MOST)) got.set(at, await old.match(at));
  got.delete(OFFLINE);
  for (const [at, res] of got) await cache.put(at, res);
  await cache.put(OFFLINE, last);
  set = { is, cache };
  await Promise.all((await ours()).filter((k) => k !== KEPT + is).map((k) => caches.delete(k)));
}

async function keep(request, url, res) {
  // What never changes, such as a picture, is of every version.
  const is = rule(res).includes('immutable') ? undefined : build(res);
  if (request.mode === 'navigate' && !(await whole(is))) {
    renewing = renewing || renew().catch(() => {}).finally(() => { renewing = undefined; });
  }
  await renewing;
  const cache = await whole(is);
  if (cache) await cache.put(url.pathname, res);
}

// gone is for a site that was taken down: its address answers, and has nothing
// any more. Then there is nothing here either, with a connection or without.
async function gone() {
  const res = await fetch('/', { credentials: 'omit', cache: 'no-store' });
  if (!nothing(res)) return;
  set = undefined;
  await Promise.all((await ours()).map((k) => caches.delete(k)));
}
const nothing = (res) => (res.status === 404 || res.status === 410) && !build(res);

async function kept(request, url) {
  const cache = await whole(), at = url.pathname;
  const hit = cache && url.search === '' && (await cache.match(at) || await cache.match(bare(at)));
  if (hit) return hit;
  if (request.mode !== 'navigate') return Response.error();
  return await lost(url) || (cache && await cache.match(OFFLINE)) || Response.error();
}

self.addEventListener('install', (e) => e.waitUntil(renew().then(() => self.skipWaiting())));

self.addEventListener('activate', (e) => e.waitUntil(self.clients.claim()));

self.addEventListener('fetch', (e) => {
  const url = new URL(e.request.url);
  if (e.request.method !== 'GET' || url.origin !== self.location.origin) return;
  const ask = () => fetch(e.request).then((res) => {
    if (e.resultingClientId) {
      if (came.size > 99) came.clear();
      came.set(e.resultingClientId, build(res));
    }
    if (keeps(res, url)) e.waitUntil(keep(e.request, url, res.clone()));
    else if (e.request.mode === 'navigate' && nothing(res)) e.waitUntil(gone());
    return res;
  }, () => kept(e.request, url));
  const is = /^(style|font)$/.test(e.request.destination) && url.search === '' && came.get(e.clientId);
  e.respondWith(is ? whole(is).then((cache) => cache && cache.match(url.pathname)).then((hit) => hit || ask()) : ask());
});
