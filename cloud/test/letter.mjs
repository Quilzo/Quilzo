// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// A visitor signs up on the public part, and the letter that asks them to
// confirm reaches a mail server, encrypted:
//
//   node cloud/test/letter.mjs QUILZO
//
// QUILZO is the program for this computer, which makes the site. The part is
// the one built into cloud/dist, and the connection it is given behaves as
// Cloudflare's does: opened in the clear or not, encrypted once, and only to a
// server whose certificate is its own.
import { execFileSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync, writeFileSync, readdirSync, statSync } from 'node:fs';
import net from 'node:net';
import tls from 'node:tls';
import { Duplex } from 'node:stream';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import assert from 'node:assert/strict';
import { disk } from '../disk.js';
import { part, lines } from '../part.js';
import { STORE, FRONT, confined, isFronts, isGiven, isPiece } from '../share.js';
import { sql } from './sql.mjs';

const program = resolve(process.argv[2]), at = mkdtempSync(join(tmpdir(), 'letter-')), HOST = 'relay.example.test';
const certificate = (name) => {
  const key = join(at, name + '.key'), cert = join(at, name + '.pem');
  execFileSync('openssl', ['req', '-x509', '-newkey', 'ec', '-pkeyopt', 'ec_paramgen_curve:prime256v1', '-nodes', '-days', '2', '-keyout', key, '-out', cert, '-subj', '/CN=' + name, '-addext', 'subjectAltName=DNS:' + name], { stdio: 'ignore' });
  return { key: readFileSync(key), cert: readFileSync(cert) };
};

// A mail server that takes one letter at a time and says who encrypted what.
function server(own) {
  const letters = [], heard = [];
  const talk = (s, sealed) => {
    let data = null, rest = '';
    s.on('error', () => {});
    s.on('data', function on(b) {
      rest += b;
      for (let i; (i = rest.indexOf('\r\n')) >= 0;) {
        const l = rest.slice(0, i); rest = rest.slice(i + 2);
        if (data) { if (l === '.') { letters.push({ sealed, text: data.join('\n') }); data = null; s.write('250 taken\r\n'); } else data.push(l); continue; }
        heard.push((sealed ? 'sealed ' : 'clear ') + l.split(' ')[0]);
        if (/^EHLO/.test(l)) s.write(sealed ? '250 relay\r\n' : '250-relay\r\n250 STARTTLS\r\n');
        else if (l === 'STARTTLS') { s.off('data', on); s.write('220 go on\r\n'); talk(new tls.TLSSocket(s, { isServer: true, ...own }), true); return; }
        else if (l === 'DATA') { data = []; s.write('354 say it\r\n'); } else s.write((l === 'QUIT' ? '221' : '250') + ' yes\r\n');
      }
    });
  };
  const it = net.createServer((s) => { s.write('220 relay\r\n'); talk(s, false); });
  return new Promise((ok) => it.listen(0, '127.0.0.1', () => ok({ it, letters, heard, port: it.address().port })));
}

// connect is cloudflare:sockets over this computer's own, to the server here
// whatever name was asked for.
const connect = (port, ca) => ({ hostname }, { secureTransport }) => {
  const as = (s, ready) => {
    s.on('error', () => {});
    const web = Duplex.toWeb(s);
    return {
      readable: web.readable, writable: web.writable,
      opened: new Promise((ok, no) => { s.once(ready, ok); s.once('error', no); }),
      closed: new Promise((ok) => s.once('close', ok)),
      close: async () => { s.destroy(); },
      startTls: () => {
        assert.equal(secureTransport, 'starttls');
        assert.ok(!web.readable.locked && !web.writable.locked);
        // What is under is taken from the web's streams and handed on.
        s.removeAllListeners('data'); s.removeAllListeners('readable');
        return as(tls.connect({ socket: s, servername: hostname, ca }), 'secureConnect');
      },
    };
  };
  return as(net.connect(port, '127.0.0.1'), 'connect');
};

// carry puts there what the office would hand over, and nothing else.
function carry(d, dir, to) {
  for (const e of readdirSync(dir, { withFileTypes: true })) {
    const p = join(dir, e.name), q = to + '/' + e.name;
    if (e.isDirectory()) carry(d, p, q); else if (isGiven(q) || isPiece(q) || isFronts(q)) d.whole.put(q, readFileSync(p), statSync(p).mode & 0o777);
  }
}

const until = async (what, limit = 20000) => { for (const t = Date.now(); !what();) { if (Date.now() - t > limit) return false; await new Promise((ok) => setTimeout(ok, 50)); } return true; };

async function signUp(own, ca) {
  const relay = await server(own), said = [];
  const d = disk(sql(), { print: lines((l) => said.push(l)) });
  for (const f of ['/tmp', '/app/templates', ...['objects', 'refs', 'media', ...FRONT].map((f) => STORE + f)]) d.whole.folder(f);
  carry(d, join(at, 'site'), '/app');
  const from = new URL('../dist/front/', import.meta.url), door = '127.0.0.1:8081';
  const { default: runner } = await import(new URL('go.js', from)), { default: table } = await import(new URL('table.js', from));
  const p = part({ runner, table, ops: confined(d.ops, async () => false), connect: connect(relay.port, ca), doors: [door], program: await WebAssembly.compile(readFileSync(new URL('quilzo.wasm', from))), env: { ADMIN_URL: 'https://admin.crumb.example', SITE_URL: 'https://crumb.example' } });
  await p.start().catch((e) => { throw new Error(e.message + '\n' + said.join('\n')); });
  const ask = (path, how = {}) => p.answer(new Request('https://crumb.example' + path, { redirect: 'manual', ...how }), door, '192.0.2.7:4000');
  const page = await (await ask('/')).text(), form = page.match(/<form[^>]*newsletter\/subscribe[\s\S]*?<\/form>/)?.[0];
  assert.ok(form, 'the page has no sign-up');
  const fields = new URLSearchParams([...form.matchAll(/<input[^>]*>/g)].map(([i]) => [i.match(/name="([^"]*)"/)?.[1], i.match(/value="([^"]*)"/)?.[1] ?? '']).filter(([n]) => n));
  fields.set('email', 'visitor@example.org');
  // The form is not taken from somebody quicker than a person.
  await new Promise((ok) => setTimeout(ok, 3100));
  const a = await ask('/newsletter/subscribe', { method: 'POST', body: fields.toString(), headers: { 'content-type': 'application/x-www-form-urlencoded', origin: 'https://crumb.example' } });
  assert.match(a.headers.get('location') ?? '', /newsletter=sent/, `the sign-up was answered ${a.status} ${a.headers.get('location')}`);
  return { relay, said };
}

let bad = 0;
try {
  const own = certificate(HOST), other = certificate('elsewhere.example.test');
  execFileSync('mkdir', [join(at, 'site')]);
  const site = (...a) => execFileSync(program, a, { cwd: join(at, 'site'), stdio: ['ignore', 'pipe', 'pipe'] });
  writeFileSync(join(at, 'site/index.json'), JSON.stringify({ title: 'Crumb', description: 'A bakery', sections: [{ newsletter: { heading: 'News', text: 'Once a month' } }] }));
  site('init', '--solution', 'websites');
  site('template', 'use', 'sections', '--dir', 'templates');
  site('add', 'index=index.json');
  site('config', 'set', 'site.base_url', 'https://crumb.example');
  site('mail', 'set', HOST + ':2525', '--from', 'hello@crumb.example');
  site('publish', '--force-unmarked', '--reason', 'a test');

  const { relay, said } = await signUp(own, [own.cert, other.cert]);
  assert.ok(await until(() => relay.letters.length), 'no letter came: ' + relay.heard.join(', ') + '\n' + said.join('\n'));
  const [l] = relay.letters;
  assert.ok(l.sealed);
  assert.match(l.text, /^To: visitor@example\.org$/m);
  assert.deepEqual(relay.heard.filter((h) => h.startsWith('clear ')), ['clear EHLO', 'clear STARTTLS']);
  console.log('a letter to the visitor left the public part, encrypted');

  // A server that cannot prove its name is told nothing.
  const { relay: false_ } = await signUp(other, [own.cert, other.cert]);
  assert.ok(await until(() => false_.heard.includes('clear STARTTLS')));
  await new Promise((ok) => setTimeout(ok, 1500));
  assert.equal(false_.letters.length, 0);
  assert.ok(!false_.heard.some((h) => h.startsWith('sealed ')));
  console.log('a server with another\'s certificate got none');
} catch (e) { bad = 1; console.error(e.message, e.stderr ? String(e.stderr) : ''); } finally { rmSync(at, { recursive: true, force: true }); }
process.exit(bad);
