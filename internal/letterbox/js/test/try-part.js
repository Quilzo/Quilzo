// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// A part that uses every word a part has (parts.js), for the tests of what the
// letterbox gives one. "fault" makes it fail where it is asked.
export const part = (box) => {
  const fault = (where) => {
    if (box.s["try-fault"] === where) throw new Error("broken on purpose");
  };
  const heard = (what, more = {}) => {
    box.rows("INSERT INTO tried(what, v) VALUES(?, ?)", what, JSON.stringify(more));
    fault(what);
  };
  return {
    name: "try",
    tables: "CREATE TABLE IF NOT EXISTS tried(i INTEGER PRIMARY KEY, what TEXT, v TEXT);",
    limits: { knock: { first: 2, loose: 2, each: 1, many: 5, all: 6 } },
    asks: {
      "/1/knock": async (asked, bytes, at) => {
        if (asked.echo) return { ok: true, member: at.member, cookie: at.cookie, origin: at.origin, bytes: undefined };
        if (asked.raw) return { bytes };
        if (asked.no) return { no: asked.no, now: 1 };
        if (asked.cookie) at.cookies.push("a=1; Path=/", "b=2; Path=/");
        return box.within(() => {
          const over = box.over("knock", at.day, at.place);
          if (over) return { no: over };
          box.tally("knock", at.day, at.place);
          const n = box.next();
          box.add("thing", { id: asked.id, n, kind: "rec", shelf: "diary", who: null, at: n, held: 0, v: JSON.stringify({ say: asked.say ?? "" }) });
          return { ok: true, n };
        });
      },
      "/1/late": async ({ ref, after }, _, { now }) => {
        box.soon("knock", ref, now + after, { after });
        return { ok: true };
      },
    },
    raw: {
      "/1/bell-rope": async (request, at) => new Response(JSON.stringify({ method: request.method, origin: at.origin, cookie: at.cookie })),
      "/1/line": async (request, at) => {
        const { 0: theirs, 1: ours } = new WebSocketPair();
        box.ctx.acceptWebSocket(ours);
        ours.serializeAttachment({ who: at.cookie });
        return new Response(null, { status: 101, webSocket: theirs });
      },
    },
    async hello(asked, out, at) {
      out.tried = { place: at.place, day: at.day };
      fault("hello");
    },
    may(kind, asked, at) {
      fault("may");
      if (asked.refuse) return { no: "parts", missing: [[0, 1]], kind, one: at.place.one.length };
    },
    came(out, kind, row) {
      out.came = `${kind} ${row.name ?? row.service}`;
      heard("came");
    },
    mine(out, row) {
      out.tried = row.number;
    },
    loose: () => heard("loose"),
    undone: (number, by) => heard("undone", { number, by }),
    erased: (id) => heard("erased", { id }),
    offered: (offer, before) => heard("offered", { rev: offer.rev, before: before?.rev ?? 0 }),
    also({ text }) {
      if (text) heard("also", text);
    },
    orders: {
      hold(order, bytes, now) {
        heard("order", { bytes: bytes.length });
        return order.v === "break" ? box.rows("no sql at all") : { n: box.next(), now };
      },
      undo: ({ id }, _, now) => (box.undo(id, "unpaid", now), {}),
      stand: ({ id }, _, now) => ({ stood: box.stand(id, now) }),
      wait: () => Promise.resolve({}),
      tell() {
        for (const line of box.ctx.getWebSockets()) line.send(line.deserializeAttachment().who);
        return {};
      },
    },
    told(out, now, asked) {
      fault("told");
      if (asked.want) out.bytes = [new Uint8Array(3), new Uint8Array(0), new Uint8Array(5)];
    },
    due: {
      knock(ref, v) {
        heard("due", { ref, v });
        fault("due " + ref);
        return v?.after === 7000 ? async () => box.within(() => heard("after")) : undefined;
      },
    },
    sweep(now, most) {
      heard("sweep", { most });
      return 0;
    },
  };
};
