// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0
//
// A hand with a field, from the device: a code read by the camera, where
// somebody is, a signature drawn with a finger. The field is there without
// it, to be typed in or given a picture. What the camera sees stays here.
(function (d, w) {
  "use strict";
  d.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest("[data-by-go]");
    if (b) {
      ({ scan: scan, place: place })[b.getAttribute("data-by-go")](b, b.parentNode.querySelector("input"));
    }
  });
  d.addEventListener("app:drawn", ready);
  d.addEventListener("reset", function (e) {
    e.target.querySelectorAll("canvas").forEach(function (c) { c.dispatchEvent(new Event("clear")); });
  });
  if (d.readyState === "loading") {
    d.addEventListener("DOMContentLoaded", ready);
  } else {
    ready();
  }

  // ready shows what this device can do, and leaves the rest hidden.
  function ready() {
    var can = { place: "geolocation" in navigator, scan: "BarcodeDetector" in w && !!navigator.mediaDevices };
    d.querySelectorAll("[data-by-go]").forEach(function (b) { b.hidden = !can[b.getAttribute("data-by-go")]; });
    d.querySelectorAll("[data-by-sign][hidden]").forEach(sign);
  }

  function said(b, text) {
    var s = b.parentNode.querySelector("[data-by-said]");
    if (s) {
      s.textContent = text;
    }
  }

  function place(b, field) {
    said(b, "Finding where you are\u2026");
    navigator.geolocation.getCurrentPosition(function (p) {
      field.value = p.coords.latitude.toFixed(5) + ", " + p.coords.longitude.toFixed(5);
      said(b, "Within " + Math.max(1, Math.round(p.coords.accuracy)) + " m.");
    }, function (err) {
      said(b, err.code === 1 ? "This site is not allowed to ask where you are. You can type it." : "Where you are could not be found. You can type it.");
    }, { enableHighAccuracy: true, timeout: 20000, maximumAge: 0 });
  }

  function scan(b, field) {
    var box = d.createElement("dialog"), film = d.createElement("video"), shut = d.createElement("button"), stream, timer;
    var text = d.createElement("p");
    box.className = "qz-by-scan";
    box.setAttribute("aria-label", "Scan a code");
    text.textContent = "Hold the code in front of the camera.";
    film.muted = film.playsInline = true;
    shut.type = "button";
    shut.className = "btn btn-tonal";
    shut.textContent = "Stop";
    shut.addEventListener("click", function () { box.close(); });
    box.append(text, film, shut);
    box.addEventListener("close", function () {
      clearTimeout(timer);
      if (stream) {
        stream.getTracks().forEach(function (t) { t.stop(); });
      }
      stream = null;
      box.remove();
      b.focus();
    });
    d.body.append(box);
    box.showModal();
    navigator.mediaDevices.getUserMedia({ video: { facingMode: "environment" } }).then(function (s) {
      if (!box.open) {
        s.getTracks().forEach(function (t) { t.stop(); });
        return;
      }
      stream = film.srcObject = s;
      var reads = new w.BarcodeDetector();
      return film.play().then(function look() {
        if (!stream) {
          return;
        }
        reads.detect(film).catch(function () { return []; }).then(function (found) {
          if (stream && found.length && found[0].rawValue) {
            field.value = found[0].rawValue.slice(0, 300);
            if (navigator.vibrate) {
              navigator.vibrate(60);
            }
            box.close();
            said(b, "Read.");
            if (field.type === "search") {
              field.form.requestSubmit();
            }
          } else {
            timer = setTimeout(look, 150);
          }
        });
      });
    }).catch(function () {
      box.close();
      said(b, "The camera could not be used. You can type the number.");
    });
  }

  // sign puts a place to sign over a file field, which keeps what is drawn.
  // Whoever cannot draw types their name, or chooses a picture of it.
  function sign(area) {
    var file = d.getElementById(area.getAttribute("data-by-sign")), c = area.querySelector("canvas"), g = c.getContext("2d");
    var typed = area.querySelector("input"), on = false, drawn = false;
    area.hidden = false;
    function clean() {
      g.fillStyle = "#fff";
      g.fillRect(0, 0, c.width, c.height);
      g.strokeStyle = g.fillStyle = "#111";
      g.lineWidth = 5;
      g.lineCap = g.lineJoin = "round";
      drawn = false;
    }
    function keep() {
      if (!drawn) {
        file.value = "";
        return;
      }
      c.toBlob(function (picture) {
        var files = new DataTransfer();
        files.items.add(new File([picture], "signature.png", { type: "image/png" }));
        file.files = files.files;
      }, "image/png");
    }
    function at(e) {
      var r = c.getBoundingClientRect();
      return [(e.clientX - r.left) * c.width / r.width, (e.clientY - r.top) * c.height / r.height];
    }
    c.addEventListener("pointerdown", function (e) {
      if (e.button) {
        return;
      }
      if (typed.value) {
        typed.value = "";
        clean();
      }
      on = drawn = true;
      c.setPointerCapture(e.pointerId);
      var p = at(e);
      g.beginPath();
      g.moveTo(p[0], p[1]);
      g.lineTo(p[0] + 0.1, p[1]);
      g.stroke();
    });
    c.addEventListener("pointermove", function (e) {
      if (on) {
        (e.getCoalescedEvents ? e.getCoalescedEvents() : [e]).forEach(function (x) {
          var p = at(x);
          g.lineTo(p[0], p[1]);
        });
        g.stroke();
      }
    });
    ["pointerup", "pointercancel"].forEach(function (name) {
      c.addEventListener(name, function () {
        if (on) {
          on = false;
          keep();
        }
      });
    });
    c.addEventListener("clear", clean);
    typed.addEventListener("input", function () {
      clean();
      if (typed.value.trim()) {
        drawn = true;
        g.font = "italic 90px Georgia, 'Times New Roman', serif";
        g.textBaseline = "middle";
        g.fillText(typed.value.trim(), 40, c.height / 2, c.width - 80);
      }
      keep();
    });
    area.querySelector("button").addEventListener("click", function () {
      typed.value = "";
      clean();
      keep();
    });
    clean();
  }
})(document, window);
