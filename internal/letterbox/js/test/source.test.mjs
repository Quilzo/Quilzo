// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// What must hold of the programs as they are written, whatever they do.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { gzipSync } from "node:zlib";

const read = (name) => readFileSync(new URL("../" + name, import.meta.url), "utf8");
const box = read("box.js"), page = read("bring.js") + read("page.js");
const code = (text) => text.replace(/^\s*\/\/.*$/gm, "");

// body is what stands in the brackets that open at a place.
function body(text, at) {
  for (let i = at, deep = 0; i < text.length; i++) {
    if (text[i] === "{") deep++;
    if (text[i] === "}" && --deep === 0) return text.slice(at, i + 1);
  }
  throw new Error("the brackets do not close");
}

test("the page's script is at most 12 KB packed", (t) => {
  const size = gzipSync(page, { level: 9 }).length;
  t.diagnostic(`${size} bytes packed, ${page.length} as it is written`);
  assert.ok(size <= 12 * 1024, `${size} bytes`);
});

test("nothing waits between looking and writing", () => {
  const all = [...code(box).matchAll(/this\.within\(\(\) => \{/g)];
  assert.ok(all.length >= 6, "the lock is found");
  for (const m of all) assert.doesNotMatch(body(code(box), m.index + m[0].length - 1), /\bawait\b|\basync\b|\.then\(/);
  assert.equal(code(box).match(/transactionSync/g).length, 1, "there is one lock");
  // What is called in there is no function that waits either.
  const slow = [...code(box).matchAll(/async (\w+)\(/g)].map((m) => m[1]);
  for (const m of all) {
    for (const name of slow) assert.doesNotMatch(body(code(box), m.index + m[0].length - 1), new RegExp(`this\\.${name}\\(`), name);
  }
});

test("the page makes no markup of a text, and keeps nothing in the browser", () => {
  assert.doesNotMatch(code(page), /innerHTML|outerHTML|insertAdjacent|document\.write|createContextualFragment|DOMParser|srcdoc|\beval\b|new Function|setTimeout\("/);
  assert.doesNotMatch(code(page), /localStorage|sessionStorage|indexedDB|document\.cookie|\bcaches\b|serviceWorker/);
  assert.doesNotMatch(code(page), /content-type|headers/i, "a request with a header of its own would need a permission first");
  assert.doesNotMatch(page, /<\/script|<!--/i, "it stands in a page");
});

test("the page keeps to what a telephone of 2020 knows", () => {
  assert.doesNotMatch(code(page), /\?\?=|\|\|=|&&=|\.at\(|\.replaceAll\(|hasOwn|structuredClone|randomUUID|replaceChildren|\.any\(|AbortSignal|\(\?<[=!]|#\w+\s*[=(;]|\.findLast|\.toSorted/);
});

test("the letterbox holds no secret of the owner, and asks nobody anything", () => {
  assert.doesNotMatch(code(box), /\bfetch\("|decrypt|deriveBits|console\./);
  const imports = [...code(box).matchAll(/^import .* from "(.*)";$/gm)].map((m) => m[1]);
  assert.deepEqual(imports, ["cloudflare:workers", "./sign.js", "./times.js"]);
});

test("the letterbox says the version that is put online", () => {
  const [, version] = read("embed.go").match(/^const Version = (\d+)$/m);
  assert.ok(code(box).includes(`v: ${version}, now,`), version);
});

test("two brackets in a row are a blank somebody has to fill in, so a finished page has none", () => {
  assert.ok(!page.includes("[["));
});
