// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Fetches the lock (kem.js) when somebody begins to write, so that a page is
// not slower for everybody who only reads it.
//
// quilzoBring(address, sum) gives quilzoSeal. sum is the file's own,
// "sha256-…", and a browser runs no other file there. It throws where the file
// does not come, and the next call asks for it again.
const quilzoBring = (() => {
  "use strict";
  let coming = null;

  const fetched = (address, sum) => new Promise((done, fail) => {
    const el = document.createElement("script");
    const none = () => fail(new Error("the lock did not come"));
    // A browser that takes no address from a script wants to be told that this
    // one is meant.
    const kinds = window.trustedTypes, meant = kinds && kinds.createPolicy("quilzo-lock", { createScriptURL: () => address });
    el.integrity = sum;
    el.onload = () => (typeof quilzoSeal === "function" ? done(quilzoSeal) : none());
    el.onerror = none;
    el.src = meant ? meant.createScriptURL("") : address;
    document.head.append(el);
    setTimeout(none, 30000);
  });

  return (address, sum) => {
    if (typeof quilzoSeal === "function") return Promise.resolve(quilzoSeal);
    if (!coming) {
      coming = fetched(address, sum);
      coming.catch(() => (coming = null));
    }
    return coming;
  };
})();
