// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// The letterbox of a web app that has more online than forms and bookings. It is
// box.js with everything of this list beside it, and only such a web app is
// given it. All parts go up together; one that is switched off answers "gone",
// for what is switched on stands in the offer.
//
// Each part is a file of its own and gives one function, part(box). What it may
// answer with is written out below (Part), and what it may use of the letterbox
// is rows, add, within, next, keep, s, sent, over, tally, room, most, day, shut,
// stale, marks, see, soon, never, gone, drop, booking, free, undo, stand and
// parts. No part reads or changes a table of another, but for what the other
// gives: parts.people.who(cookie, now), parts.text.find(q, most) and site(),
// parts.bell.ring(topic, now).
//
// Nothing waits between looking and writing: what needs crypto.subtle is worked
// out before, and the rows are read again inside box.within.
import { Letterbox as Bare, front } from "./box.js";
import { part as people } from "./people.js";
import { part as shelves } from "./shelves.js";
import { part as doors } from "./doors.js";
import { part as text } from "./text.js";
import { part as letters } from "./letters.js";
import { part as ask } from "./ask.js";
import { part as money } from "./money.js";
import { part as bell } from "./bell.js";
import { part as later } from "./later.js";

/**
 * @typedef {object} At What is known of a question beside its words.
 * @property {number} now When it came, in milliseconds.
 * @property {string} day The day at the shop, YYYY-MM-DD.
 * @property {string|null} origin The page's address, null for one that is none of ours (only raw sees that).
 * @property {{one: string, wide: string}} from Where it was sent from. It is never written down.
 * @property {{one: string, wide: string}|null} place Marks for that, good for the day, for over and tally. Null in hello.
 * @property {string} cookie What the browser sent, "" from a page that is none of ours.
 * @property {string[]} cookies Put a whole Set-Cookie line here to have it set.
 * @property {object|null} member Who is signed in, as people.who says.
 * @property {boolean} [counted] In hello: this visit was counted.
 *
 * @typedef {object} Part
 * @property {string} name
 * @property {string} [tables] CREATE TABLE IF NOT EXISTS …, each time it wakes.
 * @property {Object<string, {first, loose, each, many, all}>} [limits] As LIMITS in box.js.
 * @property {Object<string, function(object, Uint8Array, At): Promise<object>>} [asks] By address: a line of JSON and
 *   the bytes after it. {no: "…"} is a refusal, {bytes} an answer that is no JSON.
 * @property {Object<string, function(Request, At): Promise<Response>>} [raw] By address: anything else, in any way asked.
 *   The caller may be anybody: look at at.origin.
 * @property {function(object, object, At): (void|Promise<void>)} [hello] (asked, out, at) Adds to the answer of hello.
 * @property {function(string, object, At): (object|void)} [may] ("put"|"book", asked, at) Refuses a letter or a booking with {no}.
 * @property {function(object, string, object, object, At): void} [came] (out, "put"|"book", row, asked, at) One was taken.
 * @property {function(object, object, number): void} [mine] (out, row, now) Adds to a booking as whoever made it sees it.
 * @property {function(number): void} [loose] (now) Before the free times are looked at: lets go what nobody paid for.
 * @property {function(string, string, number): void} [undone] (number, by, now) A booking was taken out of the calendar.
 * @property {function(string, number): void} [erased] (id, now) The computer erased a letter or a booking, by its letter's id.
 * @property {function(object, object=): void} [offered] (offer, before) A new offer was kept.
 * @property {function(object, number): void} [also] (asked, now) Anything else in the computer's question, such as text.
 * @property {Object<string, function(object, Uint8Array, number): object>} [orders] By the order's a: (order, bytes, now).
 *   What it answers goes back in did, {n} or {no} or {no, now}.
 * @property {function(object, number, object): void} [told] (out, now, asked) Adds to the answer to the computer. out.bytes is
 *   a list of bytes that go behind the letters.
 * @property {Object<string, function(string, *, number): (void|function(): Promise<void>)>} [due] By the kind given to
 *   box.soon: (ref, v, now). What it has to wait for, it gives back as a function.
 * @property {function(number, number): void} [sweep] (now, most) Once a day: deletes at most so many lines, with box.drop.
 *
 * All but asks, raw, hello and what due gives back run inside box.within and may not wait. A fault in one undoes what it
 * did and nothing else; only in may it refuses.
 */

// shared are the tables that more than one part keeps something in.
//
//   thing  what the owner's computer hears of when it changes: a member, a
//          record (rec), a total (sum), a page that waits (later), somebody who
//          left the news (left), a payment that fits nothing (paid). n is from
//          next(), new with every change and never one a letter has; at of a
//          record is its first n.
//   size   how much a shelf has: "*" all of it, a member's id their own, and
//          "@VALUE" the places taken on a day. ("bytes", "part") and
//          ("bytes", "fedi") are bytes.
//   code   what opens something once or for a while, by its SHA-256 and never
//          itself: session, add, back, again, invite, own, phone, door.
//   due    what is to be done at a time (box.soon).
export const shared = `
CREATE TABLE IF NOT EXISTS thing(id TEXT PRIMARY KEY, n INTEGER, kind TEXT, shelf TEXT, who TEXT,
  at INTEGER, held INTEGER, v TEXT) WITHOUT ROWID;
CREATE UNIQUE INDEX IF NOT EXISTS thing_n ON thing(n);
CREATE INDEX IF NOT EXISTS thing_shelf ON thing(shelf, at) WHERE shelf IS NOT NULL;
CREATE INDEX IF NOT EXISTS thing_who ON thing(who, shelf, at) WHERE who IS NOT NULL;
CREATE TABLE IF NOT EXISTS size(shelf TEXT, what TEXT, c INTEGER, PRIMARY KEY(shelf, what)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS code(hash TEXT PRIMARY KEY, kind TEXT, who TEXT, until INTEGER, v TEXT) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS code_who ON code(who);
CREATE TABLE IF NOT EXISTS due(kind TEXT, ref TEXT, at INTEGER, v TEXT, PRIMARY KEY(kind, ref)) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS due_at ON due(at);`;

// A piece of a file is 512 KB and its 16 bytes of lock, behind a line of JSON.
const LONGER = { "/1/part": 2048 + 1 + 524288 + 16 };

// sides has a page that is tried in two ways hear which one this house sees
// today. It is worked out from the mark of the day, so nothing is kept in the
// browser and nobody is followed. What is counted is TRIAL.a and TRIAL.b, and
// with .did behind it where the page says that its aim was reached.
const sides = (box) => ({
  name: "sides",
  async hello({ tried, did }, out, { from, day, counted }) {
    const trials = box.s.offer.sides ?? [];
    if (!trials.length) return;
    const { one } = await box.marks(from, day);
    out.side = parseInt(one.slice(-2), 16) % 2 ? "b" : "a";
    if (counted && trials.includes(tried)) box.see("try", `${tried}.${out.side}${did === true ? ".did" : ""}`, day);
  },
});

export class Letterbox extends Bare {
  static parts = [people, shelves, doors, text, letters, ask, money, bell, later, sides];
  static shared = shared;

  // A part may leave a line to a page open (ctx.acceptWebSocket), on which it
  // tells and never listens: who says something there is cut off. The letterbox
  // sleeps meanwhile, and what it has to know of a line stands with the line.
  webSocketMessage(line) {
    line.close(1008, "this line only tells");
  }
}

export default front(LONGER);
