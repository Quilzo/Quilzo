// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// What must hold of the programs as they are written, whatever they do.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { gzipSync } from "node:zlib";
import { FIRST, PARTED, WRITE, partScript } from "./browser.mjs";
import { PLAIN, WHOLE } from "./runtime.mjs";

const read = (name) => readFileSync(new URL("../" + name, import.meta.url), "utf8");
const scripts = ["page.js", "write.js", ...PARTED.map((name) => name + "-page.js")];
const box = read("box.js"), page = read("bring.js") + scripts.map(read).join("\n");
const code = (text) => text.replace(/^\s*\/\/.*$/gm, "");

const PARTS = WHOLE.filter((name) => !PLAIN.includes(name));

// body is what stands in the brackets that open at a place.
function body(text, at) {
  for (let i = at, deep = 0; i < text.length; i++) {
    if (text[i] === "{") deep++;
    if (text[i] === "}" && --deep === 0) return text.slice(at, i + 1);
  }
  throw new Error("the brackets do not close");
}

test("what every page brings is at most 2 KB packed, and each other script 12 KB", (t) => {
  for (const [name, text, most] of [["every page", FIRST, 2048], ["one that somebody writes on", WRITE, 12288], ...PARTED.map((name) => [name, partScript(name), 12288])]) {
    const size = gzipSync(text, { level: 9 }).length;
    t.diagnostic(`${name}: ${size} bytes packed, ${text.length} as it is served`);
    assert.ok(size <= most, `${name}: ${size} bytes`);
  }
});

test("no text in a script goes over a line, since each line is served without what stands before it", () => {
  for (const name of ["bring.js", ...scripts]) {
    // What is in brackets inside of a text has texts of its own, which are on
    // one line as well, so every line has an even number of these.
    for (const line of code(read(name)).split("\n")) assert.equal((line.replace(/\\./g, "").match(/`/g) ?? []).length % 2, 0, `${name}: ${line}`);
  }
});

test("nothing waits between looking and writing", () => {
  assert.equal(code(box).match(/transactionSync/g).length, 1, "there is one lock");
  const slow = [...code(box).matchAll(/async (\w+)\(/g)].map((m) => m[1]);
  for (const name of ["box.js", ...PARTS]) {
    const text = code(read(name)), all = [...text.matchAll(/\.within\(\(\) => \{/g)];
    if (name === "box.js") assert.ok(all.length >= 6, "the lock is found");
    else assert.doesNotMatch(text, /transactionSync|\.sql\.exec/, `${name} goes through box.within and box.rows`);
    const own = [...text.matchAll(/async (?:function )?(\w+)\(/g)].map((m) => m[1]);
    for (const m of all) {
      const inside = body(text, m.index + m[0].length - 1);
      assert.doesNotMatch(inside, /\bawait\b|\basync\b|\.then\(/, name);
      // What is called in there is no function that waits either.
      for (const waits of new Set([...slow, ...own])) assert.doesNotMatch(inside, new RegExp(`\\b(this|box)\\.${waits}\\(`), `${name}: ${waits}`);
    }
  }
});

// What one script may and no other, and what for.
const MAY = {
  // The link to an answer, and a yes to other companies' code: each after a press.
  "letters-page.js": ["localStorage"],
  "side-page.js": ["localStorage"],
  // The number and the code of a booking, before somebody goes to pay for it.
  "money-page.js": ["sessionStorage"],
  // The worker that is rung, and the key it asks with, which it can read only there.
  "bell-page.js": ["serviceWorker", "indexedDB"],
  // The page that Go drew, of which only what stands in <main> is taken.
  "later-page.js": ["DOMParser"],
};

test("the page makes no markup of a text, and keeps nothing in the browser", () => {
  for (const name of ["bring.js", ...scripts]) {
    const may = MAY[name] ?? [], found = (pattern) => (code(read(name)).match(pattern) ?? []).filter((word) => !may.includes(word));
    assert.deepEqual(found(/innerHTML|outerHTML|insertAdjacent|document\.write|createContextualFragment|DOMParser|srcdoc|\beval\b|new Function|setTimeout\("/g), [], name);
    assert.deepEqual(found(/localStorage|sessionStorage|indexedDB|document\.cookie|\bcaches\b|serviceWorker/g), [], name);
  }
  assert.doesNotMatch(code(page), /content-type|headers/i, "a request with a header of its own would need a permission first");
  assert.doesNotMatch(page, /<\/script|<!--/i, "it stands in a page");
});

test("the page keeps to what a telephone of 2020 knows", () => {
  assert.doesNotMatch(code(page), /\?\?=|\|\|=|&&=|\.at\(|\.replaceAll\(|hasOwn|structuredClone|randomUUID|replaceChildren|\.any\(|AbortSignal|\(\?<[=!]|#\w+\s*[=(;]|\.findLast|\.toSorted/);
});

test("the letterbox holds no secret of the owner, and asks nobody anything", () => {
  assert.doesNotMatch(code(box), /\bfetch\("|decrypt|deriveBits|console\./);
  const imports = (text) => [...code(text).matchAll(/^import .* from "(.*)";$/gm)].map((m) => m[1]);
  assert.deepEqual(imports(box), ["cloudflare:workers", "./sign.js", "./times.js"]);
  // A part takes nothing but what is put there with it.
  for (const name of PARTS) assert.ok(imports(read(name)).every((from) => WHOLE.includes(from.slice(2)) && from.startsWith("./")), name);
});

test("two brackets in a row are a blank somebody has to fill in, so a finished page has none", () => {
  assert.ok(!page.includes("[["));
});
