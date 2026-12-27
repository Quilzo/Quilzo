// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Runs a part under Node with its files in a database, as Cloudflare does:
//
//   node cloud/test/run.mjs front STORE [--port N] [--reads]
//
// STORE is a folder made by Quilzo on a computer, holding .quilzo and
// templates. --reads says, at the end, which files the part asked for.
import { readFileSync, readdirSync, statSync, existsSync } from 'node:fs';
import { createServer } from 'node:http';
import { Readable } from 'node:stream';
import { join } from 'node:path';
import { disk } from '../disk.js';
import { part, lines } from '../part.js';
import { sql } from './sql.mjs';

const [which, from, ...opts] = process.argv.slice(2);
const port = Number(opts[opts.indexOf('--port') + 1] || 0) || 18990;
const dist = new URL('../dist/' + which + '/', import.meta.url);

export function carry(d, dir, to) {
  for (const e of readdirSync(dir, { withFileTypes: true })) {
    const p = join(dir, e.name), q = to + '/' + e.name;
    if (e.isDirectory()) { d.whole.folder(q); carry(d, p, q); } else if (e.isFile()) d.whole.put(q, readFileSync(p), statSync(p).mode & 0o777);
  }
}

const d = disk(sql(), { print: lines((l) => console.error(which + ': ' + l)) });
d.whole.folder('/tmp'); d.whole.folder('/app');
if (existsSync(from)) carry(d, from, '/app');
const asked = new Map(), ops = { ...d.ops };
const note = (kind, p, f) => (...a) => { const k = kind + ' ' + a[p]; try { const v = f(...a); asked.set(k, 'ok'); return v; } catch (e) { asked.set(k, e.code); throw e; } };
ops.open = (p, flags, mode) => note(flags & 3 ? 'WRITE' : 'read', 0, () => d.ops.open(p, flags, mode))(p);
for (const n of ['stat', 'lstat', 'readdir', 'mkdir', 'unlink', 'rename']) ops[n] = note(n, 0, d.ops[n]);

const { default: runner } = await import(new URL('go.js', dist));
const { default: table } = await import(new URL('table.js', dist));
const program = await WebAssembly.compile(readFileSync(new URL('quilzo.wasm', dist)));
const door = which === 'front' ? '127.0.0.1:8081' : '127.0.0.1:8080';
const p = part({ runner, program, table, ops, doors: [door], env: { ADMIN_URL: 'http://localhost:' + port, SITE_URL: 'http://localhost:' + (port + 1) } });
const t = performance.now();
await p.start();
console.log(`started in ${Math.round(performance.now() - t)} ms, ${Math.round(p.memory.buffer.byteLength / 1048576)} MB`);

const server = createServer(async (req, res) => {
  try {
    const body = req.method === 'GET' || req.method === 'HEAD' ? undefined : Readable.toWeb(req);
    const a = await p.answer(new Request('http://' + req.headers.host + req.url, { method: req.method, headers: Object.entries(req.headers).filter(([k]) => k !== 'connection'), body, duplex: 'half', redirect: 'manual' }), door, req.socket.remoteAddress + ':' + req.socket.remotePort);
    res.writeHead(a.status, [...a.headers].flat());
    if (a.body) for await (const b of a.body) res.write(b);
    res.end();
  } catch (e) { console.log(String(e.stack || e)); if (!res.headersSent) res.writeHead(500); res.end(); }
}).listen(port, '127.0.0.1');
console.log('at http://localhost:' + port);
const end = () => {
  server.close();
  console.log(`${Math.round(p.memory.buffer.byteLength / 1048576)} MB at the end`);
  if (opts.includes('--reads')) for (const [k, v] of [...asked].sort()) console.log(k, v);
  process.exit(0);
};
process.on('SIGTERM', end); process.on('SIGINT', end);
