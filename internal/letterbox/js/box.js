// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// The letterbox: a small program in the owner's own Cloudflare account that
// takes what people write on the pages, day and night, and keeps it until the
// owner's computer fetches it.
//
// What somebody writes comes here locked. The key is on the computer only, so
// this program cannot read it and holds no secret of the owner. It sees what it
// has to: which form, and for a booking the service and the time, since two
// people would otherwise be given the same one.
//
// It only goes forward. Addresses, tables and columns are added and never
// changed, because old pages and an older Quilzo go on asking.
//
// This is all of it for a web app with forms and bookings. What else a web app
// may have online is in parts (parts.js), which are put there beside it only
// for one that has some. A part is asked where it says so, and a fault in one
// stops neither a letter nor a booking.

import { DurableObject } from "cloudflare:workers";
import { signed } from "./sign.js";
import { dayOf, label, offered, room, shown, wallAt } from "./times.js";

export const SECOND = 1000, HOUR = 3600 * SECOND, DAY = 24 * HOUR;

// How long things stay: what the computer has, what it never fetched, and the
// marks of who sent how much.
const KEPT = 14 * DAY, UNREAD = 180 * DAY, MARKS = 2 * DAY;
// After so long without the computer nothing more is taken: nobody reads it.
const DESERTED = 60;

// What one place may send in a day: loose while fewer than first were sent by
// all, so that a school or a fair is not stopped, then each, and one when many
// were sent. No more than all in the end. What is no form of the owner's own
// pages is a letter, and is counted apart, so that a flood of comments closes no
// contact form; so are the owner's own trial letters.
const LIMITS = {
  form: { first: 200, loose: 100, each: 10, many: 700, all: 1000 },
  letter: { first: 200, loose: 100, each: 10, many: 700, all: 1000 },
  book: { first: 50, loose: 10, each: 3, many: 150, all: 300 },
  test: { first: 0, loose: 0, each: 50, many: 100, all: 200 },
};
// One house has 2^64 addresses of its own, and somebody who rents a network has
// 65,536 such houses. All of those together may send this many times as much.
const WIDE = 3;
const TEST = "-test";
const potOf = (name) => (name === TEST ? "test" : name.startsWith("-") ? "letter" : "form");
// Names counted in a day: more pages than that are "(other)", and so are more
// sites people came from, which anybody can invent.
const NAMES = { page: 300, from: 100, code: 300 };
const OTHER = { page: "(other)", from: "other", code: "(other)" };

// Bytes of the whole database, and of those of all web apps of one account. A
// sixteenth of it is left for forms and bookings, whatever else there is.
const MOST_KEPT = 800e6, ACCOUNT = 4000e6, OTHERS = 15 / 16;
const ROOMY = new Set(["form", "book", "test"]);
const MOST_RUNG = 50; // things that one alarm does
const MOST_SWEPT = 12000; // rows that go in one day, of the 100,000 it may write
// OVER is how much longer a letter is once it is locked (kem.js).
export const OVER = 1686;
const MOST_LINE = 2048, MOST_BOOKING = 8192 + OVER;
const MOST_ASKED = 600000, MOST_SENT = MOST_LINE + 1 + 65536 + OVER; // bytes of a question
const MOST_TOLD = 262144, MOST_ROWS = 250, MOST_COUNTS = 5000; // of one answer to the computer
const SIZES = new Set([1, 2, 4, 8, 16, 32, 64].map((k) => k * 1024 + OVER));

// shape tells what somebody sent apart from anything else, also from what only
// reads like it.
export const shape = (pattern) => (x) => typeof x === "string" && pattern.test(x);
export const isId = shape(/^[0-9a-f]{32}$/), isHash = shape(/^[0-9a-f]{64}$/), isNumber = shape(/^\d{8}-[0-9a-f]{12}$/);
export const isHost = shape(/^(?=.{1,80}$)([a-z0-9-]+\.)+[a-z0-9-]{2,}$/);
export const isKey = (n) => Number.isInteger(n) && n >= 0 && n < 2 ** 32;
const isOrder = (o) => shape(/^[0-9a-f]{16}$/)(o?.q) && typeof o.a === "string" && (o.len === undefined || (Number.isSafeInteger(o.len) && o.len >= 0));

// Every refusal there is, and its status.
const STATUS = {
  words: 400, stamp: 400, soon: 400, old: 400, sign: 401, time: 401, origin: 403, gone: 404, booking: 404,
  taken: 409, paused: 409, past: 409, size: 413, many: 429, closed: 503, full: 503, later: 503,
  // These only a part says.
  in: 401, changed: 409, parts: 409, room: 409, known: 409, people: 503,
};

// What a page may ask with a line of JSON, and what answers it.
const ASKS = new Map([["/1/hello", "hello"], ["/1/put", "put"], ["/1/book", "book"], ["/1/mine", "mine"], ["/1/cancel", "cancel"]]);
const COUNTED = new Set(["put", "book"]); // those of which one place may send only so many

const TABLES = `
CREATE TABLE IF NOT EXISTS slip(n INTEGER PRIMARY KEY, id TEXT NOT NULL UNIQUE, kind TEXT, name TEXT,
  ver TEXT, key INTEGER, start INTEGER, code TEXT, number TEXT, at INTEGER, box BLOB);
CREATE TABLE IF NOT EXISTS book(number TEXT PRIMARY KEY, id TEXT, n INTEGER, service TEXT, start INTEGER,
  minutes INTEGER, until INTEGER, code TEXT, blocked INTEGER, own INTEGER, by TEXT, gone INTEGER) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS book_n ON book(n);
CREATE INDEX IF NOT EXISTS book_until ON book(until);
CREATE TABLE IF NOT EXISTS gone(n INTEGER PRIMARY KEY, id TEXT);
CREATE TABLE IF NOT EXISTS seen(day TEXT, what TEXT, name TEXT, c INTEGER, PRIMARY KEY(day, what, name)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS src(day TEXT, who TEXT, kind TEXT, c INTEGER, PRIMARY KEY(day, who, kind)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS set_(k TEXT PRIMARY KEY, v TEXT) WITHOUT ROWID;`;
const SLIP = "n, id, kind, name, ver, key, start, code, number, at, box";
const BOOK = "number, id, n, service, start, minutes, until, code, blocked, own, by, gone";
const THING = "n, id, kind, shelf, who, at, held, v"; // parts.js

export const utf8 = (text) => new TextEncoder().encode(text);
export const hex = (bytes) => Array.from(new Uint8Array(bytes), (b) => b.toString(16).padStart(2, "0")).join("");
export const unhex = (text) => Uint8Array.from(text.match(/../g), (two) => parseInt(two, 16));
export const random = (bytes) => hex(crypto.getRandomValues(new Uint8Array(bytes)));
export const sha256 = async (bytes) => hex(await crypto.subtle.digest("SHA-256", bytes));
const isoDay = (ms) => new Date(ms).toISOString().slice(0, 10);

export async function hmac(key, text) {
  const k = await crypto.subtle.importKey("raw", unhex(key), { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
  return new Uint8Array(await crypto.subtle.sign("HMAC", k, utf8(text)));
}

// named is what o has under a name somebody sent, and never what every object
// has by itself.
export const named = (o, name) => (typeof name === "string" && Object.hasOwn(o, name) ? o[name] : undefined);

// say is an answer. A page may read it only when its own address is given back.
// What a part answers may set a cookie, or be bytes.
function say(answer, origin, at) {
  const headers = new Headers({ "content-type": "application/json", "cache-control": "no-store", "x-content-type-options": "nosniff" });
  if (origin) {
    headers.set("access-control-allow-origin", origin);
    headers.set("vary", "Origin");
    if (at) headers.set("access-control-allow-credentials", "true");
  }
  for (const cookie of at?.cookies ?? []) headers.append("set-cookie", cookie);
  if (answer.bytes) {
    headers.set("content-type", "application/octet-stream");
    return new Response(answer.bytes, { headers });
  }
  return new Response(JSON.stringify(answer), { status: answer.no ? STATUS[answer.no] ?? 400 : 200, headers });
}

// whole reads what was sent to its end, or stops and answers null when it is
// more than it may be.
async function whole(request, most) {
  if (Number(request.headers.get("content-length")) > most) return null;
  const parts = [];
  let size = 0;
  for await (const part of request.body ?? []) {
    size += part.length;
    if (size > most) return null;
    parts.push(part);
  }
  return new Blob(parts).arrayBuffer();
}

// cut takes a question apart: a line of JSON, and the bytes after it. Null is
// one that cannot be read.
function cut(body, most = Infinity) {
  const end = body.indexOf(10);
  if (end < 0 || end > most) return null;
  try {
    const line = JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(body.subarray(0, end)));
    return line && typeof line === "object" && !Array.isArray(line) ? [line, body.subarray(end + 1)] : null;
  } catch {
    return null;
  }
}

// placeOf is where something was sent from: one IPv4 address, or the first
// half of an IPv6 one. A house has all of the second half to itself and changes
// it every day. wide is the network that one is in, "" for IPv4.
function placeOf(address) {
  const v4 = /(\d{1,3}(?:\.\d{1,3}){3})$/.exec(address);
  if (v4 || !address.includes(":")) return { one: v4 ? v4[1] : "unknown", wide: "" };
  const [head, tail = ""] = address.toLowerCase().split("::").map((half) => (half ? half.split(":") : []));
  const all = [...head, ...Array(Math.max(0, 8 - head.length - tail.length)).fill("0"), ...tail].map((part) => parseInt(part, 16) || 0);
  return { one: all.slice(0, 4).join(":"), wide: all.slice(0, 3).join(":") };
}

// The front reads a question to its end before it wakes the letterbox, so that
// one that stops half way costs nothing and holds nobody up. longer is what may
// be sent to an address where that is more than a letter.
export const front = (longer = {}) => ({
  async fetch(request, env) {
    const origin = request.headers.get("origin");
    try {
      const { protocol, pathname } = new URL(request.url);
      if (protocol !== "https:") return say({ no: "origin" });
      const most = pathname === "/pc" ? MOST_ASKED : named(longer, pathname) ?? MOST_SENT;
      const body = request.method === "POST" ? await whole(request, most) : undefined;
      if (body === null) return say({ no: "size" }, origin);
      const headers = new Headers(request.headers);
      headers.set("x-quilzo-place", JSON.stringify(placeOf(request.headers.get("cf-connecting-ip") ?? "")));
      const near = env.PLACE ? env.BOX.jurisdiction(env.PLACE) : env.BOX;
      const box = near.get(near.idFromName("box"));
      return await box.fetch(new Request(request.url, { method: request.method, headers, body }));
    } catch {
      return say({ no: "later" }, origin);
    }
  },
});
export default front();

export class Letterbox extends DurableObject {
  // parts are those beside it, and shared the tables that they have together.
  static parts = [];
  static shared = "";

  constructor(ctx, env) {
    super(ctx, env);
    this.sql = ctx.storage.sql;
    this.wrote = 0;
    this.sql.exec(TABLES);
    this.join();
    this.load();
    const now = Date.now();
    if (!this.s.self) {
      this.keep("self", random(16));
      this.keep("own", random(32));
      this.keep("born", now);
    }
    this.sweepDaily(now);
    ctx.blockConcurrencyWhile(() => this.wind(now));
  }

  // join takes in the parts, by what each of them is asked for.
  join() {
    const { parts, shared } = this.constructor;
    this.shared = !!shared;
    if (shared) this.sql.exec(shared);
    this.list = parts.map((part) => part(this));
    this.limits = { ...LIMITS };
    Object.assign(this, { parts: {}, asks: {}, raw: {}, orders: {}, clocks: {} });
    for (const part of this.list) {
      this.parts[part.name] = part;
      if (part.tables) this.sql.exec(part.tables);
      for (const [all, some] of [["limits", "limits"], ["asks", "asks"], ["raw", "raw"], ["orders", "orders"], ["clocks", "due"]]) {
        for (const [name, one] of Object.entries(part[some] ?? {})) {
          if (Object.hasOwn(this[all], name)) throw new Error(`two parts have ${name}`);
          this[all][name] = one;
        }
      }
    }
  }

  // alone does something in a step of its own, and says whether that worked.
  // What was half done is undone, and the letter or the booking it came with
  // stands all the same.
  alone(work) {
    try {
      this.within(work);
      return true;
    } catch {
      return false;
    }
  }

  // each gives every part that asked for it a word of what goes on, and adds is
  // each for what may add to an answer, which comes first.
  each(hook, ...about) {
    for (const part of this.list) if (part[hook]) this.alone(() => part[hook](...about));
  }

  adds(hook, out, ...about) {
    for (const part of this.list) {
      const more = {};
      if (part[hook] && this.alone(() => part[hook](more, ...about))) Object.assign(out, more);
    }
  }

  // load reads what is remembered from the disk, at the start and after
  // something failed half way.
  load() {
    this.s = Object.fromEntries(this.rows("SELECT k, v FROM set_").map(({ k, v }) => [k, JSON.parse(v)]));
    const newest = (table) => this.rows(`SELECT max(n) n FROM ${table}`)[0].n ?? 0;
    this.changed = newest("book"); // the calendar as it is now
    this.n = Math.max(this.changed, newest("slip"), newest("gone"), this.shared ? newest("thing") : 0, this.safe(), this.s.swept ?? 0);
    this.busy = null;
    this.counted = null;
  }

  rows(sql, ...values) {
    const cursor = this.sql.exec(sql, ...values), rows = cursor.toArray();
    this.wrote += cursor.rowsWritten;
    return rows;
  }

  // add writes one row, by the names of its columns, since a table may gain
  // some.
  add(table, row) {
    const names = Object.keys(row);
    this.rows(`INSERT INTO ${table}(${names}) VALUES(${names.map(() => "?")})`, ...Object.values(row));
  }

  // keep remembers something under a name.
  keep(k, v) {
    if (this.s[k] === v) return;
    this.s[k] = v;
    this.rows("INSERT INTO set_(k, v) VALUES(?, ?) ON CONFLICT(k) DO UPDATE SET v = excluded.v", k, JSON.stringify(v));
  }

  // within does all of something or nothing of it. What is looked at and what
  // is written belong together, so nothing in it may wait: two people would
  // otherwise both be told that a time is free.
  within(work) {
    try {
      return this.ctx.storage.transactionSync(() => {
        const done = work();
        if (typeof done?.then === "function") throw new Error("this may not wait");
        return done;
      });
    } catch (e) {
      this.load();
      throw e;
    }
  }

  // next numbers what comes in, always upwards. It follows the time, so that a
  // letterbox made anew goes on above the one before it.
  next() {
    return (this.n = Math.max(Date.now(), this.n + 1));
  }

  // safe is the number up to which everything is on the computer. Beside it
  // stands since when, for what may go (sweep).
  safe() {
    return this.s.safe?.at(-1)[1] ?? 0;
  }

  // day is the date on the wall where the shop is.
  day(now) {
    const days = this.s.hours?.days ?? [], i = dayOf(days, now / SECOND);
    return i < 0 ? isoDay(now) : days[i][0];
  }

  // away is how many whole days the computer has not asked.
  away(now) {
    return Math.max(0, Math.floor((now - (this.s.heard ?? this.s.born)) / DAY));
  }

  // shut is whether it takes nothing new: it is about to be taken down, or
  // nobody has come for so long that nobody would read it.
  shut(now) {
    return !!this.s.shut || this.away(now) >= DESERTED;
  }

  async fetch(request) {
    const answer = await this.answer(request);
    if (this.sooner) await this.wind(Date.now());
    return answer;
  }

  async answer(request) {
    const { pathname, searchParams, origin: here } = new URL(request.url), now = Date.now();
    const posted = request.method === "POST";
    if (posted && pathname === "/pc") return this.pc(request, now);
    if (request.method === "GET" && pathname.startsWith("/1/calendar/")) return this.calendar(pathname.slice(12), now);

    const origin = request.headers.get("origin"), { offer } = this.s, ours = !!offer && isOurs(offer, origin, here);
    const raw = named(this.raw, pathname);
    if (raw) return raw(request, await this.at(request, now, ours ? origin : null, true));
    if (offer && !ours) return say({ no: "origin" });
    if (!offer) return say({ no: "closed" }, origin);
    if (request.method === "GET" && pathname === "/1/free") return say(this.free(searchParams, now), origin);
    const own = ASKS.get(pathname), part = named(this.asks, pathname);
    if (!posted || (!own && !part)) return say({ no: "gone" }, origin);
    const question = cut(new Uint8Array(await request.arrayBuffer()), MOST_LINE);
    if (!question) return say({ no: "words" }, origin);
    const at = await this.at(request, now, origin, part || COUNTED.has(own));
    if (own) return say(await this[own](...question, at), origin);
    return say(await part(...question, at), origin, at);
  }

  // at is what is known of a question beside its words: when it came, on which
  // day at the shop, from which page, and who is signed in there. The cookie is
  // looked at only for a page of ours: another site that has a browser ask gets
  // nothing for it. from is where it was sent from, and is written down nowhere;
  // place is a mark for it, made only where one is counted.
  async at(request, now, origin, counted) {
    const at = { now, day: this.day(now), origin, from: JSON.parse(request.headers.get("x-quilzo-place") ?? '{"one":"unknown","wide":""}'),
      place: null, cookie: (origin && request.headers.get("cookie")) || "", cookies: [], member: null };
    if (counted) at.place = await this.marks(at.from, at.day);
    if (at.cookie && this.parts.people?.who) at.member = await this.parts.people.who(at.cookie, now);
    return at;
  }

  // ---- What the pages ask

  async hello(asked, _, at) {
    const { now } = at;
    if (asked.count === true) at.counted = this.count(asked, at);
    if (this.shut(now)) return { no: "closed" };
    const { hours, heard } = this.s;
    const out = {
      stamp: await this.stamp(Math.floor(now / SECOND)),
      closed: hours?.closed ?? [], paused: !!hours?.paused, away: this.away(now), heard: Math.floor((heard ?? 0) / SECOND),
    };
    for (const part of this.list) {
      if (!part.hello) continue;
      const more = {};
      try {
        await part.hello(asked, more, at);
        Object.assign(out, more);
      } catch {
        // Without what one part adds a page still has its form.
      }
    }
    return out;
  }

  // count adds one visit, at once: the letterbox sleeps after some seconds and
  // forgets what it has not written. It keeps totals of a day and no mark of
  // who it was. It says whether there was room for it that day.
  count(asked, { day }) {
    const { offer } = this.s;
    if (this.counted?.day !== day) {
      this.counted = { day, views: 0, page: new Set(), from: new Set(), code: new Set() };
      for (const { what, name, c } of this.rows("SELECT what, name, c FROM seen WHERE day = ?", day)) {
        this.counted[what]?.add(name);
        if (what === "page") this.counted.views += c;
      }
    }
    const { counted } = this;
    if (counted.views >= offer.views) return false;
    this.within(() => {
      const one = (what, name) => {
        if (!counted[what].has(name) && counted[what].size >= NAMES[what]) name = OTHER[what];
        counted[what].add(name);
        this.see(what, name, day);
      };
      one("page", offer.pages.includes(asked.page) ? asked.page : OTHER.page);
      if (offer.codes.includes(asked.code)) one("code", asked.code);
      if (asked.first === true) one("from", isHost(asked.from) ? asked.from : "");
      counted.views++;
    });
    return true;
  }

  // see counts one more of something on a day. How many names there may be is
  // for the caller to hold.
  see(what, name, day) {
    this.rows("INSERT INTO seen(day, what, name, c) VALUES(?, ?, ?, 1) ON CONFLICT DO UPDATE SET c = c + 1", day, what, name);
  }

  // stamp is the time a page was opened, signed, so that a program cannot write
  // one itself. Everybody in the same second has the same, so it follows nobody.
  async stamp(unix) {
    const mark = (await hmac(this.s.own, "quilzo form stamp\0" + unix)).subarray(0, 16);
    return unix + "." + btoa(String.fromCharCode(...mark)).replaceAll("+", "-").replaceAll("/", "_").replaceAll("=", "");
  }

  // stale says what is wrong with a stamp: nobody reads a page and writes in it
  // within two seconds, and one of yesterday may ask other things by now.
  async stale(stamp, now) {
    const unix = Number(String(stamp).split(".")[0]), age = Math.floor(now / SECOND) - unix;
    if (!Number.isInteger(unix) || (await this.stamp(unix)) !== stamp) return "stamp";
    return age < 2 ? "soon" : age > 86400 ? "old" : "";
  }

  // marks are for where something came from, good for a day. The key they are
  // made with is thrown away at midnight, so nobody can tell afterwards that
  // yesterday's and today's are the same place.
  async marks({ one, wide }, day) {
    if (this.s.daykey?.day !== day) this.keep("daykey", { day, key: random(32) });
    const { key } = this.s.daykey, mark = async (from) => hex((await hmac(key, from)).subarray(0, 12));
    return { one: await mark(one), wide: wide && (await mark(wide)) };
  }

  sent(day, who, kind) {
    return this.rows("SELECT c FROM src WHERE day = ? AND who = ? AND kind = ?", day, who, kind)[0]?.c ?? 0;
  }

  // share is how many web apps of this account are online. What the free plan
  // has for a day, and for keeping, is one for all of them.
  share() {
    return Math.max(1, this.s.offer?.share ?? 1);
  }

  // over says whether one more is too much: from one place, or of all.
  over(kind, day, { one, wide }) {
    const apps = this.share(), { first, loose, each, many, all } = this.limits[kind], today = this.sent(day, "*", kind) * apps;
    const most = today >= many ? 1 : today < first ? loose : each;
    if (this.sent(day, one, kind) >= most || (wide && this.sent(day, wide, kind) >= WIDE * most)) return "many";
    return today >= all || !this.room(kind) ? "full" : "";
  }

  // tally counts one more that was sent.
  tally(kind, day, { one, wide }) {
    for (const who of wide ? ["*", one, wide] : ["*", one]) {
      this.rows("INSERT INTO src(day, who, kind, c) VALUES(?, ?, ?, 1) ON CONFLICT DO UPDATE SET c = c + 1", day, who, kind);
    }
  }

  // most is how many bytes the whole database may have when one more of a kind
  // is taken.
  most(kind) {
    return Math.min(MOST_KEPT, ACCOUNT / this.share()) * (ROOMY.has(kind) ? 1 : OTHERS);
  }

  // room makes some. What is on the computer already is here only to be safe,
  // and goes before anybody new is sent away.
  room(kind) {
    const most = this.most(kind);
    if (this.sql.databaseSize > most) this.forget(this.safe());
    return this.sql.databaseSize <= most;
  }

  take(kind, { day, place }, row) {
    this.add("slip", row);
    this.tally(kind, day, place);
  }

  // refused is why a part does not want a letter or a booking, in the words of
  // an answer. One with a fault refuses: it may be there to keep something out.
  refused(kind, asked, at) {
    for (const part of this.list) {
      const no = part.may?.(kind, asked, at);
      if (no) return no;
    }
    return null;
  }

  async put(asked, sealed, at) {
    const { id, name, ver, key } = asked, { now } = at;
    if (!isId(id) || !isKey(key) || !SIZES.has(sealed.length)) return { no: "size" };
    const stale = await this.stale(asked.stamp, now);
    return this.within(() => {
      // Sent before, and the answer got lost on the way.
      if (this.rows("SELECT n FROM slip WHERE id = ?", id).length) return { ok: true, again: true };
      if (stale) return { no: stale };
      const { offer, hours } = this.s, form = named(offer.forms, name);
      // A page that is older than the oldest key has to be opened anew: what it
      // locks opens nowhere any more, or for somebody else as well.
      if (!form?.ver.includes(ver) || key < (offer.key ?? 0)) return { no: "gone" };
      if (this.shut(now) || hours?.closed.includes(name)) return { no: "closed" };
      if (sealed.length > form.max + OVER) return { no: "size" };
      const pot = potOf(name), over = this.over(pot, at.day, at.place);
      if (over) return { no: over };
      const no = this.refused("put", asked, at);
      if (no) return no;
      const row = { n: this.next(), id, kind: "form", name, ver, key, at: now, box: sealed }, out = { ok: true };
      this.take(pot, at, row);
      this.adds("came", out, "put", row, asked, at);
      return out;
    });
  }

  // standing is every booking that stands. It is kept in memory, and written
  // down in one piece by free: read one by one each time the letterbox wakes,
  // a full calendar would use up the day's free reading.
  standing(now) {
    for (const known of [this.busy, this.s.busy]) if (known?.n === this.changed) return known;
    return (this.busy = { n: this.changed, list: this.rows(
      "SELECT start, until, blocked FROM book WHERE until > ? AND gone IS NULL", Math.floor(now / SECOND)) });
  }

  free(asked, now) {
    const { offer, hours } = this.s, service = named(offer.services, asked.get("s"));
    if (!service || !hours) return { no: "gone" };
    if (this.shut(now)) return { no: "closed" };
    if (hours.paused) return { no: "paused" };
    this.each("loose", now);
    const standing = this.standing(now);
    if (this.s.busy?.n !== standing.n) this.keep("busy", standing);
    return { zone: hours.zone, ahead: hours.ahead, ...shown(hours, service, standing.list, now / SECOND, asked.get("from") ?? "") };
  }

  async book(asked, sealed, at) {
    const { id, service: name, start, code, key } = asked, { now } = at;
    if (!isId(id) || !isHash(code) || !Number.isSafeInteger(start) || !isKey(key)) return { no: "size" };
    if (!SIZES.has(sealed.length) || sealed.length > MOST_BOOKING) return { no: "size" };
    const stale = await this.stale(asked.stamp, now);
    return this.within(() => {
      const before = this.rows("SELECT number FROM slip WHERE id = ?", id)[0];
      if (before) {
        const booking = this.booking(before.number);
        return booking?.code === code ? this.told(booking, now) : { no: "size" };
      }
      if (stale) return { no: stale };
      const { offer, hours } = this.s, service = named(offer.services, name);
      if (!service || !hours || key < (offer.key ?? 0)) return { no: "gone" };
      if (this.shut(now)) return { no: "closed" };
      if (hours.paused) return { no: "paused" };
      this.each("loose", now);
      const standing = this.standing(now);
      if (!offered(hours, service, standing.list, now / SECOND, start)) return { no: "taken" };
      const over = this.over("book", at.day, at.place);
      if (over) return { no: over };
      const no = this.refused("book", asked, at);
      if (no) return no;
      const n = this.next(), until = start + (service.minutes + service.buffer) * 60;
      const number = isoDay(start * SECOND).replaceAll("-", "") + "-" + random(6);
      this.take("book", at, { n, id, kind: "book", name, ver: "", key, start, code, number, at: now, box: sealed });
      this.add("book", { number, id, n, service: name, start, minutes: service.minutes, until, code, blocked: 0, own: 0 });
      this.changed = n;
      this.busy = { n, list: [...standing.list, { start, until, blocked: 0 }] };
      const row = this.booking(number), out = {};
      this.adds("came", out, "book", row, asked, at);
      return { ...this.told(row, now), ...out };
    });
  }

  booking(number) {
    return this.rows(`SELECT ${BOOK} FROM book WHERE number = ?`, number)[0];
  }

  // told is a booking as whoever made it may see it, in the words of the shop's
  // own clock: the visitor's device may keep another one.
  told(row, now) {
    const { number, service, start, minutes, gone } = row, { offer, hours } = this.s, day = hours?.days[dayOf(hours.days, start)];
    const out = {
      ok: true, number, service, start, minutes,
      state: gone ? "cancelled" : start * SECOND <= now ? "past" : "booked",
      title: named(offer.services, service)?.title ?? service,
      when: day ? `${day[1]} at ${label(wallAt(day, start))}` : "", zone: hours?.zone ?? "",
    };
    this.adds("mine", out, row, now);
    return out;
  }

  // theirs is the booking of whoever holds its private code.
  async theirs({ number, code }) {
    const hash = await sha256(utf8("quilzo booking " + code));
    const row = isNumber(number) && typeof code === "string" && this.booking(number);
    return row && !row.own && row.code === hash ? row : null;
  }

  async mine(asked, _, { now }) {
    const row = await this.theirs(asked);
    return row ? this.told(row, now) : { no: "booking" };
  }

  async cancel(asked, _, { now }) {
    if (!(await this.theirs(asked))) return { no: "booking" };
    return this.within(() => {
      const row = this.booking(asked.number);
      if (!row) return { no: "booking" };
      if (row.gone) return this.told(row, now);
      if (this.s.shut) return { no: "closed" };
      if (row.start * SECOND <= now) return { no: "past" };
      this.undo(row.number, "visitor", now);
      return this.told({ ...row, gone: now }, now);
    });
  }

  // undo takes a booking out of the calendar: the visitor did, the site, or the
  // clock, for one that was not paid.
  undo(number, by, now) {
    this.changed = this.next();
    this.rows("UPDATE book SET gone = ?, by = ?, n = ? WHERE number = ?", now, by, this.changed, number);
    this.each("undone", number, by, now);
  }

  // stand puts one back that was taken out, and says whether its time was still
  // free.
  stand(number, now) {
    const row = this.booking(number);
    if (!row?.gone) return !!row;
    if (!room(this.standing(now).list, row.start, row.until, this.s.hours?.atonce ?? 1)[0]) return false;
    this.changed = this.next();
    this.rows("UPDATE book SET gone = NULL, by = NULL, n = ? WHERE number = ?", this.changed, number);
    return true;
  }

  // calendar is for the owner's telephone: when, and which service, and never
  // who. Whoever has the address can read it.
  async calendar(file, now) {
    const { hours, offer } = this.s, secret = /^([A-Za-z0-9_-]{22,64})\.ics$/.exec(file);
    const headers = { "cache-control": "no-store", "x-content-type-options": "nosniff" };
    if (!secret || !hours?.feed || (await sha256(utf8("quilzo booking feed " + secret[1]))) !== hours.feed) {
      return new Response(null, { status: 404, headers });
    }
    const about = "New bookings can take half a day to show in your calendar. Who booked is in Quilzo.";
    const moment = (unix) => new Date(unix * SECOND).toISOString().replace(/[-:]|\.\d+/g, "");
    const lines = ["BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//Quilzo//Letterbox//EN", "CALSCALE:GREGORIAN", "METHOD:PUBLISH",
      "X-WR-CALNAME:Bookings", "X-WR-CALDESC:" + plain(about)];
    for (const b of this.rows(`SELECT ${BOOK} FROM book WHERE until > ? AND gone IS NULL ORDER BY until LIMIT 1000`,
      Math.floor((now - 7 * DAY) / SECOND))) {
      const title = b.blocked ? "Not free" : named(offer?.services ?? {}, b.service)?.title ?? b.service;
      lines.push("BEGIN:VEVENT", `UID:${b.number}@quilzo`, "DTSTAMP:" + moment(Math.floor(now / SECOND)), "DTSTART:" + moment(b.start),
        "DTEND:" + moment(b.start + b.minutes * 60), "SUMMARY:" + plain(title),
        ...(b.blocked ? [] : ["DESCRIPTION:" + plain(about)]), "STATUS:CONFIRMED", "END:VEVENT");
    }
    return new Response([...lines, "END:VCALENDAR", ""].map(fold).join("\r\n"),
      { headers: { ...headers, "content-type": "text/calendar; charset=utf-8" } });
  }

  // ---- What the owner's computer asks

  // pc answers the computer, and nobody else: every question is signed with a
  // key that only it has.
  async pc(request, now) {
    const body = new Uint8Array(await request.arrayBuffer());
    const time = request.headers.get("x-quilzo-time") ?? "", sign = request.headers.get("x-quilzo-sign") ?? "";
    const no = (why) => say({ no: why, now });
    if (!(await signed(this.env, time, sign, body))) return no("sign");
    if (!(Math.abs(Number(time) - now) <= 60 * SECOND && Number(time) > (this.s.last ?? 0))) return no("time");
    const question = cut(body);
    if (!question) return say({ no: "words" });
    this.sweepDaily(now);
    const [asked, sealed] = question, wrote = this.wrote, orders = asked.do ?? [];
    const older = this.within(() => {
      const left = this.obey(asked, sealed, now);
      if (left && (orders.length || this.wrote > wrote)) this.keep("last", Number(time));
      return left;
    });
    if (!older) return say({ no: "words" });
    let from = (asked.own ?? []).reduce((sum, { len }) => sum + (len ?? 0), 0);
    const did = orders.map((order) => this.order(order, sealed.subarray(from, (from += order.len ?? 0)), now));
    return this.tell(asked, older, did, now);
  }

  // order does one thing that a part is told to, in a step of its own, and says
  // what became of it.
  order(order, bytes, now) {
    const { q, a } = order, does = named(this.orders, a);
    if (!does) return { q, no: "gone" };
    try {
      return { q, ...this.within(() => does(order, bytes, now)) };
    } catch {
      return { q, no: "later" };
    }
  }

  // obey does what the computer says, and answers with the parts that were
  // older than what is here. It answers null, and has done nothing, for a
  // question that makes no sense: a booking left out in silence would be a time
  // given away twice.
  obey(asked, sealed, now) {
    const own = asked.own ?? [], erase = asked.erase ?? [], orders = asked.do ?? [], older = [];
    if (own.length > 200 || erase.length > 500 || !own.every(isOwn) || !erase.every((x) => isId(x) || isNumber(x))) return null;
    if (!Array.isArray(orders) || orders.length > 50 || !orders.every(isOrder)) return null;
    if ([...own, ...orders].reduce((sum, { len }) => sum + (len ?? 0), 0) !== sealed.length) return null;

    // A page may say when the shop last looked, to the hour.
    if (Math.abs(now - (this.s.heard ?? 0)) >= HOUR) this.keep("heard", now);
    const { offer, hours } = asked;
    const newer = (k) => (asked[k].rev >= (this.s[k]?.rev ?? 0) ? true : (older.push(k), false));
    if (offer && newer("offer")) {
      const forms = Object.entries(offer.forms ?? {}).map(([name, form]) => [name, { ...form, ver: form.ver ?? [] }]), before = this.s.offer;
      this.keep("offer", { views: 0, ...offer, origins: offer.origins ?? [], forms: Object.fromEntries(forms),
        services: offer.services ?? {}, pages: offer.pages ?? [], codes: offer.codes ?? [] });
      this.each("offered", this.s.offer, before);
    }
    if (hours && newer("hours")) this.keep("hours", { ...hours, closed: hours.closed ?? [], days: hours.days ?? [] });

    let at = 0;
    for (const x of own) this.write(x, sealed.subarray(at, (at += x.len ?? 0)), now);
    for (const x of erase) {
      // Written down also when it is gone already: an old copy opened later has
      // to forget it too.
      const id = isNumber(x) ? this.booking(x)?.id ?? x : x;
      this.rows("DELETE FROM slip WHERE id = ?", id);
      this.gone(id);
      this.each("erased", id, now);
    }
    if (typeof asked.shut === "boolean" && asked.shut !== !!this.s.shut) this.keep("shut", asked.shut);
    this.fetched(this.since(asked, now), now);
    if (asked.seenbefore) this.rows("DELETE FROM seen WHERE day < ?", String(asked.seenbefore));
    this.each("also", asked, now);
    return older;
  }

  // gone writes down that something is here no more, so that the computer hears
  // of it, and a copy of it opened later.
  gone(id) {
    this.add("gone", { n: this.next(), id });
  }

  // write puts a booking of the owner's own in the calendar. It stands whatever
  // else is there: who takes the bookings decides that. One that is there
  // already can only be cancelled.
  write({ number, id, service, start, minutes, until, blocked, gone, key }, box, now) {
    const there = this.booking(number);
    if (there) {
      if (gone && !there.gone) this.undo(number, "site", now);
      return;
    }
    const n = (this.changed = this.next());
    this.add("book", { number, id, n, service, start, minutes, until, code: "", blocked: blocked ? 1 : 0, own: 1,
      by: gone ? "site" : null, gone: gone ? now : null });
    if (box.length) {
      this.rows("DELETE FROM slip WHERE id = ?", id);
      this.add("slip", { n, id, kind: "own", name: service, ver: "", key: key ?? 0, start, code: "", number, at: now, box });
    }
  }

  // since is the number the computer has everything up to. One that cannot have
  // come from here is as good as none: sending a letter twice does no harm.
  since({ since }, now) {
    return Number.isSafeInteger(since) && since > 0 && since <= Math.max(this.n, now) ? since : 0;
  }

  // fetched writes down that everything up to n is on the computer, and when it
  // said so. Two in the same hour become one, so the list stays short.
  fetched(n, now) {
    if (n <= this.safe()) return;
    const list = [...(this.s.safe ?? [])];
    if (list.length > 1 && now - list.at(-2)[0] < HOUR) list.pop();
    this.keep("safe", [...list, [now, n]]);
  }

  // tell is everything newer than since, in the order it came: letters,
  // bookings that changed, what the parts keep, and what was erased. It stops
  // before the answer gets too long, and the computer asks again from there.
  tell(asked, older, did, now) {
    const since = this.since(asked, now), { s } = this;
    const most = asked.max > 0 ? Math.min(asked.max, MOST_TOLD) : MOST_TOLD;
    const list = (table, columns) => {
      const cursor = this.sql.exec(`SELECT ${columns} FROM ${table} WHERE n > ? ORDER BY n`, since);
      return { cursor, head: cursor.next().value };
    };
    // A letter and its booking have the same number, and the letter is first.
    const slips = list("slip", SLIP), books = list("book", BOOK), gone = list("gone", "n, id"), all = [slips, books, gone];
    const thing = this.shared && list("thing INDEXED BY thing_n", THING);
    if (thing) all.push(thing);
    const letters = [], sealed = [], booked = new Map(), things = [], erased = [];
    const seen = asked.seenfrom ? this.counts(String(asked.seenfrom)) : [];
    // What was counted takes its rows from the same allowance, up to most of it.
    let size = 0, rows = Math.min(seen.length, MOST_ROWS - 50), last = since, more = false;
    for (;;) {
      const from = all.filter((l) => l.head).reduce((a, b) => (a && a.head.n <= b.head.n ? a : b), null);
      if (!from) break;
      const row = from.head, weight = from === slips ? row.box.byteLength : from === thing ? row.v?.length ?? 0 : 0;
      // Two of the same number are not torn apart: the computer asks from there.
      if (row.n !== last && (rows >= MOST_ROWS || (weight && size && size + weight > most))) {
        more = true;
        break;
      }
      rows++;
      size += weight;
      if (from === slips) {
        const { box, ...letter } = row;
        sealed.push(box);
        letters.push({ ...letter, len: box.byteLength });
        // Its booking comes along, also when that was changed later.
        if (row.number && books.head?.number === row.number) booked.set(row.number, books.head);
        else if (row.number && !booked.has(row.number)) {
          rows++;
          const book = this.booking(row.number);
          if (book) booked.set(row.number, book);
        }
      } else if (from === books) booked.set(row.number, row);
      else if (from === thing) things.push({ ...row, v: JSON.parse(row.v) });
      else erased.push(row.id);
      last = row.n;
      from.head = from.cursor.next().value;
    }
    if (!more) last = Math.max(this.n, since);
    const line = {
      v: 2, now, self: s.self, born: s.born, size: this.sql.databaseSize, last, more,
      old: older, swept: s.swept ?? 0, late: s.late ?? 0, offer: s.offer?.rev ?? 0, hours: s.hours?.rev ?? 0,
      setup: (asked.want ?? []).includes("setup") ? s.hours?.setup ?? "" : "",
      // One that was changed after this answer's last comes again in its turn.
      letters, books: [...booked.values()].map((b) => ({ ...b, n: Math.min(b.n, last) })), erased,
      seen,
    };
    if (did.length) line.did = did;
    if (things.length) line.things = things;
    this.adds("told", line, now, asked);
    // Bytes that a part adds come after the letters, and here is how long each is.
    if (line.bytes) {
      sealed.push(...line.bytes);
      line.bytes = line.bytes.map((b) => b.byteLength);
    }
    return new Response(new Blob([JSON.stringify(line) + "\n", ...sealed]),
      { headers: { "content-type": "application/octet-stream", "cache-control": "no-store", "x-content-type-options": "nosniff" } });
  }

  // counts are the visits of whole days, the oldest first. After a long time
  // away they are more than the computer takes in one answer, and it asks again
  // from the newest day it has.
  counts(from) {
    const list = this.rows("SELECT day, what, name, c FROM seen WHERE day >= ? ORDER BY day, what, name LIMIT ?", from, MOST_COUNTS);
    return list.length < MOST_COUNTS ? list : list.filter(({ day }) => day !== list.at(-1).day);
  }

  // ---- Keeping tidy

  async alarm() {
    const now = Date.now();
    await this.ring(now);
    if (now >= this.untidy(now)) this.sweep(now);
    await this.wind(now, true);
  }

  // soon has a part called at a time, by the name it has for that (its due).
  // ref is what it is about, and of one kind and ref there is one. v is
  // whatever it wants to have said then.
  soon(kind, ref, at, v = null) {
    this.rows("INSERT INTO due(kind, ref, at, v) VALUES(?, ?, ?, ?) ON CONFLICT DO UPDATE SET at = excluded.at, v = excluded.v",
      kind, ref, at, JSON.stringify(v));
    this.sooner = true;
  }

  // never takes that back.
  never(kind, ref) {
    this.rows("DELETE FROM due WHERE kind = ? AND ref = ?", kind, ref);
  }

  // ring does what its time has come for, each in a step of its own. What has to
  // wait for somebody else is done after that step, and not a second time. One
  // that failed is tried again in an hour.
  async ring(now) {
    if (!this.shared) return;
    for (const { kind, ref, v } of this.rows("SELECT kind, ref, v FROM due WHERE at <= ? ORDER BY at LIMIT ?", now, MOST_RUNG)) {
      try {
        const after = this.within(() => {
          this.never(kind, ref);
          return this.clocks[kind](ref, JSON.parse(v), now);
        });
        if (after) await after();
      } catch {
        this.rows("UPDATE due SET at = ? WHERE kind = ? AND ref = ?", now + HOUR, kind, ref);
      }
    }
  }

  // wind sets the clock that calls alarm: for the next sweeping, or for what a
  // part has to do before that. One that failed too often is not called again by
  // itself, so it is looked at every time the letterbox wakes.
  async wind(now, anew = false) {
    this.sooner = false;
    const due = this.shared ? this.rows("SELECT at FROM due ORDER BY at LIMIT 1")[0]?.at ?? Infinity : Infinity;
    const first = Math.max(now + SECOND, due), set = await this.ctx.storage.getAlarm();
    if (!anew && set !== null && set > now - HOUR && set <= Math.min(now + DAY, first)) return;
    await this.ctx.storage.setAlarm(Math.min(first, Math.max(now + HOUR, Math.min(now + DAY, this.fetchedOut(now)))));
  }

  // fetchedOut is when the first letters that were fetched may go, and untidy
  // when it is time to sweep.
  fetchedOut(now) {
    return (this.s.safe?.[0]?.[0] ?? now) + KEPT;
  }

  untidy(now) {
    return Math.min((this.s.tidied ?? 0) + DAY - HOUR, this.fetchedOut(now));
  }

  // sweepDaily sweeps when a day went by without it, for an alarm that never
  // came.
  sweepDaily(now) {
    if (Math.abs(now - (this.s.tidied ?? 0)) >= DAY) this.sweep(now);
  }

  // sweep deletes what is over, what is about people first, and no more in a day
  // than leaves enough of it for who writes. The rest goes on the next. A
  // letterbox that cannot tidy up still has to take letters, so a fault here
  // stops nothing: it is tried again the next time the letterbox wakes.
  sweep(now) {
    const before = this.wrote, left = () => Math.max(0, MOST_SWEPT - (this.wrote - before));
    const drop = (table, key, where, ...values) => this.drop(table, key, left(), where, ...values);
    try {
      this.within(() => {
        // Letters stay for a while after they were fetched: if the computer
        // breaks that day, they can be fetched once more.
        const safe = this.s.safe ?? [], due = safe.findLastIndex(([when]) => when <= now - KEPT);
        if (due >= 0 && this.forget(safe[due][1], left())) {
          this.keep("safe", due === safe.length - 1 ? [[now, safe[due][1]]] : safe.slice(due + 1));
        }
        // And those that nobody came for, but never before the appointment.
        const old = now - UNREAD, seconds = now / SECOND;
        const late = drop("slip", "n", "n > ? AND n <= ? AND (start IS NULL OR start < ?)", this.safe(), old, seconds);
        if (late) this.keep("late", (this.s.late ?? 0) + late);
        drop("book", "number", "until < ? AND (n <= ? OR until < ?)", seconds - KEPT / SECOND, this.safe(), seconds - UNREAD / SECOND);
      });
      for (const part of this.list) if (part.sweep) this.alone(() => part.sweep(now, left()));
      this.within(() => {
        drop("gone", "n", "n <= ?", now - UNREAD);
        drop("src", "day, who, kind", "day < ?", isoDay(now - MARKS));
        drop("seen", "day, what, name", "day < ?", isoDay(now - UNREAD));
        this.keep("tidied", now);
      });
    } catch {
      // within has put back what was there.
    }
  }

  // drop deletes at most so many lines of a table, found again by their key, and
  // says how many it were.
  drop(table, key, most, where, ...values) {
    this.rows(`DELETE FROM ${table} WHERE (${key}) IN (SELECT ${key} FROM ${table} WHERE ${where} LIMIT ?)`, ...values, most);
    return this.rows("SELECT changes() c")[0].c;
  }

  // forget deletes the letters up to n, the oldest first, and no more than most
  // of them. It remembers how far that went, so that an old copy can say what is
  // in neither place, and says whether all are gone.
  forget(n, most = Infinity) {
    const last = (most === Infinity ? this.rows("SELECT max(n) n FROM slip WHERE n <= ?", n)
      : this.rows("SELECT max(n) n FROM (SELECT n FROM slip WHERE n <= ? ORDER BY n LIMIT ?)", n, most))[0].n;
    if (!last) return most > 0;
    this.rows("DELETE FROM slip WHERE n <= ?", last);
    this.keep("swept", last);
    return most === Infinity || !this.rows("SELECT 1 FROM slip WHERE n <= ? LIMIT 1", n).length;
  }
}

// isOurs says whether a page of an address may ask at the address it asked at.
// A web app may have two, each with its own letterbox address, and what one of
// them knows of somebody is not for the other.
function isOurs({ origins, home }, origin, here) {
  return origins.includes(origin) && (!home?.length || home.some(({ page, box }) => page === origin && box === here));
}

// isOwn says whether the computer wrote a booking down in the way the calendar
// keeps one. Its number begins with its date, by which it is found again.
function isOwn({ number, id, service, start, minutes, until, key, len }) {
  return isNumber(number) && isId(id) && typeof service === "string" && [start, minutes, until].every(Number.isSafeInteger) &&
    until > start && until < 1e11 && start > 0 && number.startsWith(isoDay(start * SECOND).replaceAll("-", "")) &&
    isKey(key ?? 0) && (!len || SIZES.has(len));
}

// plain is a text as a calendar file takes it.
function plain(text) {
  return String(text).replace(/[\\;,]/g, "\\$&").replace(/\r\n|\r|\n/g, "\\n").replace(/[\0-\x1f]/g, "");
}

// fold breaks a line after 75 bytes, never inside a letter, as RFC 5545 wants.
function fold(line) {
  let out = "", size = 0;
  for (const letter of line) {
    const bytes = utf8(letter).length;
    if (size + bytes > 75) {
      out += "\r\n ";
      size = 1;
    }
    out += letter;
    size += bytes;
  }
  return out;
}
