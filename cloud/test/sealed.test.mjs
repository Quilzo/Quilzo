// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { sealed } from '../part.js';

test('nothing is answered over plain http, and a browser is told to stay on https', async () => {
  let asked = 0;
  const f = async () => { asked++; return new Response('hello', { status: 200, headers: { 'content-type': 'text/plain' } }); };
  for (const method of ['GET', 'POST']) {
    const r = await sealed(new Request('http://shop.example/enrol/x?a=b', { method }), f);
    assert.equal(r.status, 308);
    assert.equal(r.headers.get('location'), 'https://shop.example/enrol/x?a=b');
  }
  assert.equal(asked, 0);
  const r = await sealed(new Request('https://shop.example/'), f);
  assert.equal(await r.text(), 'hello');
  assert.equal(r.headers.get('content-type'), 'text/plain');
  assert.equal(r.headers.get('strict-transport-security'), 'max-age=31536000');
  const own = await sealed(new Request('https://shop.example/'), async () => new Response(null, { status: 304, headers: { 'strict-transport-security': 'max-age=5' } }));
  assert.equal(own.status, 304);
  assert.equal(own.headers.get('strict-transport-security'), 'max-age=5');
});

test('a page asked for while the program is replaced comes from the new one, and nothing is done twice', async () => {
  const quiet = console.error; console.error = () => {};
  try {
    for (const [method, broken, status, times] of [['GET', 1, 200, 2], ['HEAD', 1, 200, 2], ['POST', 1, 503, 1], ['GET', 9, 503, 2]]) {
      let asked = 0;
      const f = async () => { if (++asked <= broken) throw new Error('its code was updated'); return new Response(null, { status: 200 }); };
      const r = await sealed(new Request('https://shop.example/', { method }), f);
      assert.deepEqual([r.status, asked], [status, times], method);
      assert.equal(r.headers.get('strict-transport-security'), 'max-age=31536000');
    }
    for (const e of [Object.assign(new Error('too much'), { overloaded: true }), new Error("Durable Object's isolate exceeded its memory limit and was reset.")]) {
      let asked = 0;
      const r = await sealed(new Request('https://shop.example/'), async () => { asked++; throw e; });
      assert.deepEqual([r.status, asked], [503, 1], e.message);
    }
  } finally { console.error = quiet; }
});
