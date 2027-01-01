// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// The page's lock: ML-KEM-1024 against Go's and Node's, and whole letters
// against testdata/letters2.json, byte for byte.
import assert from "node:assert/strict";
import { createECDH, createHash } from "node:crypto";
import { test } from "node:test";
import { gzipSync } from "node:zlib";
import { change, open, publicOf, quilzoKEM, quilzoSeal, sha, source, vectors } from "./open2.mjs";

const { app, recipient: secret } = vectors, { subtle } = crypto, KEM = "ML-KEM-1024";
const pub = new Uint8Array(Buffer.from(vectors.public, "base64"));
const about = ["form", "contact", "5f0c1b2a3d4e5f60", "ffeeddccbbaa99887766554433221100", ""];
const hash = (name, text) => createHash(name).update(text).digest();
const code = source.replace(/^\s*\/\/.*$/gm, "");

// withKnown has the browser's cryptography give known numbers where it draws
// new ones. Nothing in the page's script can be told to.
async function withKnown({ ephemeral, random }, work) {
  const pair = createECDH("secp384r1"), curve = { name: "ECDH", namedCurve: "P-384" }, scalar = Buffer.from(ephemeral, "hex");
  pair.setPrivateKey(scalar);
  const point = pair.getPublicKey(), part = (from, to) => point.subarray(from, to).toString("base64url");
  const jwk = { kty: "EC", crv: "P-384", x: part(1, 49), y: part(49, 97) };
  const known = {
    privateKey: await subtle.importKey("jwk", { ...jwk, d: scalar.toString("base64url") }, curve, false, ["deriveBits"]),
    publicKey: await subtle.importKey("jwk", jwk, curve, true, []),
  };
  subtle.generateKey = async () => known;
  crypto.getRandomValues = (out) => (out.set(Buffer.from(random, "hex")), out);
  try {
    return await work();
  } finally {
    delete subtle.generateKey;
    delete crypto.getRandomValues;
  }
}

for (const v of vectors.letters) {
  test(`the letter of the vector "${v.name}" comes out byte for byte`, async () => {
    const text = v.text.repeat(v.times), sealed = await withKnown(vectors, () => quilzoSeal(pub, app, v.key, v.aad, text));
    assert.equal(sealed.length, v.len);
    assert.equal(sha(sealed), v.sealed_sha256);
    if (v.sealed) assert.equal(Buffer.from(sealed).toString("base64"), v.sealed);
    assert.equal(await open(sealed, { secret, app, about: v.aad }), text);
  });
}

test("the recipe of the vectors gives their keys", async () => {
  assert.equal(secret, sha("quilzo letter vector 2 recipient"));
  assert.equal(vectors.random, sha("quilzo letter vector 2 random"));
  assert.equal(vectors.ephemeral, hash("sha384", "quilzo letter vector 2 ephemeral").toString("hex"));
  assert.deepEqual(await publicOf(secret), pub);
});

test("every wrong letter of the vectors stays closed", async () => {
  const first = new Uint8Array(Buffer.from(vectors.letters[0].sealed, "base64"));
  assert.ok(vectors.wrong.length >= 20);
  for (const w of vectors.wrong) {
    const lines = w.line === undefined ? about : about.with(w.line, w.says);
    await assert.rejects(async () => open(change(first, w), { secret: w.recipient ?? secret, app: w.app ?? app, about: lines }), w.name);
  }
});

test("nothing is locked to a key that is wrong, whichever half of it", async () => {
  assert.ok(vectors.wrong_keys.length >= 9);
  for (const w of vectors.wrong_keys) await assert.rejects(quilzoSeal(change(pub, w), app, 1, about, "{}"), w.name);
});

test("no letter goes with one lock only", async () => {
  // Either half of the browser's own, and the numbers drawn, may fail. What is
  // broken is put back.
  const broken = async (on, name, work) => {
    on[name] = work;
    try {
      await assert.rejects(quilzoSeal(pub, app, 1, about, "{}"), name);
    } finally {
      delete on[name];
    }
  };
  const fails = async () => {
    throw new Error("not here");
  };
  for (const name of ["generateKey", "exportKey", "deriveBits", "importKey", "encrypt", "sign"]) await broken(subtle, name, fails);
  await broken(subtle, "deriveBits", async () => new ArrayBuffer(0));
  await broken(crypto, "getRandomValues", () => {
    throw new Error("no more numbers");
  });
  // A browser that reckons wrongly finds that out by itself.
  const wrong = new Function(source.replace("0x171", "0x173") + "\nreturn quilzoSeal;")();
  await assert.rejects(wrong(pub, app, 1, about, "{}"), /this browser cannot lock a letter/);
});

test("a letter opens, never looks the same twice, and nothing beside it can be changed", async () => {
  const text = JSON.stringify({ values: { name: "माया 😀", message: "<b>=1+1</b>\n" } });
  const one = await quilzoSeal(pub, app, 4294967295, about, text), two = await quilzoSeal(pub, app, 4294967295, about, text);
  assert.equal(await open(one, { secret, app, about }), text);
  for (const [from, to] of [[5, 1573], [1573, 1670], [1670, 1e9]]) assert.notDeepEqual(one.slice(from, to), two.slice(from, to));
  for (let i = 0; i < about.length; i++) {
    await assert.rejects(open(one, { secret, app, about: about.with(i, about[i] + "x") }), `line ${i} was changed`);
  }
});

test("only seven lengths are ever seen, and a longer letter is not locked", async () => {
  const sizes = new Set();
  for (const size of [0, 1, 1020, 1021, 2044, 2045, 4092, 8188, 16380, 32764, 32765, 65532]) {
    const sealed = await quilzoSeal(pub, app, 1, about, "x".repeat(size));
    assert.equal((await open(sealed, { secret, app, about })).length, size);
    sizes.add(sealed.length - 1686);
  }
  assert.deepEqual([...sizes].sort((a, b) => a - b), [1024, 2048, 4096, 8192, 16384, 32768, 65536]);
  assert.equal(await quilzoSeal(pub, app, 1, about, "x".repeat(65533)), null);
  assert.equal(await quilzoSeal(pub, app, 1, about, "म".repeat(22000)), null, "counted in bytes, not letters");
});

test("ML-KEM-1024 comes to what Go comes to, for a thousand keys", async () => {
  const sum = createHash("sha256"), sums = [];
  for (let i = 0; i < 1000; i++) {
    const key = await subtle.importKey("raw-seed", hash("sha512", "quilzo kem " + i), KEM, true, ["decapsulateBits"]);
    const to = new Uint8Array(await subtle.exportKey("raw-public", await subtle.getPublicKey(key, ["encapsulateBits"])));
    const { shared, sent } = quilzoKEM.encapsulate(to, hash("sha256", "quilzo kem random " + i));
    sum.update(shared).update(sent);
    if (i % 100 === 99) sums.push(sum.copy().digest("hex"));
  }
  assert.deepEqual(sums, vectors.kem.sums);
});

test("and for the keys with the largest and the smallest numbers", () => {
  const sum = createHash("sha256");
  for (const n of [0, 1, 1664, 1665, 3328]) {
    const three = Buffer.from([n & 255, (n >> 8) | ((n & 15) << 4), n >> 4]);
    const to = new Uint8Array(Buffer.concat([...Array(512).fill(three), hash("sha256", "quilzo kem edge " + n)]));
    for (const random of [Buffer.alloc(32), Buffer.alloc(32, 255), hash("sha256", "quilzo kem edge")]) {
      const { shared, sent } = quilzoKEM.encapsulate(to, random);
      sum.update(shared).update(sent);
    }
  }
  assert.equal(sum.digest("hex"), vectors.kem.edges);
});

test("Node's own ML-KEM-1024 opens what is locked here", async () => {
  for (let i = 0; i < 200; i++) {
    const { publicKey, privateKey } = await subtle.generateKey(KEM, true, ["encapsulateBits", "decapsulateBits"]);
    const to = new Uint8Array(await subtle.exportKey("raw-public", publicKey));
    const { shared, sent } = quilzoKEM.encapsulate(to, crypto.getRandomValues(new Uint8Array(32)));
    assert.deepEqual(new Uint8Array(await subtle.decapsulateBits(KEM, privateKey, sent)), shared);
  }
});

test("SHA3-256 is Node's, for every length up to three blocks", () => {
  for (let size = 0; size < 410; size++) {
    const text = crypto.getRandomValues(new Uint8Array(size)), cut = size >> 1;
    assert.deepEqual(Buffer.from(quilzoKEM.sha3(text.subarray(0, cut), text.subarray(cut))), hash("sha3-256", text), `${size} bytes`);
  }
});

test("a number is made smaller rightly, for every number there is", () => {
  // squeeze does not divide, and so is held against dividing.
  const parts = [/^  const Q = .*$/m, /^  const near = .*$/m, /^  function squeeze[^]*?^  \}$/m].map((r) => r.exec(source)[0]);
  const squeeze = new Function(parts.join("\n") + "\nreturn squeeze;")();
  for (let x = 0; x < 3329; x++) {
    for (const size of [5, 11]) {
      const right = Math.floor((x * 2 ** size) / 3329 + 0.5) % 2 ** size;
      assert.ok(squeeze(x, size) === right && squeeze(x - 3329, size) === right, `${x} in ${size} bits`);
    }
  }
});

test("the lock is a small file that a telephone of 2020 reads", (t) => {
  const size = gzipSync(source, { level: 9 }).length;
  t.diagnostic(`${size} bytes packed, ${source.length} as it is written`);
  assert.ok(size <= 6 * 1024, `${size} bytes`);
  assert.doesNotMatch(code, /\?\?=|\|\|=|&&=|\.at\(|\.replaceAll\(|hasOwn|structuredClone|BigInt|\d+n\b|\(\?<[=!]|#\w+\s*[=(;]|\.with\(|\.toSorted/);
  assert.doesNotMatch(code, /\beval\b|new Function|WebAssembly|\bimport\b|Math\.random|\bfetch\b|document|window/);
  assert.equal(code.match(/getRandomValues/g).length, 1, "the numbers come from one place");
});

test("what is secret is never divided, and never compared", () => {
  // The functions that secrets go through: the remainder and the division of a
  // processor take longer for some numbers than for others.
  const from = code.indexOf("const times"), to = code.indexOf("const ZETA"), ways = code.slice(code.indexOf("function ntt"), code.indexOf("const three"));
  for (const part of [code.slice(from, to), ways, code.slice(code.indexOf("function noise"), code.indexOf("const four"))]) {
    assert.ok(part.length > 200);
    assert.doesNotMatch(part.replace(/\/\/.*$/gm, ""), / [/%] |\bif\b/);
  }
});
