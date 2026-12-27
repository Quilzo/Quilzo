// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"
)

type onlineFake struct {
	now      OnlineNow
	accounts []OnlineAccount
	asked    []OnlineAsk
	moved    string
}

func (o *onlineFake) wire(srv *Server) {
	srv.Online = &Online{
		Now: func() (OnlineNow, error) { return o.now, nil },
		Accounts: func(_ context.Context, token string) ([]OnlineAccount, error) {
			if token != "good-token" {
				return nil, errors.New("Cloudflare does not accept this token")
			}
			return o.accounts, nil
		},
		Put:   func(a OnlineAsk, _ Actor) error { o.asked = append(o.asked, a); return nil },
		Renew: func(a OnlineAsk, _ Actor) error { o.asked = append(o.asked, a); return nil },
		Stay:  func(Actor) error { o.moved = ""; return nil },
		Seen:  func() { o.now.Run = nil },
		Moved: func() string { return o.moved },
	}
}

// The token is used and let go of: it is on no page that comes back, and one
// that reaches two accounts puts nothing anywhere before one is chosen.
func TestPuttingItOnline(t *testing.T) {
	srv, tok := admins(t, "dana")
	o := &onlineFake{now: OnlineNow{Name: "vale-joinery", This: "v1", TokenLink: "https://dash.cloudflare.com/x"},
		accounts: []OnlineAccount{{"a1", "Vale"}, {"a2", "Other"}}}
	o.wire(srv)
	page := get(t, srv, "/online", tok["dana"]).Body.String()
	for _, want := range []string{"https://dash.cloudflare.com/x", `name="token" type="password"`, `value="vale-joinery"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the screen has no %s", want)
		}
	}
	w := postForm(t, srv, "/online/do", tok["dana"], "do=put&token=wrong-token&name=vale-joinery")
	if body := w.Body.String(); !strings.Contains(body, "does not accept this token") || strings.Contains(body, "wrong-token") || len(o.asked) != 0 {
		t.Errorf("a wrong token: %d %v", w.Code, o.asked)
	}
	w = postForm(t, srv, "/online/do", tok["dana"], "do=put&token=good-token&name=Vale-Joinery&domain=vale.example")
	if body := w.Body.String(); !strings.Contains(body, "Other") || strings.Contains(body, "good-token") || !strings.Contains(body, "vale.example") || len(o.asked) != 0 {
		t.Errorf("two accounts: %d %v", w.Code, o.asked)
	}
	postForm(t, srv, "/online/do", tok["dana"], "do=put&token=good-token&name=vale-joinery&account=elsewhere")
	if len(o.asked) != 0 {
		t.Error("it went to an account the token does not reach")
	}
	postForm(t, srv, "/online/do", tok["dana"], "do=put&token=good-token&name=Vale-Joinery&account=a2")
	if len(o.asked) != 1 || o.asked[0].Account != "a2" || o.asked[0].Name != "vale-joinery" {
		t.Errorf("%+v", o.asked)
	}
}

// The link that signs somebody in there is shown to whoever asked for it.
func TestTheLinkInIsForWhoeverPutItOnline(t *testing.T) {
	srv, tok := admins(t, "dana", "sam")
	o := &onlineFake{now: OnlineNow{Name: "x", Site: "https://x.example", Run: &OnlineRun{By: "dana", Over: true, Link: "https://x.example/enrol/secret"}}}
	o.wire(srv)
	if !strings.Contains(get(t, srv, "/online", tok["dana"]).Body.String(), "enrol/secret") {
		t.Error("dana has no link")
	}
	o.now.Run = &OnlineRun{By: "dana", Over: true, Link: "https://x.example/enrol/secret"}
	if strings.Contains(get(t, srv, "/online", tok["sam"]).Body.String(), "enrol/secret") {
		t.Error("sam was shown dana's link")
	}
}

// A copy says that it is one on every screen.
func TestACopySaysSoOnEveryScreen(t *testing.T) {
	srv, tok := admins(t, "dana")
	o := &onlineFake{moved: "https://x-office.example", now: OnlineNow{There: time.Now(), Admin: "https://x-office.example"}}
	o.wire(srv)
	for _, path := range []string{"/today", "/design", "/settings"} {
		if !strings.Contains(get(t, srv, path, tok["dana"]).Body.String(), "This is a copy.") {
			t.Errorf("%s does not say it is a copy", path)
		}
	}
	w := postForm(t, srv, "/online/do", tok["dana"], url.Values{"do": {"stay"}}.Encode())
	if w.Code != 303 || strings.Contains(get(t, srv, "/today", tok["dana"]).Body.String(), "This is a copy.") {
		t.Errorf("used again, it still says so: %d", w.Code)
	}
}
