// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package cloudput

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/cloudput/pretend"
)

const boxApp = "0123456789abcdef01234567"

func aBox(name string) Box {
	return Box{Account: acct, Name: BoxName(name), App: boxApp, Sign: bytes.Repeat([]byte{4}, 2689),
		Run:     "box.js",
		Modules: map[string]string{"box.js": "export default {}", "sign.js": "export const signed = 1", "times.js": "export const free = 1"}}
}

// What is sent, to the last byte, as the plan for both ends has it.
func TestTheLetterboxIsDescribedAsAgreed(t *testing.T) {
	s, c := newSky(t)
	at, err := c.PutBox(t.Context(), aBox("bakery"), quiet)
	if err != nil {
		t.Fatal(err)
	}
	it := s.Scripts["bakery-letterbox"]
	if at != "https://bakery-letterbox."+s.Home+".workers.dev" || !it.Open || it.Previews {
		t.Errorf("it is at %s, open %v, with previews %v", at, it.Open, it.Previews)
	}
	before := `{"main_module":"box.js","compatibility_date":"2026-12-01","compatibility_flags":["webcrypto_modern_algorithms"],"bindings":[` +
		`{"type":"durable_object_namespace","name":"BOX","class_name":"Letterbox"},` +
		`{"type":"plain_text","name":"APP","text":"0123456789abcdef01234567"},` +
		`{"type":"plain_text","name":"PC","text":"` + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{4}, 2689)) + `"},` +
		`{"type":"plain_text","name":"PLACE","text":""}],`
	const after = `"observability":{"enabled":false},"tags":["quilzo","quilzo-app-0123456789abcdef01234567"]}`
	p := it.Programs[0]
	if got := string(p.Metadata); got != before+`"migrations":{"new_tag":"v1","steps":[{"new_sqlite_classes":["Letterbox"]}]},`+after {
		t.Errorf("the first time it is %s", got)
	}
	const kind = "application/javascript+module"
	if p.Modules["box.js"] != "export default {}" || p.Modules["sign.js"] != "export const signed = 1" || p.Modules["times.js"] != "export const free = 1" || len(p.Modules) != 3 ||
		p.Kinds["box.js"] != kind || p.Kinds["sign.js"] != kind || p.Kinds["times.js"] != kind {
		t.Errorf("its parts are %q, %q", p.Modules, p.Kinds)
	}

	// A newer one comes into its place, and is told of no change to what it
	// keeps: Cloudflare makes one only once.
	kept := it.Box
	newer := aBox("bakery")
	newer.Sign = bytes.Repeat([]byte{5}, 2689) // another computer
	if _, err := c.PutBox(t.Context(), newer, quiet); err != nil {
		t.Fatal(err)
	}
	if got := string(it.Programs[1].Metadata); !strings.HasSuffix(got, `"text":""}],`+after) || strings.Contains(got, "migrations") {
		t.Errorf("the second time it is %s", got)
	}
	if it.Box != kept || it.Runs != 1 || !bytes.Equal(kept.PC, newer.Sign) {
		t.Errorf("version %d answers, for the key of the computer before: %v", it.Runs, !bytes.Equal(kept.PC, newer.Sign))
	}
}

// One with more online has more modules, and is given a secret or a model only
// while it needs one.
func TestALetterboxIsGivenOnlyWhatItNeeds(t *testing.T) {
	s, c := newSky(t)
	b := aBox("bakery")
	b.Run, b.Modules["parts.js"], b.Modules["money.js"] = "parts.js", "export default {}", "export const part = 1"
	b.Pay, b.Push, b.Model = "whsec_x", `{"kty":"EC"}`, true
	if _, err := c.PutBox(t.Context(), b, quiet); err != nil {
		t.Fatal(err)
	}
	p := s.Scripts["bakery-letterbox"].Programs[0]
	const extra = `,{"type":"secret_text","name":"PAY","text":"whsec_x"},{"type":"secret_text","name":"PUSH","text":"{\"kty\":\"EC\"}"},{"type":"ai","name":"AI"}]`
	if got := string(p.Metadata); !strings.HasPrefix(got, `{"main_module":"parts.js",`) || !strings.Contains(got, extra) || len(p.Modules) != 5 {
		t.Errorf("it is told %s, and has %d modules", got, len(p.Modules))
	}
	if _, err := c.PutBox(t.Context(), aBox("bakery"), quiet); err != nil {
		t.Fatal(err)
	}
	if got := string(s.Scripts["bakery-letterbox"].Programs[1].Metadata); strings.Contains(got, "secret") || strings.Contains(got, `"ai"`) {
		t.Errorf("what it no longer needs it still has: %s", got)
	}
}

func TestALetterboxOfAnotherAppOrAnotherPlaceIsLeftAlone(t *testing.T) {
	s, c := newSky(t)
	if _, err := c.PutBox(t.Context(), aBox("bakery"), quiet); err != nil {
		t.Fatal(err)
	}
	it := s.Scripts["bakery-letterbox"]
	untouched := func(what string) {
		t.Helper()
		if s.Scripts["bakery-letterbox"] != it || len(it.Programs) != 1 || !it.Open {
			t.Errorf("%s: it was touched", what)
		}
	}

	other := aBox("bakery")
	other.App = "ffffffffffffffffffffffff"
	_, err := c.PutBox(t.Context(), other, quiet)
	var of *Marked
	if !errors.Is(err, ErrTaken) || !errors.As(err, &of) || of.App != boxApp {
		t.Errorf("another app's: %v", err)
	}
	if _, err := c.BoxThere(t.Context(), acct, other.Name, other.App); !errors.Is(err, ErrTaken) {
		t.Errorf("asking for another app's: %v", err)
	}
	if err := c.TakeBoxDown(t.Context(), acct, other.Name, other.App); !errors.Is(err, ErrTaken) {
		t.Errorf("taking down another app's: %v", err)
	}
	untouched("another app")

	moved := aBox("bakery")
	moved.Place = "eu"
	if _, err := c.PutBox(t.Context(), moved, quiet); !errors.Is(err, errPlace) {
		t.Errorf("in another place: %v", err)
	}
	untouched("another place")
	moved.Place = "the moon"
	if _, err := c.PutBox(t.Context(), moved, quiet); err == nil {
		t.Error("a place there is none of was taken")
	}

	// The pages and the letterbox are never taken for each other.
	pages := Online{Account: acct, Name: "bakery-letterbox", Version: "v0"}
	p := set(someFiles(1, "x"))
	p.Name, p.App = pages.Name, boxApp
	if _, err := put(t.Context(), c, p, quiet); !errors.Is(err, ErrTaken) {
		t.Errorf("pages in the place of a letterbox: %v", err)
	}
	if err := c.TakeDown(t.Context(), pages, boxApp); !errors.Is(err, ErrTaken) {
		t.Errorf("a letterbox taken down as pages: %v", err)
	}
	untouched("pages")
	calls := s.Calls
	if there, err := c.BoxThere(t.Context(), acct, "bakery", boxApp); err == nil || there {
		t.Error("the name of the pages was taken for the letterbox's")
	}
	if err := c.TakeBoxDown(t.Context(), acct, "bakery", boxApp); err == nil {
		t.Error("the pages were taken down as a letterbox")
	}
	if s.Calls != calls {
		t.Error("something was asked for a name that is no letterbox's")
	}
}

func TestANameTooLongForALetterboxIsRefusedBeforeAnythingIsSent(t *testing.T) {
	s, c := newSky(t)
	for name, ok := range map[string]bool{strings.Repeat("a", 40): true, strings.Repeat("a", 41): false, strings.Repeat("a", 53): false, "": false, "Bakery": false, "a b": false, "../x": false} {
		calls := s.Calls
		_, err := c.PutBox(t.Context(), aBox(name), quiet)
		if ok != (err == nil) {
			t.Errorf("%q: %v", name, err)
		}
		if !ok && s.Calls != calls {
			t.Errorf("%q: something was sent", name)
		}
	}
	if _, err := c.PutBox(t.Context(), aBox(strings.Repeat("a", 41)), quiet); err == nil || !strings.Contains(err.Error(), "40 letters") {
		t.Errorf("it does not say how long it may be: %v", err)
	}
	for _, broken := range []func(*Box){func(b *Box) { b.Run = "" }, func(b *Box) { b.Run = "parts.js" }, func(b *Box) { b.Modules["box.js"] = "" }, func(b *Box) { delete(b.Modules, "sign.js") }, func(b *Box) { delete(b.Modules, "times.js") }, func(b *Box) { b.Sign = nil }, func(b *Box) { b.Sign = b.Sign[:97] }, func(b *Box) { b.Account = "x" }, func(b *Box) { b.App = "x" }} {
		b := aBox("bakery")
		if broken(&b); b.Account != "" {
			if _, err := c.PutBox(t.Context(), b, quiet); err == nil || s.Scripts["bakery-letterbox"] != nil {
				t.Errorf("a letterbox that is not whole went up: %v", err)
			}
		}
	}
}

// Wherever the line is cut, doing it again comes to one whole letterbox, and
// what the one before kept is still there.
func TestACutLineLosesNoLetterbox(t *testing.T) {
	for _, when := range []pretend.When{pretend.Before, pretend.After, pretend.Halfway} {
		for _, newer := range []bool{false, true} {
			for at := 1; ; at++ {
				s, c := newSky(t)
				s.Home = "mine"
				var kept *pretend.Box
				if newer {
					if _, err := c.PutBox(t.Context(), aBox("bakery"), quiet); err != nil {
						t.Fatal(err)
					}
					kept = s.Box("bakery-letterbox")
				}
				n, gone := 0, false
				s.Cut = func(*http.Request) pretend.When {
					if n++; n >= at { // gone for good
						gone = true
						return when
					}
					return pretend.Never
				}
				_, err := c.PutBox(t.Context(), aBox("bakery"), quiet)
				if gone == (err == nil) {
					t.Fatalf("cut %d at %d: %v", when, at, err)
				}
				s.Cut = nil
				if _, err := c.PutBox(t.Context(), aBox("bakery"), quiet); err != nil {
					t.Fatalf("cut %d at %d: trying again: %v", when, at, err)
				}
				it := s.Scripts["bakery-letterbox"]
				if !it.Open || it.Previews || it.Runs != it.Live || it.Migration != "v1" || newer && it.Box != kept {
					t.Errorf("cut %d at %d: open %v, version %d of %d answers", when, at, it.Open, it.Runs, it.Live)
				}
				if !gone {
					if at < 5 {
						t.Errorf("only %d places were tried", at)
					}
					break
				}
				// Once only is mended without anybody hearing of it.
				s, c = newSky(t)
				n = 0
				s.Cut = func(*http.Request) pretend.When {
					if n++; n == at {
						return when
					}
					return pretend.Never
				}
				if _, err := c.PutBox(t.Context(), aBox("bakery"), quiet); err != nil {
					t.Errorf("one answer lost at %d: %v", at, err)
				}
			}
		}
	}
}

func TestALetterboxIsTakenDownWithAllItKeeps(t *testing.T) {
	for _, when := range []pretend.When{pretend.Before, pretend.After} {
		for at := 1; at < 8; at++ {
			s, c := newSky(t)
			if _, err := c.PutBox(t.Context(), aBox("bakery"), quiet); err != nil {
				t.Fatal(err)
			}
			p := set(someFiles(1, "x"))
			p.App = boxApp
			if _, err := put(t.Context(), c, p, quiet); err != nil {
				t.Fatal(err)
			}
			kept := s.Box("bakery-letterbox")
			if there, err := c.BoxThere(t.Context(), acct, "bakery-letterbox", boxApp); err != nil || !there {
				t.Fatalf("it is there %v: %v", there, err)
			}
			n := 0
			s.Cut = func(*http.Request) pretend.When {
				if n++; n == at {
					return when
				}
				return pretend.Never
			}
			if err := c.TakeBoxDown(t.Context(), acct, "bakery-letterbox", boxApp); err != nil {
				t.Errorf("cut %d at %d: %v", when, at, err)
			}
			if s.Scripts["bakery-letterbox"] != nil || s.Scripts["bakery"] == nil {
				t.Errorf("cut %d at %d: it is still there, or the pages are not", when, at)
			}
			if there, err := c.BoxThere(t.Context(), acct, "bakery-letterbox", boxApp); err != nil || there {
				t.Errorf("what is gone is there %v: %v", there, err)
			}
			if err := c.TakeBoxDown(t.Context(), acct, "bakery-letterbox", boxApp); err != nil {
				t.Errorf("taking down what is gone: %v", err)
			}
			// A new one begins with nothing.
			if _, err := c.PutBox(t.Context(), aBox("bakery"), quiet); err != nil {
				t.Fatal(err)
			}
			if now := s.Box("bakery-letterbox"); now == kept || now.Self == kept.Self {
				t.Error("a new letterbox is the one that was taken away")
			}
		}
	}
}

func TestPuttingALetterboxThereCanBeStopped(t *testing.T) {
	s, c := newSky(t)
	ctx, stop := context.WithCancel(t.Context())
	_, err := c.PutBox(ctx, aBox("bakery"), func(what string, _, _ int64) {
		if what == BoxSending {
			stop()
		}
	})
	if !errors.Is(err, context.Canceled) || len(s.Scripts) != 0 {
		t.Errorf("stopped: %v, and %d programs are there", err, len(s.Scripts))
	}
}
