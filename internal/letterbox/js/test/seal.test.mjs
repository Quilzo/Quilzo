// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// The page locks the way testdata/letters.json says, byte for byte.
import assert from "node:assert/strict";
import { createECDH } from "node:crypto";
import { test } from "node:test";
import { open, quilzoSeal, sha, vectors } from "./open.mjs";

const pub = new Uint8Array(Buffer.from(vectors.recipient_public, "hex")), secret = vectors.recipient_private, { app } = vectors;
const about = ["form", "contact", "5f0c1b2a3d4e5f60", "ffeeddccbbaa99887766554433221100", ""];

// withKey has the browser's cryptography give a known key where it makes a new
// one. Nothing in the page's script can be told to.
async function withKey(scalar, work) {
  const pair = createECDH("prime256v1"), curve = { name: "ECDH", namedCurve: "P-256" }, { subtle } = crypto;
  pair.setPrivateKey(Buffer.from(scalar, "hex"));
  const point = pair.getPublicKey(), part = (from, to) => point.subarray(from, to).toString("base64url");
  const jwk = { kty: "EC", crv: "P-256", x: part(1, 33), y: part(33, 65) };
  const known = {
    privateKey: await subtle.importKey("jwk", { ...jwk, d: Buffer.from(scalar, "hex").toString("base64url") }, curve, false, ["deriveBits"]),
    publicKey: await subtle.importKey("jwk", jwk, curve, true, []),
  };
  subtle.generateKey = async () => known;
  try {
    return await work();
  } finally {
    delete subtle.generateKey;
  }
}

for (const v of vectors.letters) {
  test(`the letter of the vector "${v.name}" comes out byte for byte`, async () => {
    const sealed = await withKey(vectors.ephemeral_private, () => quilzoSeal(pub, app, v.key, v.aad, v.text));
    assert.equal(sha(sealed), v.sealed_sha256);
    assert.equal(Buffer.from(sealed).toString("base64"), v.sealed);
    assert.equal(open(sealed, { secret, app, about: v.aad }), v.text);
  });
}

test("the recipe of the vectors gives their keys", () => {
  assert.equal(secret, sha("quilzo letter vector 1 recipient"));
  assert.equal(vectors.ephemeral_private, sha("quilzo letter vector 1 ephemeral"));
});

test("a letter opens, never looks the same twice, and nothing beside it can be changed", async () => {
  const text = JSON.stringify({ values: { name: "माया 😀", message: "<b>=1+1</b>\n" } });
  const one = await quilzoSeal(pub, app, 4294967295, about, text), two = await quilzoSeal(pub, app, 4294967295, about, text);
  assert.equal(open(one, { secret, app, about }), text);
  assert.notDeepEqual(one, two);
  for (let i = 0; i < about.length; i++) {
    assert.throws(() => open(one, { secret, app, about: about.with(i, about[i] + "x") }), `line ${i} was changed`);
  }
  assert.throws(() => open(one, { secret, app: app + "0", about }), "another web app");
  for (const at of [1, 80, one.length - 1]) assert.throws(() => open(one.with(at, one[at] ^ 1), { secret, app, about }), `byte ${at}`);
});

test("only seven lengths are ever seen, and a longer letter is not locked", async () => {
  const sizes = new Set();
  for (const size of [0, 1, 1020, 1021, 2044, 2045, 4092, 8188, 16380, 32764, 32765, 65532]) {
    const sealed = await quilzoSeal(pub, app, 1, about, "x".repeat(size));
    assert.equal(open(sealed, { secret, app, about }).length, size);
    sizes.add(sealed.length - 86);
  }
  assert.deepEqual([...sizes].sort((a, b) => a - b), [1024, 2048, 4096, 8192, 16384, 32768, 65536]);
  // Not with equal: to show how 100,000 bytes differ from null takes minutes.
  assert.ok((await quilzoSeal(pub, app, 1, about, "x".repeat(65533))) === null, "one byte too many");
  assert.ok((await quilzoSeal(pub, app, 1, about, "म".repeat(22000))) === null, "counted in bytes, not letters");
});
