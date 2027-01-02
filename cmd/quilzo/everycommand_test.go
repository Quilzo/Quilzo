// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/cloudput"
	"github.com/quilzo/quilzo/internal/cloudput/pretend"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// ownShop is the home folder of one person who sells things, as the Quilzo
// window leaves it: a web app with pages, products, messages, bookings and
// figures, which is online at a Cloudflare that is none, and the key that lets
// commands in.
type ownShop struct {
	home string
	// words are names of what is in it, for the lines that are typed there.
	words map[string]string
	// key is what one person's commands come with, and owner an
	// administrator's token, which nobody has who only pressed a switch.
	key, owner string
	// wait is how long a line may take, lineTakes unless it says otherwise.
	wait time.Duration
	// env is what is set besides, for a line that is tried in a bad place.
	env []string
	// sky is the Cloudflare it is online at.
	sky *pretend.Cloudflare
}

func (s *ownShop) root() string { return filepath.Join(s.home, startFolder, defaultRoot) }

// files is the folder commands are typed in: not the web app's own, as a
// prompt that was just opened is in none.
func (s *ownShop) files() string { return filepath.Join(s.home, "files") }

// lineSaid is what a command said and how it ended.
type lineSaid struct {
	out, err string
	code     int
}

// types runs one line there as somebody types it, with a token or with the key
// that is in the home folder. What follows " > " is the file it is written to.
func (s *ownShop) types(t *testing.T, token, line string) lineSaid {
	t.Helper()
	line, to, _ := strings.Cut(line, " > ")
	words, in := splitLine(t, line)
	var with []string
	for len(words) > 0 && reSetBefore.MatchString(words[0]) {
		with, words = append(with, words[0]), words[1:]
	}
	if token != "" {
		words = append([]string{"--token", token}, words...)
	}
	wait := s.wait
	if wait == 0 {
		wait = lineTakes
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], append([]string{"quilzo-main"}, words...)...)
	cmd.Dir = s.files()
	cmd.Env = append(append(os.Environ(), homeEnv(s.home)...), "QUILZO_TOKEN=", "NO_COLOR=1")
	cmd.Env = append(append(cmd.Env, with...), s.env...)
	cmd.Stdin = strings.NewReader(in)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	err := cmd.Run()
	if to != "" {
		if err := os.WriteFile(filepath.Join(s.files(), to), out.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if ctx.Err() != nil {
		return lineSaid{out.String(), errs.String(), goesOn}
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return lineSaid{out.String(), errs.String(), cmd.ProcessState.ExitCode()}
}

// does is types for what has to go well.
func (s *ownShop) does(t *testing.T, line string) {
	t.Helper()
	if got := s.types(t, s.owner, line); got.code != 0 {
		t.Fatalf("%s: %d %s%s", line, got.code, got.out, got.err)
	}
}

// reSetBefore is a setting of the environment in front of a line.
var reSetBefore = regexp.MustCompile(`^[A-Z_]+=`)

// splitLine is the words of a line and what comes in by its standard input,
// after <<<: single and double quotes keep what is between them together.
func splitLine(t *testing.T, line string) (words []string, in string) {
	t.Helper()
	line, in, _ = strings.Cut(line, " <<< ")
	var word strings.Builder
	var quote rune
	begun := false
	for _, r := range line {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '"' || r == '\'':
			quote, begun = r, true
		case r == ' ':
			if begun {
				words = append(words, word.String())
			}
			word.Reset()
			begun = false
		default:
			word.WriteRune(r)
			begun = true
		}
	}
	if quote != 0 {
		t.Fatalf("a quote is open: %s", line)
	}
	if begun {
		words = append(words, word.String())
	}
	return words, in
}

// homeEnv is the environment of somebody whose home folder is home.
func homeEnv(home string) []string {
	return []string{"HOME=" + home, "USERPROFILE=" + home, "XDG_CONFIG_HOME=", "XDG_CACHE_HOME=", "XDG_DATA_HOME=",
		"APPDATA=" + filepath.Join(home, "AppData", "Roaming"), "LOCALAPPDATA=" + filepath.Join(home, "AppData", "Local")}
}

// openOwnShop makes one.
func openOwnShop(t *testing.T) *ownShop {
	t.Helper()
	s := &ownShop{home: t.TempDir(), words: map[string]string{}}
	for _, kv := range homeEnv(s.home) {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	t.Setenv("QUILZO_TOKEN", "")
	t.Cleanup(func() { finishBackground(10 * time.Second) })
	is := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Dir(s.root())
	root, tpl := s.root(), filepath.Join(dir, "templates")
	is(os.MkdirAll(dir, 0o700))
	r := insideStudio(t, dir)
	if code, _, page := r.press("/build", url.Values{"kind": {"business"}, "name": {"Fine Paper"}}); code != http.StatusOK || !strings.Contains(page, "Fine Paper is made.") {
		t.Fatalf("it is not made: %d %.300s", code, wordsIn(page))
	}
	if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "It is published") {
		t.Fatalf("%d %.300s", code, said)
	}
	r.end(t)
	pol, err := loadPolicy(root)
	is(err)
	by := admin.Actor{Name: administrator(pol, ""), Role: auth.RoleAdmin}
	if !openedInWindow(root) || by.Name == "" {
		t.Fatal("it is not as the window leaves it")
	}
	ts, err := loadTokens(root)
	is(err)
	s.owner, _, err = ts.Issue("boot", by.Name, auth.RoleAdmin, "/", time.Hour*24, auth.RoleAdmin)
	is(err)
	// Their own, as the window is theirs: what only a person does is asked too.
	ts.Tokens[len(ts.Tokens)-1].Kind = auth.KindPerson
	is(saveTokens(root, ts))

	// Things to sell, from a spreadsheet, with a picture.
	is(os.CopyFS(s.files(), os.DirFS(filepath.Join("testdata", "everycommand"))))
	for _, line := range []string{
		`media add photo.png --alt "A blue cup"`, `media add photo2.png --alt "A green cup"`,
		"feature from goods.csv --name prices -o prices.json", "feature install prices.json --rows prices.rows.json",
		"config set site.catalogue all_prices",
	} {
		s.does(t, line)
	}

	// Somebody books and writes, and people look.
	setup := bookingExample()
	is(saveBookingSetup(root, setup, sessionCaller(by), "setup"))
	now := time.Now()
	visit, _ := setup.Service("visit")
	days, err := booking.Free(setup, visit, nil, now)
	is(err)
	book, err := openBookings(root)
	is(err)
	for i, who := range []booking.Details{{Name: "Maya Rai", Email: "maya@example.com", Note: "The blue door"}, {Name: "माया राई", Email: "raimaya@example.com", Phone: "0123 456789"}} {
		b, _, err := book.Reserve(setup, visit, days[1+i].Slots[0].Start, now, who)
		is(err)
		s.words[[]string{"booking", "booking2"}[i]] = b.ID
	}
	// And somebody had booked for a day that is over.
	then := now.AddDate(0, 0, -7)
	were, err := booking.Free(setup, visit, nil, then)
	is(err)
	past, _, err := book.Reserve(setup, visit, were[0].Slots[0].Start, then, booking.Details{Name: "Ram Thapa", Email: "ram@example.com"})
	is(err)
	s.words["past"] = past.ID
	s.words["day"] = days[3].Date
	s.words["time"] = days[3].Slots[0].Start.Format("15:04")
	// As the window makes it: an address to answer is asked for, and may be
	// left out.
	write := contactForm()
	write.Fields = append(write.Fields, form.Field{Name: "email", Label: "E-mail", Kind: form.Email})
	is(saveForms(root, &form.Set{Forms: []form.Form{write}}))
	kept, err := openSubmissions(root)
	is(err)
	s.words["message"] = strings.Repeat("0a", 16)
	for i, words := range append([]string{"Do you send to Nepal?"}, hostile...) {
		is(kept.Put(form.Submission{ID: strings.Repeat(fmt.Sprintf("%02x", i+10), 16), Form: "contact", At: now.Unix(), Values: map[string]string{"name": "Maya", "email": "maya@example.com", "message": words}}))
	}
	is(kept.Put(form.Submission{ID: strings.Repeat("ee", 16), Form: "contact", At: now.Unix(), Values: map[string]string{"name": "Someone", "message": "Thank you"}}))
	day := analytics.Day{Date: now.UTC().Format("2006-01-02"), Views: 9, Visitors: 3, Pages: map[string]analytics.Page{"/": {Views: 5, Visitors: 2}},
		Referrers: map[string]int{"news.example": 2}, Missing: map[string]int{"/old": 1}, NoResults: map[string]int{"blue ink": 2}}
	for _, dir := range []string{analyticsDir(root), analytics.Online(analyticsDir(root))} {
		is(os.MkdirAll(dir, 0o700))
		is(saveJSON(filepath.Join(dir, day.Date+".json"), day))
	}

	// It goes online, letterbox and all.
	quickly(t)
	was, waits := boxHTTP, cloudput.Waits
	t.Cleanup(func() { boxHTTP, cloudput.Waits = was, waits })
	cloudput.Waits.Fresh, cloudput.Waits.Look, cloudput.Waits.Pause = 0, 2*time.Second, time.Millisecond
	sky := pretend.New(t)
	sky.Key = strings.Repeat("k3y", 14)
	s.sky = sky
	boxHTTP = &http.Client{Transport: sky}
	o, err := newPagesOnline(root, tpl)
	is(err)
	o.keep.HTTP = &http.Client{Transport: sky}
	is(o.token(t.Context(), sky.Key, by))
	for _, says := range []string{"Fine paper", "Fine paper and ink"} {
		write := func(page string, body map[string]any) {
			b, err := json.Marshal(body)
			is(err)
			is(os.WriteFile(filepath.Join(s.files(), page+".json"), b, 0o600))
			s.does(t, "add "+page+"="+page+".json -m \"words of "+page+"\"")
		}
		write("write", map[string]any{"title": says + ": write to us", "form": "contact"})
		write("book", map[string]any{"title": says + ": come and see", "sections": []any{bookingOf("visit")}})
		s.does(t, "provenance set write")
		s.does(t, "provenance set book")
		s.does(t, "publish")
		goes(t, o, "my-shop", by)
		if run := over(t, o); run.Problem != "" {
			t.Fatal(run.Problem)
		}
	}

	// Its owner lets commands in, and the internet is out of reach from here on.
	c, err := loadConfig(root)
	is(err)
	is(c.Set("network.mode", "offline", "", "a test"))
	is(saveConfig(root, c))
	is(letCommands(root, true, by))
	s.key = keptToken()
	st, err := store.Open(root)
	is(err)
	s.words["me"], s.words["live"], s.words["draft"] = by.Name, st.GetRef(site.RefLive), st.GetRef(site.RefDraft)
	s.words["root"], s.words["files"] = root, s.files()
	media, err := filepath.Glob(filepath.Join(root, "media", "*"))
	is(err)
	s.words["mediafiles"] = strings.Join(media, " ")
	return s
}
