// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Which part keeps which files, and how each reaches the other's.
//
// Quilzo here is two programs, each with a database only it writes: the front,
// which everybody on the internet talks to, and the office, where the owner and
// the assistant work. What visitors cause is the front's: accounts, records,
// answers to forms. Everything else is the office's.
//
// The office reads and writes the front's files, as an owner may. The front is
// given copies of the few files of the office's it needs to serve what is
// published, as they change, and can ask for a piece of content only by its
// digest, which it learns from something published. It is never given who may do
// what, the tokens, a draft or the log, and there is no call here that would
// hand them over: a front somebody has taken over cannot ask.

import { failure, clean, O } from './disk.js';

export const STORE = '/app/.quilzo/';

// FRONT is the folders the front keeps. cmd/quilzo/cloudparts_test.go holds this
// to what the confined site may write on a computer (siteWritable), and the box
// its records for the log wait in.
export const FRONT = ['submissions', 'boards', 'members', 'memberdata', 'handoff', 'analytics', 'shield', 'fediverse',
  'usage', 'webhook-deliveries', 'tmp', 'bookings', 'newsletter', 'reviews', 'events/site', 'gaps', 'chatact', 'logbox'];
const kept = FRONT.map((d) => STORE + d);
export const isFronts = (p) => kept.some((d) => p === d || p.startsWith(d + '/'));

// GIVEN is what the front is given copies of, by name: how the owner set the
// site up, the design as it was published, and the keys the site itself signs
// with. Beside these it is given the templates, what is published (refs/live),
// and the description of each picture and file in the library.
export const GIVEN = ['agents.json', 'assistants.json', 'audit.key', 'boards.json', 'bookings.json', 'business.json', 'config.json',
  'credentials.key', 'design-published', 'environments.json', 'experiments.json', 'fediverse-key.pem', 'forms.json',
  'forms.key', 'gateway.json', 'geo.json', 'indexnow.key', 'links.json', 'listings.json', 'locales.json', 'mail.json',
  'memberdata.json', 'menus.json', 'newsletter.key', 'parameters.json', 'pay/links.json', 'pay/pay.json',
  'personalise.json', 'profile.json', 'provenance.crt', 'provenance.json', 'provenance.key', 'providers.json',
  'push.key', 'redirects.json', 'refs/live', 'review-links.json', 'reviews.json', 'scripts.json', 'secrets.json', 'shares.json',
  'shop.json', 'webhooks.json'];
const given = new Set(GIVEN.map((f) => STORE + f));
const TEMPLATE = /^\/app\/templates\/(?!.*\.tmp)/, SIDECAR = /^\/app\/\.quilzo\/media\/[0-9a-f]{2}\/[0-9a-f]{2}\/[0-9a-f]{64}\.json$/;
export const isGiven = (p) => given.has(p) || TEMPLATE.test(p) || SIDECAR.test(p);

// A piece of content is asked for by its digest: 256 bits nobody guesses.
const PIECE = /^\/app\/\.quilzo\/(objects\/[0-9a-f]{2}\/[0-9a-f]{62}|media\/[0-9a-f]{2}\/[0-9a-f]{2}\/[0-9a-f]{64})$/;
export const isPiece = (p) => PIECE.test(p);

// The credentials the site itself uses, by the names these files give them:
// the models its chatbots ask, and the keys that say who a chatbot's visitor
// is. Of the sealed credentials the front is given those and no other, so the
// ones an agent signs in somewhere with stay in the office.
const NAMING = ['providers.json', 'gateway.json', 'assistants.json'], NAMES = ['key_secret', 'identity_secret'];
export function shown(p, bytes, read) {
  if (p !== STORE + 'secrets.json') return bytes;
  const names = new Set(), json = (b) => JSON.parse(new TextDecoder().decode(b));
  const look = (v) => {
    if (!v || typeof v !== 'object') return;
    for (const [k, x] of Object.entries(v)) if (NAMES.includes(k) && typeof x === 'string') names.add(x); else look(x);
  };
  for (const f of NAMING) { const b = read(STORE + f); if (b) look(json(b)); }
  const sealed = {};
  for (const [k, v] of Object.entries(json(bytes).sealed || {})) if (names.has(k)) sealed[k] = v;
  return new TextEncoder().encode(JSON.stringify({ sealed }));
}
// changes says which other given file is to be sent again when p changes.
export const changes = (p) => (NAMING.some((f) => p === STORE + f) ? STORE + 'secrets.json' : null);

const HEAD = 256 * 1024; // of a file, sent along when it is opened for reading
const FAR = 1 << 24; // descriptors of the other part's files begin here

// reach answers the other part's file calls on this part's disk, for as long as
// its session lasts: what it left open or locked is let go when it ends.
export function reach(ops, allowed) {
  const mine = new Set();
  const calls = {
    open(p, flags, mode) {
      const fd = ops.open(p, flags, mode), r = { fd, facts: ops.fstat(fd) };
      mine.add(fd);
      if (!(flags & 3) && !r.facts.isdir && r.facts.size <= HEAD) {
        const b = new Uint8Array(r.facts.size);
        r.head = b.subarray(0, ops.read(fd, b, 0, b.length, 0));
      }
      return r;
    },
    read(fd, len, pos) { const b = new Uint8Array(Math.min(len, HEAD)); return b.subarray(0, ops.read(fd, b, 0, b.length, pos)); },
    write: (fd, b, pos) => ops.write(fd, b, 0, b.length, pos),
    close(fd) { mine.delete(fd); ops.close(fd); },
    readdir: (p) => ops.readdir(p).map((name) => [name, ops.stat(p + '/' + name)]),
    fsync: ops.fsync, ftruncate: ops.ftruncate, fchmod: ops.fchmod, fstat: ops.fstat, flock: ops.flock,
    stat: ops.stat, mkdir: ops.mkdir, unlink: ops.unlink, rmdir: ops.rmdir, chmod: ops.chmod, utimes: ops.utimes,
    truncate: ops.truncate, rename: ops.rename, link: ops.link,
  };
  const paths = { open: 1, readdir: 1, stat: 1, mkdir: 1, unlink: 1, rmdir: 1, chmod: 1, utimes: 1, truncate: 1, rename: 2, link: 2 };
  return {
    // call answers [value] or [null, code].
    async call(name, args) {
      try {
        if (!Object.hasOwn(calls, name)) throw failure('ENOSYS');
        const n = paths[name] || 0;
        for (let i = 0; i < n; i++) { args[i] = clean(String(args[i])); if (!allowed(args[i])) throw failure('EACCES'); }
        if (!n && !mine.has(args[0])) throw failure('EBADF');
        return [await calls[name](...args)];
      } catch (e) {
        if (!e.code) throw e;
        return [null, e.code];
      }
    },
    end() { for (const fd of mine) { try { ops.close(fd); } catch { /* already gone */ } } mine.clear(); },
  };
}

// session makes calls on the other part's files, in one session of open's that
// is made again when it breaks: the other part may be put away or replaced at
// any moment. Getting one is tried for some seconds, since nothing was asked
// yet. A call that broke off may have been done; it is asked again when doing
// it twice comes to the same, and otherwise fails as a disk does.
export function session(open, say = () => {}, wait = (ms) => new Promise((ok) => setTimeout(ok, ms))) {
  const TRIES = 7, SAME = { stat: '', readdir: '', mkdir: 'EEXIST', unlink: 'ENOENT', rmdir: 'ENOENT', chmod: '', utimes: '', truncate: '' };
  let held = null, files = 0;
  return {
    async call(name, args) {
      let doubt = false;
      for (let n = 1; ; n++) {
        const mine = (held ??= open());
        let asked = false;
        try {
          const it = await mine;
          asked = true;
          const r = await it.call(name, args);
          if (doubt && r[1] && r[1] === SAME[name]) return [null];
          if (!r[1]) files += name === 'open' ? 1 : name === 'close' ? -1 : 0;
          return r;
        } catch (e) {
          if (held === mine) { held = null; files = 0; mine.then((it) => it[Symbol.dispose]?.()).catch(() => {}); }
          const again = !asked || Object.hasOwn(SAME, name) || (name === 'open' && !(args[1] & (3 | O.CREAT | O.TRUNC)));
          if (!again || n === TRIES) { say(name + ' on the other part’s files: ' + e); return [null, 'EIO']; }
          doubt ||= asked;
          await wait(25 << n);
        }
      }
    },
    // rest lets go of the session while nothing of it is open, so that holding
    // it keeps neither part up.
    async rest() {
      if (!held || files > 0) return;
      const mine = held;
      held = null;
      try { (await mine)[Symbol.dispose]?.(); } catch { /* it had broken off already */ }
    },
  };
}

// both is one tree out of this part's files and the other's: a path that is
// theirs is asked of them, through call (reach's, wherever it runs).
export function both(ops, theirs, call) {
  const far = new Map(); // descriptor here -> theirs, and what is known of it
  let next = FAR;
  const ask = async (name, ...args) => { const [v, code] = await call(name, args); if (code) throw failure(code); return v; };
  const seen = new Map(); // what a listing said of each entry, for the look at each that follows it at once
  const F = (fd) => { const f = far.get(fd); if (!f) throw failure('EBADF'); return f; };

  const out = { ...ops };
  out.open = (p, flags, mode) => {
    p = clean(p);
    if (!theirs(p)) return ops.open(p, flags, mode);
    if (flags & 3) seen.clear();
    return ask('open', p, flags, mode).then((r) => { const fd = next++; far.set(fd, { ...r, flags, pos: 0 }); return fd; });
  };
  out.close = (fd) => {
    if (fd < FAR) return ops.close(fd);
    const f = F(fd);
    far.delete(fd);
    const over = ask('close', f.fd);
    if (!(f.flags & 3)) { over.catch(() => {}); return; } // nothing was written that closing could fail to keep
    return over;
  };
  out.read = (fd, buf, off, len, pos) => {
    if (fd < FAR) return ops.read(fd, buf, off, len, pos);
    const f = F(fd);
    if (!f.head) return ask('read', f.fd, len, pos ?? null).then((b) => { buf.set(b, off); return b.length; });
    const at = pos ?? f.pos, b = f.head.subarray(at, at + len);
    buf.set(b, off);
    if (pos === null || pos === undefined) f.pos = at + b.length;
    return b.length;
  };
  out.write = (fd, buf, off, len, pos) => {
    if (fd < FAR) return ops.write(fd, buf, off, len, pos);
    seen.clear();
    return ask('write', F(fd).fd, buf.slice(off, off + len), pos ?? null);
  };
  out.fstat = (fd) => {
    if (fd < FAR) return ops.fstat(fd);
    const f = F(fd);
    return f.head ? f.facts : ask('fstat', f.fd);
  };
  for (const name of ['fsync', 'ftruncate', 'fchmod', 'flock']) out[name] = (fd, ...a) => (fd < FAR ? ops[name](fd, ...a) : ask(name, F(fd).fd, ...a));
  out.fchown = () => {};
  for (const name of ['mkdir', 'unlink', 'rmdir', 'chmod', 'utimes', 'truncate']) {
    out[name] = (p, ...a) => { p = clean(p); if (!theirs(p)) return ops[name](p, ...a); seen.clear(); return ask(name, p, ...a); };
  }
  out.stat = out.lstat = (p) => {
    p = clean(p);
    if (!theirs(p)) return ops.stat(p);
    const s = seen.get(p);
    if (s && Date.now() - s.at < 250) return s.facts;
    return ask('stat', p);
  };
  out.readdir = (p) => {
    p = clean(p);
    if (!theirs(p)) return ops.readdir(p);
    return ask('readdir', p).then((l) => { seen.clear(); const at = Date.now(); return l.map(([name, facts]) => { seen.set(p + '/' + name, { at, facts }); return name; }); });
  };
  for (const name of ['rename', 'link']) {
    out[name] = (a, b) => {
      a = clean(a); b = clean(b);
      if (theirs(a) !== theirs(b)) throw failure('EXDEV');
      if (!theirs(a)) return ops[name](a, b);
      seen.clear();
      return ask(name, a, b);
    };
  }
  return out;
}

// confined is the front's own view: it writes what it keeps, reads what it was
// given, and a piece of content it does not have yet is asked for through
// piece, which answers whether it is there now.
export function confined(ops, piece) {
  const may = (p) => { if (!isFronts(p) && !p.startsWith('/tmp/')) throw failure('EACCES'); };
  const out = { ...ops };
  const orAsk = (p, f) => {
    try { return f(); } catch (e) {
      if (e.code !== 'ENOENT' || !isPiece(p)) throw e;
      return piece(p).then((there) => { if (!there) throw e; return f(); });
    }
  };
  out.open = (p, flags, mode) => {
    p = clean(p);
    if ((flags & 3 || flags & (O.CREAT | O.TRUNC)) && p !== '/dev/null') may(p);
    return orAsk(p, () => ops.open(p, flags, mode));
  };
  out.stat = out.lstat = (p) => { p = clean(p); return orAsk(p, () => ops.stat(p)); };
  for (const name of ['mkdir', 'unlink', 'rmdir', 'chmod', 'utimes', 'truncate']) out[name] = (p, ...a) => { p = clean(p); may(p); return ops[name](p, ...a); };
  for (const name of ['rename', 'link']) out[name] = (a, b) => { a = clean(a); b = clean(b); may(a); may(b); return ops[name](a, b); };
  return out;
}

// How soon the office is told of what a visitor did, by where it was written.
// An agent somebody is waiting for starts at once; what staff are told of, and
// agents that start by themselves, within a minute, and then every ten at the
// most, so that a busy form does not keep the office up all day; a booking,
// whose deposit only the office can see paid, in two; the log's box
// within the hour. While the office is awake it looks by itself.
const TELL = [
  { dir: STORE + 'chatact/', after: 0, every: 5_000 },
  { dir: STORE + 'events/site/', after: 60_000, every: 600_000 },
  { dir: STORE + 'bookings/calendar/', after: 120_000, every: 300_000 },
  { dir: STORE + 'logbox/', after: 3_600_000, every: 3_600_000 },
];

// news is when the office is told: say tells it now, and later sets the clock
// for it. What the office writes itself, inside own, is no news to it. It says
// every quarter of a minute that it is there, in one of these folders, and
// waking it for that kept both parts up all day for nobody.
export function news(say, later, now = Date.now) {
  let told = 0, due = 0, office = 0;
  return {
    own(f) { office++; try { return f(); } finally { office--; } },
    told() { told = now(); due = 0; },
    wrote(p) {
      const t = !office && TELL.find((t) => p.startsWith(t.dir) && !p.endsWith('.lock'));
      if (!t) return;
      const at = Math.max(now() + t.after, told + t.every);
      if (due && due <= at) return;
      due = at;
      if (at <= now()) say(); else later(at);
    },
  };
}
