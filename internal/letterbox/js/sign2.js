// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Says whether a question came from the owner's computer, and from nobody else.
// There are two signatures on each and both have to be right: one of P-384,
// and one of ML-DSA-87, which a quantum computer does not forge either.
// internal/letterbox/sign2.go makes them, and testdata/signs2.json holds both
// to the same bytes.
//
// Cloudflare has ML-DSA-87 for a program that is put there with the flag
// "webcrypto_modern_algorithms", and only then. Without it nothing is right.

const utf8 = (text) => new TextEncoder().encode(text);
// 6,300 letters are read letter by letter only where the runtime has no quick
// way of its own: that would take a fifth of the time a question has.
const unbase64 = (text) => (Uint8Array.fromBase64 ? Uint8Array.fromBase64(text) : Uint8Array.from(atob(text), (c) => c.charCodeAt(0)));
const POINT = 97, HALF = 96, KEY = POINT + 2592, SIGN = HALF + 4627;

// The key is read once and kept: that takes as long as a check does.
let kept = { text: null };
async function keysOf(text) {
  if (kept.text === text) return kept;
  const key = unbase64(text), { subtle } = crypto;
  if (key.length !== KEY) throw new Error("this is no key to check with");
  const old = await subtle.importKey("raw", key.subarray(0, POINT), { name: "ECDSA", namedCurve: "P-384" }, false, ["verify"]);
  const pq = await subtle.importKey("raw-public", key.subarray(POINT), "ML-DSA-87", false, ["verify"]);
  return (kept = { text, old, pq });
}

// signed answers for a question asked at time, a text, with body, its bytes.
// env has PC, the key to check with, and APP; sign is what came in the head.
export async function signed(env, time, sign, body) {
  try {
    const both = unbase64(sign);
    if (both.length !== SIGN) return false;
    const { old, pq } = await keysOf(env.PC), { subtle } = crypto;
    const sum = Array.from(new Uint8Array(await subtle.digest("SHA-256", body)), (b) => b.toString(16).padStart(2, "0")).join("");
    const said = utf8(["quilzo pc 2", env.APP, time, sum].join("\n"));
    // The quicker one first: who is not this computer gets no further.
    return (await subtle.verify({ name: "ML-DSA-87", context: utf8("quilzo pc 2") }, pq, both.subarray(HALF), said)) &&
      (await subtle.verify({ name: "ECDSA", hash: "SHA-384" }, old, both.subarray(0, HALF), said));
  } catch {
    return false; // a signature that is none
  }
}
