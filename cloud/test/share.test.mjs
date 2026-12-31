// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

import test from 'node:test';
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { disk, O, LOCK } from '../disk.js';
import { reach, both, confined, isFronts, isGiven, isPiece, FRONT, shown, changes, session, news, STORE } from '../share.js';
import { sql } from './sql.mjs';

const S = '/app/.quilzo/', text = (s) => new TextEncoder().encode(s), str = (b) => new TextDecoder().decode(b);
const sum = (b) => createHash('sha256').update(b).digest('hex').slice(0, 12);
const store = () => { const d = disk(sql()); d.whole.folder('/app/.quilzo'); return d; };
const code = async (f) => { try { await f(); return ''; } catch (e) { return e.code || String(e); } };
// Sent as the platform sends it: copied, and later.
const over = (r) => async (name, args) => { const a = structuredClone(args); await 0; return structuredClone(await r.call(name, a)); };
const pair = () => {
  const front = store(), office = store(), r = reach(front.ops, isFronts);
  for (const d of FRONT) front.whole.folder(S + d);
  return { front, office, r, ops: both(office.ops, isFronts, over(r)) };
};

test('the office sees one tree, and it does what one disk does', async () => {
  const { front, office, ops } = pair(), one = store();
  for (const d of FRONT) one.whole.folder(S + d);
  let seed = 3;
  const rnd = (n) => { seed = (seed * 1103515245 + 12345) & 0x7fffffff; return (seed >> 8) % n; };
  const names = ['members/a.json', 'members/b.json', 'memberdata/k/1', 'config.json', 'policy.json'].map((n) => S + n);
  const open = [];
  const same = async (what, f) => {
    let a, b;
    try { a = await f(one.ops, 0); } catch (e) { a = e.code; }
    try { b = await f(ops, 1); } catch (e) { b = e.code; }
    assert.deepEqual(b, a, what);
  };
  for (let i = 0; i < 4000; i++) {
    const p = names[rnd(names.length)], q = names[rnd(names.length)], k = rnd(12), at = i + ' ';
    if (k < 3) {
      // One opened only for reading is seen as it was then, so it is read at once.
      await same(at + 'whole', async (o) => {
        const fd = await o.open(p, O.RDONLY, 0), b = new Uint8Array(6000), n = await o.read(fd, b, 0, 6000, null);
        await o.close(fd);
        return [n, sum(b)];
      });
      const flags = [O.RDWR | O.CREAT, O.WRONLY | O.CREAT | O.APPEND, O.WRONLY | O.CREAT | O.TRUNC, O.WRONLY | O.CREAT | O.EXCL][rnd(4)], fds = [];
      await same(at + 'open', async (o, j) => { fds[j] = await o.open(p, flags, 0o600); return 'opened'; });
      if (fds.length) open.push(fds);
    } else if (k < 8 && open.length) {
      const fds = open[rnd(open.length)], n = rnd(3000), fill = rnd(200), pos = rnd(2) ? null : rnd(5000), w = rnd(2);
      await same(at + (w ? 'write' : 'read'), async (o, j) => {
        const b = new Uint8Array(n).fill(w ? fill : 0);
        const got = await (w ? o.write(fds[j], b, 0, n, pos) : o.read(fds[j], b, 0, n, pos));
        return [got, sum(b)];
      });
    } else if (k === 8 && open.length) {
      const fds = open.splice(rnd(open.length), 1)[0];
      await same(at + 'close', async (o, j) => { await o.close(fds[j]); return 'closed'; });
    } else if (k === 9 && isFronts(p) === isFronts(q)) await same(at + 'rename', async (o) => { await o.rename(p, q); return 'renamed'; });
    else if (k === 10) await same(at + 'unlink', async (o) => { await o.unlink(p); return 'gone'; });
    else {
      await same(at + 'stat', async (o) => { const s = await o.stat(p); return [s.size, s.isdir]; });
      await same(at + 'list', async (o) => (await o.readdir(S + 'members')).sort());
    }
  }
  while (open.length) { const f = open.pop(); await ops.close(f[1]); }
  await 0;
  assert.ok(!office.whole.exists(S + 'members'), 'the office kept something of the front’s');
  assert.ok(!front.whole.exists(S + 'config.json'), 'the front was given a file of the office’s');
});

test('the other part reaches only what it is allowed, and what it opened', async () => {
  const { front, r } = pair();
  front.whole.put(S + 'config.json', text('{}'));
  const call = over(r);
  for (const p of [S + 'config.json', S + 'members/../config.json', S, '/app/templates/page.html', S + 'membersx/a', 'members/a']) {
    for (const [name, ...a] of [['open', 0, 0], ['open', O.CREAT | O.WRONLY, 0o600], ['stat'], ['unlink'], ['readdir'], ['truncate', 0]]) assert.equal((await call(name, [p, ...a]))[1], 'EACCES', name + ' ' + p);
  }
  assert.equal((await call('rename', [S + 'members', S + 'config.json']))[1], 'EACCES');
  const own = front.ops.open(S + 'config.json', 0, 0);
  for (const name of ['read', 'write', 'close', 'fstat', 'flock']) assert.equal((await call(name, [own, 10]))[1], 'EBADF', name);
  assert.equal((await call('constructor', []))[1], 'ENOSYS');
  assert.equal((await call('__proto__', []))[1], 'ENOSYS');
});

test('a lock holds between the parts, and ends with the session', async () => {
  const { front, r, ops } = pair(), p = S + 'members/.lock';
  const far = await ops.open(p, O.CREAT | O.RDWR, 0o600);
  assert.equal(await ops.flock(far, LOCK.ALONE), true);
  const near = front.ops.open(p, O.RDWR, 0);
  assert.equal(front.ops.flock(near, LOCK.ALONE | LOCK.NOW), false);
  const waits = front.ops.flock(near, LOCK.ALONE);
  r.end();
  assert.equal(await waits, true);
  front.ops.close(near);
  assert.equal(front.held(), 0);
});

test('the front writes only what is its own, and reads only what it was given', async () => {
  const front = store(), office = store(), piece = S + 'objects/ab/' + 'c'.repeat(62), asked = [];
  office.whole.put(piece, text('content'));
  front.whole.put(S + 'config.json', text('{}'));
  const ops = confined(front.ops, (p) => front.whole.receive(p, async (at) => {
    asked.push(p);
    if (!office.whole.exists(p)) return null;
    const b = office.whole.get(p);
    return { size: b.length, mode: 0o400, bytes: b.subarray(at, at + 3) };
  }));
  const W = O.CREAT | O.WRONLY;
  for (const p of ['config.json', 'policy.json', 'tokens.json', 'refs/live', 'objects/ab/' + 'd'.repeat(62), 'members/../policy.json', '../templates/page.html']) {
    assert.equal(await code(() => ops.open(S + p, W, 0o600)), 'EACCES', p);
    assert.equal(await code(() => ops.unlink(S + p)), 'EACCES', p);
    assert.equal(await code(() => ops.rename(S + 'members', S + p)), 'EACCES', p);
  }
  ops.mkdir(S + 'members', 0o700);
  ops.close(ops.open(S + 'members/a', W, 0o600));
  assert.equal(await code(() => ops.open(S + 'policy.json', 0, 0)), 'ENOENT');
  assert.deepEqual(asked, [], 'something other than a piece of content was asked for');
  assert.equal((await ops.stat(piece)).size, 7);
  ops.close(ops.open(piece, 0, 0));
  assert.equal(asked.length, 3, 'a piece of seven bytes comes in threes, once');
  assert.deepEqual(front.whole.get(piece), text('content'));
  assert.equal(await code(() => ops.open(S + 'objects/ab/' + 'e'.repeat(62), 0, 0)), 'ENOENT');
});

test('what decides access is never given, whatever is on the list', () => {
  for (const f of ['policy.json', 'tokens.json', 'passkeys.json', 'mfa.json', 'enrolments.json', 'audit.jsonl', 'refs/draft', 'lockout.json', 'keyring.json', 'types.json', 'schedule.json', 'agents/triggers.json', 'connect/accounts.json', 'config.json.tmp', 'media/ab/cd/' + 'e'.repeat(64), 'dual.json', 'signins/a', 'apps.json', 'vault.json', 'keys.json']) {
    assert.ok(!isGiven(S + f), f);
    assert.ok(!isFronts(S + f), f);
  }
  assert.ok(isPiece(S + 'objects/ab/' + '0'.repeat(62)));
  assert.ok(!isPiece(S + 'objects/ab/../../policy.json'));
});

test('of the sealed credentials the front is given those the site uses', () => {
  const files = {
    'secrets.json': { sealed: { 'key-openai': { a: 1 }, visitors: { b: 2 }, 'bank-login': { c: 3 }, 'connect-github': { d: 4 } }, set: { 'bank-login': { by: 'boss' } } },
    'providers.json': { providers: [{ name: 'x', key_secret: 'key-openai' }] },
    'gateway.json': { routes: [] },
    'assistants.json': { assistants: { help: { identity_secret: 'visitors' } } },
  };
  const read = (p) => { const f = files[p.slice(S.length)]; return f ? text(JSON.stringify(f)) : null; };
  const got = JSON.parse(new TextDecoder().decode(shown(S + 'secrets.json', read(S + 'secrets.json'), read)));
  assert.deepEqual(got, { sealed: { 'key-openai': { a: 1 }, visitors: { b: 2 } } });
  delete files['providers.json']; delete files['assistants.json'];
  assert.deepEqual(JSON.parse(new TextDecoder().decode(shown(S + 'secrets.json', read(S + 'secrets.json'), read))), { sealed: {} });
  assert.equal(changes(S + 'providers.json'), S + 'secrets.json');
  assert.equal(changes(S + 'config.json'), null);
});

test('a piece that breaks off half way leaves nothing', async () => {
  const front = store(), p = S + 'objects/ab/' + 'c'.repeat(62);
  await assert.rejects(front.whole.receive(p, async (at) => (at ? null : { size: 9, mode: 0o400, bytes: text('abc') })));
  assert.ok(!front.whole.exists(p));
  assert.deepEqual(front.ops.readdir('/tmp'), []);
  assert.equal(front.held(), 0);
  assert.equal(await front.whole.receive(p, async () => ({ size: 0, mode: 0o400, bytes: text('') })), true);
  assert.equal(front.whole.get(p).length, 0);
});

test('the other part going away in between is waited out, and nothing is done twice', async () => {
  const { front } = pair(), said = [];
  let up = false, breaks = null, opened = 0, disposed = 0;
  const s = session(async () => {
    if (!up) throw new Error('connection refused');
    opened++;
    const r = reach(front.ops, (p) => p.startsWith(S + 'members'));
    return {
      async call(name, args) {
        const got = await r.call(name, args);
        if (breaks === name) { breaks = null; r.end(); throw new Error('the other end went away'); }
        return got;
      },
      [Symbol.dispose]() { disposed++; r.end(); },
    };
  }, (l) => said.push(l), async () => { up = true; });
  // Not there yet: nothing was asked, so even a write is asked when it is.
  const [r] = await s.call('open', [S + 'members/a', O.CREAT | O.WRONLY, 0o600]);
  assert.equal(opened, 1);
  await s.call('write', [r.fd, text('one'), 0]);
  // One that has something open is not put away, and one that has not is.
  await s.rest();
  assert.equal(disposed, 0);
  await s.call('close', [r.fd]);
  await s.rest();
  assert.equal(disposed, 1);
  // Done, and the answer lost: done once, and said to be done.
  for (const [name, args] of [['mkdir', [S + 'members/d', 0o700]], ['rmdir', [S + 'members/d']], ['unlink', [S + 'members/a']]]) {
    breaks = name;
    assert.deepEqual(await s.call(name, args), [null], name);
  }
  // What is not the same twice fails as a disk does.
  front.whole.put(S + 'members/x', text('x'));
  breaks = 'rename';
  assert.deepEqual(await s.call('rename', [S + 'members/x', S + 'members/y']), [null, 'EIO']);
  assert.equal(said.length, 1);
  assert.deepEqual(await s.call('stat', [S + 'members/none']), [null, 'ENOENT']);
  // Never there: some seconds, and then an error rather than for ever.
  const never = session(async () => { throw new Error('no'); }, () => {}, async () => {});
  assert.deepEqual(await never.call('stat', [S]), [null, 'EIO']);
});

test('the office is woken by what a visitor did, and never by itself', () => {
  let clock = 1_000_000, said = 0; const set = [];
  const n = news(() => { said++; n.told(); }, (at) => set.push(at - clock), () => clock);
  const D = STORE + 'chatact/';
  // The office says it is there: a file under another name first, then its own.
  for (let i = 0; i < 100; i++) { n.own(() => { n.wrote(D + '.dispatcher.beat.123'); n.wrote(D + 'dispatcher.beat'); }); clock += 15_000; }
  n.own(() => n.wrote(STORE + 'logbox/records.jsonl'));
  assert.deepEqual([said, set], [0, []]);
  // Somebody asks a chatbot for something: at once, and once for one request.
  n.wrote(D + '.new-1');
  assert.equal(said, 1);
  n.wrote(D + 'req-1'); n.wrote(D + 'req-1.lock');
  assert.deepEqual([said, set], [1, [5_000]]);
  // A form's answer waits a minute, and what is due sooner is not put off.
  clock += 5_000; n.told();
  n.wrote(STORE + 'events/site/a');
  assert.equal(set.at(-1), 600_000);
  n.wrote(STORE + 'logbox/records.jsonl');
  assert.equal(set.length, 2);
  n.wrote(STORE + 'members/x');
  assert.deepEqual([said, set.length], [1, 2]);
  // Somebody booking may be paying a deposit, which the office looks for.
  n.wrote(STORE + 'bookings/calendar/2026-12.json.lock');
  assert.equal(set.length, 2);
  n.wrote(STORE + 'bookings/calendar/2026-12.json');
  assert.equal(set.at(-1), 300_000);
  assert.throws(() => n.own(() => { throw new Error('a disk'); }));
  n.told(); clock += 600_000; n.wrote(D + 'req-2');
  assert.equal(said, 2);
});
