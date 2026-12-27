// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// The front: the part of Quilzo the internet talks to.
//
// It keeps what visitors cause and copies of what is published. Of the office it
// can ask three things (Office below, given to it as a binding): a piece of
// content by its digest, to be sent its copies again, and to wake up.

import { DurableObject, RpcTarget, WorkerEntrypoint } from 'cloudflare:workers';
import runner from './go.js';
import program from './quilzo.wasm';
import table from './table.js';
import { disk } from './disk.js';
import { part, lines, whoFrom, sealed, sorry } from './part.js';
import { used } from './used.js';
import { STORE, FRONT, confined, isFronts, isGiven, isPiece, reach } from './share.js';

const DOOR = '127.0.0.1:8081';
const DAY = 24 * 60 * 60 * 1000;
const the = (env) => env.FRONT.getByName('front');

export default { fetch: (req, env) => sealed(req, () => the(env).fetch(req)) };

// ForOffice is what the office may ask of the front. Nothing on the internet
// reaches it: only a program on the same account it is bound to by name.
export class ForOffice extends WorkerEntrypoint {
  files() { return the(this.env).files(); }
  take(list) { return the(this.env).take(list); }
  settle(list) { return the(this.env).settle(list); }
  settled() { return the(this.env).settled(); }
  used() { return the(this.env).used(); }
}

// Files is the front's files in the office's hands. What it left open or locked
// is let go when it is done, or gone.
class Files extends RpcTarget {
  #r; #over;
  constructor(r, over) { super(); this.#r = r; this.#over = over; }
  call(name, args) { return this.#r.call(name, args); }
  [Symbol.dispose]() { this.#r.end(); this.#over(); }
}

// How soon the office is told of what a visitor did, by where it was written.
// An agent somebody is waiting for starts at once; what staff are told of, and
// agents that start by themselves, within a minute, and then every ten at the
// most, so that a busy form does not keep the office up all day; the log's box
// within the hour. While the office is awake it looks by itself.
const TELL = [
  { dir: STORE + 'chatact/', after: 0, every: 5_000 },
  { dir: STORE + 'events/site/', after: 60_000, every: 600_000 },
  { dir: STORE + 'logbox/', after: 3_600_000, every: 3_600_000 },
];

export class Front extends DurableObject {
  #disk; #part; #used; #told = 0; #due = 0; #asked;

  constructor(ctx, env) {
    super(ctx, env);
    this.#used = used(ctx.storage.sql);
    this.#disk = disk(this.#used.sql, { print: lines((l) => console.log(l)), wrote: (p) => this.#wrote(p) });
    const { ops, whole } = this.#disk;
    for (const d of ['/tmp', '/app/templates', ...['objects', 'refs', 'media', ...FRONT].map((d) => STORE + d)]) whole.folder(d);
    this.#part = part({ runner, program, table, ops: confined(ops, (p) => this.#piece(p)), doors: [DOOR], stirred: () => this.#used.stirred(), quietly: () => this.#used.rests(), stopped: (why) => { console.error('the front stopped: ' + why); setTimeout(() => ctx.abort(why), 100); } });
  }

  async fetch(req) {
    try {
      this.#used.asked();
      if (!this.#disk.whole.exists(STORE + 'config.json')) await this.#first();
      return await this.#part.answer(req, DOOR, whoFrom(req));
    } catch (e) {
      console.error('answering ' + req.method + ': ' + (e.stack || e));
      return sorry();
    }
  }

  // first is a front that has been given nothing yet: the office is asked for
  // everything, which makes it ready when it is new itself.
  #first() { return (this.#asked ??= this.env.OFFICE.again().finally(() => { this.#asked = null; })); }

  files() { this.#used.asked(); return new Files(reach(this.#disk.ops, isFronts), this.#used.stay()); }

  used() { return this.#used.today(); }

  // take is copies from the office: [path, bytes or null for gone, mode] each,
  // all of them or none.
  take(list) {
    this.#used.asked();
    const { whole } = this.#disk;
    for (const [p] of list) if (!isGiven(p)) throw new Error(p + ' is not one of the files the front is given');
    this.ctx.storage.transactionSync(() => { for (const [p, b, mode] of list) if (b) whole.put(p, b, mode); else whole.remove(p); });
  }

  // settle is this part's own files, as they come from where they were kept
  // before: [path, bytes, from where in it, mode] each. Null is that they are
  // about to, and that what is here goes.
  settle(list) {
    const { whole } = this.#disk;
    if (!list) { for (const d of FRONT) { whole.remove(STORE + d); whole.folder(STORE + d); } return; }
    for (const [p] of list) if (!isFronts(p)) throw new Error(p + ' is not one of the files the front keeps');
    for (const [p, b, at, mode] of list) whole.piece(p, b, at, mode);
  }

  settled() { return this.#disk.whole.held(FRONT.map((d) => STORE + d)); }

  // piece fetches content the front does not have yet, and answers whether it
  // is there now. What comes is kept, so each is asked for once.
  async #piece(p) {
    if (!isPiece(p)) return false;
    const { whole } = this.#disk;
    return whole.receive(p, (at) => this.env.OFFICE.piece(p, at));
  }

  #wrote(p) {
    const t = TELL.find((t) => p.startsWith(t.dir) && !p.endsWith('.lock') && !p.endsWith('.beat'));
    if (!t) return;
    const now = Date.now(), at = Math.max(now + t.after, this.#told + t.every);
    if (this.#due && this.#due <= at) return;
    this.#due = at;
    this.ctx.waitUntil(at <= now ? this.#tell() : this.ctx.storage.setAlarm(at));
  }

  async #tell() {
    this.#told = Date.now();
    this.#due = 0;
    await this.env.OFFICE.wake();
  }

  // The alarm tells the office what it is due to be told, and once a day runs
  // what the front does by the clock: letting go of what is past its time.
  async alarm() {
    await this.#tell();
    const leave = this.#part.clock.enter();
    try { if (this.#disk.whole.exists(STORE + 'config.json')) await this.#part.start(); } finally { leave(); }
    if (await this.ctx.storage.getAlarm() === null) await this.ctx.storage.setAlarm(Date.now() + DAY);
  }
}
