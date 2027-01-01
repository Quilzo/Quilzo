// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// The times the letterbox offers are the ones the calendar on the computer
// offers (internal/booking).
import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";
import { test } from "node:test";
import { free, label, offered, onWall, room, shown, wallAt } from "../times.js";

const unix = (iso) => Date.parse(iso) / 1000;
const cut = { minutes: 45, buffer: 15 }, talk = { minutes: 30, buffer: 0 };
const plainDay = (date, iso, open = [[540, 720]]) => [date, date, open, [[unix(iso), 0, 1440, 1]]];
const hours = (days, more) => ({ notice: 0, ahead: 60, atonce: 1, days, ...more });
const labels = (day) => day.times.map(([, text]) => text);
const all = (h, s, busy, now, from) => [...free(h, s, busy, now, from)];

// The nights the clocks change, as internal/letterbox/hours.go works them out.
const london = [
  plainDay("2027-03-27", "2027-03-27T00:00:00Z"),
  ["2027-03-28", "2027-03-28", [[0, 240]], [[unix("2027-03-28T00:00:00Z"), 0, 60, 1], [unix("2027-03-28T01:00:00Z"), 120, 1320, 1]]],
];
const newYork = [["2027-11-07", "2027-11-07", [[0, 180]],
  [[unix("2027-11-07T04:00:00Z"), 0, 120, 1], [unix("2027-11-07T06:00:00Z"), 60, 60, 0], [unix("2027-11-07T07:00:00Z"), 120, 1320, 1]]]];
const santiago = [
  plainDay("2027-09-04", "2027-09-04T04:00:00Z", [[0, 120]]),
  ["2027-09-05", "2027-09-05", [[0, 120]], [[unix("2027-09-05T04:00:00Z"), 60, 1380, 1]]],
];

test("a clock reads both ways", () => {
  const [, spring] = london;
  assert.equal(wallAt(spring, unix("2027-03-28T00:30:00Z")), 30);
  assert.equal(wallAt(spring, unix("2027-03-28T01:30:00Z")), 150);
  assert.equal(wallAt(spring, unix("2027-03-28T23:00:00Z")), null, "the next day");
  assert.equal(onWall(spring, 90), null, "half past one is skipped");
  assert.equal(onWall(spring, 150), unix("2027-03-28T01:30:00Z"));
  assert.equal(onWall(newYork[0], 90), unix("2027-11-07T05:30:00Z"), "the first of the two");
  assert.equal(label(545), "09:05");
});

test("a time the clocks skip is not offered, and one that comes twice is offered once", () => {
  const [day] = all(hours(london.slice(1)), talk, [], unix("2027-03-28T00:00:00Z"));
  assert.deepEqual(labels(day), ["00:00", "00:30", "02:00", "02:30", "03:00", "03:30"]);
  const h = hours(newYork), now = unix("2027-11-07T04:00:00Z"), [autumn] = all(h, talk, [], now);
  assert.deepEqual(labels(autumn), ["00:00", "00:30", "01:00", "01:30", "02:00", "02:30"]);
  assert.ok(offered(h, talk, [], now, unix("2027-11-07T05:30:00Z")));
  assert.ok(!offered(h, talk, [], now, unix("2027-11-07T06:30:00Z")), "the second half past one");
});

test("a day without a midnight is there once", () => {
  const days = all(hours(santiago), talk, [], unix("2027-09-04T04:00:00Z"));
  assert.deepEqual(days.map((d) => [d.date, labels(d)]),
    [["2027-09-04", ["00:00", "00:30", "01:00", "01:30"]], ["2027-09-05", ["01:00", "01:30"]]]);
});

test("what is booked or blocked is left out, and the next time follows it", () => {
  const day = plainDay("2027-01-05", "2027-01-04T18:15:00Z", [[540, 900]]), at = (m) => onWall(day, m), now = at(0);
  const book = (from, to, blocked = 0) => ({ start: at(from), until: at(to), blocked });
  const times = (busy, more) => labels(all(hours([day], more), cut, busy, now)[0]);
  assert.deepEqual(times([]), ["09:00", "10:00", "11:00", "12:00", "13:00", "14:00"]);
  // One that ends at 09:17 lets the next begin at the next five minutes.
  assert.deepEqual(times([book(540, 557)]), ["09:20", "10:20", "11:20", "12:20", "13:20"]);
  const two = { atonce: 2 };
  assert.deepEqual(times([book(540, 600)], two), ["09:00", "10:00", "11:00", "12:00", "13:00", "14:00"]);
  assert.deepEqual(times([book(540, 600), book(540, 600)], two), ["10:00", "11:00", "12:00", "13:00", "14:00"]);
  assert.deepEqual(times([book(540, 660, 1)], two), ["11:00", "12:00", "13:00", "14:00"], "blocked is for everybody");
  // Two that are in the way, and never at once.
  assert.deepEqual(room([book(540, 560), book(580, 600)], at(540), at(600), 2), [true, at(560)]);
  assert.deepEqual(room([], at(540), at(600), 0), [true, 0]);
  assert.deepEqual(all(hours([day]), cut, [{ start: now, until: now + 86400, blocked: 1 }], now), [], "the whole day");
});

test("the notice and the end of what is booked ahead hold", () => {
  const days = [0, 1, 2, 3].map((i) => plainDay("2027-01-0" + (5 + i), `2027-01-0${4 + i}T18:15:00Z`));
  const now = onWall(days[0], 600), h = hours(days, { notice: 24, ahead: 2 });
  assert.deepEqual(all(h, cut, [], now).map((d) => [d.date, labels(d)]),
    [["2027-01-06", ["10:00", "11:00"]], ["2027-01-07", ["09:00", "10:00", "11:00"]]]);
  const can = (day, minutes) => offered(h, cut, [], now, onWall(days[day], minutes));
  assert.ok(can(1, 600));
  assert.ok(!can(1, 595), "sooner than the notice");
  assert.ok(can(2, 675), "the last that ends by noon");
  assert.ok(!can(2, 680), "past closing");
  assert.ok(!can(2, 535), "before it opens");
  assert.ok(!can(3, 600), "further ahead than is booked");
  assert.ok(!can(0, 540), "over");
  assert.ok(!offered(h, cut, [], now, onWall(days[2], 600) + 30), "half a minute");
  assert.ok(!can(2, 603), "on no time there is");
  assert.ok(!offered(h, cut, [], now - 86400 * 9, onWall(days[2], 600)), "a day nobody worked out");
});

test("a span that opens at 09:03 is offered from there, and by the five minutes", () => {
  const h = hours([plainDay("2027-01-05", "2027-01-05T00:00:00Z", [[543, 720]])]), day = h.days[0], now = onWall(day, 0);
  assert.deepEqual(labels(all(h, cut, [], now)[0]), ["09:03", "10:03", "11:03"]);
  for (const [m, can] of [[543, true], [545, true], [548, true], [550, true], [551, false]]) {
    assert.equal(offered(h, cut, [], now, onWall(day, m)), can, label(m));
  }
});

test("seven days are shown at once, and the next begin where they end", () => {
  const days = Array.from({ length: 20 }, (_, i) => plainDay(`2027-01-${String(i + 1).padStart(2, "0")}`,
    new Date(Date.UTC(2027, 0, i + 1)).toISOString(), i % 2 ? [] : [[540, 600]]));
  const h = hours(days), now = onWall(days[0], 0), first = shown(h, talk, [], now);
  assert.deepEqual([first.days.length, first.next], [7, "2027-01-15"]);
  const second = shown(h, talk, [], now, first.next);
  assert.deepEqual([second.days[0].date, second.days.length, second.next], ["2027-01-15", 3, ""]);
  assert.deepEqual(shown(h, talk, [], now, "2029-01-01"), first, "past the end it begins again");
  assert.deepEqual(shown(hours([]), talk, [], now), { days: [], next: "" });
});

// testdata/times.json is written by Go from the calendar itself, in the form
// that internal/letterbox/hours_test.go describes.
const vectors = new URL("../../testdata/times.json", import.meta.url);
test("every answer the calendar wrote down is the same here", { skip: !existsSync(vectors) && "testdata/times.json is not there yet" }, (t) => {
  const file = JSON.parse(readFileSync(vectors, "utf8"));
  let answers = 0;
  file.cases.forEach(({ h, minutes, buffer, now, from, busy, free: days, yes, no }, i) => {
    const { sent } = file.hours[h], service = { minutes, buffer }, taken = (busy ?? []).map(([start, until, blocked]) => ({ start, until, blocked }));
    const got = all(sent, service, taken, now, from).map(({ date, times }) =>
      [date, times[0][0], times.map(([, text]) => text).join(" "), times.map(([at]) => (at - times[0][0]) / 60).join(" ")]);
    assert.deepEqual(got, days ?? [], `case ${i}`);
    for (const [list, can] of [[yes, true], [no, false]]) {
      for (const start of list ?? []) assert.equal(offered(sent, service, taken, now, start), can, `case ${i}, ${start}`);
      answers += list?.length ?? 0;
    }
    answers++;
  });
  t.diagnostic(`${answers} answers, in ${file.cases.length} cases`);
  assert.ok(answers >= 5000);
});
