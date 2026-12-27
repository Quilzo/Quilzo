// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Moving in: a Quilzo made on a computer arrives here, once.
//
// A new office that was given a secret for it starts nothing and answers
// nobody until its files are here. They come from the program that put it here
// (internal/cloudput), a few megabytes in each request, and any request may
// come twice. When all of them have come the door is shut for good: the
// secret opens nothing in an office that has been used, whoever has it.

import { clean } from './disk.js';
import { STORE, isFronts } from './share.js';

const TEMPLATES = '/app/templates/', TMP = STORE + 'tmp/';
const MOST = 16 * 1024 * 1024; // of one request

// comes says whether a file may be one that arrives.
export const comes = (p) => typeof p === 'string' && (p.startsWith(STORE) || p.startsWith(TEMPLATES)) &&
  !p.startsWith(TMP) && !p.endsWith('/') && !p.endsWith('.lock') && !p.includes('\0') && clean(p) === p;

const digest = async (b) => new Uint8Array(await crypto.subtle.digest('SHA-256', b));
const hex = (b) => Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('');
const say = (status, what) => new Response(JSON.stringify(what) + '\n', {
  status, headers: { 'content-type': 'application/json', 'cache-control': 'no-store' },
});

// arrival is the door. front is what the office may ask of the other part,
// which keeps some of the files; settled is called when everything is here, and
// starts it.
export function arrival({ sql, whole, secret, front, settled }) {
  sql.exec('CREATE TABLE IF NOT EXISTS arrival(state TEXT NOT NULL)');
  const state = () => sql.exec('SELECT state FROM arrival').toArray()[0]?.state;
  const now = (s) => { sql.exec('DELETE FROM arrival'); sql.exec('INSERT INTO arrival VALUES(?)', s); };
  // One that is used already has nothing to wait for.
  if (state() === undefined && whole.exists(STORE + 'config.json')) now('done');
  const waiting = () => !!secret && state() !== 'done';

  const theirs = async (req) => {
    const say = new TextEncoder(), sent = req.headers.get('authorization') || '';
    const [a, b] = await Promise.all([digest(say.encode(sent)), digest(say.encode('Bearer ' + secret))]);
    let off = 0;
    for (let i = 0; i < a.length; i++) off |= a[i] ^ b[i];
    return off === 0;
  };

  const acts = {
    async begin() {
      now('begun');
      for (const d of [STORE, TEMPLATES]) whole.remove(d);
      await front.settle(null);
      return say(200, { ready: true });
    },
    async files({ files, sum }, bytes) {
      if (state() !== 'begun') return say(409, { problem: 'nothing was begun' });
      if (!Array.isArray(files) || !files.every((f) => Array.isArray(f) && typeof f[0] === 'string')) return say(400, { problem: 'not one of these' });
      if (hex(await digest(bytes)) !== sum) return say(400, { problem: 'the files came damaged' });
      const mine = [], fronts = [];
      let at = 0;
      for (const [p, mode, from, long] of files) {
        if (!comes(p) || !(from >= 0) || !(long >= 0) || at + long > bytes.length) return say(400, { problem: 'a file that may not come: ' + p });
        (isFronts(p) ? fronts : mine).push([p, bytes.slice(at, at + long), from, mode & 0o777]);
        at += long;
      }
      if (at !== bytes.length) return say(400, { problem: 'more came than was listed' });
      for (const [p, b, from, mode] of mine) whole.piece(p, b, from, mode);
      if (fronts.length) await front.settle(fronts);
      return say(200, { took: files.length });
    },
    async end({ count, size }) {
      if (state() !== 'begun') return say(409, { problem: 'nothing was begun' });
      const [a, b] = [whole.held([STORE, TEMPLATES]), await front.settled()];
      if (a.count + b.count !== count || a.size + b.size !== size) {
        return say(409, { problem: `${a.count + b.count} files of ${a.size + b.size} bytes are here, not ${count} of ${size}` });
      }
      now('done');
      await settled();
      return say(200, { done: true });
    },
  };

  return {
    get waiting() { return waiting(); },
    // answer is the answer to a request at /move, or null when it is
    // somebody else's and the program is to answer it.
    async answer(req) {
      if (!secret || !(await theirs(req))) return null;
      if (!waiting()) return say(200, { done: true });
      if (req.method !== 'POST' || Number(req.headers.get('content-length')) > MOST) return say(400, { problem: 'not one of these' });
      const body = new Uint8Array(await req.arrayBuffer());
      if (body.length < 4 || body.length > MOST) return say(400, { problem: 'not one of these' });
      const long = new DataView(body.buffer).getUint32(0);
      let head;
      try { head = JSON.parse(new TextDecoder().decode(body.subarray(4, 4 + long))); } catch { return say(400, { problem: 'not one of these' }); }
      if (!head || !Object.hasOwn(acts, head.do)) return say(400, { problem: 'not one of these' });
      return acts[head.do](head, body.subarray(4 + long));
    },
  };
}
