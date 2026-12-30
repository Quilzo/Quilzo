// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// The office: where the owner and the assistant work, and where everything is
// kept but what visitors cause (share.js).

import { DurableObject, WorkerEntrypoint } from 'cloudflare:workers';
import { connect } from 'cloudflare:sockets';
import runner from './go.js';
import program from './quilzo.wasm';
import table from './table.js';
import { disk } from './disk.js';
import { part, lines, whoFrom, sealed, sorry } from './part.js';
import { arrival } from './move.js';
import { used } from './used.js';
import { STORE, both, changes, isFronts, isGiven, isPiece, session, shown } from './share.js';

const DOOR = '127.0.0.1:8080';
const DAY = 24 * 60 * 60 * 1000;
const AT_ONCE = 4 * 1024 * 1024; // of a file, or of all of them, in one call
const the = (env) => env.OFFICE.getByName('office');

export default { fetch: (req, env) => sealed(req, () => the(env).fetch(req)) };

// ForFront is all the front may ask, and nothing on the internet reaches it.
// None of it hands over a file by name, says what there is, or changes any.
export class ForFront extends WorkerEntrypoint {
  piece(p, at) { return isPiece(p) ? the(this.env).piece(p, at) : null; }
  again() { return the(this.env).again(); }
  wake() { return the(this.env).wake(); }
}

export class Office extends DurableObject {
  #disk; #part; #used; #files; #next; #sending; #soon; #arrival;

  constructor(ctx, env) {
    super(ctx, env);
    this.#used = used(ctx.storage.sql);
    const { sql } = this.#used;
    this.#disk = disk(sql, { print: lines((l) => console.log(l)), wrote: (p) => this.#wrote(p) });
    // One that is moved into waits for its files (move.js).
    this.#arrival = arrival({
      sql, whole: this.#disk.whole, secret: env.MOVE, front: env.FRONT,
      settled: async () => { this.#oweAll(); await this.#send(); await this.wake(); },
    });
    // What the front is still to be sent, in the order it changed.
    sql.exec('CREATE TABLE IF NOT EXISTS owed(n INTEGER PRIMARY KEY AUTOINCREMENT, p TEXT NOT NULL UNIQUE)');
    for (const d of ['/tmp', '/app']) this.#disk.whole.folder(d);
    // Another version of Quilzo may have the front given more than the last.
    sql.exec('CREATE TABLE IF NOT EXISTS version(id TEXT NOT NULL)');
    if (sql.exec('SELECT id FROM version').toArray()[0]?.id !== table.id) {
      this.#oweAll();
      sql.exec('DELETE FROM version');
      sql.exec('INSERT INTO version VALUES(?)', table.id);
    }
    // The front's files, in one session: locks and open files are let go of
    // when this program ends.
    this.#files = session(() => env.FRONT.files(), (l) => console.error(l));
    this.#part = part({
      runner, program, table, connect, doors: [DOOR],
      ops: both(this.#disk.ops, isFronts, this.#files.call),
      env: Object.fromEntries(['ADMIN_URL', 'SITE_URL', 'BEGIN', 'BEGIN_FOR'].filter((k) => env[k]).map((k) => [k, env[k]])),
      world: {
        due: (f) => { this.#next = () => new Promise((say) => f(say)); },
        // What both parts have used today, as JSON.
        used: async () => JSON.stringify([this.#used.today(), await env.FRONT.used()]),
      },
      stirred: () => this.#used.stirred(),
      quietly: () => { this.#used.rests(); ctx.waitUntil(this.#rest()); },
      stopped: (why) => { console.error('the office stopped: ' + why); setTimeout(() => ctx.abort(why), 100); },
    });
  }

  async fetch(req) {
    try {
      this.#used.asked();
      const moved = new URL(req.url).pathname === '/move' && await this.#arrival.answer(req);
      if (moved) return moved;
      if (this.#arrival.waiting) return sorry();
      return await this.#part.answer(req, DOOR, whoFrom(req));
    } catch (e) {
      console.error('answering ' + req.method + ': ' + (e.stack || e));
      return sorry();
    }
  }

  // wrote is told of every file that changes, and has the front sent those it
  // is given. What is owed is in the database with the change itself, so
  // neither is kept without the other.
  #wrote(p) {
    const also = changes(p);
    if (!isGiven(p) && !also) return;
    for (const x of [isGiven(p) && p, also]) if (x) this.#used.sql.exec('INSERT OR REPLACE INTO owed(p) VALUES(?)', x);
    this.#soon ??= setTimeout(() => { this.#soon = null; this.ctx.waitUntil(this.#send()); }, 20);
  }

  #send() { return (this.#sending ??= this.#sendAll().finally(() => { this.#sending = null; })); }

  async #sendAll() {
    if (this.#arrival.waiting) return;
    const { sql } = this.#used, { ops, whole } = this.#disk;
    const read = (p) => (whole.exists(p) ? whole.get(p) : null);
    for (;;) {
      const owed = sql.exec('SELECT n,p FROM owed ORDER BY n LIMIT 500').toArray();
      if (!owed.length) return;
      const list = [];
      let last = 0, size = 0;
      for (const { n, p } of owed) {
        const b = read(p), it = b && shown(p, b, read);
        if (list.length && size + (it?.length || 0) > AT_ONCE) break;
        list.push([p, it, b ? ops.stat(p).mode : 0]);
        size += it?.length || 0;
        last = n;
      }
      try { await this.env.FRONT.take(list); } catch (e) {
        console.error('the front was not sent what changed, and is tried again: ' + e);
        await this.#wakeBy(Date.now() + 30_000);
        return;
      }
      // One that changed meanwhile has a number of its own again.
      sql.exec('DELETE FROM owed WHERE n<=?', last);
    }
  }

  // piece is some of a piece of content, from at: up to four megabytes, and how
  // long it is.
  piece(p, at) {
    const { ops, whole } = this.#disk;
    if (!isPiece(p) || !whole.exists(p)) return null;
    const fd = ops.open(p, 0, 0);
    try {
      const { size, mode } = ops.fstat(fd), b = new Uint8Array(Math.max(0, Math.min(AT_ONCE, size - at)));
      ops.read(fd, b, 0, b.length, at);
      return { size, mode, bytes: b };
    } finally { ops.close(fd); }
  }

  // again sends the front everything it is given, starting this part first
  // when it is new: a front with nothing has just been made, or lost it all.
  async again() {
    await this.wake();
    this.#oweAll();
    await this.#send();
  }

  #oweAll() {
    const { whole } = this.#disk;
    for (const p of [...whole.files('/app/templates'), ...whole.files(STORE)]) this.#wrote(p);
  }

  async wake() {
    if (this.#arrival.waiting) throw new Error('it is being moved in');
    const leave = this.#part.clock.enter();
    try { await this.#part.start(); } finally { leave(); }
  }

  // rest is nobody having been here for a while: the program is asked when it
  // next has something to do, and the platform to wake it then.
  async #rest() {
    await this.#files.rest();
    const at = await this.#next?.();
    await this.#wakeBy(Math.min(at || Infinity, Date.now() + DAY));
  }

  async #wakeBy(at) {
    const set = await this.ctx.storage.getAlarm();
    if (set === null || set > at || set < Date.now()) await this.ctx.storage.setAlarm(at);
  }

  async alarm() {
    if (this.#arrival.waiting) return;
    await this.#send();
    await this.wake();
  }
}
