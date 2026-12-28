// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package browser

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/cdp"
)

// What is wrong with a page as it is drawn is found at the width it is
// wrong at, and nothing is said of a page that is right or of what cannot
// be known.
func TestAPageIsMeasuredAsItIsDrawn(t *testing.T) {
	path := localChromium(t)
	pages := map[string]string{
		"/good": `<style>body{background:#fff;color:#222}.big{font-size:32px;color:#888}.over{position:relative;height:80px}
			.over img{position:absolute;inset:0;width:100%;height:100%}.over p{position:relative;color:#fff}
			.dark{background:#123;color:#fff}.shade{background:linear-gradient(#000,#fff);color:#777}.sr{position:absolute;width:1px;height:1px;overflow:hidden;color:#eee}</style>
			<h1>Welcome</h1><p class=big>Large words need less</p><div class=over><img src="/dot.svg" alt="A dot"><p>Over a picture</p></div>
			<p class=dark>On something dark</p><p class=shade>On a shade</p><p class=sr>Only heard</p><button disabled style="color:#ddd">Not yet</button>
			<img src="https://elsewhere.example/x.png" alt="Somewhere else">`,
		// A menu laid over the opening is read against the opening.
		"/over": `<style>body{margin:0;background:#fff;color:#222}header{position:absolute;top:0;padding:20px}section{background:#bc4108;color:#fff;padding:90px 20px}
			header a{color:#bc4108}header .ok{color:#fff}</style><header><a class=ok href="/">Ledge</a> <a href="/account">Account</a></header><section><h1>Get on the wall</h1></section>`,
		"/bad": `<style>body{background:#fff;color:#222}.row{width:600px}.faint{color:#ccc}</style>
			<h1>Prices</h1><p class=faint>Forty a night</p><div class=row>Too wide for a phone</div>`,
	}
	site := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dot.svg" {
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = io.WriteString(w, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 9 9"><circle cx="4" cy="4" r="4"/></svg>`)
			return
		}
		page, ok := pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<!doctype html><meta name=viewport content="width=device-width, initial-scale=1"><title>x</title>`+page)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	b, err := cdp.Launch(ctx, cdp.Options{Path: path, Profile: filepath.Join(t.TempDir(), "p"), Stderr: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	base := &url.URL{Scheme: "http", Host: "site.invalid"}
	look := func(at string, phone bool) []string {
		t.Helper()
		out, err := Measure(ctx, b, site, base, at, phone)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, phone := range []bool{false, true} {
		if got := look("/good", phone); len(got) != 0 {
			t.Errorf("a page that is right, phone %v: %q", phone, got)
		}
		if got := look("/over", phone); len(got) != 1 || !strings.Contains(got[0], "“Account”, at 1.0 to 1") {
			t.Errorf("a menu nobody can see over the opening, phone %v: %q", phone, got)
		}
		got := look("/bad", phone)
		has := func(words string) bool {
			return slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, words) })
		}
		if !has("“Forty a night”, at 1.6 to 1 where 4.5 is needed") {
			t.Errorf("phone %v: %q", phone, got)
		}
		if has("“Too wide for a phone” runs 2") != phone {
			t.Errorf("phone %v, and too wide is said as %q", phone, got)
		}
	}
}

// Every form a page has is filled in with the least it takes, and what
// does nothing when it is pressed is named.
func TestFormsAreAnsweredAndIdleButtonsNamed(t *testing.T) {
	at, _ := url.Parse("http://site.invalid/")
	d := ParseDocument(`<h1 id=top>Hello</h1><a href="#top">Up</a><a href="#nowhere">Prices</a><a href="">Book</a><a href="/x">Fine</a>
		<h2 id="कथा">Story</h2><a href="#%E0%A4%95%E0%A4%A5%E0%A4%BE">Our story</a>
		<button type=button>More</button><button popovertarget=top>Open</button>
		<form method=post action="/form/enquiry"><label>Email<input type=email name=email required></label><label>Note<input name=note></label>
			<label>Size<select name=size required><option value="">Choose</option><option>Small</option></select></label>
			<label><input type=checkbox name=ok required>I agree</label><button>Send</button></form>
		<form method=post action="/newsletter/subscribe"><label>Email<input type=email name=e></label><button>Join</button></form>
		<form method=post action="/form/cv"><label>CV<input type=file name=cv required></label><button>Apply</button></form>
		<form method=post action="/account/signout"><button>Sign out</button></form><form action="/search"><label>Find<input name=q></label></form>`, at)
	if got := d.Idle(false); !slices.Equal(got, []string{"Prices", "Book", "More"}) {
		t.Errorf("%q", got)
	}
	if got := d.Idle(true); !slices.Equal(got, []string{"Prices", "Book"}) {
		t.Errorf("with a script on it: %q", got)
	}
	got := d.Answers(time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC))
	if len(got) != 3 || got[0].Action != "/form/enquiry" || len(got[0].Fill) != 3 || got[1].Action != "/newsletter/subscribe" || len(got[1].Fill) != 1 || got[2].Not == "" {
		t.Fatalf("%+v", got)
	}
	for _, f := range got[0].Fill {
		if err := d.Fill(f.Name, f.Value); err != nil {
			t.Error(err)
		}
	}
	sent, err := d.Press(got[0].Press)
	if err != nil {
		t.Fatal(err)
	}
	if want := []Field{{"email", "ada@example.org"}, {"note", ""}, {"size", "Small"}, {"ok", "on"}}; !slices.Equal(sent.Fields, want) {
		t.Errorf("it sends %+v", sent.Fields)
	}
}
