// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// What a page has besides page.js when somebody can write on it, book a time or
// look at their booking: it sends what they wrote to the letterbox, locked, and
// shows the free times. Where it does not run, or nobody answers, the form stays
// hidden and how to reach the shop stands in its place.
//
// It keeps nothing in the browser. What anybody wrote is put on the page as
// text and never as markup. It keeps to what a telephone of 2020 knows.
if (quilzo) (() => {
  "use strict";
  const { box, path, wait, bytes, ask, hello, seen, opened, now } = quilzo;

  // What a visitor reads. The page brings its own words, filled in and in its
  // language, and these are for what it does not bring. What stands in curly
  // brackets is filled in as it is said.
  const words = {
    sending: "Sending…",
    sent: "Thank you. SHOP reads this when it opens its computer.",
    offline: "This device has no internet just now. What you wrote is still here.",
    line: "This device has no internet just now.",
    failed: "That did not go through. What you wrote is still here. Press Send once more, or reach SHOP: REACH",
    many: "Many messages came from your internet connection today. Please reach SHOP: REACH",
    gone: "This page has changed since you opened it. Copy what you wrote and open the page again.",
    closed: "SHOP cannot take this here just now. Please reach it directly: REACH",
    away: "SHOP has not looked here for {days} days. To be sure, please ring: REACH",
    paused: "Bookings are not being taken just now.",
    looking: "Looking for free times…",
    none: "Nothing is free in the next {days} days.",
    later: "Later times",
    earlier: "Earlier times",
    taken: "That time has just been taken. Choose another. What you wrote is still here.",
    booked: "You are booked for {service}, {when} ({zone}).",
    seen: "SHOP sees this when it opens its computer. If it is for today, please ring: REACH",
    keep: "No letter is sent about this, so keep this link. With it you can see or cancel your booking.",
    copy: "Copy the link",
    copied: "The link is copied.",
    calendar: "Add to your calendar",
    cancel: "Cancel this booking",
    sure: "Cancel it now?",
    yes: "Yes, cancel it",
    no: "No, keep it",
    cancelled: "Cancelled. {when} is free again.",
    past: "This booking has already begun, so it cannot be cancelled here. Please ring: REACH",
    wrong: "This link belongs to no booking. Perhaps a part of it is missing.",
    at: "{day} at {time}",
    choose: "Choose a time ({zone})",
    time: "Choose a time.",
    fill: "Fill this in.",
    pick: "Choose one.",
    tick: "Tick this box to send the form.",
    email: "This is not a whole email address. One looks like name@example.com.",
    number: "Write a number, such as 12 or 4.5.",
    date: "Write a day, such as 2026-05-31.",
    long: "This is {count} letters long, and the most is {most}. Make it shorter.",
    size: "What you wrote is too long. Make it shorter.",
  };
  const reach = [box.phone, box.email].filter(Boolean).join(", ");
  for (const key in words) {
    const text = reach ? words[key] : words[key].replace(": REACH", ".");
    words[key] = text.replace(/SHOP|REACH/g, (token) => (token === "SHOP" ? box.shop : reach));
  }
  Object.assign(words, box.words);
  const say = (key, more = {}) => words[key].replace(/\{(\w+)\}/g, (token, name) => (name in more ? more[name] : token));

  // ---- Small tools

  const hex = (b) => Array.from(b, (n) => n.toString(16).padStart(2, "0")).join("");
  const random = (size) => crypto.getRandomValues(new Uint8Array(size));
  let ids = 0;

  // make is a new element with text or others in it.
  function make(tag, about, ...inside) {
    const el = document.createElement(tag);
    for (const name in about) el.setAttribute(name, about[name]);
    el.append(...inside);
    return el;
  }

  // put writes a text, in which the telephone and the e-mail can be pressed.
  function put(el, text) {
    el.textContent = "";
    // Two brackets in a row are a blank somebody has to fill in, all over Quilzo.
    const ways = [ [box.phone, "tel:" + String(box.phone).replace(/[^\d+]/g, "")], [box.email, "mailto:" + encodeURI(box.email)]];
    for (;;) {
      const [next] = ways.filter(([shown]) => shown && text.includes(shown)).sort((a, b) => text.indexOf(a[0]) - text.indexOf(b[0]));
      if (!next) break;
      const at = text.indexOf(next[0]);
      el.append(text.slice(0, at), make("a", { href: next[1] }, next[0]));
      text = text.slice(at + next[0].length);
    }
    el.append(text);
    return el;
  }

  const line = (text, about) => put(make("p", about), text);
  // notice is a text that stands out. What is in one is set out as a column, so
  // the text is a line in it: a link would otherwise stand below its sentence.
  const notice = (text, kind) => make("div", { class: "notice notice-" + kind }, line(text));

  // A form lets its fields go by their names before its own properties: one
  // with a field called "hidden" has no other. So it is asked only for what no
  // field can be called.
  const show = (el, yes) => (yes ? el.removeAttribute("hidden") : el.setAttribute("hidden", ""));

  // ---- Sending

  // send sends something locked. A page that was open for a day has an old
  // stamp, and a quick hand a young one: both get another and try once more.
  // So does one that got no answer, and what came twice is kept once.
  async function send(path, question, sealed) {
    for (let again = false; ; again = true) {
      const got = await ask(path, Object.assign(question, { stamp: now().stamp }), sealed, { patience: 60 });
      if (again || (got && !["stamp", "soon", "old", "later"].includes(got.no))) return got;
      if (got && got.no !== "later") await hello();
      await wait(2100);
    }
  }

  // failed says why something did not go through, or, where nobody wrote
  // anything, why there is nothing to see.
  async function failed(got, wrote = true) {
    if (got) {
      const same = { full: "closed", closed: "closed", many: "many", gone: "gone", paused: "paused", size: "size" };
      return say(same[got.no] || (wrote ? "failed" : "closed"));
    }
    try {
      // A file of the page's own. If that does not come either, the device has
      // no internet and the letterbox is not to blame.
      const here = await fetch("/qz-here.txt?" + hex(random(4)), { cache: "no-store" });
      if (here.ok) return say("closed");
    } catch {
      // No line at all.
    }
    return say(wrote ? "offline" : "line");
  }

  // bring fetches what locks a letter. That begins when somebody begins to
  // write, so that it is there when they send.
  const bring = () => quilzoBring("/qz-lock.js", box.lock);

  async function lock(about, letter) {
    const seal = await bring(), pub = Uint8Array.from(atob(box.pub), (c) => c.charCodeAt(0));
    return seal(pub, box.app, box.key, about, JSON.stringify(letter));
  }

  // ---- What a form and a calendar have in common

  // control finds one box of a form.
  const control = (form, name) => form.querySelector(`[name="${name}"]`);

  // typed is what somebody wrote, without what no keyboard has.
  const typed = (el) => el.value.replace(/[\0-\x08\x0b\x0c\x0e-\x1f\x7f]/g, "");

  // problem is what is wrong with what stands in a box, or nothing.
  function problem(el) {
    const value = typed(el), needed = el.required || el.getAttribute("aria-required") === "true";
    if (el.type === "checkbox") return needed && !el.checked ? say("tick") : "";
    // A browser gives nothing for a number or a day that it cannot read.
    if (el.validity.badInput) return say(el.type === "number" ? "number" : "date");
    if (!value.trim()) return needed ? say(el.tagName === "SELECT" ? "pick" : "fill") : "";
    if (el.type === "email" && !(/^[^\s@<>"]{1,64}@[^\s@<>".]+\.[^\s@<>"]+$/.test(value) && value.length < 255)) return say("email");
    const count = Array.from(value).length, most = el.maxLength > 0 ? el.maxLength : 4000;
    return count > most ? say("long", { count, most }) : "";
  }

  // mark ties a problem to its box, so that it is read out with it, and takes
  // it away again when there is none.
  function mark(el, text, before = el) {
    if (!el.id) el.id = "qz-" + ++ids;
    const id = "problem-" + el.id, old = document.getElementById(id);
    const about = (el.getAttribute("aria-describedby") || "").split(" ").filter((d) => d && d !== id);
    if (old) old.remove();
    el.removeAttribute("aria-invalid");
    if (text) {
      before.parentNode.insertBefore(make("span", { class: "field-problem", id }, text), before);
      about.unshift(id);
      if (el.type !== "radio") el.setAttribute("aria-invalid", "true");
    }
    if (about.length) el.setAttribute("aria-describedby", about.join(" "));
    else el.removeAttribute("aria-describedby");
  }

  // writer looks after a form that somebody fills in: it looks over what they
  // wrote, sends it once however often they press, and says what became of it.
  // What they wrote stays where it is until it arrived.
  function writer(form, { look, post, done }) {
    const note = make("div", { role: "status" }), opened = Date.now();
    let busy = false;
    form.setAttribute("novalidate", "");
    form.addEventListener("focusin", () => bring().catch(() => {}), { once: true });
    form.appendChild(note);
    const button = form.querySelector('[type="submit"], button:not([type])');
    const tell = (...inside) => {
      note.textContent = "";
      note.append(...inside);
    };
    form.addEventListener("submit", async (event) => {
      event.preventDefault();
      if (busy) return;
      tell();
      const wrong = look();
      if (wrong) return wrong.focus();
      busy = true;
      if (button) button.setAttribute("aria-disabled", "true");
      tell(line(say("sending"), { class: "muted" }));
      try {
        const trap = control(form, "website_url");
        const got = await post({ page: path, trap: trap ? trap.value : "", took: Date.now() - opened });
        if (got && got.ok) await done(got);
        else if (got && got.no === "said") tell();
        else tell(notice(await failed(got), "critical"));
      } catch (e) {
        // The lock did not come, or this browser cannot put it on. It says no
        // where the page is older than what is online now.
        tell(notice(await failed(e.no ? e : null), "critical"));
      }
      busy = false;
      if (button) button.removeAttribute("aria-disabled");
    });
    return () => busy;
  }

  // instead puts an answer where a form was, and goes there, so that somebody
  // who does not see it hears it.
  function instead(form, answer) {
    answer.setAttribute("tabindex", "-1");
    form.parentNode.insertBefore(answer, form);
    show(form, false);
    answer.focus();
  }

  // ---- What another script adds to a form or a booking

  // beside takes in what the script of another part has for them, and each of
  // these may be left out. Those that may wait are add, again and sent.
  //
  //   look(form)                  an element with something wrong in it, which
  //                               it said there, or nothing
  //   add(form, asked, letter)    adds to what the letterbox is told (asked) and
  //                               to what is locked (letter), in which the
  //                               answers are values. {no: "said"} stops it,
  //                               where the person was told why
  //   again(form, got, asked)     the letterbox said no: true where that is
  //                               mended and it is to go once more
  //   sent(form, got, answer)     it arrived, and answer is what will stand in
  //                               the form's place. True where this leads on to
  //                               another page itself
  //   booking(got, code, answer)  the page of a booking: adds to what is shown
  const others = [];
  const beside = (part) => void others.push(part);

  async function added(form, asked, letter) {
    for (const part of others) {
      const no = part.add && (await part.add(form, asked, letter));
      if (no && no.no) return no;
    }
    return null;
  }

  // goes locks a letter and sends it, with what the others have for it. about is
  // what it is locked for, by what is asked.
  async function goes(form, to, asked, letter, about) {
    const no = await added(form, asked, letter);
    if (no) return no;
    const sealed = await lock(about, letter);
    if (!sealed) return { no: "size" };
    for (let tries = 0; ; tries++) {
      const got = await send(to, asked, sealed);
      if (!got || got.ok || tries > 2) return got;
      let mended = false;
      for (const part of others) if (part.again && (await part.again(form, got, asked))) mended = true;
      if (!mended) return got;
    }
  }

  // arrived has the others hear that it did, and says whether one of them leads
  // on from here. It did arrive, so a fault in one of them says nothing else.
  async function arrived(form, got, answer) {
    let leads = false;
    for (const part of others) {
      try {
        if (part.sent && (await part.sent(form, got, answer))) leads = true;
      } catch {
        // What one has to add is missing, and the thanks stand.
      }
    }
    return leads;
  }

  const wrongIn = (form) => others.reduce((first, part) => first || (part.look && part.look(form)) || null, null);

  // ---- A form

  function letter(form) {
    const about = { name: form.getAttribute("data-name"), ver: form.getAttribute("data-ver") };
    let last = "", id = "";
    // A box that is asked only after another answer is not there until then.
    const boxes = () => Array.from(form.querySelectorAll("input, select, textarea")).filter((el) =>
      el.name && el.name !== "website_url" && !["hidden", "submit", "button", "file"].includes(el.type) && el.getClientRects().length);

    writer(form, {
      look() {
        let first = null;
        for (const el of boxes()) {
          const text = problem(el);
          mark(el, text);
          if (text && !first) first = el;
        }
        return first || wrongIn(form);
      },
      async post(more) {
        const values = {};
        for (const el of boxes()) if (!["checkbox", "radio"].includes(el.type) || el.checked) values[el.name] = typed(el);
        // The same once more has the same number, so that it is there once. Of
        // a file it is enough to know which one it is.
        const files = Array.from(form.querySelectorAll('input[type="file"]')).map((el) => Array.from(el.files).map((f) => [f.name, f.size, f.lastModified]));
        const now = JSON.stringify([values, files]);
        if (now !== last) id = hex(random(16));
        last = now;
        return goes(form, "/1/put", Object.assign({ id, key: box.key }, about), Object.assign({ values }, more), ["form", about.name, about.ver, id, ""]);
      },
      async done(got) {
        const next = form.getAttribute("data-next"), answer = notice(form.getAttribute("data-thanks") || say("sent"), "positive");
        const leads = await arrived(form, got, answer);
        HTMLFormElement.prototype.reset.call(form);
        last = "";
        if (leads) return;
        if (next) location.assign(next);
        else instead(form, answer);
      },
    });
  }

  // ---- A calendar

  function calendar(form) {
    const service = form.getAttribute("data-service"), code = btoa(String.fromCharCode(...random(16))).replace(/\+/g, "-").replace(/\//g, "_").replace(/=/g, "");
    const id = hex(random(16)), fields = ["name", "email", "phone", "note"];
    let times = form.querySelector("fieldset");
    if (!times) form.insertBefore((times = make("fieldset", { class: "slots" })), form.firstChild);
    const legend = times.querySelector("legend") || times.insertBefore(make("legend"), times.firstChild);
    const news = make("p", { role: "status", class: "muted", tabindex: "-1" }), days = make("div", { class: "slots" }), turn = make("p");
    times.append(news, days, turn);
    // The first days of the weeks gone through, the one shown last.
    let weeks = [""], looked = 0, zone = "";
    const nth = ++ids; // one page may have two calendars of one service

    const chosen = () => days.querySelector("input:checked");

    function day({ words: name, times: list }) {
      const row = make("div", { class: "slot-times" });
      for (const [start, time] of list) {
        const slot = `slot-${nth}-${start}`, label = make("label", { class: "slot", for: slot });
        label.append(make("span", { class: "visually-hidden" }, name + ", "), time);
        row.append(make("input", { class: "slot-input", type: "radio", name: "slot", id: slot, value: start, required: "",
          "data-when": say("at", { day: name, time }) }), label);
      }
      return make("div", { class: "slot-day" }, make("p", { class: "slot-date" }, name), row);
    }

    const turner = (key, to) => {
      const b = make("button", { type: "button", class: "btn btn-outlined" }, say(key));
      b.addEventListener("click", async () => {
        if (await load(to)) (days.querySelector("input") || news).focus();
      });
      return b;
    };

    // load shows the free times of the last of some weeks, or looks again at
    // those that are open. What was chosen stays chosen while it is free.
    async function load(to = weeks) {
      news.textContent = say("looking");
      const got = await ask(`/1/free?s=${encodeURIComponent(service)}&from=${to[to.length - 1]}`);
      const was = chosen(), held = was === document.activeElement;
      if (!got || !got.days) {
        put(news, await failed(got, false));
        return false;
      }
      weeks = to;
      looked = Date.now();
      zone = got.zone;
      if (!legend.textContent) legend.textContent = say("choose", { zone });
      days.textContent = turn.textContent = "";
      days.append(...got.days.map(day));
      news.textContent = got.days.length ? "" : say("none", { days: got.ahead || 60 });
      const same = was && document.getElementById(was.id);
      if (same) {
        same.checked = true;
        if (held) same.focus();
      }
      if (weeks.length > 1) turn.append(turner("earlier", weeks.slice(0, -1)), " ");
      if (got.next) turn.append(turner("later", weeks.concat(got.next)));
      return true;
    }

    const busy = writer(form, {
      look() {
        const first = days.querySelector("input"), list = fields.map((name) => control(form, name)).filter(Boolean);
        if (!first) {
          // The times never came, or there were none. Somebody who presses on
          // has them looked up once more.
          load();
          return news;
        }
        mark(first, chosen() ? "" : say("time"), days);
        const wrong = list.filter((el) => (mark(el, problem(el)), el.hasAttribute("aria-invalid")));
        return chosen() ? wrong[0] || wrongIn(form) : first;
      },
      async post(more) {
        const { value, dataset } = chosen(), letter = {};
        for (const name of fields) letter[name] = control(form, name) ? typed(control(form, name)).trim() : "";
        const hash = hex(new Uint8Array(await crypto.subtle.digest("SHA-256", bytes("quilzo booking " + code))));
        // The number and the code stay the same until it is booked: if an
        // answer gets lost, the next press finds that booking and makes no
        // second one.
        const got = await goes(form, "/1/book", { service, start: +value, id, code: hash, key: box.key }, Object.assign(letter, { code }, more), ["book", service, value, id, hash]);
        if (got && got.no === "taken") {
          await load();
          const first = days.querySelector("input");
          if (!first) return got;
          mark(first, say("taken"), days);
          first.focus();
          return { no: "said" };
        }
        return got && Object.assign({ service, start: +value, when: dataset.when, zone }, got);
      },
      async done(got) {
        const answer = booked(got, code);
        const leads = await arrived(form, Object.assign({ code }, got), answer);
        HTMLFormElement.prototype.reset.call(form);
        if (!leads) instead(form, answer);
      },
    });
    // Times that were looked up a while ago are old when somebody comes back.
    document.addEventListener("visibilitychange", () => {
      if (!document.hidden && !busy() && Date.now() - looked > 300000) load();
    });
    load();
  }

  // ---- A booking

  // when is the time of a booking on the clock of the shop, as the letterbox
  // says it, and for a day it no longer knows as the browser does.
  function when({ when: said, start }) {
    if (said) return said;
    const part = (how) => new Intl.DateTimeFormat("en-GB", Object.assign({ timeZone: box.zone || undefined }, how)).format(start * 1000);
    return say("at", { day: part({ weekday: "long", day: "numeric", month: "long" }).replace(",", ""), time: part({ hour: "2-digit", minute: "2-digit" }) });
  }
  const title = ({ title: said, service }) => said || (box.services || {})[service] || service;

  // entry is the file that puts a booking in somebody's calendar.
  function entry(got, link) {
    const moment = (unix) => new Date(unix * 1000).toISOString().replace(/[-:]|\.\d+/g, "");
    const plain = (text) => text.replace(/[\\;,]/g, "\\$&").replace(/\s+/g, " ");
    // A line is at most 75 bytes, and a letter at most 4.
    const fold = (text) => (bytes(text).length > 75 ? text.match(/.{1,18}/gu).join("\r\n ") : text);
    return new Blob([ ["BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//Quilzo//Letterbox//EN", "BEGIN:VEVENT", `UID:${got.number}@quilzo`,
      "DTSTAMP:" + moment(Date.now() / 1000), "DTSTART:" + moment(got.start), ...(got.minutes ? ["DTEND:" + moment(got.start + got.minutes * 60)] : []),
      "SUMMARY:" + plain(`${title(got)}, ${box.shop}`), "DESCRIPTION:" + plain(say("keep")) + "\\n" + link, "URL:" + link,
      "END:VEVENT", "END:VCALENDAR", ""].map(fold).join("\r\n")], { type: "text/calendar" });
  }

  // booked is what somebody reads who has a booking.
  function booked(got, code) {
    const link = `${location.origin}/booking#${got.number}.${code}`, shown = make("a", { href: link }, link), news = make("p", { role: "status" });
    const copy = make("button", { type: "button", class: "btn" }, say("copy"));
    copy.addEventListener("click", async () => {
      news.textContent = "";
      try {
        await navigator.clipboard.writeText(link);
      } catch {
        // An old browser copies what is marked. If it does not even do that,
        // it is marked and the person can.
        getSelection().selectAllChildren(shown);
        if (!document.execCommand("copy")) return;
      }
      news.textContent = say("copied");
    });
    return make("div", { class: "notice notice-positive booked" },
      line(say("booked", { service: title(got), when: when(got), zone: got.zone }), { class: "lead" }), line(say("seen")), line(say("keep")), make("p", {}, shown),
      make("div", { class: "actions" }, copy,
        make("a", { class: "btn btn-outlined", download: "booking.ics", href: URL.createObjectURL(entry(got, link)) }, say("calendar"))), news);
  }

  // mine is the page of one booking. Its number and code stand behind the # of
  // the address, which a browser sends to nobody.
  async function mine(place) {
    const [, number, code] = /^#([\w-]+)\.([\w-]+)$/.exec(location.hash) || [];
    if (!number) return;
    let got = null;
    const tell = (...inside) => {
      const answer = make("div", { tabindex: "-1" }, ...inside);
      for (const part of got && got.ok ? others : []) {
        try {
          if (part.booking) part.booking(got, code, answer);
        } catch {
          // The booking is shown without what one has to add.
        }
      }
      place.textContent = "";
      place.append(answer);
      reveal(place);
      answer.focus();
    };
    got = await ask("/1/mine", { number, code });
    if (!got || !got.ok) return tell(notice(got && got.no === "booking" ? say("wrong") : await failed(got, false), "critical"));
    got.number = number;
    const gone = () => tell(notice(say("cancelled", { when: when(got) }), "positive"));
    if (got.state === "cancelled") return gone();
    if (got.state === "past") return tell(notice(say("past"), "caution"));

    const news = make("div", { role: "status" }), foot = make("div", { class: "actions" });
    const press = (key, kind, work) => {
      const b = make("button", { type: "button", class: "btn" + kind }, say(key));
      b.addEventListener("click", work);
      return b;
    };
    const first = press("cancel", " btn-outlined", () => {
      // One press too many must not cost somebody their time.
      foot.textContent = "";
      const keep = press("no", "", () => {
        foot.textContent = "";
        foot.append(first);
        first.focus();
      });
      foot.append(make("p", {}, say("sure")), press("yes", " btn-outlined", cancel), keep);
      keep.focus();
    });
    let busy = false;
    async function cancel() {
      if (busy) return;
      busy = true;
      news.textContent = say("sending");
      const over = await ask("/1/cancel", { number, code });
      busy = false;
      if (over && over.ok) {
        Object.assign(got, over);
        return gone();
      }
      news.textContent = "";
      news.append(notice(over && over.no === "past" ? say("past") : await failed(over, false), "critical"));
    }
    foot.append(first);
    tell(booked(got, code), foot, news);
  }

  // ---- The page as it opens

  // reveal shows a form, and hides what stood in its place.
  function reveal(el) {
    const other = el.previousElementSibling;
    if (other && other.hasAttribute("data-box-else")) show(other, false);
    show(el, true);
  }

  async function start() {
    await seen;
    const places = Array.from(document.querySelectorAll("[data-box]")), kind = (el) => el.getAttribute("data-box");
    // Without the browser's own cryptography nothing can be locked, and what
    // is not locked is not sent.
    const forms = crypto.subtle ? places.filter((el) => ["form", "book"].includes(kind(el))) : [];
    for (const place of places.filter((el) => kind(el) === "mine")) {
      mine(place);
      addEventListener("hashchange", () => mine(place));
    }
    if (!forms.length) return;

    // It is asked again when nobody answers: a line comes back, and so does a
    // letterbox.
    let got = await opened;
    for (let pause = 4; !now() && pause < 300; pause *= 2) {
      if (got && got.no !== "slow" && got.no !== "later") return;
      await Promise.race([wait(pause * 1000), new Promise((back) => addEventListener("online", back, { once: true }))]);
      got = await hello();
    }
    const is = now();
    if (!is) return;
    for (const form of forms) {
      const isForm = kind(form) === "form";
      if (isForm && is.closed.includes(form.getAttribute("data-name"))) continue;
      if (!isForm && is.paused) {
        form.parentNode.insertBefore(line(say("paused"), { class: "muted" }), form);
        continue;
      }
      reveal(form);
      if (is.away >= 14) form.parentNode.insertBefore(notice(say("away", { days: is.away }), "caution"), form);
      (isForm ? letter : calendar)(form);
    }
  }

  // What the scripts of other parts of a page use, which come after this one.
  Object.assign(quilzo, { say, hex, random, make, put, line, notice, show, reveal, send, failed, bring, lock, control, typed, problem, mark, writer, instead, beside });
  start();
})();
