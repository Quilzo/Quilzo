// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

// visitors are people who open a web app on this computer, each from an
// address of their own: what one of them sent never counts against another.
type visitors struct {
	t      *testing.T
	origin string
	many   int
}

// one is the next of them.
func (v *visitors) one() *tab {
	v.t.Helper()
	v.many++
	from := &net.TCPAddr{IP: net.IPv4(127, 0, byte(v.many>>8), byte(v.many))}
	b := newTab(v.t, v.origin)
	b.client.Transport = &http.Transport{DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
		_, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		return (&net.Dialer{LocalAddr: from}).DialContext(ctx, "tcp4", net.JoinHostPort("127.0.0.1", port))
	}}
	return b
}

// sendsIn posts a form as a browser does from a page.
func (b *tab) sendsIn(to, page string, form url.Values) (int, string, string) {
	b.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, b.origin+to, strings.NewReader(form.Encode()))
	for k, v := range map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Origin": b.origin,
		"Referer": b.origin + page, "Sec-Fetch-Site": "same-origin"} {
		req.Header.Set(k, v)
	}
	res, err := b.client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Request.URL.RequestURI(), string(body)
}

var (
	postForm1  = regexp.MustCompile(`(?s)<form\b[^>]*\bmethod="post"[^>]*>.*?</form>`)
	formAction = regexp.MustCompile(`\baction="([^"]+)"`)
	oneInput   = regexp.MustCompile(`(?s)<(?:input|textarea|select)\b[^>]*\bname="([^"]+)"[^>]*>`)
	inputValue = regexp.MustCompile(`\bvalue="([^"]*)"`)
	freeTime   = regexp.MustCompile(`name="slot" id="slot-[^"]+" value="(\d+)"`)
)

// formOn is the form of a page: where it is sent, and what it holds as it
// comes, which is what nobody sees and nobody filled in.
func (b *tab) formOn(at string) (to string, holds url.Values) {
	b.t.Helper()
	code, _, page := b.get(at)
	f := postForm1.FindString(page)
	if code != http.StatusOK || f == "" {
		b.t.Fatalf("%s has no form: %d %.300s", at, code, wordsIn(page))
	}
	holds = url.Values{}
	for _, in := range oneInput.FindAllStringSubmatch(f, -1) {
		v := inputValue.FindStringSubmatch(in[0])
		if strings.Contains(in[0], `type="radio"`) || strings.Contains(in[0], `type="checkbox"`) {
			continue
		}
		if v != nil {
			holds.Set(in[1], html.UnescapeString(v[1]))
		} else {
			holds.Set(in[1], "")
		}
	}
	return html.UnescapeString(formAction.FindStringSubmatch(f)[1]), holds
}

func with(v url.Values, more map[string]string) url.Values {
	out := url.Values{}
	for k := range v {
		out.Set(k, v.Get(k))
	}
	for k, x := range more {
		if x == "-" {
			out.Del(k)
		} else {
			out.Set(k, x)
		}
	}
	return out
}

// Somebody says that people may write to them, and publishes. A visitor's
// letter is there under Messages, word for word; and whatever else is sent,
// the visitor is told in plain words what to do, still has what they wrote,
// and the owner has nothing that nobody meant to send.
func TestWhatVisitorsWriteOnThisComputer(t *testing.T) {
	r := insideStudio(t, t.TempDir())
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}, "write": {"yes"}})
	if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "It is published") {
		t.Fatalf("%d %.400s", code, said)
	}
	people := &visitors{t: t, origin: r.ready.Site}
	at, to, holds := "", "", url.Values{}
	_, _, home := people.one().get("/")
	for _, m := range leadsTo.FindAllStringSubmatch(home, -1) {
		if _, _, page := people.one().get(m[1]); strings.Contains(page, `action="/form/`) {
			at = m[1]
		}
	}
	if at == "" {
		t.Fatal("no page that the first one leads to has a form")
	}
	to, holds = people.one().formOn(at)
	t.Logf("on %s, to %s, with %v", at, to, holds)
	var text string
	for k := range holds {
		if k != "name" && k != "email" && holds.Get(k) == "" && k != "website_url" {
			text = k
		}
	}
	time.Sleep(2100 * time.Millisecond)

	said := "Is there a table for six?\r\nOn Friday at 7. We are \"vegetarian\" & <i>hungry</i>. धन्यवाद"
	right := with(holds, map[string]string{"name": "Sita O'Neil", "email": "sita@example.com", text: said})
	sita := people.one()
	code, _, page := sita.sendsIn(to, at, right)
	t.Logf("sent rightly: %d %.300s", code, wordsIn(page))
	if code != http.StatusOK {
		t.Errorf("a letter is answered %d %.300s", code, wordsIn(page))
	}
	// A button pressed twice.
	if code, _, page := sita.sendsIn(to, at, right); code != http.StatusOK {
		t.Errorf("the second press is answered %d %.300s", code, wordsIn(page))
	}
	messages := func() string {
		t.Helper()
		code, _, page := r.get("/forms")
		if code != http.StatusOK {
			t.Fatal(code)
		}
		return page
	}
	page = messages()
	t.Logf("the owner reads %.900s", wordsIn(page))
	for _, want := range []string{"Sita O&#39;Neil", "sita@example.com", "Is there a table for six?", "&lt;i&gt;hungry&lt;/i&gt;", "धन्यवाद"} {
		if !strings.Contains(page, want) {
			t.Errorf("the owner does not read %q", want)
		}
	}
	if n := strings.Count(page, `class="card message`); n != 1 {
		t.Errorf("one letter sent twice is there %d times", n)
	}

	for _, c := range []struct {
		name   string
		change map[string]string
	}{
		{"nothing at all", map[string]string{"name": "", "email": "", text: ""}},
		{"only spaces", map[string]string{"name": "   ", "email": " ", text: " \r\n "}},
		{"no address", map[string]string{"email": ""}},
		{"half an address", map[string]string{"email": "sita@"}},
		{"two addresses", map[string]string{"email": "a@example.com, b@example.com"}},
		{"a line put into the address", map[string]string{"email": "a@example.com\r\nBcc: b@example.com"}},
		{"very many letters", map[string]string{text: strings.Repeat("बहुत ", 9000)}},
		{"marks nobody can read", map[string]string{text: "a\x00b\x1b[31m"}},
		{"what nobody sees is filled in", map[string]string{"website_url": "https://spam.example"}},
		{"no time on it", map[string]string{"form_started": "-"}},
		{"a time somebody wrote", map[string]string{"form_started": "1700000000.abc"}},
		{"too much for anybody", map[string]string{text: strings.Repeat("x", 3<<20)}},
	} {
		who := people.one()
		code, at, page := who.sendsIn(to, at, with(right, c.change))
		words := wordsIn(page)
		t.Logf("%s: %d %s %.420s", c.name, code, at, words)
		if code == http.StatusOK || code >= 500 || words == "" || techWords.MatchString(words) {
			t.Errorf("%s: %d %.300s", c.name, code, words)
		}
		if strings.Contains(page, "<form") && c.change["name"] != "" && !strings.Contains(page, "Sita O&#39;Neil") {
			t.Errorf("%s: what they wrote is gone", c.name)
		}
	}
	if n := strings.Count(messages(), `class="card message`); n != 1 {
		t.Errorf("of letters that were refused the owner has %d", n-1)
	}
	r.end(t)
}

// What an owner asks for with a form of their own, in every kind of question,
// and everything a visitor can answer.
func TestEveryKindOfQuestionOnThisComputer(t *testing.T) {
	r := insideStudio(t, t.TempDir())
	r.press("/build", url.Values{"kind": {"business"}, "name": {"Tea House"}})
	said := func(at string) string {
		u, _ := url.Parse(at)
		return u.Query().Get("m") + u.Query().Get("e")
	}
	makes := func(form url.Values) string {
		t.Helper()
		_, at, _ := r.press("/forms/save", form)
		return said(at)
	}
	notice := "We use it to answer you, and for nothing else."
	for what, form := range map[string]url.Values{
		"no title":          {"notice": {notice}, "field_label": {"Name"}, "field_kind": {"text"}},
		"no question":       {"label": {"Order"}, "notice": {notice}, "field_kind": {"text"}},
		"no notice":         {"label": {"Order"}, "field_label": {"Name"}, "field_kind": {"text"}},
		"a choice of none":  {"label": {"Order"}, "notice": {notice}, "field_label": {"Size"}, "field_kind": {"choice"}},
		"a kind there isnt": {"label": {"Order"}, "notice": {notice}, "field_label": {"Size"}, "field_kind": {"wish"}},
		"a long title":      {"label": {strings.Repeat("मोमो ", 80)}, "notice": {notice}, "field_label": {"Size"}, "field_kind": {"text"}},
	} {
		t.Logf("%s: %q", what, makes(form))
	}
	_, _, page := r.get("/forms")
	kinds := regexp.MustCompile(`(?s)<select id="f-kind".*?</select>`).FindString(page)
	offered := regexp.MustCompile(`<option value="([^"]+)">([^<]*)`).FindAllStringSubmatch(kinds, -1)
	t.Logf("%v", offered)
	for i, k := range offered {
		form := url.Values{"form": {""}, "label": {"Order a cake"}, "notice": {notice}, "field_label": {"Question " + fmt.Sprint(i)}, "field_kind": {k[1]}}
		if i > 0 {
			form.Set("form", "order_a_cake")
		}
		if k[1] == "choice" {
			form.Set("choices", "small, large, \"very\" large & more")
		}
		t.Logf("%s: %q", k[1], makes(form))
	}
	_, _, page = r.get("/page/about")
	t.Logf("the page's own: %.1500s", wordsIn(page))
	r.end(t)
}
