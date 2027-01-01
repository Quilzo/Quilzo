// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// The script of every page that is a file and has a letterbox: it counts the
// visit, and asks the letterbox how it is. What a page has besides that
// somebody writes on is in write.js, which comes only with such a page.
//
// It keeps nothing in the browser, and to what a telephone of 2020 knows.

// quilzo is what the scripts after this one use of it, and null on a page that
// is on its way to another address.
const quilzo = (() => {
  "use strict";
  const told = document.getElementById("qz-box"), box = told ? JSON.parse(told.textContent) : {};
  if (!told) return null;
  if (box.at && location.protocol === "http:" && !window.isSecureContext) {
    // Over http:// a browser has nothing to lock a letter with, and somebody on
    // the way could change the page. On the owner's own computer there is no
    // such way.
    location.replace("https:" + location.href.slice(5));
    return null;
  }

  // Each address of the pages has its own of the letterbox, and another does not
  // answer them.
  if (box.homes && box.homes[location.origin]) box.at = box.homes[location.origin];

  const path = location.pathname.replace(/\/+$/, "") || "/";
  const wait = (ms) => new Promise((done) => setTimeout(done, ms));
  const bytes = (text) => new TextEncoder().encode(text);

  // ask gives the answer, {no: "slow"} when it took too long, and null when
  // nobody answered. It sends nothing a browser would ask permission for first.
  // With account the browser says who is signed in, and with raw the answer may
  // be bytes, as {bytes}.
  async function ask(path, question, sealed, { patience = 30, account = false, raw = false } = {}) {
    const stop = new AbortController(), timer = setTimeout(() => stop.abort(), patience * 1000);
    const how = { credentials: account ? "include" : "omit", referrerPolicy: "no-referrer", cache: "no-store", signal: stop.signal };
    if (question) {
      const head = bytes(JSON.stringify(question) + "\n"), body = new Uint8Array(head.length + (sealed ? sealed.length : 0));
      body.set(head);
      if (sealed) body.set(sealed, head.length);
      Object.assign(how, { method: "POST", body });
    }
    try {
      const got = await fetch(box.at + path, how);
      return raw && got.ok ? { ok: true, bytes: new Uint8Array(await got.arrayBuffer()) } : await got.json();
    } catch {
      return stop.signal.aborted ? { no: "slow" } : null;
    } finally {
      clearTimeout(timer);
    }
  }

  // hello is how the letterbox is just now, with the stamp that everything
  // sent needs. now() is its last answer that had one.
  let now = null;
  async function hello(visit) {
    const got = await ask("/1/hello", Object.assign({ count: false }, visit));
    if (got && got.stamp) now = got;
    return got;
  }

  // visit is what is counted: the page, whether somebody came from another
  // site and which, and the printed code. Nothing, for somebody whose browser
  // asks not to be.
  function visit() {
    const at = new URL(location.href), code = at.searchParams.get("c");
    if (code !== null) {
      at.searchParams.delete("c");
      history.replaceState(history.state, "", at);
    }
    if (navigator.globalPrivacyControl || [navigator.doNotTrack, window.doNotTrack].includes("1")) return null;
    const [how] = performance.getEntriesByType("navigation"), from = document.referrer ? new URL(document.referrer).hostname : "";
    const trial = document.querySelector("[data-try]");
    return { page: path, tried: trial ? trial.getAttribute("data-try") : undefined, first: (!how || how.type === "navigate") && from !== location.hostname, from, code: code || "", count: true };
  }

  // A page that a browser draws ahead of time was not looked at yet.
  const seen = document.prerendering ? new Promise((yes) => document.addEventListener("prerenderingchange", yes, { once: true })) : Promise.resolve();
  // opened is the letterbox's first answer: to the visit, or to a page that has
  // something to send. Without the browser's own cryptography nothing can be
  // locked, and what is not locked is not sent.
  const opened = seen.then(() => {
    const counted = visit(), sends = crypto.subtle && document.querySelector('[data-box="form"], [data-box="book"], [data-qz]');
    return counted || sends ? hello(counted) : null;
  });
  return { box, path, wait, bytes, ask, hello, seen, opened, now: () => now };
})();
