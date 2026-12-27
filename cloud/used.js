// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// What a part has used today of what the account is given each day: how often
// it was asked, how long it was awake, and how much of its database it read
// and wrote. The platform counts these itself and says so in its dashboard;
// this is so that the owner is told before the day's are gone, in Quilzo.
//
// It is a count of a program's own doing, so it is close and not exact: a few
// seconds are lost when the program is ended rather than put away.

const KEEP = 60_000; // how often it is written down while there is something to do
const KINDS = ['asked', 'ms', 'read', 'written'];

export function used(sql, now = Date.now) {
  sql.exec('CREATE TABLE IF NOT EXISTS used(day TEXT PRIMARY KEY, asked INT NOT NULL, ms INT NOT NULL, read INT NOT NULL, written INT NOT NULL)').toArray();
  // The platform's day, which begins at midnight UTC.
  const today = () => new Date(now()).toISOString().slice(0, 10);
  let day = today(), kept = now(), since = 0, awake = 0;
  let n = sql.exec('SELECT asked,ms,read,written FROM used WHERE day=?', day).toArray()[0] || { asked: 0, ms: 0, read: 0, written: 0 };

  const save = () => {
    kept = now();
    if (since) { n.ms += kept - since; since = kept; }
    sql.exec('INSERT OR REPLACE INTO used VALUES(?,?,?,?,?)', day, ...KINDS.map((k) => n[k])).toArray();
    n.written++;
  };
  const turn = () => {
    const d = today();
    if (d === day) return;
    save();
    day = d;
    n = { asked: 0, ms: 0, read: 0, written: 0 };
    sql.exec('DELETE FROM used WHERE day<?', new Date(now() - 30 * 24 * 60 * 60 * 1000).toISOString().slice(0, 10)).toArray();
  };

  // stay is something keeping the part awake, until what it answers is called.
  const stay = () => {
    if (awake++ === 0) since = now();
    let over = false;
    return () => {
      if (over) return;
      over = true;
      if (--awake === 0) { save(); since = 0; }
    };
  };
  let program;
  return {
    // sql is the database, counted.
    sql: {
      exec(q, ...a) {
        const c = sql.exec(q, ...a), rows = c.toArray();
        n.read += c.rowsRead || 0;
        n.written += c.rowsWritten || 0;
        return { toArray: () => rows };
      },
    },
    asked() { turn(); n.asked++; if (now() - kept > KEEP) save(); },
    stay,
    // The program is awake from when it is stirred until it is put away.
    stirred() { program ??= stay(); },
    rests() { program?.(); program = undefined; },
    today() {
      turn();
      return { day, ...n, ms: n.ms + (since ? now() - since : 0), size: sql.databaseSize || 0 };
    },
  };
}
