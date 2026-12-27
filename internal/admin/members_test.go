// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/member"
	"github.com/quilzo/quilzo/internal/webauthn"
)

func wireMembers(t *testing.T, srv *Server) *member.Store {
	t.Helper()
	store, err := member.Open(filepath.Join(t.TempDir(), "members"))
	if err != nil {
		t.Fatal(err)
	}
	srv.Members = &MembersAdmin{
		Mode: func() string { return "invite" }, List: store.List, Sessions: store.Sessions,
		SetDisabled: func(id string, d bool, _ string) error { return store.SetDisabled(id, d) },
		Remove:      func(id, _ string) error { return store.Delete(id) },
		Invite:      store.NewInviteFor, Invites: store.Invites,
		Revoke: func(h, _ string) error { return store.RevokeInvite(h) },
	}
	return store
}

func TestTheMembersScreenManagesAccounts(t *testing.T) {
	srv, token := setup(t)
	store := wireMembers(t, srv)
	m, _, err := store.Create("Ada Lovelace", webauthn.Credential{ID: []byte("k"), PublicKey: []byte("p")})
	if err != nil {
		t.Fatal(err)
	}
	if body := get(t, srv, "/members", token).Body.String(); !strings.Contains(body, "Ada Lovelace") ||
		!strings.Contains(body, "by invitation") {
		t.Fatal("the screen does not list the account or the mode")
	}

	postForm(t, srv, "/members/act", token, "do=disable&id="+m.ID)
	if got, _ := store.Get(m.ID); !got.Disabled {
		t.Error("disabling did not disable")
	}
	postForm(t, srv, "/members/act", token, "do=remove&id="+m.ID+"&confirm=nope")
	if _, err := store.Get(m.ID); err != nil {
		t.Error("an account was removed without the confirmation")
	}
	postForm(t, srv, "/members/act", token, "do=remove&id="+m.ID+"&confirm=remove")
	if _, err := store.Get(m.ID); err == nil {
		t.Error("removing did not remove")
	}

	// An invitation code is shown once, in the response that made it.
	w := postForm(t, srv, "/members/act", token, "do=invite&note=for+Bo")
	code := regexp.MustCompile(`<code>([0-9A-Z]{4}(?:-[0-9A-Z]{4}){5})</code>`).FindStringSubmatch(w.Body.String())
	if w.Code != http.StatusOK || code == nil {
		t.Fatalf("making an invitation: %d", w.Code)
	}
	if err := store.CheckInvite(code[1]); err != nil {
		t.Errorf("the code shown is not a live invitation: %v", err)
	}
	if strings.Contains(get(t, srv, "/members", token).Body.String(), code[1]) {
		t.Error("the invitation code is shown again")
	}
}

// Publishing an app nobody can sign in to yet offers the first invitation,
// to somebody who may make one, until there is an account or an invitation.
func TestPublishingOffersTheFirstInvitation(t *testing.T) {
	srv, token := setup(t)
	const offer = "nobody has an account yet"
	published := func() string { return postForm(t, srv, "/publish", token, "reason=go").Body.String() }
	if strings.Contains(published(), offer) {
		t.Error("offered with nowhere to keep an account")
	}
	wireMembers(t, srv)
	srv.Members.Mode = func() string { return "off" }
	if strings.Contains(published(), offer) {
		t.Error("offered while accounts are off")
	}
	srv.Members.Mode = func() string { return "invite" }
	srv.Members.Problem = func() string { return "the site has no address" }
	if strings.Contains(published(), offer) {
		t.Error("offered while nobody could use it")
	}
	srv.Members.Problem = func() string { return "" }
	if !strings.Contains(published(), offer) {
		t.Fatal("not offered")
	}
	// Not to somebody who publishes and may not let people in.
	if err := srv.Policy.Grant(auth.Binding{Principal: "pat", Role: auth.RolePublisher, Resource: "/"}); err != nil {
		t.Fatal(err)
	}
	ptok, _, err := srv.Tokens.IssueSession("p", "pat", auth.RolePublisher, "/", time.Hour, auth.RoleAdmin, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	if w := postForm(t, srv, "/publish", ptok, "reason=go"); !strings.Contains(w.Body.String(), "live already") {
		t.Fatalf("a publisher cannot publish here, so this tests nothing: %d %s", w.Code, w.Body.String())
	} else if strings.Contains(w.Body.String(), offer) {
		t.Error("offered to somebody who may not let people in")
	}
	if w := postForm(t, srv, "/members/act", token, "do=invite&people=1&note=The+first+account"); !strings.Contains(w.Body.String(), "The invitation") {
		t.Fatalf("the offer's own form makes no invitation: %d", w.Code)
	}
	if strings.Contains(published(), offer) {
		t.Error("offered again with an invitation waiting")
	}
}

// An invitation is a link to send, for one person or a team, with the code
// after the # where no server is sent it.
func TestAnInvitationIsALinkToSend(t *testing.T) {
	srv, token := setup(t)
	store := wireMembers(t, srv)
	srv.Members.Link = func(code string) string { return "https://vale.example/account?next=%2Fboard#invite=" + code }
	srv.Members.Problem = func() string { return "browsers offer passkeys only over HTTPS" }
	w := postForm(t, srv, "/members/act", token, "do=invite&note=the+team&people=12")
	if !strings.Contains(w.Body.String(), "Nobody can sign in yet.</strong> Browsers offer passkeys only over HTTPS.") {
		t.Error("the screen does not say that nobody can sign in at the site's address")
	}
	link := regexp.MustCompile(`value="https://vale\.example/account\?next=%2Fboard#invite=([0-9A-Z-]+)"`).FindStringSubmatch(w.Body.String())
	if link == nil || !strings.Contains(w.Body.String(), "It makes 12 accounts") {
		t.Fatalf("no link to send: %d %s", w.Code, w.Body.String())
	}
	if mail := "mailto:?body=Here%20is%20your%20invitation."; !strings.Contains(w.Body.String(), mail) || !strings.Contains(w.Body.String(), "%23invite%3D"+link[1]) {
		t.Error("the link cannot be sent by email")
	}
	if all := store.Invites(); len(all) != 1 || all[0].Left != 12 {
		t.Errorf("kept as %+v", all)
	}
	for _, people := range []string{"0", "201", "many"} {
		if w := postForm(t, srv, "/members/act", token, "do=invite&people="+people); w.Code != http.StatusSeeOther {
			t.Errorf("an invitation for %s people was made: %d", people, w.Code)
		}
	}
	if len(store.Invites()) != 1 {
		t.Error("a refused invitation is kept")
	}
}

// Who has an account, and whether they keep it, is an administrator's call.
func TestOnlyAnAdministratorSeesTheMembers(t *testing.T) {
	author, atoken := asRole(t, auth.RoleAuthor)
	store := wireMembers(t, author)
	m, _, _ := store.Create("Ada", webauthn.Credential{ID: []byte("k"), PublicKey: []byte("p")})
	if w := get(t, author, "/members", atoken); w.Code == http.StatusOK && strings.Contains(w.Body.String(), "Ada") {
		t.Error("an author read the list of members")
	}
	postForm(t, author, "/members/act", atoken, "do=remove&id="+m.ID+"&confirm=remove")
	if _, err := store.Get(m.ID); err != nil {
		t.Error("an author removed an account")
	}
}

// One account that cannot be read hides none of the others, and is named.
func TestAnUnreadableAccountHidesNoOthers(t *testing.T) {
	srv, token := setup(t)
	store := wireMembers(t, srv)
	if _, _, err := store.Create("Ada Lovelace", webauthn.Credential{ID: []byte("k"), PublicKey: []byte("p")}); err != nil {
		t.Fatal(err)
	}
	bo, _, err := store.Create("Bo", webauthn.Credential{ID: []byte("b"), PublicKey: []byte("p")})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store.Dir, bo.ID+".json"), []byte(`{"id":`), 0o600); err != nil {
		t.Fatal(err)
	}
	body := get(t, srv, "/members", token).Body.String()
	if !strings.Contains(body, "Ada Lovelace") || !strings.Contains(body, "could not be read") || !strings.Contains(body, bo.ID) {
		t.Error("the screen does not show the account it can read and name the one it cannot")
	}
}
