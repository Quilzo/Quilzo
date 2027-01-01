// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Locks what somebody writes, in their own browser, so that only the owner's
// computer can open it. This is HPKE in its base mode (RFC 9180), with the
// curve P-256, HKDF-SHA256 and AES-256-GCM: what every browser has by itself.
// internal/letterbox/seal.go opens it, and testdata/letters.json holds both to
// the same bytes.
//
// quilzoSeal(pub, app, key, about, letter) gives the bytes to send. about is
// what stands outside the letter and cannot be changed without breaking the
// lock. It gives null for a letter that is too long.
const quilzoSeal = (() => {
  "use strict";
  const bytes = (text) => new TextEncoder().encode(text);
  const none = new Uint8Array(0), version = bytes("HPKE-v1");
  const curve = { name: "ECDH", namedCurve: "P-256" };
  const letters = bytes("KEM\0\x10"), lock = bytes("HPKE\0\x10\0\x01\0\x02");

  function join(...parts) {
    const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0));
    let at = 0;
    for (const p of parts) {
      out.set(p, at);
      at += p.length;
    }
    return out;
  }

  async function mac(key, text) {
    // An empty key and one of zeros are the same, and some browsers refuse the
    // empty one.
    const k = await crypto.subtle.importKey("raw", key.length ? key : new Uint8Array(32), { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
    return new Uint8Array(await crypto.subtle.sign("HMAC", k, text));
  }
  const extract = (suite, salt, label, text) => mac(salt, join(version, suite, bytes(label), text));
  const expand = async (suite, key, label, info, size) =>
    (await mac(key, join([0, size], version, suite, bytes(label), info, [1]))).slice(0, size);

  // pad hides how long a letter is: every one is as long as one of seven.
  function pad(letter) {
    const text = bytes(letter);
    let size = 1024;
    while (size < text.length + 4) size *= 2;
    if (size > 65536) return null;
    const out = new Uint8Array(size);
    new DataView(out.buffer).setUint32(0, text.length);
    out.set(text, 4);
    return out;
  }

  return async (pub, app, key, about, letter) => {
    const plain = pad(letter), { subtle } = crypto;
    if (!plain) return null;
    const mine = await subtle.generateKey(curve, false, ["deriveBits"]);
    const enc = new Uint8Array(await subtle.exportKey("raw", mine.publicKey));
    const theirs = await subtle.importKey("raw", pub, curve, false, []);
    const both = new Uint8Array(await subtle.deriveBits({ name: "ECDH", public: theirs }, mine.privateKey, 256));
    const shared = await expand(letters, await extract(letters, none, "eae_prk", both), "shared_secret", join(enc, pub), 32);

    const info = bytes(["quilzo letter 1", app, key].join("\n"));
    const context = join([0], await extract(lock, none, "psk_id_hash", none), await extract(lock, none, "info_hash", info));
    const secret = await extract(lock, shared, "secret", none);
    const aes = await subtle.importKey("raw", await expand(lock, secret, "key", context, 32), "AES-GCM", false, ["encrypt"]);
    const iv = await expand(lock, secret, "base_nonce", context, 12);
    const locked = await subtle.encrypt({ name: "AES-GCM", iv, additionalData: bytes(about.join("\n")) }, aes, plain);

    const head = new Uint8Array(5);
    head[0] = 1;
    new DataView(head.buffer).setUint32(1, key);
    return join(head, enc, new Uint8Array(locked));
  };
})();
