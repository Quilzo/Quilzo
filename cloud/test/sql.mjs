// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// A Durable Object's database, as far as cloud/ uses it, over Node's own.
import { DatabaseSync } from 'node:sqlite';

export function sql(at = ':memory:') {
  const db = new DatabaseSync(at);
  const known = new Map();
  let rows = 0; // written, roughly: statements that change something
  return {
    get written() { return rows; },
    exec(q, ...a) {
      let s = known.get(q);
      if (!s) known.set(q, (s = db.prepare(q)));
      const args = a.map((x) => (x instanceof ArrayBuffer ? new Uint8Array(x) : x));
      if (/^\s*(INSERT|UPDATE|DELETE)/.test(q) && !/RETURNING/.test(q)) { rows += Number(s.run(...args).changes); return { toArray: () => [] }; }
      if (/RETURNING/.test(q)) rows++;
      const r = s.all(...args);
      return { toArray: () => r };
    },
  };
}
