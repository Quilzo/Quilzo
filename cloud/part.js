// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// A part of Quilzo, running where there is no computer.
//
// The program is Go, compiled to WebAssembly. It is given what a computer would
// give it: files (disk.js), a clock, a way to fetch, and somebody handing it
// requests. It never sees the platform's own objects, only the functions made
// here, so a flaw in the program reaches what those functions reach and no more.

const PIECE = 256 * 1024; // of a request's body, handed over at a time

// timers wait while nobody is there. A program made for a computer looks around
// all day; here that would keep it in memory, and the day's allowance running,
// for no one. Held timers leave nothing pending, so the platform can put the
// program away, and what is in the database starts it again.
// quietly is called as they are held, and stirred as somebody comes.
export function timers(rest, quietly = () => {}, now = Date.now, stirred = () => {}) {
  const all = new Map();
  let next = 1, here = 0, held = false, quiet;
  const arm = (id, t) => { t.real = setTimeout(() => { all.delete(id); t.f(); }, Math.max(0, t.due - now())); };
  return {
    get here() { return here; },
    get held() { return held; },
    set(f, ms) { const id = next++, t = { f, due: now() + (ms || 0) }; all.set(id, t); if (!held) arm(id, t); return id; },
    clear(id) { const t = all.get(id); if (t) { clearTimeout(t.real); all.delete(id); } },
    enter() {
      here++;
      stirred();
      clearTimeout(quiet);
      if (held) { held = false; for (const [id, t] of all) arm(id, t); }
      let gone = false;
      return () => {
        if (gone) return;
        gone = true;
        if (--here === 0) quiet = setTimeout(() => { held = true; for (const t of all.values()) clearTimeout(t.real); quietly(); }, rest);
      };
    },
  };
}

// callbacks is the files as Go asks for them: each call ends by calling back,
// whether the answer is there at once or has to be waited for.
export function callbacks(ops) {
  const fs = { constants: { O_WRONLY: 1, O_RDWR: 2, O_CREAT: 64, O_EXCL: 128, O_TRUNC: 512, O_APPEND: 1024, O_DIRECTORY: 65536 } };
  const facts = (r) => {
    const at = r.at, mode = r.mode | (r.isdir ? 0o40000 : 0o100000);
    return { dev: 1, ino: r.id, mode, nlink: 1, uid: 0, gid: 0, rdev: 0, size: r.size, blksize: 4096, blocks: Math.ceil(r.size / 512), atimeMs: at, mtimeMs: at, ctimeMs: at, isDirectory: () => !!r.isdir };
  };
  for (const [name, f] of Object.entries(ops)) {
    const shape = name === 'stat' || name === 'lstat' || name === 'fstat' ? facts : (v) => v;
    fs[name] = (...a) => {
      const cb = a.pop();
      let v;
      try { v = f(...a); } catch (e) { queueMicrotask(() => cb(e)); return; }
      if (v && typeof v.then === 'function') v.then((x) => cb(null, shape(x)), (e) => cb(e));
      else queueMicrotask(() => cb(null, shape(v)));
    };
  }
  fs.writeSync = (fd, b) => ops.write(fd, b, 0, b.length, null);
  return fs;
}

// whoFrom is who asked, by the one header the platform writes itself and lets
// nobody send.
export function whoFrom(req) {
  const a = req.headers.get('cf-connecting-ip') || '0.0.0.0';
  return (a.includes(':') ? '[' + a + ']' : a) + ':0';
}

// sealed is f's answer to a request, over an encrypted connection only. The
// platform answers plain http too, at its own addresses and a domain of the
// owner's: whoever comes by it is sent to https before anything is read or
// answered, and a browser told once goes there by itself for a year.
export async function sealed(req, f) {
  const url = new URL(req.url);
  if (url.protocol === 'http:') {
    url.protocol = 'https:';
    return new Response(null, { status: 308, headers: { location: url.href, 'cache-control': 'no-store' } });
  }
  const its = await answered(req, () => f(url)), H = 'strict-transport-security';
  if (its.headers.has(H)) return its;
  const a = new Response(its.body, its); // the other's headers cannot be written
  a.headers.set(H, 'max-age=31536000');
  return a;
}

// answered is f's answer, also at the moment the program is put in the place of
// the one before or starts anew, which lets go of whoever was being answered.
// What only reads is asked once more, of the one that is there now. What may
// have been done already is not, and neither is one that ended by using more
// than the platform lets it, which would end the next one too.
async function answered(req, f) {
  try { return await f(); } catch (e) {
    console.error('answering ' + req.method + ': ' + e);
    if (e.overloaded || /exceeded/i.test(e.message) || (req.method !== 'GET' && req.method !== 'HEAD')) return sorry();
  }
  await new Promise((go) => setTimeout(go, 150));
  try { return await f(); } catch { return sorry(); }
}

// sorry is the answer when there is none.
export const sorry = () => new Response('This is not answering just now. Please try again in a minute.\n', {
  status: 503, headers: { 'content-type': 'text/plain; charset=utf-8', 'cache-control': 'no-store', 'retry-after': '30' },
});

// lines gives what a program prints a line at a time.
export function lines(say) {
  const t = new TextDecoder();
  let part = '';
  return (b) => {
    part += t.decode(b, { stream: true });
    const i = part.lastIndexOf('\n');
    if (i < 0) return;
    for (const l of part.slice(0, i).split('\n')) say(l);
    part = part.slice(i + 1);
  };
}

// MAIL is the ports a letter leaves by. The program asks for a connection for
// nothing else, so no other is opened, whatever it asks. The platform refuses
// 25, which is for one mail server speaking to another.
export const MAIL = [465, 587, 2525, 2587];

// dialer opens a connection to a mail server. The platform encrypts it, from its
// first byte at 465 and when seal is called at the others, and checks that the
// server is the one named: the program has no list of who may vouch for one.
// It is kept awake until the connection is closed.
// One that has not opened, or not been encrypted, after limit is given up on.
export function dialer(connect, clock, limit = 30000) {
  return async (hostname, port) => {
    if (!MAIL.includes(port)) throw new Error('mail leaves here by port ' + MAIL.slice(0, -1).join(', ') + ' or ' + MAIL.at(-1) + ', and not by ' + port);
    const leave = clock.enter();
    let s, from, to;
    const on = async (socket) => { s = socket; from = s.readable.getReader(); to = s.writable.getWriter(); s.closed.catch(() => {});
      let late;
      try { await Promise.race([s.opened, new Promise((_, no) => { late = setTimeout(no, limit, new Error('it did not answer, or could not prove that it is ' + hostname)); })]); } finally { clearTimeout(late); }
    };
    const close = () => { leave(); Promise.resolve(s?.close()).catch(() => {}); };
    try { await on(connect({ hostname, port }, { secureTransport: port === 465 ? 'on' : 'starttls', allowHalfOpen: false })); } catch (e) { close(); throw e; }
    return Object.freeze({
      async read() { const { done, value } = await from.read(); return done ? null : value; },
      write: (b) => to.write(b),
      async seal() { from.releaseLock(); to.releaseLock(); await on(s.startTls()); },
      close,
    });
  };
}

// fill writes the table of functions the build left out of the program: for
// each, its number sixteen times, with sixteen zeros after each.
export function fill(memory, { at, funcs }) {
  const m = new Uint32Array(memory.buffer, at, funcs * 80);
  for (let i = 0, n = 0; n < funcs; n++) for (let k = 0; k < 16; k++, i += 5) m[i] = n;
}

// part is one program. runner is Go's wasm_exec.js (go.js, made by the build),
// program the compiled module, table where the table the build left out of it
// goes (table.js), ops its files, doors the addresses it has to be
// listening on before it is ready, connect the platform's way to open a
// connection, and world anything else it is given.
export function part({ runner, program, table, ops, connect, args = ['quilzo'], env = {}, doors, rest = 35000, quietly, stirred, world = {}, stopped = () => {} }) {
  const clock = timers(rest, quietly, Date.now, stirred), takes = new Map();
  let running, dead, died;
  const ended = new Promise((_, no) => { died = no; });
  ended.catch(() => {});

  // Something the program asked of the internet keeps it awake until the whole
  // answer is in: an agent's work is mostly waiting for a model.
  const asked = async (what, how) => {
    const leave = clock.enter();
    how?.signal?.addEventListener('abort', leave);
    try {
      const r = await globalThis.fetch(what, how), it = { status: r.status, headers: r.headers, url: r.url, redirected: r.redirected };
      if (!r.body) { leave(); return Object.assign(it, { arrayBuffer: async () => new ArrayBuffer(0) }); }
      const from = r.body.getReader();
      const body = new ReadableStream({
        async pull(c) { try { const { done, value } = await from.read(); if (done) { leave(); c.close(); } else c.enqueue(value); } catch (e) { leave(); c.error(e); } },
        cancel(why) { leave(); return from.cancel(why); },
      });
      return Object.assign(it, { body });
    } catch (e) { leave(); throw e; }
  };

  const start = () => (running ??= (async () => {
    let ready;
    const open = new Promise((ok) => { ready = ok; });
    // All the program can see of where it runs.
    const mine = {};
    for (const n of ['Object', 'Array', 'Promise', 'Error', 'String', 'Date', 'Uint8Array', 'Uint8ClampedArray', 'Headers', 'AbortController', 'TextEncoder', 'TextDecoder', 'WebAssembly', 'crypto', 'performance', 'console']) mine[n] = globalThis[n];
    Object.assign(mine, {
      fs: callbacks(ops),
      path: { resolve: (...a) => a.join('/') },
      process: { pid: 1, ppid: 0, getuid: () => 0, geteuid: () => 0, getgid: () => 0, getegid: () => 0, getgroups: () => [0], umask: () => 0o022, cwd: () => '/app', chdir() {} },
      fetch: asked,
      setTimeout: clock.set, clearTimeout: clock.clear,
      quilzo: Object.freeze({
        ...world,
        ...(connect && { dial: dialer(connect, clock) }),
        serve(addr, take) { if (take) takes.set(addr, take); else takes.delete(addr); if (doors.every((d) => takes.has(d))) ready(); },
      }),
    });
    const Go = runner(mine), go = new Go();
    go.argv = args;
    go.env = { HOME: '/app', TMPDIR: '/tmp', USER: 'owner', NO_COLOR: '1', GOGC: '50', GOMEMLIMIT: '90MiB', ...env };
    let code = 0;
    go.exit = (c) => { code = c; };
    const inst = await WebAssembly.instantiate(program, go.importObject);
    const made = inst.exports ? inst : inst.instance;
    api.memory = made.exports.mem;
    fill(made.exports.mem, table);
    const over = go.run(made).then(() => { dead = 'it ended with ' + code; }, (e) => { dead = String((e && e.stack) || e); }).then(() => { takes.clear(); died(new Error('the program ended: ' + dead)); stopped(dead); });
    await Promise.race([open, over]);
    if (dead !== undefined) throw new Error('the program did not start: ' + dead);
  })());

  const api = {
    memory: null,
    clock,
    start,
    get dead() { return dead; },
    // answer hands one request to whoever listens at door. from is who asked, as
    // the platform says it, never as a header does.
    async answer(req, door, from) {
      const leave = clock.enter();
      try {
        await start();
        const take = takes.get(door);
        if (!take) throw new Error('nothing listens at ' + door + (dead ? ': ' + dead : ''));
        const url = new URL(req.url), head = [];
        // The platform compresses what it sends, so the program is not asked to.
        for (const [k, v] of req.headers) if (k !== 'accept-encoding') head.push(k, v);
        const reader = req.body ? req.body.getReader() : null;
        const cut = [];
        const read = reader && (async () => {
          if (cut.length) return cut.shift();
          const { done, value } = await reader.read();
          if (done) return null;
          for (let i = PIECE; i < value.length; i += PIECE) cut.push(value.subarray(i, i + PIECE));
          return value.length > PIECE ? value.subarray(0, PIECE) : value;
        });
        const a = await Promise.race([take({ method: req.method, url: url.pathname + url.search, host: url.host, from, head, read }), ended]);
        const h = new Headers();
        for (let i = 0; i < a.head.length; i += 2) h.append(a.head[i], a.head[i + 1]);
        if (a.empty) { a.end(); leave(); return new Response(null, { status: a.status, headers: h }); }
        const body = new ReadableStream({
          async pull(c) {
            try {
              const b = await a.next();
              if (b === null) { c.close(); leave(); } else c.enqueue(b);
            } catch (e) { leave(); c.error(e); }
          },
          cancel() { a.end(); leave(); },
        });
        return new Response(body, { status: a.status, headers: h });
      } catch (e) { leave(); throw e; }
    },
  };
  return api;
}
