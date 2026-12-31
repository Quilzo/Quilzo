// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/letters"
)

func lettersOver(s *letters.Setup) *LetterHooks {
	return &LetterHooks{
		Now: func() (LettersNow, error) {
			return LettersNow{On: s.On, Letters: s.Shown(), Bookings: true, Went: map[string]int{letters.Booked: 3}, Failed: map[string]int{letters.Before: 2}}, nil
		},
		Turn: func(on bool, _ Actor) error { s.On = on; return nil },
		Set: func(kind string, o letters.Own, _ Actor) error {
			next, err := s.With(kind, o, time.Now())
			if err == nil {
				*s = next
			}
			return err
		},
		Test: func(to string, _ Actor) (int, error) {
			if to == "" {
				return 0, errors.New("say which address")
			}
			return 5, nil
		},
		Look: func(kind string) (letters.Letter, error) {
			return s.Write(kind, letters.About{What: "Haircut", Start: time.Now(), Name: "Sam"}, letters.From{Name: "Hair"}, letters.Links{}), nil
		},
	}
}

// What it says after saving is what the letter says from then on.
func TestSavingALetterSaysWhatItSaysNow(t *testing.T) {
	srv, token := setup(t)
	srv.Letters = lettersOver(&letters.Setup{})
	for _, c := range []struct{ sent, words, want string }{
		{"1", "Lovely.", "Kept. The next one says this."}, {"1", " \r\n", "It says the usual words again."}, {"", "Lovely.", "Kept. This letter does not go out"}} {
		v := url.Values{"do": {"save"}, "kind": {"booked"}, "subject": {"See you"}, "words": {c.words}}
		if c.sent != "" {
			v.Set("sent", c.sent)
		}
		if got, err := url.QueryUnescape(postForm(t, srv, "/letters/do", token, v.Encode()).Header().Get("Location")); err != nil || !strings.Contains(got, c.want) {
			t.Errorf("saved with %q, sent %q: %s", c.words, c.sent, got)
		}
	}
}

// Each letter is read, changed and put back, and all of them are tried and
// switched.
func TestLettersScreen(t *testing.T) {
	srv, token := setup(t)
	s := &letters.Setup{}
	srv.Letters = lettersOver(s)
	page := get(t, srv, "/letters", token).Body.String()
	for _, want := range []string{"Letters are off", "Turn them on", "The day before", "3 in the last 30 days", "2 could not be sent", `value="Booked: {what}, {when}"`, `src="/letters/look?kind=thanks"`} {
		if !strings.Contains(page, want) {
			t.Errorf("no %q on the page", want)
		}
	}
	do := func(v url.Values) string {
		t.Helper()
		res := postForm(t, srv, "/letters/do", token, v.Encode())
		if res.Code != http.StatusSeeOther {
			return res.Body.String()
		}
		return res.Header().Get("Location")
	}
	do(url.Values{"do": {"on"}})
	do(url.Values{"do": {"save"}, "kind": {"booked"}, "sent": {"1"}, "subject": {"See you"}, "words": {"Lovely.\r\n\r\n{where}"}})
	do(url.Values{"do": {"save"}, "kind": {"paid"}, "subject": {"Thank you for your order"}})
	if !s.On || s.Own["booked"] != (letters.Own{Subject: "See you", Words: "Lovely.\n\n{where}"}) || !s.Own["paid"].Off {
		t.Errorf("kept %+v", s)
	}
	if got := do(url.Values{"do": {"test"}, "to": {"me@example.org"}}); !strings.Contains(got, "5+letters") || strings.Contains(got, "example.org") {
		t.Errorf("a test: %s", got)
	}
	// What cannot be kept is there to put right.
	if got := do(url.Values{"do": {"save"}, "kind": {"booked"}, "sent": {"1"}, "subject": {"Hi {nme}"}}); !strings.Contains(got, `value="Hi {nme}"`) || !strings.Contains(got, "stands for nothing") {
		t.Error("a mistake is not shown to put right")
	}
	do(url.Values{"do": {"usual"}, "kind": {"booked"}, "sent": {"1"}})
	do(url.Values{"do": {"off"}})
	if _, own := s.Own["booked"]; own || s.On {
		t.Errorf("after: %+v", s)
	}
	// Bring a friend.
	var friend []string
	srv.Letters.Friend = func(on bool, words, to, code string, _ Actor) error {
		friend = []string{fmt.Sprint(on), words, to, code}
		return nil
	}
	now, _ := srv.Letters.Now()
	now.Friend = FriendNow{On: true, Words: "Tell a friend.", To: "/book", Code: "HELLO5", Codes: []string{"HELLO5", "SPRING"}, Came: 4, Problem: "The code has ended."}
	srv.Letters.Now = func() (LettersNow, error) { return now, nil }
	page = get(t, srv, "/letters", token).Body.String()
	whole(t, page)
	for _, want := range []string{"Bring a friend", "4 came in the last 90 days", "The code has ended.", "<option selected>HELLO5</option>", `value="/book"`} {
		if !strings.Contains(page, want) {
			t.Errorf("no %q on the page", want)
		}
	}
	do(url.Values{"do": {"friend"}, "words": {"Hi"}, "to": {"/"}, "code": {"SPRING"}})
	if strings.Join(friend, ",") != "true,Hi,/,SPRING" {
		t.Errorf("asked for %v", friend)
	}
	if do(url.Values{"do": {"friend-off"}}); friend[0] != "false" {
		t.Errorf("asked for %v", friend)
	}
	if res := postForm(t, srv, "/letters/do", token, "do=else"); res.Code != http.StatusBadRequest {
		t.Errorf("an action there is none of: %d", res.Code)
	}
}

// The letter is framed as it arrives, with nothing in it that can run.
func TestALetterIsShownAsItArrives(t *testing.T) {
	srv, token := setup(t)
	srv.Letters = lettersOver(&letters.Setup{})
	res := get(t, srv, "/letters/look?kind=booked", token)
	if csp := res.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") || !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "frame-ancestors 'self'") || res.Header().Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Errorf("held by %q", csp)
	}
	if !strings.Contains(res.Body.String(), "Hello Sam,") {
		t.Error("the letter is not there")
	}
	if res := get(t, srv, "/letters/look?kind=other", token); res.Code != http.StatusNotFound {
		t.Errorf("a letter there is none of: %d", res.Code)
	}
}
