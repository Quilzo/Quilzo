// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Opens what seal.js locks, written a second time with Node's own library so
// that a mistake in one does not hide in the other.
import { createDecipheriv, createECDH, createHash, createHmac } from "node:crypto";
import { readFileSync } from "node:fs";

export const sha = (text) => createHash("sha256").update(text).digest("hex");
export const vectors = JSON.parse(readFileSync(new URL("../../testdata/letters.json", import.meta.url), "utf8"));

// quilzoSeal is the page's own function, taken out of its file.
export const quilzoSeal = new Function(readFileSync(new URL("../seal.js", import.meta.url), "utf8") + "\nreturn quilzoSeal;")();

const mac = (key, ...parts) => createHmac("sha256", key).update(Buffer.concat(parts.map((p) => Buffer.from(p)))).digest();

// open gives the letter inside, or throws.
export function open(sealed, { secret, app, about }) {
  const all = Buffer.from(sealed), mine = createECDH("prime256v1");
  mine.setPrivateKey(Buffer.from(secret, "hex"));
  const enc = all.subarray(5, 70), number = all.readUInt32BE(1);
  const suites = { kem: Buffer.from("4b454d0010", "hex"), all: Buffer.from("48504b45001000010002", "hex") };
  const extract = (suite, salt, label, text) => mac(salt, "HPKE-v1", suite, label, text);
  const expand = (suite, key, label, info, size) => mac(key, [0, size], "HPKE-v1", suite, label, info, [1]).subarray(0, size);
  const zero = Buffer.alloc(32);
  const shared = expand(suites.kem, extract(suites.kem, zero, "eae_prk", mine.computeSecret(enc)), "shared_secret",
    Buffer.concat([enc, mine.getPublicKey()]), 32);
  const context = Buffer.concat([[0], extract(suites.all, zero, "psk_id_hash", ""),
    extract(suites.all, zero, "info_hash", `quilzo letter 1\n${app}\n${number}`)].map((p) => Buffer.from(p)));
  const key = extract(suites.all, shared, "secret", "");
  const d = createDecipheriv("aes-256-gcm", expand(suites.all, key, "key", context, 32), expand(suites.all, key, "base_nonce", context, 12));
  d.setAAD(Buffer.from(about.join("\n")));
  d.setAuthTag(all.subarray(-16));
  const plain = Buffer.concat([d.update(all.subarray(70, -16)), d.final()]), size = plain.readUInt32BE(0);
  if (all[0] !== 1 || plain.subarray(4 + size).some((b) => b)) throw new Error("not a letter as it is meant to be");
  return plain.subarray(4, 4 + size).toString();
}
