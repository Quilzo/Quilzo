// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/experiment"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/seo"
	"github.com/quilzo/quilzo/internal/site"
)

// What goes online of a whole shop: every page of it works with nothing
// behind it, and nothing private is in any file.
func TestAWholeShopGoesOnlineAsFiles(t *testing.T) {
	if w == nil {
		demoStore(t)
	}
	root, tpl := storeFolder(t)+"/st", t.TempDir()+"/tpl"
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	if err := cmdDemo(root, []string{"-templates", tpl}); err != nil {
		t.Fatal(err)
	}
	fin, err := finishSite(root, tpl, "https://marginalia.example")
	if err != nil {
		t.Fatal(err)
	}
	if len(fin.Stops) > 0 {
		t.Errorf("the shop may not go online: %+v", fin.Stops)
	}
	for _, l := range fin.Looks {
		if strings.Contains(l.What, "nothing there") || strings.Contains(l.What, "form is left out") {
			t.Errorf("%s: %s", l.At, l.What)
		}
	}
	for _, name := range []string{"index.html", "404.html", "robots.txt", "sitemap.xml", "site.css", "manifest.webmanifest"} {
		if len(fin.Files[name]) == 0 {
			t.Errorf("there is no %s: %v", name, slices.Sorted(maps.Keys(fin.Files)))
		}
	}
	for name, body := range fin.Files {
		if regexp.MustCompile(`(?i)method="?post`).Match(body) && strings.HasSuffix(name, ".html") {
			t.Errorf("%s still has a form nothing answers", name)
		}
		for _, private := range []string{root, tpl, "localhost", ".invalid", "Quilzo-Copy"} {
			if bytes.Contains(body, []byte(private)) {
				t.Errorf("%s says %q", name, private)
			}
		}
	}
	if len(fin.Left) == 0 {
		t.Error("the shop has a form, and nobody is told that it stays behind")
	}
	for _, want := range []string{"X-Content-Type-Options: nosniff", "Referrer-Policy: ", "Permissions-Policy: ", "frame-ancestors 'none'"} {
		if !strings.Contains(fin.Headers, want) {
			t.Errorf("no %q in the headers:\n%s", want, fin.Headers)
		}
	}
	// The same thing twice is the same files, so nothing is sent again.
	again, err := finishSite(root, tpl, "https://marginalia.example")
	if err != nil || !maps.EqualFunc(fin.Files, again.Files, bytes.Equal) || fin.Headers != again.Headers {
		for n, b := range fin.Files {
			if !bytes.Equal(b, again.Files[n]) {
				t.Errorf("%s is another file the second time", n)
			}
		}
	}
	if dir := os.Getenv("QUILZO_KEEP_COPY"); dir != "" {
		for name, body := range fin.Files {
			p := filepath.Join(dir, filepath.FromSlash(name))
			_ = os.MkdirAll(filepath.Dir(p), 0o755)
			if err := os.WriteFile(p, body, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		_ = os.WriteFile(filepath.Join(dir, "_headers"), []byte(fin.Headers), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "_redirects"), []byte(fin.Redirects), 0o644)
		t.Logf("%d files, %d bytes; left %v; looks %v", len(fin.Files), fin.Bytes(), fin.Left, fin.Looks)
	}
}

// Nothing is taken along because it was there.
func TestWhatIsNotPublishedDoesNotGo(t *testing.T) {
	if w == nil {
		demoStore(t)
	}
	root, tpl := storeFolder(t)+"/st", t.TempDir()+"/tpl"
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	if err := cmdDemo(root, []string{"-templates", tpl}); err != nil {
		t.Fatal(err)
	}
	s, err := open(root)
	if err != nil {
		t.Fatal(err)
	}
	lib, err := openMedia(root)
	if err != nil {
		t.Fatal(err)
	}
	files, err := lib.List()
	if err != nil || len(files) < 2 {
		t.Fatalf("%d pictures: %v", len(files), err)
	}
	fin, err := finishSite(root, tpl, "https://marginalia.example")
	if err != nil {
		t.Fatal(err)
	}
	everything := func(f *finishedSite) string {
		var b strings.Builder
		for _, n := range slices.Sorted(maps.Keys(f.Files)) {
			b.WriteString(n + "\n")
			b.Write(f.Files[n])
		}
		return b.String()
	}
	all := everything(fin)
	for _, f := range files {
		if n := strings.Count(all, f.ID); n == 1 {
			t.Errorf("%s goes and no page shows it", f.Name)
		}
		if f.Origin.Instruction != "" && strings.Contains(all, f.Origin.Instruction) {
			t.Errorf("%s goes with the words it was made from", f.Name)
		}
	}
	pages, err := site.PagesAt(s, site.RefDraft)
	if err != nil {
		t.Fatal(err)
	}
	pages["secret-plan"] = map[string]any{"title": "Sesame plan"}
	if _, err := site.SaveDraft(s, pages, "a plan", "dana"); err != nil {
		t.Fatal(err)
	}
	if fin, err = finishSite(root, tpl, "https://marginalia.example"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(everything(fin), "esame") {
		t.Error("a page that is not published went online")
	}
}

// Every ready beginning goes online as it is, with nothing on a page that
// needs somebody to answer: no form, no question to a chatbot, and no link to
// what stayed behind.
func TestEveryReadyBeginningGoesOnline(t *testing.T) {
	for _, k := range feature.SiteKinds() {
		if k.Name == "app" {
			continue // nothing without somebody to sign people in, so it is not offered (internal/admin, deskKinds)
		}
		t.Run(k.Name, func(t *testing.T) {
			root, tpl := siteStore(t)
			builtAndInstalled(t, root, feature.SiteBrief{Kind: k.Name, Name: "Sample", Description: "A small place by the lake", PagesOnly: true}, false)
			if err := assistant.Save(assistantsPath(root), &assistant.Set{Assistants: []assistant.Assistant{{Name: "help", Title: "Help",
				Greeting: "Hello", Public: true, Launcher: &assistant.Launcher{Label: "Talk to Quill"}}}}); err != nil {
				t.Fatal(err)
			}
			// How to reach them stands on the card, which the contact page shows.
			if err := os.WriteFile(businessPath(root), []byte(`{"kind":"other","reach":"online","phone":"+44 113 496 0000","email":"hello@sample.example"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			publishNow(t, root)
			fin, err := finishSite(root, tpl, "https://sample.example")
			if err != nil {
				t.Fatal(err)
			}
			if len(fin.Stops) > 0 {
				t.Errorf("may not go online: %+v", fin.Stops)
			}
			for _, l := range fin.Looks {
				if strings.Contains(l.What, "nothing there") || strings.Contains(l.What, "form is left out") {
					t.Errorf("%s: %s", l.At, l.What)
				}
			}
			for _, l := range fin.Left {
				if l.Page != "contact" || l.What != "the chatbot" { // the one put in above
					t.Errorf("it is made with something that stays behind: %+v", l)
				}
			}
			if page := string(fin.Files["contact/index.html"]); !strings.Contains(page, `href="tel:`) || !strings.Contains(page, `href="mailto:`) {
				t.Errorf("nothing on the contact page is pressed to call or write: %s", page)
			}
			for name, body := range fin.Files {
				if strings.HasSuffix(name, ".html") && regexp.MustCompile(`(?i)<form|/ask/|Talk to Quill`).Match(body) {
					t.Errorf("%s has something nobody answers: %s", name, regexp.MustCompile(`(?i).{0,80}(<form|/ask/|Talk to Quill).{0,80}`).Find(body))
				}
			}
		})
	}
}

// The copy that goes online is the published site, and the site is more than
// its pages: where the moved ones went, when each was changed, which are
// other versions of a page, and a look that was published too.
func TestWhatTheSiteKnowsBesidesItsPagesGoesOnlineToo(t *testing.T) {
	if w == nil {
		demoStore(t)
	}
	root, tpl := storeFolder(t)+"/st", t.TempDir()+"/tpl"
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	if err := cmdDemo(root, []string{"-templates", tpl}); err != nil {
		t.Fatal(err)
	}
	finish := func() *finishedSite {
		t.Helper()
		fin, err := finishSite(root, tpl, "https://marginalia.example")
		if err != nil {
			t.Fatal(err)
		}
		return fin
	}
	fin := finish()
	var other string
	for _, p := range fin.Pages {
		if name := strings.Trim(p.At, "/"); name != "" && !strings.Contains(name, "/") {
			other = name
		}
	}
	if other == "" {
		t.Fatalf("the shop has one page: %+v", fin.Pages)
	}
	if !strings.Contains(string(fin.Files["sitemap.xml"]), "/"+other+"<") || !strings.Contains(string(fin.Files["sitemap.xml"]), "<lastmod>") {
		t.Errorf("the list for search engines says nothing of %s, or of when a page changed:\n%s", other, fin.Files["sitemap.xml"])
	}

	if err := changeRedirects(root, func(f *redirectFile) error {
		f.Redirects = append(f.Redirects, seo.Redirect{From: "/old-shop.php", To: "/" + other})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := finish().Redirects; !strings.Contains(got, "/old-shop.php /"+other+" 30") && !strings.Contains(got, "/old-shop.php /"+other+" ") {
		t.Errorf("an address that moved is lost online: %q", got)
	}

	if err := experiment.Save(experimentsPath(root), &experiment.Set{Experiments: []experiment.Experiment{{
		Name: "words", Page: "index", Goal: "page:/thanks", Running: true,
		Variants: []experiment.Variant{{Name: "a", Page: "index", Weight: 1}, {Name: "b", Page: other, Weight: 1}},
	}}}); err != nil {
		t.Fatal(err)
	}
	fin = finish()
	if fin.Files[other+"/index.html"] != nil || strings.Contains(string(fin.Files["sitemap.xml"]), "/"+other+"<") {
		t.Errorf("%s is another version of the first page, and went online as a page", other)
	}

	if len(fin.Stops) > 0 {
		t.Fatalf("stopped before the look changed: %+v", fin.Stops)
	}
	if _, _, err := markDesignPublished(root, tpl, ""); err != nil {
		t.Fatal(err)
	}
	css := filepath.Join(tpl, "site.css")
	was, err := os.ReadFile(css)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(css, append(was, "\nbody { letter-spacing: 1px }\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	if fin = finish(); !fin.LookWaits || len(fin.Stops) != 1 || !strings.Contains(fin.Stops[0].What, "Press Put the change online") {
		t.Errorf("a look nobody published goes online: %+v", fin.Stops)
	}
	if _, _, err := markDesignPublished(root, tpl, ""); err != nil {
		t.Fatal(err)
	}
	if fin = finish(); fin.LookWaits || len(fin.Stops) > 0 {
		t.Errorf("published, and still stopped: %+v", fin.Stops)
	}
}
