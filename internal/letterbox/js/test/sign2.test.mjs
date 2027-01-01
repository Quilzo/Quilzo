// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Who the letterbox takes for the owner's computer: testdata/signs2.json, in
// Node and in Cloudflare's own runtime.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { copyFileSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { signed } from "../sign2.js";
import { change } from "./open2.mjs";
import { needsRuntime, WORKERD } from "./runtime.mjs";

const v = JSON.parse(readFileSync(new URL("../../testdata/signs2.json", import.meta.url), "utf8"));
// FLAG is what Cloudflare has to be told for it to have ML-DSA.
const FLAG = ["webcrypto_modern_algorithms"];
const right = new Uint8Array(Buffer.from(v.sign, "base64"));

// asks are all questions of the file: what each says, and whether it is right.
const asks = [{ name: "the right one", ok: true }, ...v.wrong].map((w) => ({
  name: w.name, ok: !!w.ok, app: w.app ?? v.app, time: w.time ?? v.time, body: w.body ?? v.body, pc: w.public ?? v.public,
  sign: w.text ?? Buffer.from(change(right, w)).toString("base64"),
}));

test("only the right one of the vectors is taken", async () => {
  assert.ok(asks.length > 20);
  for (const a of asks) {
    assert.equal(await signed({ PC: a.pc, APP: a.app }, a.time, a.sign, new TextEncoder().encode(a.body)), a.ok, a.name);
  }
});

// serve runs the module in Cloudflare's runtime behind a front of a few lines.
async function serve(t, flags) {
  const dir = mkdtempSync(join(tmpdir(), "qz-sign-"));
  copyFileSync(new URL("../sign2.js", import.meta.url), join(dir, "sign2.js"));
  writeFileSync(join(dir, "front.js"), `import { signed } from "./sign2.js";
export default { async fetch(request) {
  const h = (name) => request.headers.get(name) ?? "", body = new Uint8Array(await request.arrayBuffer());
  if (h("x-nothing")) return new Response("nothing");
  return new Response(String(await signed({ PC: h("x-pc"), APP: h("x-app") }, h("x-quilzo-time"), h("x-quilzo-sign"), body)));
} };`);
  writeFileSync(join(dir, "front.capnp"), `using Workerd = import "/workerd/workerd.capnp";
const config :Workerd.Config = (services = [(name = "front", worker = .front)], sockets = [(name = "http", address = "127.0.0.1:0", http = (), service = "front")]);
const front :Workerd.Worker = (compatibilityDate = "2026-12-01", compatibilityFlags = [${flags.map((f) => `"${f}"`).join(", ")}],
  modules = [(name = "front.js", esModule = embed "front.js"), (name = "sign2.js", esModule = embed "sign2.js")]);
`);
  const run = spawn(WORKERD, ["serve", "--control-fd=3", join(dir, "front.capnp")], { stdio: ["ignore", "ignore", "pipe", "pipe"] });
  t.after(async () => {
    const over = new Promise((resolve) => run.on("exit", resolve));
    run.kill("SIGKILL");
    await over;
    rmSync(dir, { recursive: true, force: true });
  });
  const port = await new Promise((resolve, reject) => {
    let heard = "";
    run.stdio[3].on("data", (b) => {
      const line = (heard += b).split("\n").find((l) => l.includes('"listen"'));
      if (line) resolve(JSON.parse(line).port);
    });
    run.on("exit", () => reject(new Error("the runtime did not start")));
    run.on("error", reject);
  });
  // spent is how long its processor worked, in milliseconds.
  const spent = () => readdirSync(`/proc/${run.pid}/task`).reduce((all, task) =>
    all + Number(readFileSync(`/proc/${run.pid}/task/${task}/schedstat`, "utf8").split(" ")[0]) / 1e6, 0);
  const ask = async (a, more = {}) => {
    const headers = { "x-pc": a.pc, "x-app": a.app, "x-quilzo-time": a.time, "x-quilzo-sign": a.sign, ...more };
    return (await fetch(`http://127.0.0.1:${port}/`, { method: "POST", body: a.body, headers })).text();
  };
  return { ask, spent };
}

test("and by Cloudflare's own runtime as well", needsRuntime, async (t) => {
  const { ask } = await serve(t, FLAG);
  for (const a of asks) assert.equal(await ask(a), String(a.ok), a.name);
  // The right one still, after all the others, and of half a megabyte no less.
  assert.equal(await ask(asks[0]), "true");
  assert.equal(await ask({ ...asks[0], body: "x".repeat(600000) }), "false");
});

test("without the flag nobody is taken for the computer", needsRuntime, async (t) => {
  const { ask } = await serve(t, []);
  for (const a of asks) assert.equal(await ask(a), "false", a.name);
});

test("a check leaves most of the ten milliseconds a question has", { skip: needsRuntime.skip || (process.platform !== "linux" && "measured on Linux") }, async (t) => {
  const nothing = { "x-nothing": "1" };
  const cost = async ({ ask, spent }, more, times) => {
    const before = spent();
    for (let i = 0; i < times; i++) await ask(asks[0], more);
    return (spent() - before) / times;
  };
  // The first question after a pause is the slowest, for the runtime has yet
  // to read the program.
  const firsts = [];
  for (let i = 0; i < 5; i++) {
    const one = await serve(t, FLAG);
    await cost(one, nothing, 3);
    firsts.push((await cost(one, {}, 1)) - (await cost(one, nothing, 1)));
  }
  const one = await serve(t, FLAG);
  await cost(one, {}, 50);
  const usual = (await cost(one, {}, 300)) - (await cost(one, nothing, 300)), first = firsts.sort((a, b) => a - b)[2];
  t.diagnostic(`the first check takes ${first.toFixed(2)} ms of the processor, and one of the next ${usual.toFixed(2)} ms`);
  assert.ok(first < 8 && usual < 5, `${first} and ${usual} ms`);
});
