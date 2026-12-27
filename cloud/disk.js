// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Files kept in a database, in the form Go's WebAssembly asks for them.
//
// Quilzo keeps everything in files. A Durable Object has no disk, but it has a
// database of its own that only it writes, so a file is a row there. One of up
// to 64 KB has its bytes beside its name; a longer one has them in pieces, so
// that a line added to a long log writes one piece and not the log.
//
// What is written is in the database when a file is synced or closed. The
// platform does not let an answer out before what was written for it is safe,
// which is all that syncing means here.

const PIECE = 65536;
export const O = { RDONLY: 0, WRONLY: 1, RDWR: 2, CREAT: 64, EXCL: 128, TRUNC: 512, APPEND: 1024, DIRECTORY: 65536 };
export const LOCK = { SHARE: 1, ALONE: 2, NOW: 4, END: 8 };

export const failure = (code) => Object.assign(new Error(code), { code });
const none = new Uint8Array(0);

// clean is a path without its dots, from the root.
export function clean(p) {
  const out = [];
  for (const s of (p.startsWith('/') ? p : '/app/' + p).split('/')) {
    if (s === '' || s === '.') continue;
    if (s === '..') out.pop(); else out.push(s);
  }
  return '/' + out.join('/');
}
const dirOf = (p) => (p === '/' ? '' : p.slice(0, p.lastIndexOf('/')) || '/');
const baseOf = (p) => p.slice(p.lastIndexOf('/') + 1);

// disk is the files in one database. sql is a Durable Object's, print is given
// what the program writes to its output, and wrote is told each path changed.
export function disk(sql, { print = () => {}, wrote = () => {} } = {}) {
  const run = (q, ...a) => sql.exec(q, ...a).toArray();
  run('CREATE TABLE IF NOT EXISTS f(id INTEGER PRIMARY KEY, dir INT NOT NULL, name TEXT NOT NULL, isdir INT NOT NULL, mode INT NOT NULL, at INT NOT NULL, size INT NOT NULL, data BLOB, UNIQUE(dir,name))');
  run('CREATE TABLE IF NOT EXISTS b(id INT NOT NULL, n INT NOT NULL, data BLOB NOT NULL, PRIMARY KEY(id,n)) WITHOUT ROWID');
  // Files removed while somebody had them open, whose pieces go when they are
  // closed, or here when the program ended first.
  run('CREATE TABLE IF NOT EXISTS gone(id INTEGER PRIMARY KEY)');
  for (const { id } of run('SELECT id FROM gone')) { run('DELETE FROM b WHERE id=?', id); run('DELETE FROM gone WHERE id=?', id); }
  if (!run('SELECT id FROM f WHERE id=1').length) run("INSERT INTO f VALUES(1,0,'',1,493,?,0,NULL)", Date.now());

  // Folders are asked for at every step of every path, so those known are kept.
  const dirs = new Map([['/', 1]]);
  const live = new Map(); // a file's id -> what is known of it while it is open
  const fds = new Map();
  let next = 10;
  // A number is never used again while the program runs: a file removed while it
  // is open and one made after it would be taken for each other.
  let top = run('SELECT max(id) m FROM f')[0].m;

  const child = (dir, name) => run('SELECT id,dir,isdir,mode,at,size FROM f WHERE dir=? AND name=?', dir, name)[0];
  const dirId = (p) => {
    const known = dirs.get(p);
    if (known !== undefined) return known;
    const up = dirId(dirOf(p));
    if (!up) return 0;
    const r = child(up, baseOf(p));
    if (!r) return 0;
    if (!r.isdir) throw failure('ENOTDIR');
    dirs.set(p, r.id);
    return r.id;
  };
  const row = (p) => {
    if (p === '/') return run('SELECT id,dir,isdir,mode,at,size FROM f WHERE id=1')[0];
    const d = dirId(dirOf(p));
    return d ? child(d, baseOf(p)) : undefined;
  };
  const need = (p) => { const r = row(p); if (!r) throw failure('ENOENT'); return r; };
  const nothing = { id: 0, isdir: 0, mode: 438, at: 0, size: 0 };
  const facts = (r) => { const o = live.get(r.id); return { id: r.id, isdir: r.isdir, mode: r.mode, at: o?.at ?? r.at, size: o?.size ?? r.size }; };
  const F = (fd) => { const f = fds.get(fd); if (!f) throw failure('EBADF'); return f; };

  // now is the time something changed. The platform's clock stands still while a
  // program computes, so two changes in a row would have one time, and what
  // looks at a file's or a folder's time to know it changed would miss the
  // second: no two here are the same.
  let last = 0;
  const now = () => (last = Math.max(Date.now(), last + 1));
  // touch is what adding a name to a folder, or taking one away, does to it.
  const touch = (d) => run('UPDATE f SET at=? WHERE id=?', now(), d);

  // piece is one piece of an open file, kept while it is open: 64 of them, four
  // megabytes, at most, beside those not yet written.
  const piece = (o, n) => {
    let p = o.pieces.get(n);
    if (p) return p;
    const r = o.whole ? (n === 0 ? run('SELECT data FROM f WHERE id=?', o.id)[0] : null) : run('SELECT data FROM b WHERE id=? AND n=?', o.id, n)[0];
    p = r?.data ? new Uint8Array(r.data) : none;
    o.pieces.set(n, p);
    if (o.pieces.size > 64) for (const k of o.pieces.keys()) if (k !== n && !o.dirty.has(k)) { o.pieces.delete(k); break; }
    return p;
  };
  const bytes = (p) => p.slice().buffer;
  const save = (o) => {
    if (!o.changed || o.dead) return;
    const at = (o.at ??= now());
    if (o.size <= PIECE) {
      const p = piece(o, 0);
      if (!o.whole) run('DELETE FROM b WHERE id=?', o.id);
      run('UPDATE f SET size=?, at=?, data=? WHERE id=?', o.size, at, bytes(p.subarray(0, o.size)), o.id);
      o.whole = true;
    } else {
      if (o.whole) { piece(o, 0); o.dirty.add(0); }
      for (const n of o.dirty) run('INSERT INTO b VALUES(?,?,?) ON CONFLICT(id,n) DO UPDATE SET data=excluded.data', o.id, n, bytes(piece(o, n)));
      run('UPDATE f SET size=?, at=?, data=NULL WHERE id=?', o.size, at, o.id);
      o.whole = false;
    }
    o.dirty.clear();
    o.changed = false;
    wrote(o.path);
  };
  const cut = (o, size) => {
    if (size < o.size) {
      const last = Math.floor(size / PIECE), keep = size % PIECE;
      const end = piece(o, last).slice(0, keep);
      if (!o.whole) run('DELETE FROM b WHERE id=? AND n>=?', o.id, last);
      for (const n of [...o.pieces.keys()]) if (n >= last) { o.pieces.delete(n); o.dirty.delete(n); }
      o.pieces.set(last, end);
      if (keep) o.dirty.add(last);
    }
    o.size = size;
    o.changed = true;
    o.at = now();
  };
  const gone = (r) => {
    const o = live.get(r.id);
    // Whoever has it open reads it as it was: what was in the row is kept.
    if (o) { if (o.whole) piece(o, 0); else run('INSERT INTO gone VALUES(?)', r.id); o.dead = true; }
    else if (r.size > PIECE) run('DELETE FROM b WHERE id=?', r.id);
    run('DELETE FROM f WHERE id=?', r.id);
    touch(r.dir);
  };
  const make = (p, isdir, mode) => {
    const d = dirId(dirOf(p));
    if (!d) throw failure('ENOENT');
    touch(d);
    return run('INSERT INTO f(id,dir,name,isdir,mode,at,size) VALUES(?,?,?,?,?,?,0) RETURNING id,dir,isdir,mode,at,size', ++top, d, baseOf(p), isdir, mode & 0o777, now())[0];
  };
  const settle = (r) => { const o = live.get(r.id); if (o) save(o); };

  // Locks, as flock has them: they belong to an open file, one has it alone or
  // several share it, and closing lets go.
  const locks = new Map(); // a file's id -> { alone: fd or 0, shared: fds, waiting }
  const mayHold = (l, fd, how) => (l.alone === 0 || l.alone === fd) && (how & LOCK.SHARE || ![...l.shared].some((x) => x !== fd));
  const hold = (l, fd, how) => { if (how & LOCK.ALONE) { l.alone = fd; l.shared.delete(fd); } else { l.shared.add(fd); if (l.alone === fd) l.alone = 0; } };
  const letGo = (id, fd) => {
    const l = locks.get(id);
    if (!l) return;
    if (l.alone === fd) l.alone = 0;
    l.shared.delete(fd);
    l.waiting = l.waiting.filter((w) => { if (w.fd !== fd) return true; w.got(false); return false; });
    while (l.waiting.length && mayHold(l, l.waiting[0].fd, l.waiting[0].how)) { const w = l.waiting.shift(); hold(l, w.fd, w.how); w.got(true); }
    if (!l.alone && !l.shared.size && !l.waiting.length) locks.delete(id);
  };

  const ops = {
    open(p, flags, mode) {
      p = clean(p);
      if (p.startsWith('/dev/')) { if (p !== '/dev/null') throw failure('ENOENT'); fds.set(next, { nul: true }); return next++; }
      let r = row(p);
      if (r && (flags & O.CREAT) && (flags & O.EXCL)) throw failure('EEXIST');
      if (!r) { if (!(flags & O.CREAT)) throw failure('ENOENT'); r = make(p, 0, mode); wrote(p); }
      if (r.isdir) { if (flags & 3) throw failure('EISDIR'); fds.set(next, { r, pos: 0 }); return next++; }
      if (flags & O.DIRECTORY) throw failure('ENOTDIR');
      let o = live.get(r.id);
      if (!o) { o = { id: r.id, path: p, size: r.size, whole: r.size <= PIECE, pieces: new Map(), dirty: new Set(), changed: false, uses: 0 }; live.set(r.id, o); }
      o.uses++;
      if (flags & O.TRUNC) cut(o, 0);
      fds.set(next, { r, o, flags, pos: 0 });
      return next++;
    },
    close(fd) {
      const f = F(fd);
      fds.delete(fd);
      if (!f.o) return;
      letGo(f.o.id, fd);
      if (--f.o.uses) { if (f.flags & 3) save(f.o); return; }
      live.delete(f.o.id);
      if (!f.o.dead) save(f.o);
      else if (!f.o.whole) { run('DELETE FROM b WHERE id=?', f.o.id); run('DELETE FROM gone WHERE id=?', f.o.id); }
    },
    fsync(fd) { const f = F(fd); if (f.o) save(f.o); },
    read(fd, buf, off, len, pos) {
      const f = F(fd);
      if (f.nul) return 0;
      if (!f.o) throw failure('EISDIR');
      let at = pos ?? f.pos, got = 0;
      len = Math.min(len, Math.max(0, f.o.size - at));
      while (got < len) {
        const p = piece(f.o, Math.floor(at / PIECE)), i = at % PIECE, k = Math.min(len - got, PIECE - i), have = p.subarray(i, i + k);
        buf.set(have, off + got);
        if (have.length < k) buf.fill(0, off + got + have.length, off + got + k); // a hole reads as zeros
        got += k; at += k;
      }
      if (pos === null || pos === undefined) f.pos = at;
      return got;
    },
    write(fd, buf, off, len, pos) {
      if (fd === 1 || fd === 2) { print(buf.subarray(off, off + len)); return len; }
      const f = F(fd);
      if (f.nul) return len;
      if (!f.o || !(f.flags & 3)) throw failure('EBADF');
      const o = f.o;
      let at = (f.flags & O.APPEND) ? o.size : pos ?? f.pos, put = 0;
      while (put < len) {
        const n = Math.floor(at / PIECE), i = at % PIECE, k = Math.min(len - put, PIECE - i);
        let p = piece(o, n);
        if (p.length < i + k) { const g = new Uint8Array(i + k); g.set(p); p = g; }
        p.set(buf.subarray(off + put, off + put + k), i);
        o.pieces.set(n, p); o.dirty.add(n);
        put += k; at += k;
      }
      o.size = Math.max(o.size, at);
      o.changed = true;
      o.at = now();
      if (pos === null || pos === undefined || (f.flags & O.APPEND)) f.pos = at;
      return len;
    },
    ftruncate(fd, n) { const f = F(fd); if (f.o) cut(f.o, n); },
    truncate(p, n) { const fd = ops.open(p, O.RDWR, 0); try { cut(F(fd).o, n); } finally { ops.close(fd); } },
    stat(p) { p = clean(p); return p === '/dev/null' ? nothing : facts(need(p)); },
    fstat(fd) {
      if (fd <= 2) return nothing;
      const f = F(fd);
      if (f.nul) return nothing;
      return facts(run('SELECT id,isdir,mode,at,size FROM f WHERE id=?', f.r.id)[0] || f.r);
    },
    mkdir(p, mode) { p = clean(p); if (row(p)) throw failure('EEXIST'); make(p, 1, mode); wrote(p); },
    readdir(p) { const r = need(clean(p)); if (!r.isdir) throw failure('ENOTDIR'); return run('SELECT name FROM f WHERE dir=? ORDER BY name', r.id).map((x) => x.name); },
    unlink(p) { p = clean(p); const r = need(p); if (r.isdir) throw failure('EISDIR'); gone(r); wrote(p); },
    rmdir(p) {
      p = clean(p);
      const r = need(p);
      if (!r.isdir) throw failure('ENOTDIR');
      if (run('SELECT 1 x FROM f WHERE dir=? LIMIT 1', r.id).length) throw failure('ENOTEMPTY');
      run('DELETE FROM f WHERE id=?', r.id);
      touch(r.dir);
      dirs.delete(p);
      wrote(p);
    },
    rename(a, b) {
      a = clean(a); b = clean(b);
      // In the order a disk looks: both folders, then what is in them.
      if (!dirId(dirOf(a))) throw failure('ENOENT');
      const d = dirId(dirOf(b));
      if (!d) throw failure('ENOENT');
      const r = need(a), t = row(b);
      if (a === b) return;
      if (b.startsWith(a + '/')) throw failure('EINVAL');
      if (a.startsWith(b + '/')) throw failure('ENOTEMPTY');
      settle(r);
      if (t) {
        if (t.isdir) { if (!r.isdir) throw failure('EISDIR'); ops.rmdir(b); } else if (r.isdir) throw failure('ENOTDIR'); else gone(t);
      }
      run('UPDATE f SET dir=?, name=? WHERE id=?', d, baseOf(b), r.id);
      if (r.dir !== d) touch(r.dir);
      touch(d);
      if (live.has(r.id)) live.get(r.id).path = b;
      if (r.isdir) for (const k of [...dirs.keys()]) if (k === a || k.startsWith(a + '/')) dirs.delete(k);
      wrote(a); wrote(b);
    },
    link(a, b) {
      a = clean(a); b = clean(b);
      if (row(b)) throw failure('EEXIST');
      const r = need(a);
      if (r.isdir) throw failure('EPERM');
      settle(r);
      // Two names for one file are two files with the same bytes: what is
      // linked here is never changed after.
      const n = make(b, 0, r.mode);
      run('UPDATE f SET (size,data)=(SELECT size,data FROM f WHERE id=?) WHERE id=?', r.id, n.id);
      run('INSERT INTO b SELECT ?,n,data FROM b WHERE id=?', n.id, r.id);
      wrote(b);
    },
    chmod(p, m) { run('UPDATE f SET mode=? WHERE id=? AND mode<>?', m & 0o777, need(clean(p)).id, m & 0o777); },
    fchmod(fd, m) { const f = F(fd); if (f.r) run('UPDATE f SET mode=? WHERE id=? AND mode<>?', m & 0o777, f.r.id, m & 0o777); },
    utimes(p, _, m) { const { id } = need(clean(p)), at = Math.round(m * 1000), o = live.get(id); if (o) o.at = at; run('UPDATE f SET at=? WHERE id=?', at, id); },
    // flock answers whether it has the lock, or a promise of that when it has
    // to wait.
    flock(fd, how) {
      const id = F(fd).o?.id;
      if (!id) throw failure('EBADF');
      if (how & LOCK.END) { letGo(id, fd); return true; }
      let l = locks.get(id);
      if (!l) locks.set(id, (l = { alone: 0, shared: new Set(), waiting: [] }));
      if (!l.waiting.length && mayHold(l, fd, how)) { hold(l, fd, how); return true; }
      if (how & LOCK.NOW) return false;
      return new Promise((got) => l.waiting.push({ fd, how, got }));
    },
    chown() {}, fchown() {}, lchown() {},
    readlink() { throw failure('EINVAL'); },
    symlink() { throw failure('ENOSYS'); },
  };
  ops.lstat = ops.stat;

  // read and write take whole files, for what puts them here itself.
  const whole = {
    exists: (p) => { try { return !!row(clean(p)); } catch { return false; } },
    get(p) { const fd = ops.open(p, O.RDONLY, 0); try { const b = new Uint8Array(ops.fstat(fd).size); ops.read(fd, b, 0, b.length, null); return b; } finally { ops.close(fd); } },
    put(p, b, mode) { whole.piece(p, b, 0, mode); },
    // piece writes some of a file, from at on. With its start it is a new one.
    piece(p, b, at, mode = 0o600) {
      p = clean(p);
      const up = dirOf(p);
      if (!row(up)) whole.folder(up);
      const fd = ops.open(p, O.CREAT | O.WRONLY | (at ? 0 : O.TRUNC), mode);
      try { if (b.length) ops.write(fd, b, 0, b.length, at); else F(fd).o.changed = true; } finally { ops.close(fd); }
    },
    // receive writes a file that comes a piece at a time: next(at) answers
    // { size, mode, bytes } from there on, or null when there is no such file.
    // It has its name once it is whole.
    async receive(p, next) {
      let part = await next(0);
      if (!part) return false;
      whole.folder('/tmp');
      const tmp = '/tmp/' + crypto.randomUUID(), { size, mode } = part;
      const fd = ops.open(tmp, O.CREAT | O.EXCL | O.WRONLY, mode);
      try {
        for (let at = 0; ;) {
          ops.write(fd, part.bytes, 0, part.bytes.length, at);
          at += part.bytes.length;
          if (at >= size) break;
          ops.fsync(fd);
          part = await next(at);
          if (!part?.bytes.length || part.size !== size) throw failure('EIO');
        }
        if (!size) F(fd).o.changed = true;
        ops.close(fd);
      } catch (e) { if (fds.has(fd)) ops.close(fd); whole.remove(tmp); throw e; }
      if (whole.exists(p)) whole.remove(tmp); else { whole.folder(dirOf(clean(p))); ops.rename(tmp, p); }
      return true;
    },
    // remove takes away a file, or a folder with all in it.
    remove(p) {
      p = clean(p);
      const r = row(p);
      if (!r) return;
      if (!r.isdir) { ops.unlink(p); return; }
      for (const name of ops.readdir(p)) whole.remove(p + '/' + name);
      ops.rmdir(p);
    },
    // files is every file under p, or p itself.
    files(p) {
      p = clean(p);
      const r = row(p);
      if (!r) return [];
      return r.isdir ? ops.readdir(p).flatMap((name) => whole.files((p === '/' ? '' : p) + '/' + name)) : [p];
    },
    // held is how many files are in some folders, and how much is in them.
    held(folders) {
      const all = folders.flatMap((d) => whole.files(d));
      return { count: all.length, size: all.reduce((n, p) => n + ops.stat(p).size, 0) };
    },
    // receive writes a file that comes a piece at a time: next(at) answers
    // { size, mode, bytes } from there on, or null when there is no such file.
    // It has its name once it is whole.
    async receive(p, next) {
      let part = await next(0);
      if (!part) return false;
      whole.folder('/tmp');
      const tmp = '/tmp/' + crypto.randomUUID(), { size, mode } = part;
      const fd = ops.open(tmp, O.CREAT | O.EXCL | O.WRONLY, mode);
      try {
        for (let at = 0; ;) {
          ops.write(fd, part.bytes, 0, part.bytes.length, at);
          at += part.bytes.length;
          if (at >= size) break;
          ops.fsync(fd);
          part = await next(at);
          if (!part?.bytes.length || part.size !== size) throw failure('EIO');
        }
        if (!size) F(fd).o.changed = true;
        ops.close(fd);
      } catch (e) { if (fds.has(fd)) ops.close(fd); whole.remove(tmp); throw e; }
      if (whole.exists(p)) whole.remove(tmp); else { whole.folder(dirOf(clean(p))); ops.rename(tmp, p); }
      return true;
    },
    // remove takes away a file, or a folder with all in it.
    remove(p) {
      p = clean(p);
      const r = row(p);
      if (!r) return;
      if (!r.isdir) { ops.unlink(p); return; }
      for (const name of ops.readdir(p)) whole.remove(p + '/' + name);
      ops.rmdir(p);
    },
    // files is every file under p, or p itself.
    files(p) {
      p = clean(p);
      const r = row(p);
      if (!r) return [];
      return r.isdir ? ops.readdir(p).flatMap((name) => whole.files((p === '/' ? '' : p) + '/' + name)) : [p];
    },
    folder(p, mode = 0o700) { p = clean(p); if (p === '/' || row(p)) return; whole.folder(dirOf(p), mode); ops.mkdir(p, mode); },
  };
  return { ops, whole, held: () => fds.size };
}
