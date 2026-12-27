// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/member"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/webauthn"
	"github.com/quilzo/quilzo/internal/webpush"
)

// push says something of a browser to the site, signed in with a session or
// with none.
func (b *subscriber) push(st *public.Site, ps *pushService, to, session string, mine bool) *httptest.ResponseRecorder {
	b64 := base64.RawURLEncoding
	body, _ := json.Marshal(map[string]any{"endpoint": ps.URL + b.path, "mine": mine,
		"keys": map[string]string{"p256dh": b64.EncodeToString(b.key.PublicKey().Bytes()), "auth": b64.EncodeToString(b.auth)}})
	req := httptest.NewRequest(http.MethodPost, to, bytes.NewReader(body))
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if session != "" {
		req.AddCookie(&http.Cookie{Name: public.MemberCookie, Value: session})
	}
	w := httptest.NewRecorder()
	st.Handler().ServeHTTP(w, req)
	return w
}

// Somebody has their phone remind them of what is theirs: once, in the
// morning, for as long as they are signed in there, and of nobody else's.
func TestADayIsRemindedOfOnceAndToWhoseItIs(t *testing.T) {
	root, design := builtSite(t)
	ps := newPushService(t)
	for k, v := range map[string]string{"app.push": "true", "site.base_url": "https://leeds.example", "site.members": "open",
		"site.timezone": "Asia/Tokyo"} {
		if err := cmdConfig(root, []string{"set", k, v}); err != nil {
			t.Fatal(err)
		}
	}
	all := []string{"what", "day"}
	c := memberdata.Collection{Name: "visits", Title: "Visits", Notice: "Kept.", Purpose: "to plan", Basis: "contract", UntilErased: true,
		Fields: []form.Field{{Name: "what", Label: "What", Kind: form.Line}, {Name: "day", Label: "The day", Kind: form.Date}},
		Rules: []memberdata.Rule{{Who: memberdata.Owner, May: memberdata.Create, Fields: all}, {Who: memberdata.Owner, May: memberdata.Read, Fields: all},
			{Who: memberdata.Owner, May: memberdata.Delete}},
		Remind: &memberdata.Remind{On: "day", Before: 1}}
	if err := memberdata.Save(root, &memberdata.Set{Collections: []memberdata.Collection{c}}); err != nil {
		t.Fatal(err)
	}
	people, err := member.Open(membersDir(root))
	if err != nil {
		t.Fatal(err)
	}
	joins := func(name, key string) (string, string) {
		m, _, err := people.Create(name, webauthn.Credential{ID: []byte(key), PublicKey: []byte(key), Algorithm: -7})
		if err != nil {
			t.Fatal(err)
		}
		s, err := people.StartSession(m.ID)
		if err != nil {
			t.Fatal(err)
		}
		return m.ID, s
	}
	ana, anas := joins("Ana", "k1")
	_, bos := joins("Bo", "k2")
	md, err := openMemberData(root)
	if err != nil {
		t.Fatal(err)
	}
	tokyo, _ := time.LoadLocation("Asia/Tokyo")
	now := time.Now().In(tokyo)
	at := func(days, hour int) time.Time {
		return time.Date(now.Year(), now.Month(), now.Day()+days, hour, 5, 0, 0, tokyo)
	}
	for what, day := range map[string]time.Time{"Mrs Hale": at(2, 0), "Barn floor": at(3, 0)} {
		if _, err := md.Create(&c, ana, map[string]string{"what": what, "day": day.Format(time.DateOnly)}); err != nil {
			t.Fatal(err)
		}
	}
	d, err := loadDesign(design)
	if err != nil {
		t.Fatal(err)
	}
	st, err := siteFor(root, d, siteOpts{})
	if err != nil {
		t.Fatal(err)
	}

	phone, desk, news := newBrowser("/sub/ana"), newBrowser("/sub/bo"), newBrowser("/sub/news")
	news.subscribe(t, st, ps)
	if w := phone.push(st, ps, "/push/subscribe", "", true); w.Code != http.StatusUnauthorized {
		t.Fatalf("somebody signed out is reminded of what is theirs: %d %s", w.Code, w.Body)
	}
	for b, s := range map[*subscriber]string{phone: anas, desk: bos} {
		if w := b.push(st, ps, "/push/subscribe", s, true); w.Code != http.StatusNoContent {
			t.Fatalf("asking to be reminded: %d %s", w.Code, w.Body)
		}
	}
	state := func(b *subscriber, session string) string {
		return strings.TrimSpace(b.push(st, ps, "/push/state", session, false).Body.String())
	}
	if s := state(phone, anas); s != `{"news":false,"mine":true}` {
		t.Errorf("Ana's phone: %s", s)
	}
	if s := state(phone, bos); s != `{"news":false,"mine":false}` {
		t.Errorf("Ana's phone, with Bo signed in: %s", s)
	}

	// What a person sends everybody goes to those who asked for that.
	dana := &Caller{Name: "dana", Role: auth.RoleAdmin, Kind: audit.KindHuman, Verified: true}
	if sent, err := sendPush(context.Background(), root, dana, pushSendOpts{Title: "Open on Sunday"}); err != nil || sent.To != 1 {
		t.Errorf("to everybody: %+v %v", sent, err)
	}
	if len(ps.got) != 1 {
		t.Errorf("a browser that asked only to be reminded was sent the news: %d", len(ps.got))
	}

	run := func(when time.Time) reminded {
		t.Helper()
		got, err := remindDue(context.Background(), root, when)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := run(at(1, 7)); got != (reminded{}) {
		t.Errorf("before it is morning there: %+v", got)
	}
	if got := run(at(1, 22)); got != (reminded{}) {
		t.Errorf("at night: %+v", got)
	}
	if next, ok := nextRemind(root, at(1, 7)); !ok || !next.Equal(time.Date(now.Year(), now.Month(), now.Day()+1, remindAt, 0, 0, 0, tokyo)) {
		t.Errorf("it is next at %v, %v", next, ok)
	}
	if got := run(at(1, 8)); got != (reminded{People: 1, Sent: 1}) {
		t.Errorf("in the morning: %+v", got)
	}
	plain, err := webpush.Decrypt(phone.key, phone.auth, ps.got["/sub/ana"])
	if err != nil {
		t.Fatal(err)
	}
	var m webpush.Message
	if err := json.Unmarshal(plain, &m); err != nil || m.Title != "Visits" || m.Body != "Mrs Hale. The day: tomorrow." {
		t.Errorf("it says %s %v", plain, err)
	}
	if ps.got["/sub/bo"] != nil {
		t.Error("Bo is reminded of what is Ana's")
	}
	if got := run(at(1, 9)); got != (reminded{}) {
		t.Errorf("a second time the same day: %+v", got)
	}

	// Signed out, and nothing more is sent, nor kept.
	people.EndSession(anas)
	if got := run(at(2, 8)); got != (reminded{}) {
		t.Errorf("after signing out: %+v", got)
	}
	if held, err := pushSubs(root).Get(ps.URL + phone.path); err != nil || held != nil {
		t.Errorf("what was kept of it is still there: %v %v", held, err)
	}

	// One browser asks for both, and stops one.
	for _, mine := range []bool{true, false} {
		if !mine {
			desk.subscribe(t, st, ps)
		} else if w := desk.push(st, ps, "/push/subscribe", bos, true); w.Code != http.StatusNoContent {
			t.Fatal(w.Code)
		}
	}
	if s := state(desk, bos); s != `{"news":true,"mine":true}` {
		t.Errorf("both: %s", s)
	}
	if w := desk.push(st, ps, "/push/unsubscribe", bos, false); w.Code != http.StatusNoContent {
		t.Fatal(w.Code, w.Body)
	}
	if s := state(desk, bos); s != `{"news":false,"mine":true}` {
		t.Errorf("the news stopped: %s", s)
	}
	if w := desk.push(st, ps, "/push/unsubscribe", bos, true); w.Code != http.StatusNoContent {
		t.Fatal(w.Code, w.Body)
	}
	if held, _ := pushSubs(root).Get(ps.URL + desk.path); held != nil {
		t.Errorf("both stopped, and it is kept: %+v", held)
	}
}
