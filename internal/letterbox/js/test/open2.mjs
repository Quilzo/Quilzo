// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Opens what kem.js locks, written a second time with Node's own library so
// that a mistake in one does not hide in the other.
import { createDecipheriv, createECDH, createHash, createHmac } from "node:crypto";
import { readFileSync } from "node:fs";

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");
export const sha = (text) => createHash("sha256").update(text).digest("hex");
export const vectors = JSON.parse(read("../../testdata/letters2.json"));
export const source = read("../kem.js");

// Both are what the page's own file gives, taken out of it.
export const { quilzoSeal, quilzoKEM } = new Function(source + "\nreturn { quilzoSeal, quilzoKEM };")();

const KEM = "ML-KEM-1024";

// halves are the two keys that the 32 bytes kept on the computer stand for.
export async function halves(secret) {
  const all = createHash("shake256", { outputLength: 112 }).update(Buffer.from(secret, "hex")).digest(), old = createECDH("secp384r1");
  old.setPrivateKey(all.subarray(64));
  return { old, pq: await crypto.subtle.importKey("raw-seed", all.subarray(0, 64), KEM, true, ["decapsulateBits"]) };
}

// publicOf is the key a page is given.
export async function publicOf(secret) {
  const { old, pq } = await halves(secret), pub = await crypto.subtle.getPublicKey(pq, ["encapsulateBits"]);
  return new Uint8Array(Buffer.concat([Buffer.from(await crypto.subtle.exportKey("raw-public", pub)), old.getPublicKey()]));
}

const mac = (key, ...parts) => createHmac("sha384", key).update(Buffer.concat(parts.map((p) => Buffer.from(p)))).digest();

// open gives the letter inside, or throws.
export async function open(sealed, { secret, app, about }) {
  const all = Buffer.from(sealed), { old, pq } = await halves(secret);
  if (all.length < 1686 || all[0] !== 2) throw new Error("not a letter as it is meant to be");
  const sent = all.subarray(5, 1573), point = all.subarray(1573, 1670), number = all.readUInt32BE(1);
  const shared = createHash("sha3-256").update(Buffer.from(await crypto.subtle.decapsulateBits(KEM, pq, sent)))
    .update(old.computeSecret(point)).update(point).update(old.getPublicKey()).update("MLKEM1024-P384").digest();
  const suite = Buffer.from("48504b45005100020002", "hex"), zero = Buffer.alloc(48);
  const extract = (salt, label, text) => mac(salt, "HPKE-v1", suite, label, text);
  const expand = (key, label, info, size) => mac(key, [0, size], "HPKE-v1", suite, label, info, [1]).subarray(0, size);
  const context = Buffer.concat([Buffer.from([0]), extract(zero, "psk_id_hash", ""), extract(zero, "info_hash", `quilzo letter 2\n${app}\n${number}`)]);
  const key = extract(shared, "secret", ""), d = createDecipheriv("aes-256-gcm", expand(key, "key", context, 32), expand(key, "base_nonce", context, 12));
  d.setAAD(Buffer.from(about.join("\n")));
  d.setAuthTag(all.subarray(-16));
  const plain = Buffer.concat([d.update(all.subarray(1670, -16)), d.final()]), size = plain.readUInt32BE(0);
  if (size + 4 > plain.length || plain.subarray(4 + size).some((b) => b)) throw new Error("not a letter as it is meant to be");
  return plain.subarray(4, 4 + size).toString();
}

// change does to bytes what one of the wrong ones in the vectors says.
export function change(bytes, { at = 0, xor = 0, set = "", cut = 0, more = 0 }) {
  const out = new Uint8Array(Buffer.concat([bytes, Buffer.alloc(more)])).slice(0, bytes.length + more - cut);
  if (at < out.length) out[at] ^= xor;
  out.set(Buffer.from(set, "hex"), set ? at : 0);
  return out;
}
