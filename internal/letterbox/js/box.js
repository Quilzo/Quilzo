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

import { DurableObject } from "cloudflare:workers";
import { signed } from "./sign.js";
import { dayOf, label, offered, shown, wallAt } from "./times.js";

const SECOND = 1000, HOUR = 3600 * SECOND, DAY = 24 * HOUR;

// How long letters stay: what the computer has, and what it never fetched.
const KEPT = 14 * DAY, UNREAD = 180 * DAY;
// After so long without the computer nothing more is taken: nobody reads it.
const DESERTED = 60;

// What one place may send in a day, what it may once many were sent that day,
// and what all of them may. The owner's own trial letters are counted apart, so
// that trying does not use up what visitors have. The day is the one in
// Greenwich, as for everything Cloudflare gives for nothing: by the shop's own
// day, two days' worth would fall into one of theirs, and all would stand still.
const LIMITS = {
  form: { each: 10, many: 1000, all: 2000 },
  book: { each: 3, many: 150, all: 300 },
  test: { each: 50, many: 100, all: 200 },
};
const TEST = "-test";
// Names counted in a day: more pages than that are "(other)", and so are more
// sites people came from, which anybody can invent.
const NAMES = { page: 300, from: 100, code: 300 };
const OTHER = { page: "(other)", from: "other", code: "(other)" };

const MOST_KEPT = 300e6; // bytes of the whole database
// OVER is how much longer a letter is once it is locked (kem.js).
const OVER = 1686;
const MOST_LINE = 2048, MOST_BOOKING = 8192 + OVER;
const MOST_ASKED = 600000, MOST_SENT = MOST_LINE + 1 + 65536 + OVER; // bytes of a question
const MOST_TOLD = 262144, MOST_ROWS = 250, MOST_COUNTS = 5000; // of one answer to the computer
// So many letters are tidied away at once, and the next an hour later. After a
// flood there are more than a day's free writing would be enough for.
const MOST_TIDIED = 2000;
// So many bookings are read one by one without writing them down together.
const FEW = 100;
const SIZES = new Set([1, 2, 4, 8, 16, 32, 64].map((k) => k * 1024 + OVER));

// shape tells what somebody sent apart from anything else, also from what only
// reads like it.
const shape = (pattern) => (x) => typeof x === "string" && pattern.test(x);
const isId = shape(/^[0-9a-f]{32}$/), isHash = shape(/^[0-9a-f]{64}$/), isNumber = shape(/^\d{8}-[0-9a-f]{12}$/);
const isHost = shape(/^(?=.{1,80}$)([a-z0-9-]+\.)+[a-z0-9-]{2,}$/);
const isKey = (n) => Number.isInteger(n) && n >= 0 && n < 2 ** 32;

// Every refusal there is, and its status.
const STATUS = {
  words: 400, stamp: 400, soon: 400, old: 400, sign: 401, time: 401, origin: 403, gone: 404, booking: 404,
  taken: 409, paused: 409, past: 409, size: 413, many: 429, closed: 503, full: 503, later: 503,
};

// What a page may ask with a line of JSON, and what answers it.
const ASKS = new Map([["/1/hello", "hello"], ["/1/put", "put"], ["/1/book", "book"], ["/1/mine", "mine"], ["/1/cancel", "cancel"]]);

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

const utf8 = (text) => new TextEncoder().encode(text);
const hex = (bytes) => Array.from(new Uint8Array(bytes), (b) => b.toString(16).padStart(2, "0")).join("");
const unhex = (text) => Uint8Array.from(text.match(/../g), (two) => parseInt(two, 16));
const random = (bytes) => hex(crypto.getRandomValues(new Uint8Array(bytes)));
const sha256 = async (bytes) => hex(await crypto.subtle.digest("SHA-256", bytes));
const isoDay = (ms) => new Date(ms).toISOString().slice(0, 10);

async function hmac(key, text) {
  const k = await crypto.subtle.importKey("raw", unhex(key), { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
  return new Uint8Array(await crypto.subtle.sign("HMAC", k, utf8(text)));
}

// named is what o has under a name somebody sent, and never what every object
// has by itself.
const named = (o, name) => (typeof name === "string" && Object.hasOwn(o, name) ? o[name] : undefined);

// say is an answer. A page may read it only when its own address is given back.
function say(answer, origin) {
  const headers = { "content-type": "application/json", "cache-control": "no-store", "x-content-type-options": "nosniff" };
  if (origin) Object.assign(headers, { "access-control-allow-origin": origin, vary: "Origin" });
  return new Response(JSON.stringify(answer), { status: answer.no ? STATUS[answer.no] : 200, headers });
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
// it every day.
function placeOf(address) {
  const v4 = /(\d{1,3}(?:\.\d{1,3}){3})$/.exec(address);
  if (v4 || !address.includes(":")) return v4 ? v4[1] : "unknown";
  const [head, tail = ""] = address.toLowerCase().split("::").map((half) => (half ? half.split(":") : []));
  const all = [...head, ...Array(Math.max(0, 8 - head.length - tail.length)).fill("0"), ...tail];
  return all.slice(0, 4).map((part) => parseInt(part, 16) || 0).join(":");
}

// The front reads a question to its end before it wakes the letterbox, so that
// one that stops half way costs nothing and holds nobody up.
export default {
  async fetch(request, env) {
    const origin = request.headers.get("origin");
    try {
      const { protocol, pathname } = new URL(request.url);
      if (protocol !== "https:") return say({ no: "origin" });
      const body = request.method === "POST" ? await whole(request, pathname === "/pc" ? MOST_ASKED : MOST_SENT) : undefined;
      if (body === null) return say({ no: "size" }, origin);
      const headers = new Headers(request.headers);
      headers.set("x-quilzo-place", placeOf(request.headers.get("cf-connecting-ip") ?? ""));
      const near = env.PLACE ? env.BOX.jurisdiction(env.PLACE) : env.BOX;
      const box = near.get(near.idFromName("box"));
      return await box.fetch(new Request(request.url, { method: request.method, headers, body }));
    } catch {
      return say({ no: "later" }, origin);
    }
  },
};

export class Letterbox extends DurableObject {
  constructor(ctx, env) {
    super(ctx, env);
    this.sql = ctx.storage.sql;
    this.wrote = 0;
    this.sql.exec(TABLES);
    this.load();
    const now = Date.now();
    if (!this.s.self) {
      this.keep("own", random(32));
      this.keep("born", now);
      // The last of them, so that one that stopped half way begins again.
      this.keep("self", random(16));
    }
    this.sweepDaily(now);
    // Where the clock cannot be set, it is tried again the next time this wakes,
    // and until then everything else goes on.
    ctx.blockConcurrencyWhile(() => this.wind(now).catch(() => {}));
  }

  // load reads what is remembered from the disk, at the start and after
  // something failed half way. While that fails as well, nothing is known.
  load() {
    this.s = null;
    const s = Object.fromEntries(this.rows("SELECT k, v FROM set_").map(({ k, v }) => [k, JSON.parse(v)]));
    const newest = (table) => this.rows(`SELECT max(n) n FROM ${table}`)[0].n ?? 0;
    this.changed = newest("book"); // the calendar as it is now
    this.n = Math.max(this.changed, newest("slip"), newest("gone"), s.safe?.at(-1)[1] ?? 0);
    this.busy = null;
    this.counted = null;
    this.s = s;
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

  // keep remembers something under a name, on the disk first: what could not be
  // written there is not known here either.
  keep(k, v) {
    if (this.s[k] === v) return;
    this.rows("INSERT INTO set_(k, v) VALUES(?, ?) ON CONFLICT(k) DO UPDATE SET v = excluded.v", k, JSON.stringify(v));
    this.s[k] = v;
  }

  // within does all of something or nothing of it. What is looked at and what
  // is written belong together, so nothing in it may wait: two people would
  // otherwise both be told that a time is free.
  within(work) {
    try {
      return this.ctx.storage.transactionSync(work);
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
    if (!this.s) this.load();
    const { pathname, searchParams } = new URL(request.url), now = Date.now();
    const posted = request.method === "POST";
    if (posted && pathname === "/pc") return this.pc(request, now);
    if (request.method === "GET" && pathname.startsWith("/1/calendar/")) return this.calendar(pathname.slice(12), now);

    const origin = request.headers.get("origin"), { offer } = this.s;
    if (offer && !offer.origins.includes(origin)) return say({ no: "origin" });
    if (!offer) return say({ no: "closed" }, origin);
    if (request.method === "GET" && pathname === "/1/free") return say(this.free(searchParams, now), origin);
    if (!posted || !ASKS.has(pathname)) return say({ no: "gone" }, origin);
    const question = cut(new Uint8Array(await request.arrayBuffer()), MOST_LINE);
    if (!question) return say({ no: "words" }, origin);
    return say(await this[ASKS.get(pathname)](...question, now, request.headers.get("x-quilzo-place")), origin);
  }

  // ---- What the pages ask

  async hello(asked, _, now) {
    if (asked.count === true) this.count(asked, now);
    if (this.shut(now)) return { no: "closed" };
    const { hours } = this.s;
    return {
      stamp: await this.stamp(Math.floor(now / SECOND)),
      closed: hours?.closed ?? [], paused: !!hours?.paused, away: this.away(now),
    };
  }

  // count adds one visit, at once: the letterbox sleeps after some seconds and
  // forgets what it has not written. It keeps totals of the shop's day and no
  // mark of who it was. How many it counts is limited by the day in Greenwich.
  count(asked, now) {
    const day = this.day(now), utc = isoDay(now), { offer } = this.s;
    if (this.counted?.day !== day || this.counted.utc !== utc) {
      const counted = { day, utc, views: 0, page: new Set(), from: new Set(), code: new Set() };
      for (const { what, name, c } of this.rows("SELECT what, name, c FROM seen WHERE day = ?", day)) {
        counted[what]?.add(name);
        if (what === "page") counted.views += c;
      }
      counted.views -= this.less(day, utc, counted.views);
      this.counted = counted;
    }
    const { counted } = this;
    if (counted.views >= offer.views) return;
    this.within(() => {
      const one = (what, name) => {
        if (!counted[what].has(name) && counted[what].size >= NAMES[what]) name = OTHER[what];
        counted[what].add(name);
        this.rows("INSERT INTO seen(day, what, name, c) VALUES(?, ?, ?, 1) ON CONFLICT DO UPDATE SET c = c + 1", day, what, name);
      };
      one("page", offer.pages.includes(asked.page) ? asked.page : OTHER.page);
      if (offer.codes.includes(asked.code)) one("code", asked.code);
      if (asked.first === true) one("from", isHost(asked.from) ? asked.from : "");
      counted.views++;
    });
  }

  // less is what the visits of the shop's day have to be made less by, to be
  // those since midnight in Greenwich: what there was by then. It is below zero
  // once the shop's day has changed, by what was counted before that.
  less(day, utc, views) {
    const was = this.s.visits;
    if (was?.utc !== utc) this.keep("visits", { utc, day, less: views });
    else if (was.day !== day) this.keep("visits", { utc, day, less: views - (this.viewed(was.day) - was.less) });
    return this.s.visits.less;
  }

  viewed(day) {
    return this.rows("SELECT sum(c) c FROM seen WHERE day = ? AND what = 'page'", day)[0].c ?? 0;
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
    if (typeof stamp !== "string") return "stamp";
    const unix = Number(stamp.split(".")[0]), age = Math.floor(now / SECOND) - unix;
    if (!Number.isInteger(unix) || (await this.stamp(unix)) !== stamp) return "stamp";
    return age < 2 ? "soon" : age > 86400 ? "old" : "";
  }

  // sender is a mark for where something came from, good for a day. The next day
  // has another key and this one is thrown away, so nobody can tell afterwards
  // that yesterday's and today's are the same place.
  async sender(place, day) {
    if (this.s.daykey?.day !== day) this.keep("daykey", { day, key: random(32) });
    return hex((await hmac(this.s.daykey.key, place)).subarray(0, 12));
  }

  sent(day, who, kind) {
    return this.rows("SELECT c FROM src WHERE day = ? AND who = ? AND kind = ?", day, who, kind)[0]?.c ?? 0;
  }

  // over says whether one more is too much: from one place, or of all.
  over(kind, day, who) {
    const { each, many, all } = LIMITS[kind], today = this.sent(day, "*", kind);
    if (this.sent(day, who, kind) >= (today >= many ? 1 : each)) return "many";
    return today >= all || !this.room() ? "full" : "";
  }

  // room makes some. What is on the computer already is here only to be safe,
  // and goes before anybody new is sent away.
  room() {
    if (this.sql.databaseSize > MOST_KEPT) this.forget(this.safe());
    return this.sql.databaseSize <= MOST_KEPT;
  }

  take(kind, day, who, row) {
    this.add("slip", row);
    for (const w of ["*", who]) {
      this.rows("INSERT INTO src(day, who, kind, c) VALUES(?, ?, ?, 1) ON CONFLICT DO UPDATE SET c = c + 1", day, w, kind);
    }
  }

  async put(asked, sealed, now, place) {
    const { id, name, ver, key } = asked;
    if (!isId(id) || !isKey(key) || !SIZES.has(sealed.length)) return { no: "size" };
    const stale = await this.stale(asked.stamp, now), day = isoDay(now), who = await this.sender(place, day);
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
      const kind = name === TEST ? "test" : "form", over = this.over(kind, day, who);
      if (over) return { no: over };
      this.take(kind, day, who, { n: this.next(), id, kind: "form", name, ver, key, at: now, box: sealed });
      return { ok: true };
    });
  }

  // standing is every booking that stands. It is kept in memory, and written
  // down in one piece: read one by one each time the letterbox wakes, a full
  // calendar would use up the day's free reading.
  standing(now) {
    for (const known of [this.busy, this.s.busy]) if (known?.n === this.changed) return known;
    this.busy = { n: this.changed, list: this.rows(
      "SELECT start, until, blocked FROM book WHERE until > ? AND gone IS NULL", Math.floor(now / SECOND)) };
    if (this.busy.list.length > FEW) this.remember();
    return this.busy;
  }

  // remember writes that down. It only saves reading, so the free times are
  // given out also where it cannot be written.
  remember() {
    try {
      this.keep("busy", this.busy);
    } catch {
      // It is read one by one the next time.
    }
  }

  free(asked, now) {
    const { offer, hours } = this.s, service = named(offer.services, asked.get("s"));
    if (!service || !hours) return { no: "gone" };
    if (this.shut(now)) return { no: "closed" };
    if (hours.paused) return { no: "paused" };
    const standing = this.standing(now);
    if (this.s.busy?.n !== standing.n) this.remember();
    return { zone: hours.zone, ahead: hours.ahead, ...shown(hours, service, standing.list, now / SECOND, asked.get("from") ?? "") };
  }

  async book(asked, sealed, now, place) {
    const { id, service: name, start, code, key } = asked;
    if (!isId(id) || !isHash(code) || !Number.isSafeInteger(start) || !isKey(key)) return { no: "size" };
    if (!SIZES.has(sealed.length) || sealed.length > MOST_BOOKING) return { no: "size" };
    const stale = await this.stale(asked.stamp, now), day = isoDay(now), who = await this.sender(place, day);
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
      const standing = this.standing(now);
      if (!offered(hours, service, standing.list, now / SECOND, start)) return { no: "taken" };
      const over = this.over("book", day, who);
      if (over) return { no: over };
      const n = this.next(), until = start + (service.minutes + service.buffer) * 60;
      const number = isoDay(start * SECOND).replaceAll("-", "") + "-" + random(6);
      this.take("book", day, who, { n, id, kind: "book", name, ver: "", key, start, code, number, at: now, box: sealed });
      this.add("book", { number, id, n, service: name, start, minutes: service.minutes, until, code, blocked: 0, own: 0 });
      this.changed = n;
      this.busy = { n, list: [...standing.list, { start, until, blocked: 0 }] };
      return this.told(this.booking(number), now);
    });
  }

  booking(number) {
    return this.rows(`SELECT ${BOOK} FROM book WHERE number = ?`, number)[0];
  }

  // told is a booking as whoever made it may see it, in the words of the shop's
  // own clock: the visitor's device may keep another one.
  told({ number, service, start, minutes, gone }, now) {
    const { offer, hours } = this.s, day = hours?.days[dayOf(hours.days, start)];
    return {
      ok: true, number, service, start, minutes,
      state: gone ? "cancelled" : start * SECOND <= now ? "past" : "booked",
      title: named(offer.services, service)?.title || service,
      when: day ? `${day[1]} at ${label(wallAt(day, start))}` : "", zone: hours?.zone ?? "",
    };
  }

  // theirs is the booking of whoever holds its private code.
  async theirs({ number, code }) {
    if (!isNumber(number) || typeof code !== "string") return null;
    const hash = await sha256(utf8("quilzo booking " + code)), row = this.booking(number);
    return row && !row.own && row.code === hash ? row : null;
  }

  async mine(asked, _, now) {
    const row = await this.theirs(asked);
    return row ? this.told(row, now) : { no: "booking" };
  }

  async cancel(asked, _, now) {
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

  undo(number, by, now) {
    this.changed = this.next();
    this.rows("UPDATE book SET gone = ?, by = ?, n = ? WHERE number = ?", now, by, this.changed, number);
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
      const title = b.blocked ? "Not free" : named(offer?.services ?? {}, b.service)?.title || b.service;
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
    if (!(await signed(this.env, time, sign, body))) return say({ no: "sign", now });
    // One question is taken once, so each has a later time than the last that
    // changed something. Where that is ahead by more than any could have been,
    // the clock here was wrong, and waiting for it to come again would shut the
    // owner out.
    const ahead = 60 * SECOND, newest = this.s.last ?? 0, last = newest > now + ahead ? 0 : newest;
    if (!(Math.abs(Number(time) - now) <= ahead && Number(time) > last)) return say({ no: "time", now, last });
    const question = cut(body);
    if (!question) return say({ no: "words" });
    this.sweepDaily(now);
    const [asked, sealed] = question, wrote = this.wrote;
    const older = this.within(() => {
      const left = this.obey(asked, sealed, now);
      if (left && this.wrote > wrote) this.keep("last", Number(time));
      return left;
    });
    return older ? this.tell(asked, older, now) : say({ no: "words" });
  }

  // obey does what the computer says, and answers with the parts that were
  // older than what is here. It answers null, and has done nothing, for a
  // question that makes no sense: a booking left out in silence would be a time
  // given away twice.
  obey(asked, sealed, now) {
    const own = asked.own ?? [], erase = asked.erase ?? [], older = [];
    if (own.length > 200 || erase.length > 500 || !own.every(isOwn) || !erase.every((x) => isId(x) || isNumber(x))) return null;
    if (own.reduce((sum, { len }) => sum + (len ?? 0), 0) !== sealed.length) return null;

    const day = Math.floor(now / DAY);
    if (Math.floor((this.s.heard ?? 0) / DAY) !== day) this.keep("heard", now);
    const { offer, hours } = asked;
    const newer = (k) => (asked[k].rev >= (this.s[k]?.rev ?? 0) ? true : (older.push(k), false));
    if (offer && newer("offer")) {
      const forms = Object.entries(offer.forms ?? {}).map(([name, form]) => [name, { ...form, ver: form.ver ?? [] }]);
      this.keep("offer", { views: 0, ...offer, origins: offer.origins ?? [], forms: Object.fromEntries(forms),
        services: offer.services ?? {}, pages: offer.pages ?? [], codes: offer.codes ?? [] });
    }
    if (hours && newer("hours")) this.keep("hours", { ...hours, closed: hours.closed ?? [], days: hours.days ?? [] });

    let at = 0;
    for (const x of own) this.write(x, sealed.subarray(at, (at += x.len ?? 0)), now);
    for (const x of erase) {
      // Written down also when it is gone already: an old copy opened later has
      // to forget it too.
      const id = isNumber(x) ? this.booking(x)?.id ?? x : x;
      this.rows("DELETE FROM slip WHERE id = ?", id);
      this.add("gone", { n: this.next(), id });
    }
    if (typeof asked.shut === "boolean" && asked.shut !== !!this.s.shut) this.keep("shut", asked.shut);
    this.fetched(this.since(asked, now), now);
    if (asked.seenbefore) this.unsee(String(asked.seenbefore));
    return older;
  }

  // unsee deletes the visits of the days before one. Those of today stay counted
  // for the limit.
  unsee(before) {
    const { visits } = this.s, gone = visits && visits.day < before ? this.viewed(visits.day) : 0;
    if (gone) this.keep("visits", { ...visits, less: visits.less - gone });
    this.rows("DELETE FROM seen WHERE day < ?", before);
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
    // What comes in from now on has a higher number, also when the clock here
    // goes back, or nobody would ever ask for it.
    this.n = Math.max(this.n, n);
    const list = [...(this.s.safe ?? [])];
    if (list.length > 1 && now - list.at(-2)[0] < HOUR) list.pop();
    this.keep("safe", [...list, [now, n]]);
  }

  // tell is everything newer than since, in the order it came: letters,
  // bookings that changed, and what was erased. It stops before the answer gets
  // too long, and the computer asks again from there.
  tell(asked, older, now) {
    const since = this.since(asked, now), { s } = this;
    const most = asked.max > 0 ? Math.min(asked.max, MOST_TOLD) : MOST_TOLD;
    const list = (table, columns) => {
      const cursor = this.sql.exec(`SELECT ${columns} FROM ${table} WHERE n > ? ORDER BY n`, since);
      return { cursor, head: cursor.next().value };
    };
    // A letter and its booking have the same number, and the letter is first.
    const slips = list("slip", SLIP), books = list("book", BOOK), gone = list("gone", "n, id"), all = [slips, books, gone];
    const letters = [], sealed = [], booked = new Map(), erased = [];
    const seen = asked.seenfrom ? this.counts(String(asked.seenfrom)) : [];
    // What was counted takes its rows from the same allowance, up to most of it.
    let size = 0, rows = Math.min(seen.length, MOST_ROWS - 50), last = since, more = false;
    for (;;) {
      const from = all.filter((l) => l.head).reduce((a, b) => (a && a.head.n <= b.head.n ? a : b), null);
      if (!from) break;
      const row = from.head;
      if (rows >= MOST_ROWS || (from === slips && letters.length && size + row.box.byteLength > most)) {
        more = true;
        break;
      }
      rows++;
      if (from === slips) {
        const { box, ...letter } = row;
        size += box.byteLength;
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
      else erased.push(row.id);
      last = row.n;
      from.head = from.cursor.next().value;
    }
    if (!more) last = Math.max(this.n, since);
    const line = {
      v: 2, now, self: s.self, born: s.born, size: this.sql.databaseSize, last, more, safe: this.safe(),
      old: older, swept: s.swept ?? 0, late: s.late ?? 0, offer: s.offer?.rev ?? 0, hours: s.hours?.rev ?? 0,
      setup: (asked.want ?? []).includes("setup") ? s.hours?.setup ?? "" : "",
      // One that was changed after this answer's last comes again in its turn.
      letters, books: [...booked.values()].map((b) => ({ ...b, n: Math.min(b.n, last) })), erased,
      seen,
    };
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
    this.sweep(now);
    await this.wind(now, true);
  }

  // wind sets the clock that calls alarm. One that failed too often is not
  // called again by itself, so it is looked at every time the letterbox wakes.
  async wind(now, anew = false) {
    const set = await this.ctx.storage.getAlarm();
    if (!anew && set !== null && set > now - HOUR && set <= now + DAY) return;
    const due = Math.min((this.s.safe?.[0]?.[0] ?? now) + KEPT, (this.s.tidied ?? now) + DAY);
    await this.ctx.storage.setAlarm(Math.max(now + HOUR, Math.min(now + DAY, due)));
  }

  // sweepDaily sweeps when a day went by without it, for an alarm that never
  // came.
  sweepDaily(now) {
    if (Math.abs(now - (this.s.tidied ?? 0)) >= DAY) this.sweep(now);
  }

  // sweep deletes what is over. A letterbox that cannot tidy up still has to
  // take letters, so a fault here stops nothing: it is tried again the next time
  // the letterbox wakes.
  sweep(now) {
    try {
      this.within(() => {
        // Letters stay for a while after they were fetched: if the computer
        // breaks that day, they can be fetched once more.
        const safe = this.s.safe ?? [], due = safe.findLastIndex(([when]) => when <= now - KEPT);
        const more = due >= 0 && this.forget(safe[due][1]);
        if (due >= 0 && !more) this.keep("safe", due === safe.length - 1 ? [[now, safe[due][1]]] : safe.slice(due + 1));
        // And those that nobody came for, but never before the appointment.
        const old = now - UNREAD, seconds = now / SECOND, unread = "FROM slip WHERE n > ? AND n <= ? AND (start IS NULL OR start < ?)";
        const late = this.oldest(unread, this.safe(), old, seconds);
        if (late.c) {
          this.rows(`DELETE ${unread}`, this.safe(), late.n, seconds);
          this.keep("late", (this.s.late ?? 0) + late.c);
        }
        // A booking stays at least as long as its letter, which does not say
        // on its own what became of the time.
        this.rows(`DELETE FROM book WHERE until < ? AND (n <= ? OR until < ?)
          AND NOT EXISTS (SELECT 1 FROM slip WHERE slip.id = book.id)`, seconds - KEPT / SECOND, this.safe(), seconds - UNREAD / SECOND);
        this.rows("DELETE FROM gone WHERE n <= ?", old);
        // The marks of who sent how much count for one day, and go at the first
        // tidying after it: within two days of what somebody sent.
        const today = isoDay(now);
        this.rows("DELETE FROM src WHERE day <> ?", today);
        if (this.s.daykey && this.s.daykey.day !== today) this.keep("daykey", null);
        this.rows("DELETE FROM seen WHERE day < ?", isoDay(old));
        this.keep("tidied", more || late.c === MOST_TIDIED ? now - DAY + HOUR : now);
      });
    } catch {
      // within has put back what was there.
    }
  }

  // oldest is how many letters of some go at once, the oldest first, and the
  // number of the last of them.
  oldest(some, ...values) {
    return this.rows(`SELECT count(*) c, max(n) n FROM (SELECT n ${some} ORDER BY n LIMIT ?)`, ...values, MOST_TIDIED)[0];
  }

  // forget deletes letters up to n, and remembers how far that went, so that an
  // old copy can say what is in neither place. It says whether there are more.
  forget(n) {
    const gone = this.oldest("FROM slip WHERE n <= ?", n);
    if (!gone.c) return false;
    this.rows("DELETE FROM slip WHERE n <= ?", gone.n);
    this.keep("swept", gone.n);
    return gone.c === MOST_TIDIED;
  }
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
    const bytes = letter < "\x80" ? 1 : utf8(letter).length;
    if (size + bytes > 75) {
      out += "\r\n ";
      size = 1;
    }
    out += letter;
    size += bytes;
  }
  return out;
}
