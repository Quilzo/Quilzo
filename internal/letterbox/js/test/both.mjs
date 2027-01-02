// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// The browser's half for internal/letterbox/browser_test.go. It is given a list
// on its input: what to lock as a page does, and what to open that was locked
// there. It answers with a list of what came of each.
import { text } from "node:stream/consumers";
import { open, quilzoSeal } from "./open.mjs";

const answers = [];
for (const { pub, secret, app, key, about, letter, sealed } of JSON.parse(await text(process.stdin))) {
  if (pub) {
    const locked = await quilzoSeal(new Uint8Array(Buffer.from(pub, "base64")), app, key, about, letter);
    answers.push({ sealed: locked && Buffer.from(locked).toString("base64") });
    continue;
  }
  try {
    answers.push({ letter: await open(Buffer.from(sealed, "base64"), { secret, app, about }) });
  } catch {
    answers.push({ shut: true });
  }
}
process.stdout.write(JSON.stringify(answers));
