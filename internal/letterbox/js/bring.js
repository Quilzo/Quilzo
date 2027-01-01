// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Fetches the lock (kem.js) when somebody begins to write, so that a page is
// not slower for everybody who only reads it.
//
// quilzoBring(address, sum) gives quilzoSeal. sum is the file's own,
// "sha256-…": nothing else is run in its place, for the page's policy knows
// the same sum. It is put into the page as text, since a browser from before
// July 2022 (Safari) or August 2023 (Firefox) knows a script by its sum only
// there. It throws where the file does not come, and the next call asks for it
// again. Where another file came, the page is older than what is online now: the
// error then has no: "gone", for only opening the page anew helps.
const quilzoBring = (() => {
  "use strict";
  let coming = null;
  const none = (no) => Object.assign(new Error("the lock did not come"), { no });

  async function file(address) {
    const stop = new AbortController(), timer = setTimeout(() => stop.abort(), 30000);
    try {
      // An older one that the browser kept would have another sum.
      const got = await fetch(address, { cache: "no-cache", signal: stop.signal });
      if (got.ok) return await got.text();
    } finally {
      clearTimeout(timer);
    }
    throw none();
  }

  async function fetched(address, sum) {
    const text = await file(address), hash = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(text));
    if ("sha256-" + btoa(String.fromCharCode(...new Uint8Array(hash))) !== sum) throw none("gone");
    // A browser that takes no script from a script wants to be told that this
    // one is meant.
    const kinds = window.trustedTypes, meant = kinds && kinds.createPolicy("quilzo-lock", { createScript: () => text });
    const el = document.createElement("script");
    el.textContent = meant ? meant.createScript("") : text;
    document.head.append(el);
    if (typeof quilzoSeal !== "function") throw none();
    return quilzoSeal;
  }

  return (address, sum) => {
    if (typeof quilzoSeal === "function") return Promise.resolve(quilzoSeal);
    if (!coming) {
      coming = fetched(address, sum);
      coming.catch(() => (coming = null));
    }
    return coming;
  };
})();
