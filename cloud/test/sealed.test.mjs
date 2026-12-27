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
