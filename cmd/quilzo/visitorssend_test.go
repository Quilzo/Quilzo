// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	kindsOfAnswer = regexp.MustCompile(`(?s)<select id="f-kind".*?</select>`)
	oneOfThem     = regexp.MustCompile(`<option value="([^"]+)"[^>]*>([^<]*)`)
	// namesInside are the short names a form and a question are known by in
	// the files, which nobody gave and nobody knows.
	namesInside = regexp.MustCompile(`\w_\w|[<>{}]|"`)
)

// asksWith presses Save under Make a form, and answers with what is said.
func (r *oneDeskRun) asksWith(form url.Values) string {
	r.t.Helper()
	code, at, page := r.press("/forms/save", form)
	u, err := url.Parse(at)
	if err != nil || code != http.StatusOK {
		r.t.Fatalf("%d %s: %.300s", code, at, wordsIn(page))
	}
	said := u.Query().Get("m") + u.Query().Get("e")
	if said == "" || techWords.MatchString(said) || namesInside.MatchString(said) {
		r.t.Errorf("%v is answered %q", form, said)
	}
	return said
}

// A form somebody makes for their web app, question by question, as people do:
// with something forgotten, with names the program needs for itself, the same
// question twice. Each is kept or it is said in plain words what is missing.
// A question that was a mistake is taken away again, and so is the form.
func TestAFormIsMadeByHandInEveryWay(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"business"}, "name": {"Tea House"}})
	const notice = "We use it to answer you, and for nothing else."
	for what, c := range map[string]struct {
		form url.Values
		says string
	}{
		"no title":        {url.Values{"notice": {notice}, "field_label": {"Name"}, "field_kind": {"line"}}, "Give the form a title."},
		"no question":     {url.Values{"label": {"Order"}, "notice": {notice}, "field_kind": {"line"}}, "Write the question."},
		"no promise":      {url.Values{"label": {"Order"}, "field_label": {"Name"}, "field_kind": {"line"}}, "Write what you do with what they send."},
		"nothing chosen":  {url.Values{"label": {"Order"}, "notice": {notice}, "field_label": {"Size"}, "field_kind": {"choice"}}, "Write what they can choose"},
		"only commas":     {url.Values{"label": {"Order"}, "notice": {notice}, "field_label": {"Size"}, "field_kind": {"choice"}, "choices": {" , ,"}}, "Write what they can choose"},
		"no kind":         {url.Values{"label": {"Order"}, "notice": {notice}, "field_label": {"Size"}}, "Choose what people answer with"},
		"a file, not yet": {url.Values{"label": {"Order"}, "notice": {notice}, "field_label": {"Photo"}, "field_kind": {"file"}}, "Choose what people answer with"},
	} {
		if said := r.asksWith(c.form); !strings.Contains(said, c.says) {
			t.Errorf("%s: it says %q", what, said)
		}
	}
	if _, _, page := r.get("/forms"); !strings.Contains(page, "Your web app has no form") {
		t.Errorf("one that was not taken is there: %.300s", wordsIn(page))
	}

	_, _, page := r.get("/forms")
	offered := oneOfThem.FindAllStringSubmatch(kindsOfAnswer.FindString(page), -1)
	if len(offered) < 6 {
		t.Fatalf("only %d kinds of answer are offered", len(offered))
	}
	order := ""
	for i, k := range offered {
		said := r.asksWith(url.Values{"form": {order}, "label": {"Order a cake"}, "notice": {notice}, "field_label": {fmt.Sprintf("Question %d", i)},
			"field_kind": {k[1]}, "choices": {`small, large, "very" large & <more>`}, "required": {"1"}})
		if !strings.Contains(said, "Saved.") {
			t.Errorf("%s: it says %q", k[2], said)
		}
		order = "order_a_cake"
	}
	// Names the program has for itself, and a question with no Latin letter.
	for _, label := range []string{"Website URL", "Form started", "Form page", "तपाईंको नाम", "你的名字", "2. Size?", strings.Repeat("how ", 20) + "?", "<b>Bold</b> & \"quoted\"", "Method", "Action", "Name", "id"} {
		if said := r.asksWith(url.Values{"form": {order}, "field_label": {label}, "field_kind": {"line"}}); !strings.Contains(said, "Saved.") {
			t.Errorf("%s: it says %q", label, said)
		}
	}
	if said := r.asksWith(url.Values{"form": {order}, "field_label": {"Name"}, "field_kind": {"para"}}); !strings.Contains(said, "“Name” was there already, and is changed.") {
		t.Errorf("a question asked twice: %q", said)
	}
	if said := r.asksWith(url.Values{"label": {"Order a cake"}, "notice": {notice}, "field_label": {"Name"}, "field_kind": {"line"}}); !strings.Contains(said, "There is a form of that title already") {
		t.Errorf("a second form of one title: %q", said)
	}
	for i := range 30 {
		if said := r.asksWith(url.Values{"form": {order}, "field_label": {fmt.Sprintf("And number %d", i)}, "field_kind": {"line"}}); !strings.Contains(said, "Saved.") {
			if !strings.Contains(said, "24 questions") {
				t.Errorf("too many: %q", said)
			}
			break
		} else if i == 29 {
			t.Error("a form asks without end")
		}
	}

	// On a page, and published, each question is there once.
	if code, at, page := r.press("/save", url.Values{"__name": {"contact"}, "__form": {order}, "__seo": {"1"}, "title": {"Contact"}}); code != http.StatusOK || strings.Contains(at, "e=") {
		t.Fatalf("it does not go on a page: %d %s %.300s", code, at, wordsIn(page))
	}
	if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "It is published") {
		t.Fatalf("%d %.400s", code, said)
	}
	_, _, page = newTab(t, r.ready.Site).get("/contact")
	for _, label := range []string{"Website URL", "Form started", "Form page", "तपाईंको नाम", "Question 3"} {
		if n := strings.Count(page, ">"+label+"</label>") + strings.Count(page, ">"+label+" <"); n != 1 {
			t.Errorf("%q is asked %d times", label, n)
		}
	}
	seen := map[string]bool{}
	for _, in := range regexp.MustCompile(`(?s)<(?:input|textarea|select)\b[^>]*?\bname="([^"]+)"`).FindAllStringSubmatch(page, -1) {
		if seen[in[1]] {
			t.Errorf("two boxes of the form are called %s", in[1])
		}
		seen[in[1]] = true
	}

	// A mistake is taken away, and the form from the page first.
	takes := func(form url.Values) string {
		t.Helper()
		_, at, _ := r.press("/forms/save", form)
		u, _ := url.Parse(at)
		return u.Query().Get("m") + u.Query().Get("e")
	}
	_, _, page = r.get("/forms")
	if !strings.Contains(page, `name="do" value="without"`) || !strings.Contains(page, `name="do" value="gone"`) {
		t.Error("nothing takes a question or a form away")
	}
	if said := takes(url.Values{"do": {"without"}, "form": {order}, "field": {"question_3"}}); !strings.Contains(said, "“Question 3” is not asked any more.") {
		t.Errorf("a question taken away: %q", said)
	}
	if _, _, page := r.get("/forms"); strings.Contains(page, "Question 3") {
		t.Error("the question is still there")
	}
	if said := takes(url.Values{"do": {"without"}, "form": {order}, "field": {"question_3"}}); !strings.Contains(said, "That question is not there any more.") {
		t.Errorf("taken away twice: %q", said)
	}
	if said := takes(url.Values{"do": {"gone"}, "form": {order}}); !strings.Contains(said, "“Order a cake” is on the page “Contact”. Take it off there first") {
		t.Errorf("a form that a page has: %q", said)
	}
	r.press("/save", url.Values{"__name": {"contact"}, "__form": {""}, "__seo": {"1"}, "title": {"Contact"}})
	if said := takes(url.Values{"do": {"gone"}, "form": {order}}); !strings.Contains(said, "People still see it on the page “Contact”. Publish first") {
		t.Errorf("a form that the published page has: %q", said)
	}
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %.300s", code, said)
	}
	if said := takes(url.Values{"do": {"gone"}, "form": {order}}); !strings.Contains(said, "“Order a cake” is taken away.") {
		t.Errorf("a form on no page: %q", said)
	}
	if said := takes(url.Values{"do": {"gone"}, "form": {order}}); !strings.Contains(said, "That form is not here any more.") {
		t.Errorf("taken away twice: %q", said)
	}
	// The last question is not taken from a form: one that asks nothing is none.
	r.asksWith(url.Values{"label": {"Ring me"}, "notice": {notice}, "field_label": {"Telephone"}, "field_kind": {"line"}})
	if said := takes(url.Values{"do": {"without"}, "form": {"ring_me"}, "field": {"telephone"}}); !strings.Contains(said, "It is the only question of this form.") {
		t.Errorf("the only question: %q", said)
	}
	r.end(t)
}

// Somebody made a form by hand that has the name of one in the web app they
// try next. The new one comes, and going back has theirs again.
func TestAFormMadeByHandIsInNobodysWay(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"business"}, "name": {"Tea House"}, "write": {"no"}})
	r.asksWith(url.Values{"label": {"Contact"}, "notice": {"We ring you."}, "field_label": {"Your telephone"}, "field_kind": {"line"}})
	r.press("/save", url.Values{"__name": {"contact"}, "__form": {"contact"}, "__seo": {"1"}, "title": {"Contact"}})
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %.300s", code, said)
	}
	asks := func(at string) string {
		t.Helper()
		_, _, page := newTab(t, r.ready.Site).get(at)
		return page
	}
	if !strings.Contains(asks("/contact"), "Your telephone") {
		t.Fatal("their own form is not there")
	}
	code, at, page := r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}, "write": {"yes"}, "replace": {"1"}})
	if code != http.StatusOK || !strings.Contains(at, "is+made") {
		t.Fatalf("the new one is not made: %d %s %.400s", code, at, wordsIn(page))
	}
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %.300s", code, said)
	}
	if page := asks("/contact"); strings.Contains(page, "Your telephone") || !strings.Contains(page, "Your message") {
		t.Error("the new one has the form of the old one")
	}
	r.backTo("Tea House")
	if page := asks("/contact"); !strings.Contains(page, "Your telephone") || strings.Contains(page, "Your message") {
		t.Error("gone back, their own form is not there")
	}
	r.backTo("Momo House")
	if page := asks("/contact"); strings.Contains(page, "Your telephone") || !strings.Contains(page, "Your message") {
		t.Error("and forward, the new one has the form of the old one")
	}
	r.end(t)
}

// What is sent to a web app on this computer is tried and never kept: not by
// its form, and not by a program that knows the address a form had once.
func TestNothingSentOnThisComputerIsKept(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}, "write": {"yes"}})
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %.300s", code, said)
	}
	v := newTab(t, r.ready.Site)
	_, _, page := v.get("/contact")
	if !strings.Contains(page, `data-box="form"`) || !strings.Contains(wordsIn(page), "This is a trial on this computer. Nothing is kept.") {
		t.Fatalf("it does not say that it is a trial: %.500s", wordsIn(page))
	}
	for _, to := range []string{"/form/contact", "/book/table", "/book/cancel", "/newsletter/subscribe", "/board/guests", "/1/put", "/1/book", "/1/cancel", "/1/hello", "/1/mine"} {
		for what, body := range map[string]string{"a form": "name=Sita&email=sita%40example.com&message=Hello", "nothing": "", "half a letter": `{"stamp":`,
			"a whole one": `{"name":"contact","ver":"","stamp":"1.a"}` + "\nlocked", "very much": strings.Repeat("x", 1<<20)} {
			res, err := v.client.Post(v.origin+to, "application/x-www-form-urlencoded", strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()
			if res.StatusCode >= 500 {
				t.Errorf("%s, sent %s, answers %d", to, what, res.StatusCode)
			}
		}
	}
	for _, at := range []string{"/forms", "/bookings"} {
		if _, _, page := r.get(at); strings.Contains(page, "sita@example.com") || strings.Contains(page, `class="card message`) {
			t.Errorf("%s has what was only tried: %.300s", at, wordsIn(page))
		}
	}
	if kept, err := os.ReadDir(filepath.Join(dir, ".quilzo", "submissions")); err == nil && len(kept) > 0 {
		t.Errorf("%d were kept", len(kept))
	}
	r.end(t)
}
