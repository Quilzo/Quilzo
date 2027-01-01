// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Starts a letterbox in Cloudflare's own runtime on this computer, and asks it
// what a page and the owner's computer ask. QZ_WORKERD says where the runtime
// is.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { createHash, generateKeyPairSync, randomBytes, sign } from "node:crypto";
import { copyFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

export const WORKERD = process.env.QZ_WORKERD;
export const needsRuntime = WORKERD ? {} : { skip: "QZ_WORKERD does not say where Cloudflare's runtime is" };

export const SHOP = "https://shop.example.workers.dev", APP = "0123456789abcdef01234567";
export const SECOND = 1000, HOUR = 3600 * SECOND, DAY = 24 * HOUR;
export const SECRET = "A".repeat(43);
// Every letterbox here begins on a Monday at six in the morning in Kathmandu.
// So a test says the same whenever it runs, and since that is years ahead, no
// alarm rings by itself.
const MORNING = Date.parse("2035-01-08T00:15:00Z");
export const sha = (text) => createHash("sha256").update(text).digest("hex");
// newKey is what the owner's computer signs with, and publicOf the half of it
// that the letterbox checks with.
export const newKey = () => ({ p384: generateKeyPairSync("ec", { namedCurve: "secp384r1" }), mldsa: generateKeyPairSync("ml-dsa-87") });
const publicOf = ({ p384, mldsa }) => Buffer.concat([p384.publicKey.export({ type: "spki", format: "der" }).subarray(-97),
  mldsa.publicKey.export({ type: "spki", format: "der" }).subarray(-2592)]).toString("base64");
const signWith = ({ p384, mldsa }, words) => Buffer.concat([sign("sha384", words, { key: p384.privateKey, dsaEncoding: "ieee-p1363" }),
  sign(null, words, { key: mldsa.privateKey, context: Buffer.from("quilzo pc 2") })]).toString("base64");
export const newId = () => randomBytes(16).toString("hex");
// junk is as long as a locked letter and opens with no key.
export const junk = (size = 1024) => randomBytes(size + 1686);

// kathmandu is a shop that is open from nine to five every day, as the computer
// sends it: one clock that never changes, 5 hours and 45 minutes ahead.
export function kathmandu(now, { from = -1, to = 200, open = [[540, 1020]] } = {}) {
  const ahead = 20700, midnight = Math.floor((now / 1000 + ahead) / 86400) * 86400 - ahead, days = [];
  for (let i = from; i <= to; i++) {
    const unix = midnight + i * 86400, date = new Date((unix + ahead) * 1000);
    const words = new Intl.DateTimeFormat("en-GB", { weekday: "long", day: "numeric", month: "long", timeZone: "UTC" })
      .format(date).replace(",", "");
    days.push([date.toISOString().slice(0, 10), words, open, [[unix, 0, 1440, 1]]]);
  }
  return days;
}

export const offerOf = (more = {}) => ({
  rev: 1, set: "b1", origins: [SHOP],
  forms: { contact: { ver: ["a".repeat(16), "b".repeat(16)], max: 16384 }, long: { ver: ["c".repeat(16)], max: 65536 }, "-test": { ver: ["0"], max: 1024 } },
  services: { cut: { title: "Haircut, short", minutes: 45, buffer: 15 }, talk: { title: "Talk", minutes: 30, buffer: 0 } },
  pages: ["/", "/menu", "/contact"], codes: ["poster"], views: 6000, ...more,
});
export const hoursOf = (now, more = {}) => ({
  rev: 1, zone: "Kathmandu time", notice: 24, ahead: 60, atonce: 1, paused: false, closed: [],
  feed: sha("quilzo booking feed " + SECRET), setup: '{"zone":"Asia/Kathmandu"}', days: kathmandu(now), ...more,
});

// What is put there: PLAIN for a web app with forms and bookings, and WHOLE for
// one that has more online (parts.js).
export const PLAIN = ["box.js", "sign.js", "times.js"];
export const WHOLE = [...PLAIN, "parts.js", "people.js", "shelves.js", "judge.js", "doors.js", "text.js", "letters.js", "ask.js",
  "money.js", "bell.js", "later.js"];

// Box is one letterbox with its own folder and its own clock. It has every part
// where a test does not say plain, and beside them part, the name of a file
// next to the tests.
export class Box {
  static async start(t, { ahead = 0, offer = {}, hours = {}, empty = false, plain = false, part = "" } = {}) {
    const box = new Box(plain, part);
    box.ahead += ahead;
    t.after(() => box.end());
    await box.up();
    if (!empty) {
      const got = await box.pc({ offer: offerOf(offer), hours: hoursOf(box.now(), hours) });
      if (got.status !== 200) throw new Error("the letterbox did not take the offer: " + JSON.stringify(got));
    }
    return box;
  }

  constructor(plain = false, part = "") {
    this.ahead = MORNING - Date.now(); // how far its clock is moved, in milliseconds
    this.lastTime = 0;
    this.places = 0;
    this.dir = mkdtempSync(join(tmpdir(), "qz-box-"));
    this.key = newKey();
    mkdirSync(join(this.dir, "disk"));
    this.have(plain, part);
  }

  // have writes what the runtime is given: the program, and what it is told.
  have(plain, part) {
    const files = [...(plain ? PLAIN : WHOLE)];
    for (const file of files) copyFileSync(new URL("../" + file, import.meta.url), join(this.dir, file));
    for (const file of ["hook.js", ...(part ? [part] : [])]) copyFileSync(new URL(file, import.meta.url), join(this.dir, file));
    writeFileSync(join(this.dir, "main.js"), part ? `import front, { Letterbox as Whole } from "./parts.js";
import { part } from "./${part}";
export class Letterbox extends Whole { static parts = [...Whole.parts, part]; }
export default front;
` : `export { default, Letterbox } from "./${plain ? "box" : "parts"}.js";
`);
    files.unshift("hook.js", "main.js", ...(part ? [part] : []));
    writeFileSync(join(this.dir, "box.capnp"), `using Workerd = import "/workerd/workerd.capnp";
const config :Workerd.Config = (
  services = [(name = "box", worker = .box), (name = "disk", disk = (path = "${join(this.dir, "disk")}", writable = true))],
  sockets = [(name = "http", address = "127.0.0.1:0", http = (forwardedProtoHeader = "x-forwarded-proto"), service = "box")]);
const box :Workerd.Worker = (compatibilityDate = "2026-12-01", compatibilityFlags = ["webcrypto_modern_algorithms"],
  modules = [${files.map((m) => `(name = "${m}", esModule = embed "${m}")`).join(", ")}],
  bindings = [(name = "BOX", durableObjectNamespace = "Letterbox"), (name = "APP", text = "${APP}"),
    (name = "PC", text = "${publicOf(this.key)}"), (name = "PLACE", text = "")],
  durableObjectNamespaces = [(className = "Letterbox", uniqueKey = "letterbox", enableSql = true)],
  durableObjectStorage = (localDisk = "disk"));
`);
  }

  // grow puts the whole program in the place of the plain one.
  async grow() {
    await this.kill();
    this.have(false, "");
    await this.up();
  }

  now() {
    return Date.now() + this.ahead;
  }

  // up starts the runtime, and waits until it says at which port it listens.
  async up() {
    this.run = spawn(WORKERD, ["serve", "--control-fd=3", join(this.dir, "box.capnp")], { stdio: ["ignore", "ignore", "pipe", "pipe"] });
    this.said = "";
    this.run.stderr.on("data", (b) => (this.said += b));
    const port = await new Promise((resolve, reject) => {
      let heard = "";
      this.run.stdio[3].on("data", (b) => {
        heard += b;
        const line = heard.split("\n").find((l) => l.includes('"listen"'));
        if (line) resolve(JSON.parse(line).port);
      });
      this.run.on("exit", () => reject(new Error("the runtime did not start: " + this.said)));
      this.run.on("error", reject);
    });
    this.at = "http://127.0.0.1:" + port;
  }

  // kill ends it as a power cut does.
  async kill() {
    if (this.run.exitCode !== null || this.run.signalCode) return;
    const over = new Promise((resolve) => this.run.on("exit", resolve));
    this.run.kill("SIGKILL");
    await over;
  }

  async end() {
    await this.kill();
    rmSync(this.dir, { recursive: true, force: true });
  }

  // place is another house each time.
  place() {
    const n = ++this.places;
    return `10.${n >> 16}.${(n >> 8) & 255}.${n & 255}`;
  }

  async ask(path, { method = "GET", body, headers = {}, origin = SHOP, from = this.place(), proto = "https" } = {}) {
    const all = { "x-forwarded-proto": proto, "x-test-ahead": String(this.ahead), ...headers };
    if (origin) all.origin = origin;
    if (from) all["cf-connecting-ip"] = from;
    return fetch(this.at + path, { method, body, headers: all });
  }

  // post asks as a page does, and answers with the status beside what it said.
  async post(path, line, sealed = new Uint8Array(0), more = {}) {
    const body = Buffer.concat([Buffer.from(typeof line === "string" ? line : JSON.stringify(line) + "\n"), sealed]);
    return read(await this.ask(path, { method: "POST", body, ...more }));
  }

  async get(path, more) {
    return read(await this.ask(path, more));
  }

  // stamp is one that is old enough to send something with.
  async stamp() {
    const { stamp } = await this.post("/1/hello", { count: false });
    this.ahead += 3 * SECOND;
    return stamp;
  }

  put(more = {}, sealed = junk(), ask) {
    return this.post("/1/put", { name: "contact", ver: "a".repeat(16), id: newId(), key: 1, stamp: this.held, ...more }, sealed, ask);
  }

  book(start, more = {}, sealed = junk(), ask) {
    const line = { service: "cut", start, id: newId(), code: sha("quilzo booking code"), key: 1, stamp: this.held, ...more };
    return this.post("/1/book", line, sealed, ask);
  }

  // crowded has so many of a kind sent already today, by nobody in particular.
  // Until some were, one place may send more.
  async crowded(kind = "form", many = 200) {
    const [{ day }] = await this.sql("SELECT max(day) day FROM src WHERE kind = ?", kind);
    await this.sql("INSERT INTO src VALUES(?, '*', ?, ?) ON CONFLICT DO UPDATE SET c = excluded.c", day, kind, many);
  }

  // ready has a stamp in the hand for put and book.
  async ready() {
    this.held = await this.stamp();
    return this;
  }

  // times is every time that is free, from one page of days to the next.
  async times(service = "cut") {
    const all = [];
    let from = "";
    do {
      const got = await this.get(`/1/free?s=${service}&from=${from}`);
      all.push(...got.days.flatMap((d) => d.times.map(([at]) => at)));
      from = got.next;
    } while (from);
    return all;
  }

  // pc asks as the owner's computer does, signed with its key.
  async pc(asked = {}, sealed = [], { skew = 0, key = this.key, change = (b) => b, app = APP, time, odd } = {}) {
    const body = Buffer.concat([Buffer.from(JSON.stringify({ v: 1, ...asked }) + "\n"), ...sealed]);
    time ??= this.lastTime = Math.max(this.now() + skew, this.lastTime + 1);
    const sent = { time: String(time), sign: signWith(key, Buffer.from(["quilzo pc 2", app, time, sha(body)].join("\n"))) };
    const answer = await this.ask("/pc", { method: "POST", origin: null, body: change(body),
      headers: { "x-quilzo-time": sent.time, "x-quilzo-sign": sent.sign } });
    const all = Buffer.from(await answer.arrayBuffer()), end = all.indexOf(10);
    const got = JSON.parse(end < 0 ? all : all.subarray(0, end));
    let at = end + 1;
    for (const letter of got.letters ?? []) letter.sealed = all.subarray(at, (at += letter.len));
    got.extra = (got.bytes ?? []).map((n) => all.subarray(at, (at += n)));
    if (answer.status === 200 && !odd) fits({ ...got, rest: all.length - at }, asked.since ?? 0);
    return { ...got, status: answer.status, headers: answer.headers, ...counted(answer) };
  }

  // fetch fetches everything newer than since, in as many rounds as it takes.
  async fetch(since = 0, more = {}) {
    const all = { letters: [], books: [], erased: [], rounds: 0, most: 0 };
    for (let go = true; go;) {
      const got = await this.pc({ since, ...more });
      for (const k of ["letters", "books", "erased"]) all[k].push(...got[k]);
      all.rounds++;
      all.most = Math.max(all.most, got.read);
      since = all.last = got.last;
      go = got.more;
    }
    return all;
  }

  test(what, asked = {}) {
    return this.ask("/test/" + what, { method: "POST", body: JSON.stringify(asked) }).then((r) => r.json());
  }

  sql(sql, ...values) {
    return this.test("sql", { sql, values });
  }

  // sleep has it forget what is in its memory, as it does after some seconds
  // in which nobody asks.
  async sleep() {
    await this.test("sleep").catch(() => {});
  }
}

// fits holds every answer to what the computer takes (internal/letterbox/
// wire.go). One that it refuses would keep it from ever fetching again.
function fits(got, since) {
  const is = (yes, what) => assert.ok(yes, "the computer would refuse this answer: " + what);
  const number = /^\d{8}-[0-9a-f]{12}$/, id = /^[0-9a-f]{32}$/, hash = /^[0-9a-f]{64}$/, service = /^[a-z][a-z0-9-]{0,39}$/;
  const thing = /^[a-z0-9][a-z0-9-]{0,63}$/;
  const isBooking = (b) => number.test(b.number) && b.number.startsWith(new Date(b.start * 1000).toISOString().slice(0, 10).replaceAll("-", ""));
  is(got.v === 2 && id.test(got.self) && got.rest === 0 && (!got.more || got.last > since), "its head");
  is(got.letters.length <= 1000 && got.books.length <= 500 && (got.seen?.length ?? 0) <= 60000, "its length");
  is(got.letters.length < 2 || got.letters.reduce((n, l) => n + l.len, 0) <= 262144, "its size");
  const books = new Map(got.books.map((b) => [b.number, b]));
  is(books.size === got.books.length, "a booking that comes twice");
  for (const b of got.books) {
    is(isBooking(b) && id.test(b.id) && b.n > 0 && b.n <= got.last && b.minutes > 0 && b.until >= b.start + b.minutes * 60, "a booking");
    is([null, "", "visitor", "site", "unpaid"].includes(b.by) && (service.test(b.service) || (b.blocked && !b.service)), "a booking's words");
    is(hash.test(b.code) || (b.own && !b.code), "a booking's code");
  }
  let before = since;
  for (const l of got.letters) {
    is(l.n > before && l.n <= got.last && id.test(l.id) && Math.log2(l.len - 1686) % 1 === 0, "a letter");
    before = l.n;
    if (l.kind === "form") is(!l.start && !l.code && !l.number, "a letter of a form");
    else {
      const b = books.get(l.number);
      is(isBooking(l) && !l.ver && hash.test(l.code) === (l.kind === "book"), "a letter of a booking");
      is(b && b.id === l.id && b.start === l.start && b.service === l.name, "its booking is not with it");
    }
  }
  is(got.erased.every((x) => thing.test(x)), "what is erased");
  is((got.things ?? []).every((x) => thing.test(x.id) && x.n > since && x.n <= got.last && /^[a-z]{1,16}$/.test(x.kind)), "what a part keeps");
  is(got.seen.every((s) => s.c > 0 && (s.what === "from" ? /^[a-z0-9.-]*$/.test(s.name) : s.name)), "a count");
}

const counted = (answer) => ({ read: Number(answer.headers.get("x-read")), wrote: Number(answer.headers.get("x-wrote")) });

async function read(answer) {
  const text = await answer.text();
  let said = {};
  try {
    said = JSON.parse(text);
  } catch {
    said = { text };
  }
  return { ...said, status: answer.status, headers: answer.headers, ...counted(answer) };
}
