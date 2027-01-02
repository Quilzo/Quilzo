// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Locks what somebody writes, in their own browser, so that only the owner's
// computer can open it. Two locks are on every letter, and both have to be
// broken to read it: P-384, which every browser has by itself, and ML-KEM-1024,
// which a quantum computer does not break either. Safari and Firefox do not
// have that one yet, so its half that a page needs is here.
//
// Together they are HPKE in its base mode (RFC 9180) with MLKEM1024-P384,
// HKDF-SHA384 and AES-256-GCM, as Go's crypto/hpke has it.
// internal/letterbox/lock2.go opens it, and testdata/letters2.json holds both
// to the same bytes.
//
// It is a file of its own, fetched when somebody begins to write.

// quilzoKEM is ML-KEM-1024 (FIPS 203) as far as a sender needs it, and the
// SHA-3 (FIPS 202) it is made of.
//
//	encapsulate(pub, random) gives {shared, sent}: 32 bytes that only whoever
//	has the key can work out again, and the 1568 bytes they need for it. It
//	throws for a key that is none.
//	sha3(...parts) is SHA3-256.
//
// What is secret chooses no branch and no place in a list: it is only added,
// multiplied, shifted and masked, all in whole numbers of 32 bits, and never
// divided. How long a browser takes for those it does not promise, and no
// script can. The one thing that is chosen by what it reads, which numbers
// sample() leaves out, reads the public key only.
const quilzoKEM = (() => {
  "use strict";

  // ---- SHA-3

  // A state is 25 numbers of 64 bits, each in two halves, the low one first.
  // TURN and TO are how far each is turned and where it goes, and ROUND what
  // is mixed into the first in each round, as the standard works them out.
  const TURN = [], TO = [], ROUND = [];
  for (let t = 0, x = 1, y = 0, turn = 0; t < 24; t++) {
    [x, y] = [y, (2 * x + 3 * y) % 5];
    turn += t + 1;
    TURN.push(turn % 64);
    TO.push(2 * (x + 5 * y));
  }
  for (let round = 0, bits = 1; round < 24; round++) {
    const halves = [0, 0];
    for (let j = 0; j < 7; j++) {
      const at = (1 << j) - 1;
      if (bits & 1) halves[at >> 5] |= 1 << (at & 31);
      bits = (bits << 1) ^ ((bits >> 7) * 0x171);
    }
    ROUND.push(halves);
  }

  const sum = new Int32Array(10), row = new Int32Array(10);
  function stir(s) {
    for (let round = 0; round < 24; round++) {
      for (let x = 0; x < 10; x++) sum[x] = s[x] ^ s[x + 10] ^ s[x + 20] ^ s[x + 30] ^ s[x + 40];
      for (let x = 0; x < 10; x += 2) {
        const a = (x + 8) % 10, b = (x + 2) % 10;
        const low = sum[a] ^ ((sum[b] << 1) | (sum[b + 1] >>> 31)), high = sum[a + 1] ^ ((sum[b + 1] << 1) | (sum[b] >>> 31));
        for (let y = x; y < 50; y += 10) {
          s[y] ^= low;
          s[y + 1] ^= high;
        }
      }
      let low = s[2], high = s[3];
      for (let i = 0; i < 24; i++) {
        // Turned by 32 or more, the halves have changed places.
        const over = TURN[i] >> 5, n = TURN[i] & 31, to = TO[i], a = over ? high : low, b = over ? low : high;
        low = s[to];
        high = s[to + 1];
        s[to] = (a << n) | (b >>> (32 - n));
        s[to + 1] = (b << n) | (a >>> (32 - n));
      }
      for (let y = 0; y < 50; y += 10) {
        for (let x = 0; x < 10; x++) row[x] = s[y + x];
        for (let x = 0; x < 10; x++) s[y + x] = row[x] ^ (~row[(x + 2) % 10] & row[(x + 4) % 10]);
      }
      s[0] ^= ROUND[round][0];
      s[1] ^= ROUND[round][1];
    }
  }

  // sponge takes the parts in, rate bytes at a time, and gives what to call for
  // each next rate bytes that come out. mark is which function it is.
  function sponge(rate, mark, ...parts) {
    // Every computer a browser runs on writes the low byte of a number first,
    // as the standard does.
    const s = new Int32Array(50), bytes = new Uint8Array(s.buffer);
    let at = 0;
    for (const part of parts) {
      for (let i = 0; i < part.length; i++) {
        bytes[at++] ^= part[i];
        if (at === rate) {
          stir(s);
          at = 0;
        }
      }
    }
    bytes[at] ^= mark;
    bytes[rate - 1] ^= 128;
    return () => {
      stir(s);
      return bytes.slice(0, rate);
    };
  }
  const sha3 = (...parts) => sponge(136, 6, ...parts)().slice(0, 32);

  // ---- Numbers modulo Q

  const Q = 3329;

  // times is a·b/65536, between -Q and Q, for a·b up to 32768·Q (Montgomery).
  // -3327 is 1/Q modulo 65536.
  const times = (a, b) => {
    const p = Math.imul(a, b);
    return (p - Math.imul((Math.imul(p, -3327) << 16) >> 16, Q)) >> 16;
  };
  // near is the same number closest to 0, for one of 16 bits (Barrett).
  const near = (a) => a - Math.imul((Math.imul(a, 20159) + (1 << 25)) >> 26, Q);

  // squeeze is round(x·2^size/Q) modulo 2^size. It divides by Q with a guess
  // that is right or 1 too small: dividing takes longer for some numbers than
  // for others, and these are secret.
  function squeeze(x, size) {
    x = near(x);
    x += (x >> 31) & Q;
    const all = (x << size) + 1664, guess = Math.imul(all >> 7, 20158) >> 19;
    return (guess + ((Q - 1 - (all - Math.imul(guess, Q))) >>> 31)) & ((1 << size) - 1);
  }

  // ---- Polynomials: 256 numbers each

  // ZETA are the powers of 17 that both ways of turn go through, each times
  // 65536 so that times() takes it away again.
  const ZETA = new Int16Array(128);
  for (let i = 0, power = 65536 % Q; i < 128; i++, power = (power * 17) % Q) {
    let at = 0;
    for (let bit = 0; bit < 7; bit++) at |= ((i >> bit) & 1) << (6 - bit);
    ZETA[at] = near(power);
  }

  // ntt turns a polynomial so that two can be multiplied number by number.
  function ntt(p) {
    for (let long = 128, k = 1; long > 1; long >>= 1) {
      for (let from = 0; from < 256; from += 2 * long, k++) {
        for (let i = from; i < from + long; i++) {
          const t = times(ZETA[k], p[i + long]);
          p[i + long] = p[i] - t;
          p[i] += t;
        }
      }
    }
    return p.map(near);
  }

  // back turns it back, and takes the 1/65536 of product() away with it.
  function back(p) {
    for (let long = 2, k = 127; long < 256; long <<= 1) {
      for (let from = 0; from < 256; from += 2 * long, k--) {
        for (let i = from; i < from + long; i++) {
          const t = p[i];
          p[i] = near(t + p[i + long]);
          p[i + long] = times(ZETA[k], p[i + long] - t);
        }
      }
    }
    return p.map((x) => times(x, 1441)); // 65536·65536/128
  }

  // product is the sum of a[j]·b[j], each pair turned, divided by 65536.
  function product(a, b) {
    const out = new Int16Array(256);
    for (let j = 0; j < a.length; j++) {
      for (let i = 0; i < 256; i += 2) {
        const zeta = ZETA[64 + (i >> 2)], a0 = a[j][i], a1 = a[j][i + 1], b0 = b[j][i], b1 = b[j][i + 1];
        out[i] = near(out[i] + times(a0, b0) + times(times(a1, b1), i & 2 ? -zeta : zeta));
        out[i + 1] = near(out[i + 1] + times(a0, b1) + times(a1, b0));
      }
    }
    return out;
  }

  // three reads two numbers of 12 bits out of three bytes.
  const three = (b, at) => [b[at] | ((b[at + 1] & 15) << 8), (b[at + 1] >> 4) | (b[at + 2] << 4)];

  // sample makes one of the 16 polynomials of the key out of its seed.
  function sample(seed, i, j) {
    const out = new Int16Array(256), next = sponge(168, 31, seed, [i, j]);
    for (let n = 0; n < 256;) {
      const block = next();
      for (let at = 0; at < 168; at += 3) for (const x of three(block, at)) if (x < Q && n < 256) out[n++] = x;
    }
    return out;
  }

  // noise is 256 small numbers from -2 to 2.
  function noise(seed, n) {
    const bytes = sponge(136, 31, seed, [n])();
    return new Int16Array(256).map((_, i) => {
      const b = bytes[i >> 1] >> (4 * (i & 1));
      return (b & 1) + ((b >> 1) & 1) - ((b >> 2) & 1) - ((b >> 3) & 1);
    });
  }

  // write puts a polynomial at a place in out, each number in size bits.
  function write(out, at, p, size) {
    for (let i = 0, held = 0, bits = 0; i < 256; i++) {
      held |= squeeze(p[i], size) << bits;
      for (bits += size; bits > 7; bits -= 8, held >>= 8) out[at++] = held;
    }
  }

  // ---- ML-KEM-1024

  const four = [0, 1, 2, 3];

  function encapsulate(pub, random) {
    if (pub.length !== 1568 || random.length !== 32) throw new Error("this is no key to lock with");
    const t = four.map((j) => {
      const p = new Int16Array(256);
      for (let i = 0; i < 256; i += 2) p.set(three(pub, 384 * j + (3 * i) / 2), i);
      if (p.some((x) => x >= Q)) throw new Error("this is no key to lock with");
      return p;
    });
    const seed = pub.subarray(1536), mixed = sponge(72, 6, random, sha3(pub))(), coins = mixed.slice(32, 64);
    const r = four.map((j) => ntt(noise(coins, j))), sent = new Uint8Array(1568);
    for (const i of four) {
      const u = back(product(four.map((j) => sample(seed, i, j)), r)), e = noise(coins, 4 + i);
      write(sent, 352 * i, u.map((x, n) => x + e[n]), 11);
    }
    const v = back(product(t, r)), e = noise(coins, 8);
    // A bit that is 1 is half of Q, and one that is 0 is nothing.
    write(sent, 1408, v.map((x, n) => x + e[n] + (-((random[n >> 3] >> (n & 7)) & 1) & 1665)), 5);
    return { shared: mixed.slice(0, 32), sent };
  }

  return { encapsulate, sha3 };
})();

// quilzoSeal(pub, app, key, about, letter) gives the bytes to send. about is
// what stands outside the letter and cannot be changed without breaking the
// lock. It gives null for a letter that is too long, and throws where either of
// the two locks cannot be put on: a letter with one of them never goes. It also
// throws for a key it would lock to and nobody could open with.
const quilzoSeal = (() => {
  "use strict";
  const bytes = (text) => new TextEncoder().encode(text);
  const none = new Uint8Array(0), version = bytes("HPKE-v1"), suite = bytes("HPKE\0\x51\0\x02\0\x02");
  const curve = { name: "ECDH", namedCurve: "P-384" };

  function join(...parts) {
    const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0));
    let at = 0;
    for (const p of parts) {
      out.set(p, at);
      at += p.length;
    }
    return out;
  }

  // right is that this browser reckons rightly: the lock it makes for a key of
  // nothing but 17 is the one Go makes. A browser with a fault would otherwise
  // lock what nobody can ever open.
  const same = (size) => new Uint8Array(size).fill(17), tried = quilzoKEM.encapsulate(same(1568), same(32));
  const right = quilzoKEM.sha3(tried.shared, tried.sent).slice(0, 8).join() === "128,70,221,224,177,68,125,194";

  async function mac(key, text) {
    // An empty key and one of zeros are the same, and some browsers refuse the
    // empty one.
    const k = await crypto.subtle.importKey("raw", key.length ? key : new Uint8Array(48), { name: "HMAC", hash: "SHA-384" }, false, ["sign"]);
    return new Uint8Array(await crypto.subtle.sign("HMAC", k, text));
  }
  const extract = (salt, label, text) => mac(salt, join(version, suite, bytes(label), text));
  const expand = async (key, label, info, size) => (await mac(key, join([0, size], version, suite, bytes(label), info, [1]))).slice(0, size);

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

  // draw gives 32 bytes that nobody can guess. A browser that only says it drew
  // them gives the same twice, and then ML-KEM would hide nothing. They are
  // looked at to the end, for how soon they differ would say a little of them.
  function draw() {
    const [one, two] = [0, 0].map(() => crypto.getRandomValues(new Uint8Array(32)));
    if (!one.reduce((apart, b, i) => apart | (b ^ two[i]), 0)) throw new Error("this browser cannot lock a letter");
    return one;
  }

  // both makes a secret that is safe as long as either of the two holds, and
  // what the owner's computer needs to work it out as well.
  async function both(pub) {
    const { subtle } = crypto, point = pub.subarray(1568);
    const theirs = await subtle.importKey("raw", point, curve, false, []), mine = await subtle.generateKey(curve, false, ["deriveBits"]);
    const own = new Uint8Array(await subtle.exportKey("raw", mine.publicKey));
    const old = new Uint8Array(await subtle.deriveBits({ name: "ECDH", public: theirs }, mine.privateKey, 384));
    const { shared, sent } = quilzoKEM.encapsulate(pub.subarray(0, 1568), draw());
    if (!right || old.length !== 48 || own.length !== 97) throw new Error("this browser cannot lock a letter");
    return [join(sent, own), quilzoKEM.sha3(shared, old, own, point, bytes("MLKEM1024-P384"))];
  }

  return async (pub, app, key, about, letter) => {
    // Some browsers take a point that is written shorter, and a number that is
    // none would go out as another one. The owner's computer knows neither.
    if (pub.length !== 1665 || !key || key !== key >>> 0) throw new Error("this is no key to lock with");
    const plain = pad(letter);
    if (!plain) return null;
    const [enc, shared] = await both(pub);

    const info = bytes(["quilzo letter 2", app, key].join("\n"));
    const context = join([0], await extract(none, "psk_id_hash", none), await extract(none, "info_hash", info));
    const secret = await extract(shared, "secret", none);
    const aes = await crypto.subtle.importKey("raw", await expand(secret, "key", context, 32), "AES-GCM", false, ["encrypt"]);
    const iv = await expand(secret, "base_nonce", context, 12);
    const locked = await crypto.subtle.encrypt({ name: "AES-GCM", iv, additionalData: bytes(about.join("\n")) }, aes, plain);

    const head = new Uint8Array(5);
    head[0] = 2;
    new DataView(head.buffer).setUint32(1, key);
    return join(head, enc, new Uint8Array(locked));
  };
})();
