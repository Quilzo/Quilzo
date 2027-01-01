// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// The times somebody can book, worked out the way internal/booking/booking.go
// does it, line by line, so that the letterbox and the computer never say
// different things. testdata/times.json holds both to the same answers.
//
// Nothing here knows a time zone. The computer sends each day worked out:
//
//   [date, words, open, clock]
//
// open is a list of [from, to], in minutes of the clock on the wall. clock is a
// list of [unix, wall, long, use]: at that moment the clock on the wall shows
// wall, and goes on for so many minutes. A day the clocks change has more than
// one piece. use is 0 for the hour that comes a second time: nobody could say
// which of the two they booked.
//
// Moments are in seconds. A booking that stands is {start, until, blocked}.

// wallAt is what the clock on the wall shows at a moment, in minutes of that
// day, or null when the moment is not in it.
export function wallAt([, , , clock], at) {
  for (const [unix, wall, long] of clock) {
    if (at >= unix && at < unix + long * 60) return wall + (at - unix) / 60;
  }
  return null;
}

// onWall is the moment the clock on the wall shows so many minutes, or null
// for a time the clocks skip that day.
export function onWall([, , , clock], minutes) {
  for (const [unix, wall, long, use] of clock) {
    if (use && minutes >= wall && minutes < wall + long) return unix + (minutes - wall) * 60;
  }
  return null;
}

// dayOf is the place in days of the one a moment is in, or -1.
export function dayOf(days, at) {
  return days.findIndex((day) => wallAt(day, at) !== null);
}

// label is a time as people read it: 09:05.
export function label(minutes) {
  return [minutes / 60, minutes % 60].map((n) => String(Math.floor(n)).padStart(2, "0")).join(":");
}

// room says whether one more can be booked from one time to another, and if
// not, when the first of those in its way is over. A time that was blocked has
// room for nobody.
export function room(busy, from, to, atOnce) {
  const met = busy.filter((b) => from < b.until && b.start < to);
  let free = true, next = 0;
  for (const b of met) {
    if (!next || b.until < next) next = b.until;
    // How many there are is most when one of them begins.
    const at = Math.max(b.start, from);
    const n = met.filter((o) => o.start <= at && at < o.until).length;
    if (b.blocked || n >= Math.max(atOnce, 1)) free = false;
  }
  return [free, next];
}

// free is the times a service can start, day by day, from now, or from a date
// on, to the end of what is booked ahead. Days with nothing free are left out.
// They come one at a time, so that whoever wants a week does not wait for a year.
export function* free(hours, service, busy, now, from = "") {
  const earliest = now + hours.notice * 3600;
  const need = (service.minutes + service.buffer) * 60;
  const step = Math.max(service.minutes + service.buffer, 5);
  const first = dayOf(hours.days, now);
  for (let i = first; first >= 0 && i <= first + hours.ahead && i < hours.days.length; i++) {
    const day = hours.days[i], [date, words, open, clock] = day;
    if (date < from) continue;
    const [began, , long] = clock[clock.length - 1], over = began + long * 60;
    const near = busy.filter((b) => b.until > clock[0][0] && b.start < over + need);
    const times = [];
    for (const [opens, closes] of open) {
      for (let m = opens; m + service.minutes <= closes;) {
        const start = onWall(day, m), was = m;
        m += step;
        // A time the clocks skipped is not offered: 01:30 on the night they go
        // forward does not exist.
        if (start === null || start < earliest) continue;
        const [fits, next] = room(near, start, start + need, hours.atonce);
        if (!fits) {
          const wall = wallAt(day, next);
          if (wall === null) break;
          // On to the next five minutes after it, and always further: an hour
          // the clocks go through twice reads as earlier.
          m = Math.max(Math.floor((Math.floor(wall) + 4) / 5) * 5, was + 5);
          continue;
        }
        times.push([start, label(was)]);
      }
    }
    if (times.length) yield { date, words, times };
  }
}

// shown is what a page shows at once: seven days that have free times, and the
// date the next seven begin at, "" at the end.
export function shown(hours, service, busy, now, from = "") {
  const days = [];
  for (const day of free(hours, service, busy, now, from)) {
    if (days.length === 7) return { days, next: day.date };
    days.push(day);
  }
  // Past the last free day there is nothing to show, so it begins again.
  return days.length || !from ? { days, next: "" } : shown(hours, service, busy, now);
}

// offered says whether a time can be booked: within the hours, not sooner than
// the notice, and with room. Not whether free would show it at this moment:
// those move when somebody else books earlier the same day, and a time that
// somebody was shown and that is still free is theirs.
export function offered(hours, service, busy, now, start) {
  const first = dayOf(hours.days, now), i = dayOf(hours.days, start);
  if (first < 0 || i < first || i > first + hours.ahead || start < now + hours.notice * 3600) return false;
  const day = hours.days[i], m = wallAt(day, start);
  // With seconds in it, or the second of an hour that comes twice.
  if (onWall(day, m) !== start || !Number.isInteger(m)) return false;
  const within = day[2].some(([opens, closes]) =>
    m >= opens && m + service.minutes <= closes && (m % 5 === 0 || (m - opens) % 5 === 0));
  return within && room(busy, start, start + (service.minutes + service.buffer) * 60, hours.atonce)[0];
}
