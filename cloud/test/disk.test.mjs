// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// node --test cloud/test
import test from 'node:test';
import assert from 'node:assert/strict';
import * as fs from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { disk, O, LOCK, clean } from '../disk.js';
import { sql } from './sql.mjs';

const text = (s) => new TextEncoder().encode(s), str = (b) => new TextDecoder().decode(b);
const code = (c, f) => assert.throws(f, (e) => e.code === c, `not ${c}`);
const save = (d, p, s) => { const t = p + '.tmp', fd = d.ops.open(t, O.CREAT | O.EXCL | O.WRONLY, 0o600); const b = text(s); d.ops.write(fd, b, 0, b.length, null); d.ops.fsync(fd); d.ops.close(fd); d.ops.rename(t, p); };
const load = (d, p) => str(d.whole.get(p));

test('a path is made plain and never leaves the root', () => {
  assert.equal(clean('/a/./b/../c//d'), '/a/c/d');
  assert.equal(clean('/../../etc'), '/etc');
  assert.equal(clean('x'), '/app/x');
});

test('files are kept, replaced whole, and found again by a program started later', () => {
  const db = sql(), d = disk(db);
  d.ops.mkdir('/app', 0o700);
  code('EEXIST', () => d.ops.mkdir('/app', 0o700));
  save(d, '/app/config.json', '{"a":1}');
  save(d, '/app/config.json', '{"a":22}');
  assert.equal(load(disk(db), '/app/config.json'), '{"a":22}');
  assert.deepEqual(d.ops.readdir('/app'), ['config.json']);
  code('ENOENT', () => d.ops.open('/app/none', O.RDONLY, 0));
  code('ENOENT', () => d.ops.open('/no/where', O.CREAT | O.WRONLY, 0o600));
  code('EEXIST', () => d.ops.open('/app/config.json', O.CREAT | O.EXCL | O.WRONLY, 0o600));
  code('ENOTDIR', () => d.ops.stat('/app/config.json/x'));
});

test('any size and any order of writes comes back as it was, across the 64 KB pieces', () => {
  let seed = 7;
  const rnd = (n) => { seed = (seed * 1103515245 + 12345) & 0x7fffffff; return seed % n; };
  const db = sql(), d = disk(db);
  for (let round = 0; round < 60; round++) {
    const p = '/f' + (round % 3);
    let is = d.whole.exists(p) ? d.whole.get(p) : new Uint8Array(0);
    const fd = d.ops.open(p, O.CREAT | O.RDWR, 0o600);
    for (let k = 0; k < 8; k++) {
      if (rnd(5) === 0) { const n = rnd(200000); d.ops.ftruncate(fd, n); const g = new Uint8Array(n); g.set(is.subarray(0, n)); is = g; continue; }
      const at = rnd(200000), n = rnd(90000), b = new Uint8Array(n).fill(1 + rnd(250));
      d.ops.write(fd, b, 0, n, at);
      if (n === 0) continue;
      const g = new Uint8Array(Math.max(is.length, at + n)); g.set(is); g.set(b, at); is = g;
      if (rnd(3) === 0) d.ops.fsync(fd);
    }
    d.ops.close(fd);
    assert.deepEqual(Buffer.from(disk(db).whole.get(p)), Buffer.from(is), 'round ' + round);
  }
});

test('a line added to a long log writes one piece, not the log', () => {
  const db = sql(), d = disk(db);
  d.whole.put('/log', new Uint8Array(5 * 1024 * 1024).fill(65));
  const before = db.written, line = text('one line\n');
  const fd = d.ops.open('/log', O.WRONLY | O.APPEND, 0);
  d.ops.write(fd, line, 0, line.length, null);
  d.ops.close(fd);
  assert.ok(db.written - before <= 4, `${db.written - before} rows were written`);
  assert.equal(str(d.whole.get('/log').slice(-9)), 'one line\n');
});

test('whoever has a file open reads it as it was when it is replaced or removed', () => {
  for (const big of [10, 200000]) {
    const d = disk(sql()), was = 'x'.repeat(big);
    save(d, '/a', was);
    const fd = d.ops.open('/a', O.RDONLY, 0);
    save(d, '/a', 'new');
    d.ops.unlink('/a');
    const b = new Uint8Array(big);
    assert.equal(d.ops.read(fd, b, 0, big, null), big);
    assert.equal(str(b), was);
    d.ops.close(fd);
    assert.equal(d.held(), 0);
  }
});

test('folders move with what is in them, and not into themselves', () => {
  const d = disk(sql());
  d.whole.put('/a/b/c', text('1'));
  d.ops.rename('/a', '/z');
  assert.equal(load(d, '/z/b/c'), '1');
  code('ENOENT', () => d.ops.stat('/a/b/c'));
  code('EINVAL', () => d.ops.rename('/z', '/z/b/z'));
  code('ENOTEMPTY', () => d.ops.rmdir('/z'));
});

test('a lock is one file’s, held alone or shared, and ends when the file is closed', async () => {
  const d = disk(sql());
  d.whole.put('/l', text(''));
  const open = () => d.ops.open('/l', O.RDWR, 0);
  const a = open(), b = open(), c = open();
  assert.equal(d.ops.flock(a, LOCK.ALONE | LOCK.NOW), true);
  assert.equal(d.ops.flock(b, LOCK.ALONE | LOCK.NOW), false);
  assert.equal(d.ops.flock(b, LOCK.SHARE | LOCK.NOW), false);
  const waits = d.ops.flock(b, LOCK.ALONE);
  const after = d.ops.flock(c, LOCK.SHARE);
  d.ops.close(a);
  assert.equal(await waits, true);
  assert.equal(await Promise.race([after, Promise.resolve('waits')]), 'waits');
  d.ops.flock(b, LOCK.END);
  assert.equal(await after, true);
  assert.equal(d.ops.flock(b, LOCK.SHARE | LOCK.NOW), true);
  assert.equal(d.ops.flock(b, LOCK.ALONE | LOCK.NOW), false);
});

test('a file removed while it is open is never taken for one made after it', () => {
  for (const big of [100, 200000]) {
    const db = sql(), d = disk(db);
    save(d, '/a', 'x'.repeat(big));
    const fd = d.ops.open('/a', O.RDWR, 0);
    d.ops.unlink('/a');
    d.ops.write(fd, text('still written'), 0, 13, 0);
    save(d, '/b', 'y'.repeat(big));
    assert.equal(load(d, '/b'), 'y'.repeat(big));
    // The program ends here, with the first still open.
    const after = disk(db);
    save(after, '/c', 'z'.repeat(70000));
    assert.equal(load(after, '/b'), 'y'.repeat(big));
    assert.equal(load(after, '/c'), 'z'.repeat(70000));
    const left = db.exec('SELECT DISTINCT id FROM b').toArray().length;
    assert.equal(left, big > 65536 ? 2 : 1, 'pieces of the removed file are left behind');
  }
});

// Every rule a program may lean on, held to the disk of the computer this runs
// on: the same calls in the same order on both, each answer the same, and after
// each the same files and folders have a new time. A list was read as unchanged
// for ever because adding a file to a folder here did not change the folder.
test('it does what a real disk does, times of folders included', { skip: process.platform === 'win32' }, () => {
  const top = fs.mkdtempSync(join(tmpdir(), 'quilzo-disk-')), R = (p) => join(top, p), d = disk(sql()), OLD = 1000000000;
  let seed = 11;
  const rnd = (n) => { seed = (seed * 1103515245 + 12345) & 0x7fffffff; return (seed >> 8) % n; };
  const names = ['/a', '/b', '/a/c', '/a/d', '/b/c', '/b/e', '/a/c/f', '/b/c/g'], any = () => names[rnd(names.length)];
  const open = []; // [there, here]
  const all = () => names.concat('/').filter((p) => fs.existsSync(R(p)));
  const both = (what, real, ours) => {
    for (const p of all()) { fs.utimesSync(R(p), OLD, OLD); d.ops.utimes(p, OLD, OLD); }
    const say = (f) => { try { return [f() ?? null]; } catch (e) { if (!e.code) throw e; return e.code; } };
    const a = say(real), b = say(ours);
    assert.deepEqual(b, a, what);
    for (const p of names) {
      const see = (stat) => { try { const s = stat(p); return s; } catch (e) { return e.code; } };
      const x = see((q) => { const s = fs.lstatSync(R(q)); return [s.isDirectory(), s.isDirectory() ? 0 : s.size, s.mode & 0o777, Math.round(s.mtimeMs) !== OLD * 1000]; });
      const y = see((q) => { const s = d.ops.stat(q); return [!!s.isdir, s.isdir ? 0 : s.size, s.mode, s.at !== OLD * 1000]; });
      assert.deepEqual(y, x, `${what}: ${p}`);
    }
    return Array.isArray(a);
  };
  try {
    for (let i = 0; i < 4000; i++) {
      const p = any(), q = any();
      switch (rnd(9)) {
        case 0: both('mkdir ' + p, () => fs.mkdirSync(R(p), 0o700), () => d.ops.mkdir(p, 0o700)); break;
        case 1: both('rmdir ' + p, () => fs.rmdirSync(R(p)), () => d.ops.rmdir(p)); break;
        case 2: { // Linux says EISDIR for a folder, and others EPERM
          if (fs.existsSync(R(p)) && fs.lstatSync(R(p)).isDirectory()) break;
          both('unlink ' + p, () => fs.unlinkSync(R(p)), () => d.ops.unlink(p)); break;
        }
        case 3: both(`rename ${p} ${q}`, () => fs.renameSync(R(p), R(q)), () => d.ops.rename(p, q)); break;
        case 4: both('list ' + p, () => fs.readdirSync(R(p)).sort(), () => d.ops.readdir(p)); break;
        case 5: { // an open file, kept open over what happens to its name
          const flags = [O.CREAT | O.WRONLY, O.CREAT | O.EXCL | O.WRONLY, O.RDONLY, O.CREAT | O.RDWR | O.TRUNC, O.WRONLY | O.APPEND, O.RDWR][rnd(6)];
          let x, y;
          if (both(`open ${p} ${flags}`, () => { x = fs.openSync(R(p), flags, 0o600); }, () => { y = d.ops.open(p, flags, 0o600); }) && x !== undefined) open.push([x, y]);
          break;
        }
        case 6: if (open.length) { const [x, y] = open[rnd(open.length)], b = text('x'.repeat(1 + rnd(300)));
          both('write', () => { const n = fs.writeSync(x, b, 0, b.length, null); fs.fsyncSync(x); return n; }, () => { const n = d.ops.write(y, b, 0, b.length, null); d.ops.fsync(y); return n; }); } break;
        case 7: if (open.length) { const [[x, y]] = open.splice(rnd(open.length), 1); both('close', () => fs.closeSync(x), () => d.ops.close(y)); } break;
        case 8: both('chmod ' + p, () => fs.chmodSync(R(p), 0o750), () => d.ops.chmod(p, 0o750)); break;
      }
    }
  } finally { for (const [x] of open) fs.closeSync(x); fs.rmSync(top, { recursive: true, force: true }); }
});

test('no two changes have one time, however fast they come', () => {
  const d = disk(sql()), seen = new Set();
  d.ops.mkdir('/app', 0o700);
  for (let i = 0; i < 300; i++) { save(d, '/app/x', String(i % 10)); for (const p of ['/app', '/app/x']) { const { at } = d.ops.stat(p); assert.ok(!seen.has(at)); seen.add(at); } }
});
