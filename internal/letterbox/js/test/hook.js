// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// The letterbox as the tests run it: the very program, in Cloudflare's own
// runtime, with a clock that can be moved, its rows counted, and a way to look
// at its tables. None of this is in the program itself.

import front, { Letterbox as Real } from "./box.js";

const now = Date.now;
let ahead = 0, read = 0, wrote = 0, breaks = null, inside = false, woke = null, deaf = false;
Date.now = () => now.call(Date) + ahead;

// counting has every question to the database counted, and one of them fail
// when a test asks for it: the nth from now that has some words in it, or of
// those that stand or fall together. Another one can be named to fail then.
function counting(storage) {
  const { sql } = storage, { exec } = sql, together = storage.transactionSync;
  storage.transactionSync = (work) => {
    inside = true;
    try {
      return together.call(storage, work);
    } finally {
      inside = false;
    }
  };
  sql.exec = (text, ...values) => {
    if (breaks && (breaks.text ? text.includes(breaks.text) : inside) && --breaks.nth === 0) {
      breaks = breaks.then ? { nth: 1, ...breaks.then } : null;
      throw new Error("broken on purpose");
    }
    const cursor = exec.call(sql, text, ...values);
    open.push(cursor);
    return cursor;
  };
}
let open = [];
function settle() {
  for (const c of open) {
    read += c.rowsRead;
    wrote += c.rowsWritten;
  }
  open = [];
  const was = { read, wrote };
  read = wrote = 0;
  return was;
}

export class Letterbox extends Real {
  constructor(ctx, env) {
    counting(ctx.storage);
    if (deaf) ctx.storage.setAlarm = async () => { throw new Error("broken on purpose"); };
    super(ctx, env);
    woke = settle();
  }

  async fetch(request) {
    const { pathname } = new URL(request.url);
    if (pathname.startsWith("/test/")) return this.test(pathname.slice(6), await request.json());
    settle();
    const answer = await super.fetch(request), { read, wrote } = settle();
    answer.headers.set("x-read", read);
    answer.headers.set("x-wrote", wrote);
    return answer;
  }

  async test(what, asked) {
    const { storage } = this.ctx;
    const out = await {
      sql: () => this.sql.exec(asked.sql, ...(asked.values ?? [])).toArray().map((row) => ({ ...row, box: row.box?.byteLength })),
      breaks: () => void (breaks = asked.text || asked.nth ? { nth: 1, ...asked } : null),
      woke: () => woke,
      alarm: () => storage.getAlarm(),
      noalarm: () => storage.deleteAlarm(),
      // No alarm can be set from now on, as when the day's writing is used up.
      deaf: () => void (deaf = true),
      ring: () => storage.setAlarm(now.call(Date) + 20),
      // Every letter is as large as a test says, since the real limit is 300 MB.
      heavy: () => void Object.defineProperty(storage.sql, "databaseSize", { configurable: true,
        get: () => asked.each * this.rows("SELECT count(*) c FROM slip")[0].c }),
      sleep: () => this.ctx.abort("asleep"),
    }[what]();
    settle();
    return Response.json(out ?? null);
  }
}

export default {
  fetch(request, env) {
    ahead = Number(request.headers.get("x-test-ahead") ?? 0);
    // What a letterbox is asked that has to stay in the EU.
    if (new URL(request.url).pathname === "/eu") {
      const asked = [];
      const near = { idFromName: (name) => (asked.push(name), env.BOX.idFromName(name)), get: (id) => env.BOX.get(id) };
      const eu = { ...env, PLACE: "eu", BOX: { jurisdiction: (place) => (asked.push(place), near) } };
      return front.fetch(request, eu).then(() => Response.json(asked));
    }
    return front.fetch(request, env);
  },
};
