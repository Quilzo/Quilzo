// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/memberdata"
)

func claimsKept() memberdata.Collection {
	return memberdata.Collection{Name: "claims", Title: "Your claims", Notice: "We read every claim.",
		Purpose: "to settle what you claim", Basis: "contract",
		Fields: []form.Field{
			{Name: "subject", Label: "What it is about", Kind: form.Line, Required: true},
			{Name: "details", Label: "Details", Kind: form.Para},
			{Name: "status", Label: "Status", Kind: form.Choice, Choices: []string{"open", "paid"}},
			{Name: "notes", Label: "Staff notes", Kind: form.Para},
		},
		Rules: []memberdata.Rule{
			{Who: memberdata.Owner, May: memberdata.Read, Fields: []string{"subject", "details", "status"}},
			{Who: memberdata.Owner, May: memberdata.Create, Fields: []string{"subject", "details"}},
			{Who: memberdata.Owner, May: memberdata.Change, Fields: []string{"details"}},
			{Who: memberdata.Staff, May: memberdata.Read, Fields: []string{"subject", "details", "status", "notes"}},
			{Who: memberdata.Staff, May: memberdata.Change, Fields: []string{"status", "notes"}},
		}}
}

// memberDataSite is a members' site that keeps claims for its members.
func memberDataSite(t *testing.T) (*Site, *memberdata.Store) {
	t.Helper()
	st, _ := memberSite(t, "open")
	store, err := memberdata.Open(filepath.Join(t.TempDir(), "memberdata"))
	if err != nil {
		t.Fatal(err)
	}
	set := &memberdata.Set{Collections: []memberdata.Collection{claimsKept()}}
	st.MemberData = &MemberData{Set: func() (*memberdata.Set, error) { return set, nil }, Store: store}
	return st, store
}

// sendFrom fills the form a page drew and sends it, as a person would:
// with a stamp from ten seconds before, since a person does not answer a
// form in the instant it is served.
func sendFrom(t *testing.T, v *visitor, page, action string, values url.Values) *httptest.ResponseRecorder {
	t.Helper()
	if !strings.Contains(page, `name="form_started"`) || !strings.Contains(page, `action="`+action+`"`) {
		t.Fatalf("the page draws no form that sends to %s:\n%s", action, page)
	}
	values.Set(form.StampField, form.Stamp(v.st.stampKey(), action, time.Now().Add(-10*time.Second)))
	return v.form(action, values)
}

// A member's record is theirs: they send it, see it and change what the
// rules let them; another member, and a visitor nobody signed in, find
// nothing at its address, and nothing about it anywhere on their pages.
func TestAMembersRecordIsOpenedByItsOwnerAlone(t *testing.T) {
	st, store := memberDataSite(t)
	ana := &visitor{t: t, st: st, site: "same-origin"}
	if w, out := signUp(t, ana, newDevice(t), "Ana", ""); w.Code != 200 {
		t.Fatalf("Ana signs up: %d %v", w.Code, out)
	}
	bo := &visitor{t: t, st: st, site: "same-origin"}
	if w, out := signUp(t, bo, newDevice(t), "Bo", ""); w.Code != 200 {
		t.Fatalf("Bo signs up: %d %v", w.Code, out)
	}

	// The account page leads to the collection; the collection's page
	// draws the form, saying what the claim is for.
	if body := ana.do(http.MethodGet, "/account", nil, "").Body.String(); !strings.Contains(body, `href="/my/claims"`) {
		t.Fatalf("the account page does not lead to the member's claims:\n%s", body)
	}
	w := ana.do(http.MethodGet, "/my/claims", nil, "")
	page := w.Body.String()
	if w.Code != 200 || !strings.Contains(page, "to settle what you claim") || !strings.Contains(page, `name="subject"`) {
		t.Fatalf("the claims page: %d\n%s", w.Code, page)
	}
	if strings.Contains(page, `name="status"`) || strings.Contains(page, `name="notes"`) || strings.Contains(strings.Replace(page, nativeJS, "", 1), "<script>(") {
		t.Fatalf("the form asks for a field no rule lets the owner send, or runs a script:\n%s", page)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("a member's page is cached: %q", cc)
	}

	// Sent, with a status no rule lets the owner set, which is not kept.
	sent := sendFrom(t, ana, page, "/my/claims", url.Values{"subject": {"A broken window"},
		"details": {"The one at the back"}, "status": {"paid"}})
	if sent.Code != http.StatusSeeOther || !strings.HasPrefix(sent.Header().Get("Location"), "/my/claims/") {
		t.Fatalf("sending a claim: %d %s\n%s", sent.Code, sent.Header().Get("Location"), sent.Body.String())
	}
	id := strings.TrimPrefix(strings.SplitN(sent.Header().Get("Location"), "?", 2)[0], "/my/claims/")
	all, _ := store.All("claims")
	if len(all) != 1 || all[0].ID != id || all[0].Owner != ana.memberID(t) || all[0].Values["status"] != "" {
		t.Fatalf("the store holds %+v", all)
	}
	// Staff's notes are never on the owner's page.
	kept := claimsKept()
	if _, err := store.Set(&kept, id, memberdata.Taken{Fields: []string{"status", "notes"},
		Values: map[string]string{"status": "open", "notes": "Ask the neighbour first"}}, "sam"); err != nil {
		t.Fatal(err)
	}
	mine := ana.do(http.MethodGet, "/my/claims/"+id, nil, "").Body.String()
	if !strings.Contains(mine, "A broken window") || !strings.Contains(mine, "open") || strings.Contains(mine, "neighbour") {
		t.Fatalf("the owner's page of the claim:\n%s", mine)
	}

	// Another member: the address is "not here", the list is empty, and
	// a change sent to it changes nothing.
	for _, path := range []string{"/my/claims/" + id, "/my/claims"} {
		w := bo.do(http.MethodGet, path, nil, "")
		if strings.Contains(w.Body.String(), "A broken window") || strings.Contains(w.Body.String(), "The one at the back") {
			t.Errorf("Bo reads Ana's claim at %s", path)
		}
		if path == "/my/claims/"+id && w.Code != http.StatusNotFound {
			t.Errorf("Bo is answered %d at Ana's claim, where an address naming nothing is answered 404", w.Code)
		}
	}
	forged := url.Values{"details": {"Bo was here"},
		form.StampField: {form.Stamp(st.stampKey(), "/my/claims/"+id, time.Now().Add(-10*time.Second))}}
	if got := bo.form("/my/claims/"+id, forged); got.Code != http.StatusNotFound {
		t.Errorf("Bo changing Ana's claim is answered %d", got.Code)
	}
	if r, _ := store.Get("claims", id); r.Values["details"] != "The one at the back" {
		t.Errorf("Bo changed Ana's claim: %+v", r)
	}

	// Nobody signed in: the way to sign in, and no claim.
	nobody := &visitor{t: t, st: st, site: "same-origin"}
	for _, path := range []string{"/my/claims/" + id, "/my/claims"} {
		w := nobody.do(http.MethodGet, path, nil, "")
		if strings.Contains(w.Body.String(), "A broken window") || w.Code == 200 && !strings.Contains(w.Body.String(), "/account") {
			t.Errorf("a visitor nobody signed in, at %s: %d\n%s", path, w.Code, w.Body.String())
		}
	}
	if w := nobody.form("/my/claims", url.Values{"subject": {"x"}}); w.Code != http.StatusSeeOther {
		t.Errorf("a visitor nobody signed in sending a claim: %d", w.Code)
	}

	// The owner changes only what the rules let them: the details, not
	// the subject.
	changed := sendFrom(t, ana, mine, "/my/claims/"+id, url.Values{"details": {"The back one, and the frame"},
		"subject": {"Something else"}})
	if changed.Code != http.StatusSeeOther {
		t.Fatalf("changing the claim: %d\n%s", changed.Code, changed.Body.String())
	}
	if r, _ := store.Get("claims", id); r.Values["details"] != "The back one, and the frame" || r.Values["subject"] != "A broken window" {
		t.Errorf("after the change the claim is %+v", r)
	}

	// From another site, nothing is written.
	ana.site = "cross-site"
	if w := ana.form("/my/claims", url.Values{"subject": {"forged"}}); w.Code != http.StatusForbidden {
		t.Errorf("a create from another site: %d", w.Code)
	}
	ana.site = "same-origin"

	// Deleting the account deletes the claim with it.
	ana.form("/account/delete", url.Values{"confirm": {"delete"}})
	if all, _ := store.All("claims"); len(all) != 0 {
		t.Errorf("Ana's account is deleted and her claims are kept: %+v", all)
	}
}

// An address under /my/ that names no collection kept for members is an
// ordinary page's, and on a site with no members it is nobody's.
func TestAnUndeclaredCollectionUnderMyIsNoPage(t *testing.T) {
	st, _ := memberDataSite(t)
	v := &visitor{t: t, st: st, site: "same-origin"}
	if w := v.do(http.MethodGet, "/my/secrets", nil, ""); w.Code != http.StatusNotFound {
		t.Errorf("/my/secrets: %d", w.Code)
	}
	st.Members = nil
	if w := v.do(http.MethodGet, "/my/claims", nil, ""); w.Code != http.StatusNotFound {
		t.Errorf("with members off, /my/claims: %d", w.Code)
	}
}

// A record sent by a member signed in as their account was deleted is not
// kept: the account goes while it is being written (here, from inside
// the write), and the site, finding no account when it has written,
// erases it and says nothing was kept.
func TestARecordSentAsTheAccountWentIsNotKept(t *testing.T) {
	st, store := memberDataSite(t)
	ana := &visitor{t: t, st: st, site: "same-origin"}
	if w, out := signUp(t, ana, newDevice(t), "Ana", ""); w.Code != 200 {
		t.Fatalf("sign-up: %d %v", w.Code, out)
	}
	id := ana.memberID(t)
	page := ana.do(http.MethodGet, "/my/claims", nil, "").Body.String()
	var once sync.Once
	store.Now = func() time.Time {
		once.Do(func() {
			if err := st.Members.Store.Delete(id); err != nil {
				t.Error(err)
			}
		})
		return time.Now()
	}
	w := sendFrom(t, ana, page, "/my/claims", url.Values{"subject": {"Sent as I left"}})
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "nothing was kept") {
		t.Errorf("a record sent as the account went: %d %s", w.Code, w.Body.String())
	}
	if all, err := store.All("claims"); err != nil || len(all) != 0 {
		t.Errorf("kept for an account that is gone: %+v %v", all, err)
	}
	if _, err := os.Stat(filepath.Join(store.Dir, "claims", id)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the gone account's directory is left: %v", err)
	}
}

// A member whose record cannot be read is shown the rest and told one is
// missing; deleting the account takes that one too, with the directory.
func TestARecordThatCannotBeReadGoesWithTheAccount(t *testing.T) {
	st, store := memberDataSite(t)
	ana := &visitor{t: t, st: st, site: "same-origin"}
	if w, out := signUp(t, ana, newDevice(t), "Ana", ""); w.Code != 200 {
		t.Fatalf("sign-up: %d %v", w.Code, out)
	}
	id := ana.memberID(t)
	page := ana.do(http.MethodGet, "/my/claims", nil, "").Body.String()
	if w := sendFrom(t, ana, page, "/my/claims", url.Values{"subject": {"A broken window"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("sending a claim: %d %s", w.Code, w.Body.String())
	}
	broken := filepath.Join(store.Dir, "claims", id, strings.Repeat("c", 32)+".json")
	if err := os.WriteFile(broken, []byte(`{"id": "cut sh`), 0o600); err != nil {
		t.Fatal(err)
	}
	mine := ana.do(http.MethodGet, "/my/claims", nil, "")
	if mine.Code != http.StatusOK || !strings.Contains(mine.Body.String(), "A broken window") ||
		!strings.Contains(mine.Body.String(), "could not be read") {
		t.Errorf("the list with one that cannot be read: %d %s", mine.Code, mine.Body.String())
	}
	ana.form("/account/delete", url.Values{"confirm": {"delete"}})
	if _, err := st.Members.Store.Get(id); err == nil {
		t.Fatal("the account was not deleted")
	}
	if _, err := os.Stat(filepath.Dir(broken)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the account is deleted and a record of it is left on the disk: %v", err)
	}
}

// A collection whose rules let its owner send one and read none says so,
// rather than that they have none.
func TestACollectionItsOwnerMayOnlySendToSaysSo(t *testing.T) {
	st, store := memberDataSite(t)
	c := claimsKept()
	c.Rules = c.Rules[1:2]
	set := &memberdata.Set{Collections: []memberdata.Collection{c}}
	st.MemberData.Set = func() (*memberdata.Set, error) { return set, nil }
	ana := &visitor{t: t, st: st, site: "same-origin"}
	if w, out := signUp(t, ana, newDevice(t), "Ana", ""); w.Code != 200 {
		t.Fatalf("Ana signs up: %d %v", w.Code, out)
	}
	if _, err := store.Create(&c, ana.memberID(t), map[string]string{"subject": "A broken window"}); err != nil {
		t.Fatal(err)
	}
	body := ana.do(http.MethodGet, "/my/claims", nil, "").Body.String()
	if strings.Contains(body, "You have none yet") || strings.Contains(body, "broken window") ||
		!strings.Contains(body, "is not shown back to you") {
		t.Errorf("the page of a collection its owner may not read:\n%s", body)
	}
}

// With the shield keeping members' records from being sent, a member is told
// to come back later, nothing is kept, and what they sent before is still
// theirs to read.
func TestSendingARecordRestsWithTheShield(t *testing.T) {
	st, store := memberDataSite(t)
	ana := &visitor{t: t, st: st, site: "same-origin"}
	if w, out := signUp(t, ana, newDevice(t), "Ana", ""); w.Code != 200 {
		t.Fatalf("Ana signs up: %d %v", w.Code, out)
	}
	c := claimsKept()
	r, err := store.Create(&c, ana.memberID(t), map[string]string{"subject": "A broken window", "details": "As it was"})
	if err != nil {
		t.Fatal(err)
	}
	page := ana.do(http.MethodGet, "/my/claims", nil, "").Body.String()
	st.Shield = func(target string) (string, time.Time, bool) {
		return "off", time.Now().Add(time.Hour), target == "member-records"
	}
	if w := sendFrom(t, ana, page, "/my/claims", url.Values{"subject": {"Another"}}); w.Code != http.StatusServiceUnavailable ||
		w.Header().Get("Retry-After") == "" {
		t.Errorf("sending while it rests: %d", w.Code)
	}
	form := url.Values{"details": {"Changed"}, form.StampField: {form.Stamp(st.stampKey(), "/my/claims/"+r.ID, time.Now().Add(-10*time.Second))}}
	if w := ana.form("/my/claims/"+r.ID, form); w.Code != http.StatusServiceUnavailable {
		t.Errorf("changing while it rests: %d", w.Code)
	}
	if all, _ := store.All("claims"); len(all) != 1 || all[0].Values["details"] != "As it was" {
		t.Errorf("the store holds %+v", all)
	}
	if w := ana.do(http.MethodGet, "/my/claims/"+r.ID, nil, ""); w.Code != 200 || !strings.Contains(w.Body.String(), "As it was") {
		t.Errorf("the member's own record while it rests: %d", w.Code)
	}
}
