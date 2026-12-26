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

const STORE = '/app/.quilzo/';

// FRONT is the folders the front keeps. cmd/quilzo/cloudparts_test.go holds this
// to what the confined site may write on a computer (siteWritable), and the box
// its records for the log wait in.
export const FRONT = ['submissions', 'boards', 'members', 'memberdata', 'handoff', 'analytics', 'shield', 'fediverse',
  'usage', 'webhook-deliveries', 'tmp', 'bookings', 'newsletter', 'events/site', 'gaps', 'chatact', 'logbox'];
const kept = FRONT.map((d) => STORE + d);
export const isFronts = (p) => kept.some((d) => p === d || p.startsWith(d + '/'));

// GIVEN is what the front is given copies of, by name.
export const GIVEN = [];
const given = new Set(GIVEN.map((f) => STORE + f));
export const isGiven = (p) => given.has(p) || p.startsWith('/app/templates/') || p === '/app/templates' || p === STORE + 'refs/live';

// A piece of content is asked for by its digest: 256 bits nobody guesses.
const PIECE = /^\/app\/\.quilzo\/objects\/[0-9a-f]{2}\/[0-9a-f]{62}$/;
export const isPiece = (p) => PIECE.test(p);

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
// given, and a piece of content it does not have yet is asked for.
export function confined(ops, whole, piece) {
  const may = (p) => { if (!isFronts(p) && !p.startsWith('/tmp/')) throw failure('EACCES'); };
  const out = { ...ops };
  const orAsk = (p, f) => {
    try { return f(); } catch (e) {
      if (e.code !== 'ENOENT' || !isPiece(p)) throw e;
      return piece(p).then((b) => { if (!b) throw e; if (!whole.exists(p)) whole.put(p, b, 0o400); return f(); });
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
