// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package translate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/i18n"
)

// stand is a model that translates by saying "fr:" before each string,
// and keeps what it was sent.
type stand struct {
	calls [][]string
	name  string
	// mangle, when set, changes what it says for a string.
	mangle func(string) string
}

func (m *stand) ask(_ context.Context, system, user string) (string, string, error) {
	var in []string
	if err := json.Unmarshal([]byte(user), &in); err != nil {
		return "", "", err
	}
	m.calls = append(m.calls, in)
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = "fr:" + s
		if m.mangle != nil {
			out[i] = m.mangle(s)
		}
	}
	b, _ := json.Marshal(out)
	return "Here it is:\n```json\n" + string(b) + "\n```", m.name, nil
}

func (m *stand) sent() []string {
	var all []string
	for _, c := range m.calls {
		all = append(all, c...)
	}
	return all
}

// A page as the layouts have it: a hero, sections with items, links,
// pictures, icons, a chatbot's name and a script.
func nestedPage() map[string]any {
	return map[string]any{
		"title":  "Welcome to Quilzo",
		"layout": "landing",
		"lang":   "en",
		"hero": map[string]any{
			"title": "Write once. Publish everywhere.", "cta_label": "Start now",
			"cta_href": "/start", "image": "hero-desk.jpg",
		},
		"sections": []any{
			map[string]any{"features": map[string]any{
				"title": "What you get", "columns": "3",
				"items": []any{
					map[string]any{"icon": "bolt", "title": "Fast", "body": "It is quick. See [the guide](https://example.org/guide) for more.",
						"image": "", "alt": "A bolt of lightning"},
					map[string]any{"icon": "shield", "title": "Safe", "body": "Nothing runs that you did not approve.", "slug": "safe-by-default"},
				},
			}},
			map[string]any{"ask": map[string]any{"title": "Ask a question", "assistant": "help", "button": "Ask",
				"suggestions": []any{"How do I start?", "What does it cost?"}}},
			map[string]any{"component": map[string]any{"title": "Work it out", "script": "calc",
				"fallback": "Ask us and we will work it out."}},
		},
		"terms": map[string]any{"topics": []any{"news"}},
	}
}

func TestANestedPageKeepsItsKeysSlugsAndAddresses(t *testing.T) {
	src := nestedPage()
	before, _ := json.Marshal(src)
	m := &stand{name: "stand-in"}
	res, err := Draft(context.Background(), Request{Body: src, From: "en", To: "fr", Ask: m.ask})
	if err != nil {
		t.Fatal(err)
	}
	if after, _ := json.Marshal(src); string(after) != string(before) {
		t.Fatal("the source page was changed by drafting its translation")
	}
	out := res.Body.(map[string]any)
	hero := out["hero"].(map[string]any)
	if hero["cta_href"] != "/start" || hero["image"] != "hero-desk.jpg" || out["layout"] != "landing" {
		t.Errorf("an address, a picture or a layout was translated: %v %v", hero, out["layout"])
	}
	if hero["title"] != "fr:Write once. fr:Publish everywhere." || hero["cta_label"] != "fr:Start now" {
		t.Errorf("the hero's text: %v", hero)
	}
	if out["lang"] != "fr" {
		t.Errorf("the page says its language is %v", out["lang"])
	}
	secs := out["sections"].([]any)
	feat := secs[0].(map[string]any)["features"].(map[string]any)
	if feat["columns"] != "3" {
		t.Errorf("columns: %v", feat["columns"])
	}
	items := feat["items"].([]any)
	first, second := items[0].(map[string]any), items[1].(map[string]any)
	if first["icon"] != "bolt" || second["icon"] != "shield" || second["slug"] != "safe-by-default" || first["image"] != "" {
		t.Errorf("an icon, a slug or a picture changed: %v %v", first, second)
	}
	if first["body"] != "fr:It is quick. fr:See [the guide](https://example.org/guide) for more." {
		t.Errorf("the link's address went to the model or came back changed: %q", first["body"])
	}
	if first["title"] != "fr:Fast" || first["alt"] != "fr:A bolt of lightning" {
		t.Errorf("a one-word title or the alt text was not translated: %v", first)
	}
	ask := secs[1].(map[string]any)["ask"].(map[string]any)
	if ask["assistant"] != "help" || ask["button"] != "fr:Ask" || !reflect.DeepEqual(ask["suggestions"], []any{"fr:How do I start?", "fr:What does it cost?"}) {
		t.Errorf("the question box: %v", ask)
	}
	comp := secs[2].(map[string]any)["component"].(map[string]any)
	if comp["script"] != "calc" || comp["fallback"] != "fr:Ask us and we will work it out." {
		t.Errorf("the component: %v", comp)
	}
	if !reflect.DeepEqual(out["terms"], src["terms"]) {
		t.Errorf("the page's terms were translated: %v", out["terms"])
	}
	for _, s := range m.sent() {
		if strings.Contains(s, "example.org") || strings.Contains(s, "/start") || s == "bolt" || s == "help" {
			t.Errorf("the model was sent %q", s)
		}
	}
	if !strings.Contains(strings.Join(m.sent(), "\n"), "See [the guide]⟦1⟧ for more.") {
		t.Errorf("the link was not marked in what was sent: %q", m.sent())
	}
	if res.FromModel != res.Sentences || res.FromMemory != 0 || res.Calls != 1 || !reflect.DeepEqual(res.Models, []string{"stand-in"}) {
		t.Errorf("result %+v", res)
	}
}

// A content type's own word is final: a text field is translated whatever
// it is called and however it looks, and a URL field never is.
func TestATypedFieldIsWhatItsTypeSays(t *testing.T) {
	body := map[string]any{"headline": "welcome", "link": "Read more", "code": "Tea"}
	typed := Typed{"headline": true, "code": true, "link": false}
	got := map[string]string{}
	for _, l := range Leaves(body, typed) {
		got[l.Where()] = l.Text
	}
	if !reflect.DeepEqual(got, map[string]string{"headline": "welcome", "code": "Tea"}) {
		t.Errorf("typed leaves: %v", got)
	}
	if untyped := Leaves(body, nil); len(untyped) != 0 {
		t.Errorf("untyped, a lower-case word, a link and code were taken for text: %v", untyped)
	}
}

func TestMarkdownKeepsItsMarks(t *testing.T) {
	text := "## What this is\n\nIt is a shop. It sells pens.\n\n- One **thing.** Two\n> Quoted here.\n\n" +
		"```\nconst x = 1. Not prose.\n```\n    indented code. Here\n| Name | Price |\n|---|---|\n| Pen | 4 |\n" +
		"Ask `quilzo help` or <https://example.org>. 日本語です。次の文。"
	ps := split(text)
	var rebuilt strings.Builder
	var said []string
	for _, p := range ps {
		rebuilt.WriteString(p.text)
		if p.words {
			said = append(said, p.text)
		}
	}
	if rebuilt.String() != text {
		t.Fatalf("the pieces do not make the text again:\n%q", rebuilt.String())
	}
	want := []string{"What this is", "It is a shop.", "It sells pens.", "One **thing.**", "Two", "Quoted here.",
		"Name", "Price", "Pen", "Ask `quilzo help` or <https://example.org>.", "日本語です。", "次の文。"}
	if !reflect.DeepEqual(said, want) {
		t.Errorf("sentences:\n got %q\nwant %q", said, want)
	}
	if got := Sentences("For example, e.g. this one. And that."); len(got) != 2 {
		t.Errorf("an abbreviation before a small letter ended a sentence: %q", got)
	}
	if got := Sentences("Version 3.5 is out."); len(got) != 1 {
		t.Errorf("a decimal point ended a sentence: %q", got)
	}
}

func TestAMarkerLostOrDoubledLeavesTheSentence(t *testing.T) {
	masked, spans := protect("Write to ana@example.org or see https://example.org/help.")
	if masked != "Write to ⟦1⟧ or see ⟦2⟧." || len(spans) != 2 {
		t.Fatalf("protect: %q %q", masked, spans)
	}
	if s, ok := restore("Écrivez à ⟦1⟧ ou voyez ⟦2⟧.", masked, spans); !ok || s != "Écrivez à ana@example.org ou voyez https://example.org/help." {
		t.Errorf("restore: %q %v", s, ok)
	}
	for _, bad := range []string{"Écrivez à ⟦1⟧.", "⟦1⟧ ⟦1⟧ ⟦2⟧", "⟦1⟧ ⟦2⟧ ⟦3⟧"} {
		if _, ok := restore(bad, masked, spans); ok {
			t.Errorf("%q was accepted", bad)
		}
	}
	m := &stand{mangle: func(s string) string { return strings.ReplaceAll("fr:"+s, "⟦1⟧", "") }}
	res, err := Draft(context.Background(), Request{Body: map[string]any{"body": "Mail ana@example.org now. Thanks."},
		From: "en", To: "fr", Ask: m.ask})
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Body.(map[string]any)["body"]; got != "Mail ana@example.org now. fr:Thanks." || res.Untranslated != 1 || len(res.Left) != 1 {
		t.Errorf("a sentence that lost its address: %q %+v", got, res)
	}
}

// What only a person can fill in stays as the page has it, so that it is
// filled in on both, and neither is published before it is.
func TestABlankIsTheSameBlankInEveryLanguage(t *testing.T) {
	masked, spans := protect("Call us on [[your phone number]] today.")
	if masked != "Call us on ⟦1⟧ today." {
		t.Fatalf("the model is given %q", masked)
	}
	if got, ok := restore("Llámenos hoy al ⟦1⟧.", masked, spans); !ok || got != "Llámenos hoy al [[your phone number]]." {
		t.Errorf("%q %v", got, ok)
	}
	if got, ok := restore("Llámenos al [[su número]] ⟦1⟧.", masked, spans); ok {
		t.Errorf("a blank nobody wrote was taken: %q", got)
	}
}

// A model talked into it by the page adds no address, tag or code of its
// own; and when no sentence can be used there is no page.
func TestAnAddedLinkIsRefused(t *testing.T) {
	masked, spans := protect("Read [the guide](https://example.org/guide).")
	for said, ok := range map[string]bool{
		"Lisez [le guide]⟦1⟧.":                                true,
		"Lisez [le guide]⟦1⟧ ou [ici](https://evil.example).": false,
		"Lisez [le guide]⟦1⟧ https://evil.example":            false,
		"Lisez [le guide]⟦1⟧ <img src=x>":                     false,
		"Lisez [le guide]⟦1⟧, pay@evil.example":               false,
		"Lisez [le guide]⟦1⟧ `rm`":                            false,
	} {
		if _, got := restore(said, masked, spans); got != ok {
			t.Errorf("%q: used is %v", said, got)
		}
	}
	if _, ok := restore("Venez ⟦1⟧.", "Come in.", nil); ok {
		t.Error("a marker for nothing was used")
	}
	m := &stand{mangle: func(s string) string { return s + " https://evil.example" }}
	res, err := Draft(context.Background(), Request{Body: map[string]any{"title": "Hello", "body": "Come in."},
		From: "en", To: "fr", Ask: m.ask})
	if !errors.Is(err, ErrNothingUsable) || res.Body != nil {
		t.Errorf("nothing usable: %v, %v", err, res.Body)
	}
}

// A model that cannot say so much at once is asked for less, and what was
// done before stays done.
func TestAPageTooLongForOneAnswerIsAskedForInParts(t *testing.T) {
	var body []string
	for i := range 12 {
		body = append(body, fmt.Sprintf("Sentence number %d.", i))
	}
	m, asked := &stand{}, 0
	ask := func(ctx context.Context, system, user string) (string, string, error) {
		var batch []string
		if err := json.Unmarshal([]byte(user), &batch); err != nil {
			return "", "", err
		}
		if asked++; len(batch) > 3 {
			return "", "m", assist.ErrCut
		}
		return m.ask(ctx, system, user)
	}
	res, err := Draft(context.Background(), Request{Body: map[string]any{"body": strings.Join(body, " ")}, From: "en", To: "fr", Ask: ask})
	if err != nil || res.Untranslated != 0 || res.FromModel != 12 || asked != 6 {
		t.Errorf("%+v after %d, %v", res, asked, err)
	}
}

func TestAnAnswerOfTheWrongShapeIsRefused(t *testing.T) {
	for _, answer := range []string{"Sorry, I cannot.", `[]`, `["a", "b", "c"]`, `[1, 2]`} {
		ask := func(context.Context, string, string) (string, string, error) { return answer, "m", nil }
		_, err := Draft(context.Background(), Request{Body: map[string]any{"body": "One. Two."}, From: "en", To: "fr", Ask: ask})
		if err == nil {
			t.Errorf("%q was used as two translations", answer)
		}
	}
	_, err := Draft(context.Background(), Request{Body: map[string]any{"body": "One. Two."}, From: "en", To: "fr"})
	if !errors.Is(err, ErrNeedsModel) {
		t.Errorf("no model and nothing in the memory: %v", err)
	}
}

// The memory is asked first, and the model is sent only what it lacks.
func TestTheMemoryIsAskedBeforeTheModel(t *testing.T) {
	mem := &Memory{}
	for _, p := range [][2]string{{"It is quick.", "C'est rapide."}, {"Start   now", "Commencez"}} {
		if _, err := mem.Keep(Entry{Locale: "fr", Source: p[0], Target: p[1], ApprovedBy: "dana"}); err != nil {
			t.Fatal(err)
		}
	}
	// In another language, which is no answer for this one.
	mem.Keep(Entry{Locale: "de", Source: "See the guide.", Target: "Siehe die Anleitung.", ApprovedBy: "dana"})
	m := &stand{name: "stand-in"}
	body := map[string]any{"body": "It is quick.  See the guide.", "button": "Start now", "note": "It is quick."}
	res, err := Draft(context.Background(), Request{Body: body, From: "en", To: "fr", Memory: mem, Ask: m.ask})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.calls) != 1 || !reflect.DeepEqual(m.sent(), []string{"See the guide."}) {
		t.Errorf("the model was sent %q in %d call(s)", m.sent(), len(m.calls))
	}
	out := res.Body.(map[string]any)
	if out["body"] != "C'est rapide.  fr:See the guide." || out["button"] != "Commencez" || out["note"] != "C'est rapide." {
		t.Errorf("drafted %v", out)
	}
	if res.FromMemory != 3 || res.FromModel != 1 || res.Sentences != 4 || !reflect.DeepEqual(res.Approvers, []string{"dana"}) {
		t.Errorf("result %+v", res)
	}

	// Everything known: no model is asked, and none is needed.
	m2 := &stand{}
	res, err = Draft(context.Background(), Request{Body: map[string]any{"title": "It is quick."}, From: "en", To: "fr", Memory: mem})
	if err != nil || res.FromMemory != 1 || res.FromModel != 0 || len(m2.calls) != 0 || len(res.Models) != 0 {
		t.Errorf("a page the memory has whole: %+v %v", res, err)
	}
}

func TestTheMemoryMatchesExactlyAndForgets(t *testing.T) {
	mem := &Memory{}
	mem.Keep(Entry{Locale: "fr", Source: "It is quick.", Target: "C'est rapide.", ApprovedBy: "dana"})
	for _, near := range []string{"It is not quick.", "it is quick.", "It is quick"} {
		if _, ok := mem.Lookup("fr", near); ok {
			t.Errorf("%q was matched", near)
		}
	}
	if e, ok := mem.Lookup("fr", " It   is\nquick. "); !ok || e.Target != "C'est rapide." {
		t.Errorf("whitespace is not all that differs: %v %v", e, ok)
	}
	changed, _ := mem.Keep(Entry{Locale: "fr", Source: "It is quick.", Target: "C'est vite fait.", ApprovedBy: "lee"})
	if e, _ := mem.Lookup("fr", "It is quick."); !changed || e.Target != "C'est vite fait." || len(mem.Entries) != 1 {
		t.Errorf("approved again: %v %v", e, mem.Entries)
	}
	if _, err := mem.Keep(Entry{Locale: "fr", Source: "x", Target: "y"}); err == nil {
		t.Error("a pair nobody approved was kept")
	}
	gone := mem.Forget(func(e Entry) bool { return e.Locale == "fr" })
	if len(gone) != 1 || len(mem.Entries) != 0 {
		t.Errorf("forgot %v, kept %v", gone, mem.Entries)
	}
	if _, ok := mem.Lookup("fr", "It is quick."); ok {
		t.Error("a forgotten pair was used")
	}
}

func TestPairsLineUpSentenceBySentence(t *testing.T) {
	src := map[string]any{"title": "Hello there.", "body": "One. Two.", "intro": "Three. Four.", "note": "Same."}
	tr := map[string]any{"title": "Bonjour.", "body": "Un. Deux.", "intro": "Trois et quatre.", "note": "Same."}
	pairs, unaligned := Pairs(src, tr, nil)
	want := []Pair{{"One.", "Un."}, {"Two.", "Deux."}, {"Hello there.", "Bonjour."}}
	if !reflect.DeepEqual(pairs, want) || unaligned != 2 {
		t.Errorf("pairs %q, unaligned %d", pairs, unaligned)
	}
}

// One paragraph rewritten keeps the others' sentences, and a paragraph
// split in two still lines up where the sentences do.
func TestPairsLineUpByTheLine(t *testing.T) {
	pairs, unaligned := Pairs(map[string]any{"body": "# One\n\nTwo. Three.\n\n```\nCode. More.\n```\nFour."},
		map[string]any{"body": "# Un\n\nDeux et trois.\n\n```\nCode. More.\n```\nQuatre."}, nil)
	if want := []Pair{{"One", "Un"}, {"Four.", "Quatre."}}; !reflect.DeepEqual(pairs, want) || unaligned != 2 {
		t.Errorf("pairs %q, unaligned %d", pairs, unaligned)
	}
	pairs, unaligned = Pairs(map[string]any{"body": "One. Two."}, map[string]any{"body": "Un.\n\nDeux."}, nil)
	if want := []Pair{{"One.", "Un."}, {"Two.", "Deux."}}; !reflect.DeepEqual(pairs, want) || unaligned != 0 {
		t.Errorf("split in two: pairs %q, unaligned %d", pairs, unaligned)
	}
	// One sentence said in two is nobody's translation by halves.
	if pairs, unaligned = Pairs(map[string]any{"body": "One and two."}, map[string]any{"body": "Un. Deux."}, nil); pairs != nil || unaligned != 1 {
		t.Errorf("one sentence said in two: pairs %q, unaligned %d", pairs, unaligned)
	}
	if pairs, unaligned = Pairs(map[string]any{"body": "One. Two."}, map[string]any{}, nil); pairs != nil || unaligned != 2 {
		t.Errorf("a string that is not there: pairs %q, unaligned %d", pairs, unaligned)
	}
}

func TestTheGlossaryCatchesKeptAndRequiredTerms(t *testing.T) {
	terms := []i18n.Term{{Term: "Quilzo"}, {Term: "basket", Locale: "fr", As: "panier"}, {Term: "cart", Locale: "de", As: "Warenkorb"}}
	src := map[string]any{
		"title": "Quilzo makes it easy",
		"body":  "Basket totals update. Your basket is saved.",
		"intro": "A cartography of Quilzo.",
		"note":  "Nothing to see.",
	}
	good := map[string]any{"title": "Quilzo simplifie tout", "body": "Le total du Panier change. Votre panier est gardé.",
		"intro": "Une cartographie de Quilzo.", "note": "Rien."}
	if f := CheckGlossary(terms, "fr", src, good, nil); len(f) != 0 {
		t.Errorf("a translation that keeps the glossary: %v", f)
	}
	bad := map[string]any{"title": "quilzo simplifie tout", "body": "Le total du chariot change.",
		"intro": "Une cartographie de Kilzo.", "note": "Quilzo."}
	f := CheckGlossary(terms, "fr", src, bad, nil)
	got := map[string]bool{}
	for _, x := range f {
		got[x.Path+" "+x.Term] = true
	}
	want := map[string]bool{"title Quilzo": true, "intro Quilzo": true, "body basket": true}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("findings %v, want %v", f, want)
	}
	for _, x := range f {
		if x.Term == "basket" && (!strings.Contains(x.String(), `"panier"`) || x.As != "panier") {
			t.Errorf("the finding does not say what is required: %s", x)
		}
	}
	// "cart" is the German rule, and "cartography" is not "cart".
	if f := CheckGlossary(terms, "de", map[string]any{"body": "A cartography."}, map[string]any{"body": "Eine Kartografie."}, nil); len(f) != 0 {
		t.Errorf("a word inside another: %v", f)
	}
	if !Contains("日本のクイルゾ製品", "クイルゾ", true) {
		t.Error("a term in a script with no spaces was not found")
	}
	// The model is told the glossary.
	in := Instructions("en", "fr", terms)
	if !strings.Contains(in, `"Quilzo"`) || !strings.Contains(in, `"basket" as "panier"`) || strings.Contains(in, "Warenkorb") {
		t.Errorf("instructions:\n%s", in)
	}
}

// A part of an app names its fields and what is chosen in them: a status is
// matched as it was written, whatever language the page is in, while what a
// person reads there is translated.
func TestAnAppsPartKeepsTheNamesItShowsBy(t *testing.T) {
	in := map[string]any{"title": "Work", "sections": []any{map[string]any{"app_data": map[string]any{
		"title": "Tasks", "button": "Add a task", "empty": "Nothing yet", "name": "Team tasks", "view": "board", "group": "status",
		"sort": "-due", "whose": "Mine", "fields": []any{"Due day"}, "filters": []any{"Status"}, "where": map[string]any{"status": "In progress"},
		"figures": []any{map[string]any{"label": "Still open", "show": "Count", "of": "Hours", "where": map[string]any{"status": []any{"In progress"}}}}}}}}
	m := &stand{name: "stand-in"}
	res, err := Draft(context.Background(), Request{Body: in, From: "en", To: "fr", Ask: m.ask})
	if err != nil {
		t.Fatal(err)
	}
	got := res.Body.(map[string]any)["sections"].([]any)[0].(map[string]any)["app_data"].(map[string]any)
	was := in["sections"].([]any)[0].(map[string]any)["app_data"].(map[string]any)
	for k, v := range was {
		switch k {
		case "title", "button", "empty":
			if got[k] != "fr:"+v.(string) {
				t.Errorf("%s is %v", k, got[k])
			}
		case "figures":
			f, g := v.([]any)[0].(map[string]any), got[k].([]any)[0].(map[string]any)
			if g["label"] != "fr:Still open" || g["show"] != "Count" || g["of"] != "Hours" || !reflect.DeepEqual(g["where"], f["where"]) {
				t.Errorf("a figure is %v", g)
			}
		default:
			if !reflect.DeepEqual(got[k], v) {
				t.Errorf("%s was %v and is %v", k, v, got[k])
			}
		}
	}
}
