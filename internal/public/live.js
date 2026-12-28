// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0
//
// What changes on a page, as it changes. Each list marked data-live opens
// one event stream; when the stream says it changed, the page is fetched
// again and only that list is swapped for the fresh one, so something
// somebody is halfway through writing is never touched.
//
// And what an app's people keep (data-app): adding one, moving one on and
// looking for one are done where they are, by the same forms and links the
// page has. Without this script they load the page again and do the same.
(function () {
  "use strict";
  if (!window.DOMParser || !window.fetch) {
    return;
  }
  // Placed in the head, so it waits for the lists it looks for.
  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", start);
  } else {
    start();
  }

  function parse(html) {
    return new DOMParser().parseFromString(html, "text/html");
  }

  function start() {
    document.querySelectorAll("[data-live]").forEach(listen);
    if (document.querySelector("[data-app]")) {
      document.documentElement.classList.add("qz-app-js");
      apps();
      document.querySelectorAll("[data-app]").forEach(cards);
    }
  }

  // -- a list that others change ------------------------------------------

  // One stream for each address, whatever number of lists and charts on the
  // page it is for: a browser allows a site six connections at once.
  var streams = {};
  function listen(list) {
    var at = list.getAttribute("data-live");
    if (!window.EventSource) {
      return;
    }
    streams[at] = streams[at] || stream(at);
    var says = streams[at][list.id];
    if (!says || !document.contains(says)) {
      says = document.createElement("p");
      says.className = "visually-hidden";
      says.setAttribute("role", "status");
      list.parentNode.insertBefore(says, list.nextSibling);
      streams[at][list.id] = says;
    }
  }

  // stream listens at an address, and answers the lists it is for: each by
  // its id, with where it is said that it changed.
  function stream(at) {
    var lists = {}, source = null, waiting = false;
    // Held only while the page can be seen: a few tabs left open kept the
    // next page waiting. Back in sight, the lists are asked for again.
    function open() {
      if (source || document.hidden) {
        return;
      }
      source = new EventSource(at);
      source.addEventListener("changed", fresh);
    }
    function close() {
      if (source) {
        source.close();
      }
      source = null;
    }
    function seen() {
      if (document.hidden) {
        close();
      } else if (!source) {
        open();
        fresh();
      }
    }
    document.addEventListener("visibilitychange", seen);
    open();
    return lists;

    function fresh() {
      var ids = Object.keys(lists).filter(function (id) {
        var now = document.getElementById(id);
        return now && now.getAttribute("data-live") === at;
      });
      if (!ids.length) {
        close();
        document.removeEventListener("visibilitychange", seen);
        delete streams[at];
        return;
      }
      // Not under somebody's hand: once they have let go of it.
      var free = ids.filter(function (id) { return !busy(document.getElementById(id)); });
      if (free.length < ids.length && !waiting) {
        waiting = true;
        setTimeout(function () { waiting = false; fresh(); }, 1500);
      }
      if (!free.length) {
        return;
      }
      fetch(location.pathname + location.search, { credentials: "same-origin" })
        .then(function (r) { return r.ok ? r.text() : null; })
        .then(function (html) {
          var page = html && parse(html);
          if (page) {
            free.forEach(function (id) { swap(id, page, lists[id]); });
          }
        })
        .catch(function () {});
    }
    // A stream the server refuses, or that a page from a static host asks
    // for, is closed by the browser and not asked for again until the page
    // is looked at again.
  }

  function busy(list) {
    return list.contains(document.activeElement) && /^(SELECT|INPUT|TEXTAREA)$/.test(document.activeElement.tagName) ||
      list.querySelector(".qz-app-held");
  }

  // swap puts one list as it is in a page just fetched where it is now.
  function swap(id, page, status) {
    var next = page.getElementById(id);
    var current = document.getElementById(id);
    var app = current && current.closest("[data-app]");
    if (app && !next && page.getElementById(app.id)) {
      // What was open here is gone, or is not shown to them any more.
      app.replaceWith(document.importNode(page.getElementById(app.id), true));
      app = document.getElementById(app.id);
      app.querySelectorAll("[data-live]").forEach(listen);
      cards(app);
      say(app);
      history.replaceState(null, "", location.pathname);
      return;
    }
    if (!next || !current) {
      return;
    }
    // What somebody opened to read stays open.
    current.querySelectorAll("details[open][id]").forEach(function (d) {
      var same = page.getElementById(d.id);
      if (same) {
        same.open = true;
      }
    });
    if (next.innerHTML === current.innerHTML) {
      return;
    }
    var were = shown(app);
    var before = current.children.length;
    var says = current.getAttribute("data-live-says");
    var held = focused(current);
    current.replaceWith(document.importNode(next, true));
    refocus(held);
    var added = next.children.length - before;
    status.textContent = "";
    setTimeout(function () {
      status.textContent = says || (added > 0 ? (added === 1 ? "A new post." : added + " new posts.") : "");
    }, 50);
    if (app) {
      cards(app);
      point(app, were);
    }
  }

  // Where somebody was, by its id or its address, to put them back there.
  function focused(area) {
    var el = document.activeElement;
    return el && area.contains(el) ? el.id || el.getAttribute("href") : "";
  }
  function refocus(held) {
    if (!held) {
      return;
    }
    var el = document.getElementById(held);
    if (!el) {
      document.querySelectorAll("[data-app] a").forEach(function (a) {
        if (!el && a.getAttribute("href") === held) {
          el = a;
        }
      });
    }
    if (el) {
      el.focus({ preventScroll: true });
    }
  }

  // -- what an app's people keep ------------------------------------------

  function apps() {
    document.addEventListener("submit", function (e) {
      // Asked of its attributes: a field somebody calls action, matches or
      // closest stands where the form's own would be.
      var form = e.target;
      var app = form.parentNode && form.parentNode.closest && form.parentNode.closest("[data-app]");
      if (!app || !form.hasAttribute("data-app-send") && !form.hasAttribute("data-app-find")) {
        return;
      }
      e.preventDefault();
      if (app.getAttribute("aria-busy") === "true") {
        return;
      }
      var typed = new FormData(form);
      if (form.getAttribute("enctype") === "multipart/form-data") {
        // A photograph takes a while on a slow link, so it is said.
        if (Array.from(typed.values()).some(function (v) { return v.size > 0; })) {
          tell(app, "Sending\u2026");
        }
        load(app, form.getAttribute("action"), typed, false, form.hasAttribute("data-app-more"));
        return;
      }
      var said = new URLSearchParams(typed);
      if (form.hasAttribute("data-app-find")) {
        Array.from(said.keys()).forEach(function (k) { if (!said.get(k)) { said.delete(k); } });
        load(app, form.getAttribute("action") + "?" + said, null, true);
      } else {
        load(app, form.getAttribute("action"), said, false, form.hasAttribute("data-app-more"));
      }
    });
    document.addEventListener("change", function (e) {
      if (e.target.matches("[data-app] [data-app-now]")) {
        var form = e.target.form;
        form.requestSubmit(form.querySelector("button"));
      }
    });
    prints();
    document.addEventListener("app:drawn", prints);
    document.addEventListener("click", function (e) {
      if (e.target.closest && e.target.closest("[data-app-print]")) {
        print();
        return;
      }
      var a = e.target.closest && e.target.closest("[data-app] a[data-app-go]");
      if (!a || e.defaultPrevented || e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey ||
          a.pathname !== location.pathname || a.origin !== location.origin) {
        return;
      }
      e.preventDefault();
      load(a.closest("[data-app]"), a.href, null, true);
    });
    document.addEventListener("app:again", function (e) {
      var app = document.getElementById(e.detail.id);
      if (busy(app)) {
        tell(app, e.detail.says);
      } else {
        load(app, location.pathname + location.search, null, false, false, e.detail.says);
      }
    });
    addEventListener("popstate", function () {
      document.querySelectorAll("[data-app]").forEach(function (app) {
        load(app, location.pathname + location.search, null, false);
      });
    });
  }

  function prints() {
    document.querySelectorAll("[data-app-print]").forEach(function (b) { b.hidden = !window.print; });
  }

  // load asks for the page and puts this one part of it in place. body is
  // what is sent, move whether the address becomes this one, and more
  // whether somebody is adding several. says is what to say of it.
  function load(app, url, body, move, more, says) {
    var id = app.id;
    var held = focused(app);
    app.setAttribute("aria-busy", "true");
    fetch(url, body ? { method: "POST", body: body, credentials: "same-origin" } : { credentials: "same-origin" })
      .then(function (r) {
        return r.text().then(function (html) {
          var away = r.headers.get("Quilzo-Away");
          if (away) {
            // There was no connection, and this device has it (appaway.js).
            app.removeAttribute("aria-busy");
            document.dispatchEvent(new CustomEvent("app:away", { detail: { id: id, kept: away === "kept", why: html } }));
            return;
          }
          var to = new URL(r.url);
          var next = parse(html).getElementById(id);
          if (!next) {
            // Signed out, say, or the page is gone: go where it led.
            if (r.redirected || !body) {
              location.assign(r.url);
              return;
            }
            throw new Error("no answer to show");
          }
          var now = document.getElementById(id);
          if (!now) {
            return;
          }
          var were = shown(now);
          now.replaceWith(document.importNode(next, true));
          var here = document.getElementById(id);
          if (move) {
            history.pushState(null, "", to.pathname + to.search);
          } else if (body && r.ok) {
            // The message is said once: not again when the page is.
            Array.from(to.searchParams.keys()).forEach(function (k) { if (/-done$/.test(k)) { to.searchParams.delete(k); } });
            history.replaceState(null, "", to.pathname + to.search);
          }
          here.querySelectorAll("[data-live]").forEach(listen);
          cards(here);
          if (says) {
            tell(here, says);
          }
          say(here);
          document.dispatchEvent(new CustomEvent("app:drawn"));
          var add = here.querySelector(".qz-app-add");
          if (more && r.ok && add) {
            add.open = true;
            held = (add.querySelector("input:not([type=hidden]):not([tabindex]),textarea,select") || {}).id;
          } else if (body && r.ok && add && !held) {
            // Back where the next one is added from, with what was added in
            // sight.
            add.querySelector("summary").focus({ preventScroll: true });
          }
          if (body && r.ok) {
            point(here, were, true);
          }
          var bad = !r.ok && here.querySelector("details[open] input:not([type=hidden]):not([tabindex]),details[open] textarea");
          refocus(bad ? bad.id : held);
        });
      })
      .catch(function () {
        app.removeAttribute("aria-busy");
        tell(app, body ? "That was not sent. Check your connection and try again." : "That could not be loaded. Check your connection and try again.");
      });
  }

  function tell(app, text) {
    var said = app.querySelector("[data-app-said]");
    if (said) {
      said.textContent = text;
    }
  }

  // What is on the page now that was not a moment ago is pointed out: what
  // somebody just added, brought into sight, and what others add.
  function entries(app) {
    return Array.from(app.querySelectorAll("[data-app-card],tbody tr")).filter(function (c) { return c.querySelector("a"); });
  }
  function shown(app) {
    var there = {};
    if (app) {
      entries(app).forEach(function (c) { there[c.querySelector("a").pathname + c.querySelector("a").search] = true; });
    }
    return there;
  }
  function point(app, were, mine) {
    var first = null, n = 0;
    entries(app).forEach(function (c) {
      if (!were[c.querySelector("a").pathname + c.querySelector("a").search]) {
        c.classList.add("qz-app-new");
        first = first || c;
        n++;
      }
    });
    if (mine && n === 1) {
      first.scrollIntoView({ block: "nearest" });
    }
  }

  // A message that arrives with the page is not read out: said again, it is.
  function say(app) {
    var said = app.querySelector("[data-app-said]");
    var text = said && said.textContent;
    if (text) {
      said.textContent = "";
      setTimeout(function () { said.textContent = text; }, 50);
    }
  }

  // Cards are dragged from one column to another; each has the form that
  // does the same, which is what is sent.
  function cards(app) {
    app.querySelectorAll("[data-app-card]").forEach(function (card) {
      var form = card.querySelector(".qz-app-quick");
      if (!form || !card.closest("[data-app-col]")) {
        return;
      }
      card.draggable = true;
      card.addEventListener("dragstart", function (e) {
        card.classList.add("qz-app-held");
        e.dataTransfer.effectAllowed = "move";
        e.dataTransfer.setData("text/plain", "");
      });
      card.addEventListener("dragend", function () {
        card.classList.remove("qz-app-held");
        over(app, null);
      });
    });
    app.querySelectorAll("[data-app-col]").forEach(function (col) {
      col.addEventListener("dragover", function (e) {
        if (col.getAttribute("data-app-col") && app.querySelector(".qz-app-held")) {
          e.preventDefault();
          over(app, col);
        }
      });
      col.addEventListener("drop", function (e) {
        var card = app.querySelector(".qz-app-held");
        over(app, null);
        if (!card) {
          return;
        }
        e.preventDefault();
        var form = card.querySelector(".qz-app-quick");
        var select = form.querySelector("select");
        card.classList.remove("qz-app-held");
        if (select.value !== col.getAttribute("data-app-col")) {
          select.value = col.getAttribute("data-app-col");
          col.querySelector(".qz-app-cards").prepend(card);
          form.requestSubmit(form.querySelector("button"));
        }
      });
    });
  }
  function over(app, col) {
    app.querySelectorAll(".qz-app-over").forEach(function (c) { c.classList.remove("qz-app-over"); });
    if (col) {
      col.classList.add("qz-app-over");
    }
  }
})();
