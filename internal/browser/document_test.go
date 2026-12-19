// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package browser

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

const formPage = `<!doctype html><html lang="en"><head><title>Contact</title></head><body>
<main><h1>Contact us</h1>
<form method="post" action="/form/contact">
  <input type="hidden" name="_stamp" value="abc&amp;def">
  <label>Your name <input name="name" required></label>
  <label>Email <input type="email" name="email" value="old@example.org"></label>
  <label>Topic <select name="topic"><option value="">Choose</option><option value="leak">A leak</option><option>Boilers</option></select></label>
  <label><input type="checkbox" name="news" value="yes"> Send me news</label>
  <fieldset><legend>When</legend>
    <label><input type="radio" name="when" value="am" checked> Morning</label>
    <label><input type="radio" name="when" value="pm"> Afternoon</label></fieldset>
  <label>Message <textarea name="message"></textarea></label>
  <input name="off" value="x" disabled aria-label="Off">
  <button name="go" value="send">Send</button>
  <button type="button">Preview</button>
</form>
<input name="outside" form="other" value="1" aria-label="Outside">
<form id="other" action="/search" method="get"><button>Search</button></form>
<form action="/upload" method="post" enctype="multipart/form-data"><input name="n" value="1" aria-label="N"><button>Upload</button></form>
<a href="about#team">About</a>
</main></body></html>`

func refFor(t *testing.T, d *Document, role, name string) string {
	t.Helper()
	for ref, el := range d.Outline.Elements {
		if el.Role == role && el.Name == name {
			return ref
		}
	}
	t.Fatalf("no %s %q in\n%s", role, name, d.Outline.Text)
	return ""
}

func fields(s *Send) map[string]string {
	out := map[string]string{}
	for _, f := range s.Fields {
		out[f.Name] += f.Value + ";"
	}
	return out
}

// A form is filled in and sent as a browser with scripts off sends it:
// every named control, the hidden ones too, the button pressed, a box
// only when ticked, the option chosen.
func TestAFormIsFilledAndSentAsABrowserWould(t *testing.T) {
	at, _ := url.Parse("http://site.test/contact")
	d := ParseDocument(formPage, at)
	send := refFor(t, d, "button", "Send")

	// A required group of radio buttons asks for one, any one.
	group := ParseDocument(`<form method="post" action="/b"><fieldset><legend>Choose a time</legend>`+
		`<label><input type="radio" name="t" value="9" required> 9:00</label>`+
		`<label><input type="radio" name="t" value="10" required> 10:00</label></fieldset><button>Book</button></form>`, at)
	if _, err := group.Press(refFor(t, group, "button", "Book")); err == nil || !strings.Contains(err.Error(), `one of "Choose a time" is to be chosen`) {
		t.Errorf("a required group with none chosen was sent: %v", err)
	}
	if err := group.Fill(refFor(t, group, "radio", "10:00"), "on"); err != nil {
		t.Fatal(err)
	}
	if s, err := group.Press(refFor(t, group, "button", "Book")); err != nil || fields(s)["t"] != "10;" {
		t.Errorf("%+v %v", s, err)
	}

	// Required and empty: a browser does not send it.
	if _, err := d.Press(send); err == nil || !strings.Contains(err.Error(), `"Your name" is required and empty`) {
		t.Fatalf("an empty required field was sent: %v", err)
	}
	for _, f := range []struct{ role, name, value string }{
		{"textbox", "Your name", "Ada <Lovelace>"},
		{"textbox", "Email", "ada@example.org"},
		{"combobox", "Topic", "A leak"},
		{"checkbox", "Send me news", "on"},
		{"radio", "Afternoon", "on"},
		{"textbox", "Message", "The tap drips & drips"},
	} {
		if err := d.Fill(refFor(t, d, f.role, f.name), f.value); err != nil {
			t.Fatal(err)
		}
	}
	// What was typed is in the outline, under the same references.
	if !strings.Contains(d.Outline.Text, `textbox "Your name" = "Ada <Lovelace>"`) || refFor(t, d, "button", "Send") != send {
		t.Errorf("%s", d.Outline.Text)
	}
	s, err := d.Press(send)
	if err != nil {
		t.Fatal(err)
	}
	got := fields(s)
	want := map[string]string{"_stamp": "abc&def;", "name": "Ada <Lovelace>;", "email": "ada@example.org;",
		"topic": "leak;", "news": "yes;", "when": "pm;", "message": "The tap drips & drips;", "go": "send;"}
	if s.Method != "POST" || s.URL.String() != "http://site.test/form/contact" || s.Multipart || len(got) != len(want) {
		t.Fatalf("%+v %v", s, got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	// Choosing by the option's words where it has no value.
	if err := d.Fill(refFor(t, d, "combobox", "Topic"), "Boilers"); err != nil {
		t.Fatal(err)
	}
	if s, _ := d.Press(send); fields(s)["topic"] != "Boilers;" {
		t.Errorf("%v", fields(s))
	}
	if err := d.Fill(refFor(t, d, "combobox", "Topic"), "Gas"); err == nil || !strings.Contains(err.Error(), "the options are Choose, A leak, Boilers") {
		t.Errorf("an option that is not there was chosen: %v", err)
	}
	// Unticking, and a value a box does not take.
	if err := d.Fill(refFor(t, d, "checkbox", "Send me news"), "off"); err != nil {
		t.Fatal(err)
	}
	if s, _ := d.Press(send); fields(s)["news"] != "" {
		t.Errorf("an unticked box was sent")
	}
	if err := d.Fill(refFor(t, d, "checkbox", "Send me news"), "maybe"); err == nil {
		t.Error("a box was given words")
	}

	// What a script would do is said so, and what is disabled is refused.
	if _, err := d.Press(refFor(t, d, "button", "Preview")); !errors.Is(err, ErrNotTried) {
		t.Errorf("%v", err)
	}
	if err := d.Fill(refFor(t, d, "textbox", "Off"), "y"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("%v", err)
	}
	if err := d.Fill(refFor(t, d, "link", "About"), "y"); err == nil || !strings.Contains(err.Error(), "takes no value") {
		t.Errorf("a link took a value: %v", err)
	}
	if _, err := d.Press("e999"); err == nil {
		t.Error("a reference not in the outline was pressed")
	}

	// A GET form puts its fields in the address, with a control the form
	// attribute ties to it; a multipart form says so; a link is followed.
	if s, err := d.Press(refFor(t, d, "button", "Search")); err != nil || s.Method != "GET" || s.URL.String() != "http://site.test/search?outside=1" {
		t.Errorf("%+v %v", s, err)
	}
	if s, err := d.Press(refFor(t, d, "button", "Upload")); err != nil || !s.Multipart || fields(s)["n"] != "1;" {
		t.Errorf("%+v %v", s, err)
	}
	if s, err := d.Press(refFor(t, d, "link", "About")); err != nil || s.Method != "GET" || s.URL.String() != "http://site.test/about#team" {
		t.Errorf("%+v %v", s, err)
	}
}

// The rest of what a form's markup says about what it sends: a button's
// own address, method and checks; a form that does not check; what is
// disabled, in a template, or tied to what is not a form; and what a
// box sends with no value of its own.
func TestAFormSendsWhatItsMarkupSays(t *testing.T) {
	at, _ := url.Parse("http://site.test/p")
	d := ParseDocument(`<html><head><title>T</title></head><body>
<form method="post" action="/main" id="f">
  <input name="need" required aria-label="Need">
  <textarea name="note" aria-label="Note">
first line</textarea>
  <input type="checkbox" name="tick" checked aria-label="Tick">
  <fieldset disabled><legend>Off</legend><input name="gone" value="1" aria-label="Gone"></fieldset>
  <template><input name="tpl" value="1"></template>
  <input type="file" name="upload" aria-label="Upload">
  <input type="submit" name="act" value="save" aria-label="Save">
  <button name="act" value="drop">Drop</button>
  <button formaction="/other" formmethod="get" formnovalidate>Look</button>
  <button formmethod="dialog">Close</button>
  <button disabled>Later</button>
</form>
<div id="notaform"></div>
<button form="notaform">Nowhere</button>
<form method="post" action="/loose" novalidate>
  <input name="tied" form="notaform" value="1" aria-label="Tied">
  <input name="empty" required aria-label="Empty">
  <button>Go</button>
</form>
</body></html>`, at)

	// formnovalidate, formaction and formmethod: the button's own.
	s, err := d.Press(refFor(t, d, "button", "Look"))
	if err != nil || s.Method != "GET" || s.URL.Path != "/other" || s.URL.Query().Get("note") != "first line" ||
		s.URL.Query().Get("tick") != "on" || s.URL.Query().Has("gone") || s.URL.Query().Has("tpl") || s.URL.Query().Has("act") {
		t.Fatalf("%+v %v", s, err)
	}
	// Without it, the required field is checked; with it filled, only
	// the button pressed of the two with one name is sent.
	if _, err := d.Press(refFor(t, d, "button", "Drop")); err == nil {
		t.Error("a required field left empty was sent")
	}
	if err := d.Fill(refFor(t, d, "textbox", "Need"), "Tom &amp; Jerry"); err != nil {
		t.Fatal(err)
	}
	s, err = d.Press(refFor(t, d, "button", "Drop"))
	if err != nil || s.Method != "POST" || fields(s)["act"] != "drop;" || fields(s)["need"] != "Tom &amp; Jerry;" {
		t.Errorf("%v %v", fields(s), err)
	}
	if _, err := d.Press(refFor(t, d, "button", "Close")); err == nil || !strings.Contains(err.Error(), "closes a dialog") {
		t.Errorf("%v", err)
	}
	if _, err := d.Press(refFor(t, d, "button", "Later")); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("a disabled button was pressed: %v", err)
	}
	if err := d.Fill(refFor(t, d, "textbox", "Gone"), "2"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("a field in a disabled fieldset was filled: %v", err)
	}
	if err := d.Fill(refFor(t, d, "button", "Upload"), "x"); err == nil || !strings.Contains(err.Error(), "takes a file") {
		t.Errorf("a file was chosen: %v", err)
	}

	// novalidate sends a required field empty; a control tied by its form
	// attribute to what is not a form belongs to none.
	s, err = d.Press(refFor(t, d, "button", "Go"))
	if err != nil || fields(s)["empty"] != ";" || fields(s)["tied"] != "" {
		t.Errorf("%v %v", fields(s), err)
	}

	if _, err := d.Press(refFor(t, d, "button", "Nowhere")); err == nil || !strings.Contains(err.Error(), "is in no form") {
		t.Errorf("a button tied to what is not a form sent it: %v", err)
	}

	// A reference from another page's outline is not this page's.
	other := ParseDocument(`<a href="/x">X</a>`, at)
	other.Outline = d.Outline
	if _, err := other.Press(refFor(t, d, "button", "Go")); err == nil {
		t.Error("a reference from another page was pressed")
	}
}
