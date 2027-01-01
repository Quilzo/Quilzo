// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Runs every test of the letterbox and of the page's script:
//
//	QZ_WORKERD=…/workerd QZ_CHROME=…/chrome node internal/letterbox/js/test/run.mjs
//
// QZ_WORKERD is Cloudflare's own runtime and QZ_CHROME a Chromium. Without one
// of them most would be skipped and look as if they had passed, so this stops
// instead. Each file runs beside the others, with its own letterbox.
import { spawn } from "node:child_process";
import { accessSync, constants, mkdtempSync, readdirSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const here = import.meta.dirname, temporary = mkdtempSync(join(tmpdir(), "qz-letterbox-"));
for (const name of ["QZ_WORKERD", "QZ_CHROME"]) {
  try {
    accessSync(process.env[name] ?? "", constants.X_OK);
  } catch {
    rmSync(temporary, { recursive: true });
    console.error(`${name} has to say where the program is`);
    process.exit(2);
  }
}
const files = readdirSync(here).filter((f) => f.endsWith(".test.mjs")).map((f) => join(here, f));
const run = spawn(process.execPath, ["--test", "--test-timeout=120000", ...files], { stdio: "inherit", env: { ...process.env, TMPDIR: temporary } });
run.on("exit", (code) => {
  rmSync(temporary, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 });
  process.exit(code ?? 1);
});
