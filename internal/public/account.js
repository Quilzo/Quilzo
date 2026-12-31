// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0
//
// Passkeys for a site's members: creating an account, signing in, and adding
// another key. The server checks everything; this only carries bytes between
// the browser's passkey prompt and the server, because WebAuthn is a browser
// API and there is no way to reach it without a script.
//
// Nothing is stored here, and nothing is read from the page but the buttons
// it wires up. Every message reaches the page through textContent.
(function () {
  "use strict";

  var msg = document.getElementById("account-msg");
  function say(text) {
    if (msg) {
      msg.textContent = text;
    }
  }

  // Base64url both ways: WebAuthn speaks ArrayBuffer and JSON does not.
  function toBytes(s) {
    s = s.replace(/-/g, "+").replace(/_/g, "/");
    while (s.length % 4) {
      s += "=";
    }
    var raw = atob(s);
    var out = new Uint8Array(raw.length);
    for (var i = 0; i < raw.length; i++) {
      out[i] = raw.charCodeAt(i);
    }
    return out;
  }
  function toText(buffer) {
    var bytes = new Uint8Array(buffer);
    var s = "";
    for (var i = 0; i < bytes.length; i++) {
      s += String.fromCharCode(bytes[i]);
    }
    return btoa(s).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  }

  // Every request goes to this page's own address, which is what a site
  // served under a sub-path rewrote; everything else is relative to it.
  var root = (document.body.getAttribute("data-account") || "/account").replace(/\/+$/, "");
  function post(path, body) {
    return fetch(root + path, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      credentials: "same-origin",
      body: JSON.stringify(body || {})
    }).then(function (response) {
      return response.json().catch(function () {
        return {};
      }).then(function (data) {
        if (!response.ok) {
          var err = new Error(data.error || "That did not work. Try again.");
          err.prove = data.prove === true;
          throw err;
        }
        return data;
      });
    });
  }

  function supported() {
    if (!window.PublicKeyCredential) {
      say("This browser cannot use passkeys. Try a current version of Chrome, Edge, Safari or Firefox.");
      return false;
    }
    return true;
  }

  // Where to go after signing in: a path on this site, never anywhere else.
  //
  // Read with the browser's own URL parser, and the parsed address used,
  // rather than the text matched against a pattern. The parser drops tabs
  // and newlines before it looks for a host, so "/\t/evil.example" passed a
  // check for one slash and then went to evil.example straight after a real
  // sign-in. Keeping only the path of the parsed address would not do
  // either: "/.//evil.example" parses to the path "//evil.example", which is
  // another site again once it is assigned on its own.
  function next() {
    var n = new URLSearchParams(location.search).get("next") || "";
    if (!/^\/(?!\/)/.test(n) || n.indexOf("\\") >= 0) {
      return root;
    }
    var u;
    try {
      u = new URL(n, location.href);
    } catch (e) {
      return root;
    }
    return u.origin === location.origin ? u.href : root;
  }

  function registered(credential, challenge, extra) {
    var made = credential.response;
    if (!made.getPublicKey || !made.getPublicKey()) {
      throw new Error("This browser cannot report the passkey in a form this site reads. Use a current browser.");
    }
    var body = {
      challenge: challenge,
      id: credential.id,
      clientDataJSON: toText(made.clientDataJSON),
      authenticatorData: toText(made.getAuthenticatorData()),
      publicKey: toText(made.getPublicKey()),
      algorithm: made.getPublicKeyAlgorithm()
    };
    for (var k in extra) {
      body[k] = extra[k];
    }
    return body;
  }

  function create(start) {
    return navigator.credentials.create({
      publicKey: {
        challenge: toBytes(start.challenge),
        rp: { id: start.rp.id, name: start.rp.name },
        user: {
          id: toBytes(start.user.id),
          name: start.user.name,
          displayName: start.user.displayName
        },
        pubKeyCredParams: [
          { type: "public-key", alg: -7 },
          { type: "public-key", alg: -8 },
          { type: "public-key", alg: -257 }
        ],
        // Verification required, as the site requires it: the browser then
        // offers to set a PIN on a key that has none.
        authenticatorSelection: { residentKey: "required", userVerification: "required" },
        excludeCredentials: (start.exclude || []).map(function (id) {
          return { type: "public-key", id: toBytes(id) };
        }),
        timeout: 120000,
        attestation: "none"
      }
    });
  }

  function byId(id) {
    return document.getElementById(id);
  }

  // The codes as the file has them, with what they are for.
  function codesText() {
    var href = byId("codes-file").getAttribute("href");
    return decodeURIComponent(href.slice(href.indexOf(",") + 1));
  }
  var copy = byId("codes-copy");
  if (copy) {
    copy.hidden = !(navigator.clipboard && navigator.clipboard.writeText);
    copy.addEventListener("click", function () {
      navigator.clipboard.writeText(codesText()).then(function () {
        byId("codes-msg").textContent = "Copied. Paste them somewhere safe.";
      }, function () {
        byId("codes-msg").textContent = "Your browser did not copy them. Save them as a file instead.";
      });
    });
  }
  var print = byId("codes-print");
  if (print) {
    print.hidden = false;
    print.addEventListener("click", function () {
      window.print();
    });
  }

  function showCodes(codes, file) {
    var box = document.getElementById("account-codes");
    var list = document.getElementById("account-code-list");
    if (!box || !list) {
      return;
    }
    list.textContent = "";
    codes.forEach(function (c) {
      var li = document.createElement("li");
      li.textContent = c;
      list.appendChild(li);
    });
    byId("codes-file").setAttribute("href", file);
    box.hidden = false;
    box.querySelector("a.qz-button").href = next();
    // The page is about them now, and is called so.
    var h = byId("account-h");
    if (h) {
      h.textContent = "Save your recovery codes";
      document.title = h.textContent + document.title.slice(document.title.indexOf(" — "));
      h.focus();
    }
  }

  var signup = document.getElementById("signup-form");
  // An invitation opened as a link: the code is after the #, which a
  // browser sends to nobody, and leaves the address bar once it is read.
  var sent = signup && new URLSearchParams(location.hash.slice(1)).get("invite");
  if (sent) {
    var into = signup.querySelector("[name=invite]");
    if (into) {
      into.value = sent;
      into.closest("p").hidden = true;
    }
    history.replaceState(null, "", location.pathname + location.search);
    var hello = document.getElementById("account-h");
    if (hello) {
      hello.textContent = "You are invited";
    }
    var before = document.getElementById("in-h");
    if (before) {
      before.textContent = "Been here before?";
    }
    // Making the account comes before signing in to one.
    var mine = signup.closest("section");
    mine.parentNode.insertBefore(mine, mine.parentNode.querySelector("section"));
    signup.querySelector("[name=name]").focus();
  }
  if (signup) {
    signup.addEventListener("submit", function (e) {
      e.preventDefault();
      if (!supported()) {
        return;
      }
      var button = signup.querySelector("button");
      button.disabled = true;
      say("Follow your device's prompt to make a passkey.");
      var name = signup.querySelector("[name=name]").value;
      var inviteField = signup.querySelector("[name=invite]");
      var invite = inviteField ? inviteField.value : "";
      var challenge = null;
      post("/signup/start", { name: name, invite: invite }).then(function (start) {
        challenge = start.challenge;
        return create(start);
      }).then(function (credential) {
        if (!credential) {
          throw new Error("No passkey was made.");
        }
        return post("/signup/finish", registered(credential, challenge, {}));
      }).then(function (done) {
        // Signed in now: the ways to sign in are no longer the point, and
        // the codes are the one thing on the page to read.
        Array.prototype.forEach.call(document.querySelectorAll("main > section"), function (sec) {
          sec.hidden = sec.id !== "account-codes";
        });
        say("Your account is ready.");
        showCodes(done.codes || [], done.file || "");
      }).catch(function (err) {
        button.disabled = false;
        if (inviteField && err.name !== "NotAllowedError") {
          inviteField.closest("p").hidden = false;
        }
        say(err.name === "NotAllowedError" ? "The passkey prompt was closed. Nothing was made." : err.message);
      });
    });
  }

  // Ask for a passkey, and sign this browser in with it. On an account's own
  // page only that account's passkeys are offered, so that what is asked for
  // next is done to this account and no other.
  function usePasskey() {
    var challenge = null;
    var mine = document.querySelectorAll("form[action$='/passkey/remove'] [name=id]");
    return post("/signin/start").then(function (start) {
      challenge = start.challenge;
      return navigator.credentials.get({
        publicKey: {
          challenge: toBytes(start.challenge),
          rpId: start.rpId,
          allowCredentials: Array.prototype.map.call(mine, function (i) {
            return { type: "public-key", id: toBytes(i.value) };
          }),
          userVerification: "required",
          timeout: 120000
        }
      });
    }).then(function (credential) {
      if (!credential) {
        throw new Error("No passkey was offered.");
      }
      var got = credential.response;
      return post("/signin/finish", {
        challenge: challenge,
        id: credential.id,
        clientDataJSON: toText(got.clientDataJSON),
        authenticatorData: toText(got.authenticatorData),
        signature: toText(got.signature)
      });
    });
  }

  var signin = document.getElementById("signin-button");
  if (signin) {
    signin.addEventListener("click", function () {
      if (!supported()) {
        return;
      }
      signin.disabled = true;
      say("Follow your device's prompt to sign in.");
      usePasskey().then(function () {
        location.assign(next());
      }).catch(function (err) {
        signin.disabled = false;
        say(err.name === "NotAllowedError" ? "The passkey prompt was closed. You are not signed in." : err.message);
      });
    });
  }

  // What changes how the account is signed in to, or ends it, asks for the
  // passkey first. The server refuses it without.
  Array.prototype.forEach.call(document.querySelectorAll("form[data-prove]"), function (form) {
    form.addEventListener("submit", function (e) {
      e.preventDefault();
      if (!supported()) {
        return;
      }
      var button = form.querySelector("button");
      button.disabled = true;
      say("Follow your device's prompt to show it is you.");
      usePasskey().then(function () {
        form.submit();
      }).catch(function (err) {
        button.disabled = false;
        say(err.name === "NotAllowedError" ? "The passkey prompt was closed. Nothing was changed." : err.message);
      });
    });
  });

  var add = document.getElementById("add-passkey");
  if (add) {
    add.addEventListener("click", function () {
      if (!supported()) {
        return;
      }
      add.disabled = true;
      say("Follow your device's prompt to make another passkey.");
      var challenge = null;
      post("/passkey/start").catch(function (err) {
        if (!err.prove) {
          throw err;
        }
        say("First show a passkey you have already.");
        return usePasskey().then(function () {
          say("Now follow the prompt to make another passkey.");
          return post("/passkey/start");
        });
      }).then(function (start) {
        challenge = start.challenge;
        return create(start);
      }).then(function (credential) {
        if (!credential) {
          throw new Error("No passkey was made.");
        }
        var label = document.getElementById("passkey-label");
        return post("/passkey/finish", registered(credential, challenge,
          { label: label ? label.value : "" }));
      }).then(function () {
        location.assign(root + "?done=passkey-added");
      }).catch(function (err) {
        add.disabled = false;
        say(err.name === "NotAllowedError" ? "The passkey prompt was closed. Nothing was added." : err.message);
      });
    });
  }
})();
