// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package phrase

import (
	"slices"
	"strings"
	"testing"
)

// A page's own words are left alone, this program's are put in its language,
// and those the table has not are marked as the English they are.
func TestAPageSpeaksItsLanguage(t *testing.T) {
	for _, c := range []struct{ lang, in, out string }{
		{"fr", `<a class="skip" href="#main">Skip to main content</a>`, `<a class="skip" href="#main">Aller au contenu principal</a>`},
		{"fr-CA", `<button>Book</button>`, `<button>Réserver</button>`},
		{"es", `<h2>Book</h2><p>Book</p>`, `<h2>Book</h2><p>Book</p>`},
		{"de", `<label for="a">Your name</label>`, `<label for="a">Ihr Name</label>`},
		{"sv", `<label for="a">Your name</label>`, `<label for="a"><span lang="en" dir="ltr">Your name</span></label>`},
		{"zh-TW", `<label>Your name</label>`, `<label><span lang="en" dir="ltr">Your name</span></label>`},
		{"zh-CN", `<label>Your name</label>`, `<label>您的姓名</label>`},
		{"es", "<label>Telephone <span class=\"hint\">(optional)</span></label>", `<label>Teléfono <span class="hint">(opcional)</span></label>`},
		{"fr", `<legend>Choose a time (London time)</legend>`, `<legend>Choisissez une heure (heure de London)</legend>`},
		{"es", `<p>We come to you: Leeds &amp; York</p>`, `<p>Vamos a su casa: Leeds &amp; York</p>`},
		{"de", `<h2>What&#39;s on</h2>`, `<h2>Veranstaltungen</h2>`},
		{"de", `<p class="slot-date">Friday 1 January</p>`, `<p class="slot-date">Freitag, 1. Januar</p>`},
		{"fr", `<span class="visually-hidden">Friday 1 January, </span>`, `<span class="visually-hidden">Vendredi 1er janvier, </span>`},
		{"pt-BR", `<p>Last updated 3 May 2026.</p>`, `<p>Última atualização: 3 de maio de 2026.</p>`},
		{"ja", `<time>3 May 2026</time>`, `<time>2026年5月3日</time>`},
		{"sv", `<time>3 May 2026</time>`, `<time><span lang="en" dir="ltr">3 May 2026</span></time>`},
		{"es", `<dt>Monday to Friday</dt><dd><bdi>09:00 to 12:00, 13:00 to 17:00</bdi></dd><dd><bdi>Closed</bdi></dd>`,
			`<dt>De lunes a viernes</dt><dd><bdi>09:00–12:00, 13:00–17:00</bdi></dd><dd><bdi>Cerrado</bdi></dd>`},
		{"ar", `<p><strong>You are booked</strong> for Monday 4 January 2027 at 15:04, London time.</p>`,
			`<p><strong>تم تأكيد حجزك</strong>: الاثنين 4 يناير 2027, 15:04، بتوقيت London.</p>`},
		{"it", `<p>Usiamo questo per rispondere. We keep your answers for 90 days, then delete them.</p>`,
			`<p>Usiamo questo per rispondere. Conserviamo le tue risposte per 90 giorni, poi le cancelliamo.</p>`},
		{"it", `<p>Notizie. We keep your answers for 2 years, then delete them.</p>`,
			`<p>Notizie. <span lang="en" dir="ltr">We keep your answers for 2 years, then delete them.</span></p>`},
		{"ne", `<nav aria-label="Main" id="n"></nav>`, `<nav aria-label="मुख्य" id="n"></nav>`},
		{"fr", `<title>Not sent yet. Commande</title>`, `<title>Pas encore envoyé. Commande</title>`},
		{"sv", `<title>Not sent yet. Best&auml;llning</title>`, `<title>Not sent yet. Best&auml;llning</title>`},
		{"ar", `<p>Visit, 60 minutes · £60</p>`, `<p>Visit، 60 دقيقة · <bdi>£60</bdi></p>`},
		{"de", `<select><option value="">Any</option><option>Any</option><option>Red</option></select>`,
			`<select><option value="">Beliebig</option><option>Beliebig</option><option>Red</option></select>`},
		{"sv", `<select><option value="">Any</option><option>Red</option></select><p>Any</p>`,
			`<select><option value="" lang="en">Any</option><option>Red</option></select><p>Any</p>`},
		{"nl", `<div data-live="/x" data-live-says="The list changed just now." aria-label="Your question">x</div>`,
			`<div data-live="/x" data-live-says="De lijst is net gewijzigd." aria-label="Uw vraag">x</div>`},
		{"fr", `<a class="btn" href="/account">Sign in to take part</a>`, `<a class="btn" href="/account">Connectez-vous pour participer</a>`},
		// What is somebody's own, or no words of the page.
		{"fr", `<p lang="en">Nothing here yet.</p><p>Nothing here yet.</p>`, `<p lang="en">Nothing here yet.</p><p>Rien ici pour le moment.</p>`},
		{"fr", `<textarea>Fill this in.</textarea><script>"<p>Fill this in.</p>"</script><!-- <p>Fill this in.</p> -->`,
			`<textarea>Fill this in.</textarea><script>"<p>Fill this in.</p>"</script><!-- <p>Fill this in.</p> -->`},
		{"fr", `<p>We met on 3 May 2026 in Leeds.</p>`, `<p>We met on 3 May 2026 in Leeds.</p>`},
		{"fr", `<section class="x" aria-label="Your question"></section><section aria-label="Your comment on Leeds"></section>`,
			`<section class="x" aria-label="Votre question"></section><section aria-label="Your comment on Leeds"></section>`},
		{"es", "<p>You are talking to an automated assistant, not a person. Answers come from this site's pages, and\n  every sentence links to where it came from. Nothing you ask is stored.</p>",
			`<p>Está hablando con un asistente automático, no con una persona. <span lang="en" dir="ltr">Answers come from this site&#39;s pages, and every sentence links to where it came from. Nothing you ask is stored.</span></p>`},
		{"es", `<p class="event-when">Friday 1 January, 19:00 · Leeds · online · £5</p>`, `<p class="event-when">Viernes 1 de enero, 19:00 · Leeds · en línea · £5</p>`},
		{"es", `<p class="event-when">19:00 · Leeds &amp; York · £5</p>`, `<p class="event-when">19:00 · Leeds &amp; York · £5</p>`},
		{"de", `<p class="muted">Haircut, 30 minutes · £12. About &amp; more</p>`, `<p class="muted">Haircut, 30 Minuten · £12. About &amp; more</p>`},
		{"fr", `<a>Buy for £5<span class="visually-hidden">: A door</span></a>`, `<a>Acheter pour £5<span class="visually-hidden">: A door</span></a>`},
		{"fr", `<span class="event-month">Jul</span>`, `<span class="event-month">juil</span>`},
		{"pl", `<span class="event-month">Oct</span>`, `<span class="event-month">paź</span>`},
		{"ne", `<span class="event-month">Oct</span>`, `<span class="event-month">अक्टोबर</span>`},
		{"sv", `<span class="event-month">Oct</span>`, `<span class="event-month"><span lang="en" dir="ltr">Oct</span></span>`},
		{"es", `<p class="reviews-who"><strong>Zoë</strong><br>Haircut &amp; wash, May 2026</p>`, `<p class="reviews-who"><strong>Zoë</strong><br>Haircut &amp; wash, mayo de 2026</p>`},
		{"pl", `<p>Haircut, May 2026</p>`, `<p>Haircut, 05.2026</p>`},
		{"ja", `<p>Haircut, May 2026</p>`, `<p>Haircut, 2026年5月</p>`},
		{"sv", `<p>Haircut, May 2026</p>`, `<p>Haircut, <span lang="en" dir="ltr">May 2026</span></p>`},
		{"nl", `<p><strong>4.5 out of 5</strong>, from 12 customers</p>`, `<p><strong>4.5 van de 5</strong>, van 12 klanten</p>`},
		{"en-GB", `<p>Nothing here yet.</p>`, `<p>Nothing here yet.</p>`},
		{"", `<p>Nothing here yet.</p>`, `<p>Nothing here yet.</p>`},
		{"fr", `<p>We come to you: <b>x</b> <`, `<p>We come to you: <b>x</b> <`},
	} {
		if got := In(c.in, c.lang); got != c.out {
			t.Errorf("%s: %s\n     is %s\n not as %s", c.lang, c.in, got, c.out)
		}
	}
}

// The table is whole: every line of it is a language there is, everything
// that stands in a phrase stands in its translations, and each language has
// most of them.
func TestTheTableIsWhole(t *testing.T) {
	count := map[string]int{}
	phrases := 0
	seen := map[*said]bool{}
	look := func(s *said) {
		if seen[s] {
			return
		}
		seen[s] = true
		phrases++
		for lang, is := range s.other {
			if !slices.Contains(Languages(), lang) {
				t.Errorf("%q is in %q, which is no language here", s.english, lang)
			}
			count[lang]++
			for _, m := range slot.FindAllStringSubmatch(s.english, -1) {
				if !strings.Contains(is, "{"+m[2]+"}") {
					t.Errorf("%s: %q leaves out what stands in %q", lang, is, s.english)
				}
			}
			if strings.TrimSpace(is) == "" || strings.ContainsAny(is, "<>&") {
				t.Errorf("%s: %q cannot be said", lang, is)
			}
		}
	}
	for _, all := range all().whole {
		for _, s := range all {
			look(s)
		}
	}
	for _, s := range all().open {
		look(s)
	}
	for _, lang := range Languages() {
		if count[lang] < phrases/2 {
			t.Errorf("%s has %d of %d phrases", lang, count[lang], phrases)
		}
		c, ok := calendars[lang]
		if !ok || len(strings.Fields(c.days)) != 7 || len(strings.Fields(c.months)) != 12 || c.zone == "" {
			t.Errorf("%s has no days and months", lang)
		}
	}
}

// Each file of phrases is read, and no phrase is in two of them: only the first
// would ever be said.
func TestAPhraseIsInOneFile(t *testing.T) {
	files, err := words.ReadDir(".")
	if err != nil || len(files) != len(wordFiles) {
		t.Fatalf("there are %d files of phrases, and %d are read: %v", len(files), len(wordFiles), err)
	}
	in := map[string]string{}
	for _, name := range wordFiles {
		b, err := words.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		first := true
		for line := range strings.Lines(string(b)) {
			line = strings.TrimRight(line, "\r\n")
			if line != "" && line[0] != '#' && first {
				if was := in[line]; was != "" && was != name {
					t.Errorf("%q is in %s and in %s", line, was, name)
				}
				in[line] = name
			}
			first = line == "" || first && line[0] == '#'
		}
	}
}

func BenchmarkIn(b *testing.B) {
	page := `<html lang="fr"><body>` + strings.Repeat(`<section><h2>Nos horaires</h2><p>Une phrase de tous les jours, avec des mots.</p><dl><dt>Monday</dt><dd>09:00 to 17:00</dd></dl></section>`, 200)
	for b.Loop() {
		In(page, "fr")
	}
}
