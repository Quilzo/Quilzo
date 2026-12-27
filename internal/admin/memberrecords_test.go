// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/a11y"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/site"
)

// keptForMembers is a collection of claims as the screens' hooks answer
// it, and what was asked of them.
type keptForMembers struct {
	coll    *MemberCollection
	records []MemberRecord
	damaged []memberdata.Unreadable
	asked   []string
	refuse  error
}

func aClaim(n int, who, status string) MemberRecord {
	at := time.Date(2026, 3, 1, 9, n, 0, 0, time.UTC)
	choice := MemberField{Name: "status", Label: "Status", Kind: "choice", Value: status, Choices: []string{"open", "paid"}}
	return MemberRecord{ID: fmt.Sprintf("%032x", n), Owner: strings.Repeat("a", 31) + fmt.Sprint(n%10), OwnerName: who,
		Created: at, Updated: at,
		Shown: []MemberField{{Name: "subject", Label: "What it is about", Kind: "line", Value: "A broken <window>"}, choice},
		Ask: []MemberField{choice, {Name: "notes", Label: "Staff notes", Kind: "para", Help: "The member does not see these."},
			{Name: "urgent", Label: "It is urgent", Kind: "agree"}}}
}

func wireMemberRecords(srv *Server) *keptForMembers {
	k := &keptForMembers{records: []MemberRecord{aClaim(2, "Bo", "open"), aClaim(1, "Ada Lovelace", "paid")}}
	k.coll = &MemberCollection{Name: "claims", Title: "Your claims", Purpose: "to settle what you claim", Basis: "contract",
		Kept: "365 days after it last changed", Held: 2, Reads: true, Rules: []memberdata.Rule{{Who: "staff", May: "read", Fields: []string{"subject", "status"}}}}
	srv.MemberRecords = &MemberRecordsAdmin{
		Collections: func(Actor) ([]MemberCollection, error) { return []MemberCollection{*k.coll}, k.refuse },
		Records: func(name, owner string, by Actor) (MemberCollection, []MemberRecord, []memberdata.Unreadable, error) {
			k.asked = append(k.asked, "list "+name+" "+owner+" as "+by.Name)
			return *k.coll, slices.Clone(k.records), k.damaged, k.refuse
		},
		Record: func(name, id string, by Actor) (MemberCollection, MemberRecord, error) {
			k.asked = append(k.asked, "read "+name+" "+id)
			for _, m := range k.records {
				if m.ID == id {
					return *k.coll, m, k.refuse
				}
			}
			return *k.coll, MemberRecord{}, fmt.Errorf("%w: %s", memberdata.ErrNotFound, id)
		},
		Decide: func(name, id string, sent memberdata.Sent, by Actor) ([]string, error) {
			values := sent.Values
			var set []string
			for f, u := range sent.Files {
				set = append(set, fmt.Sprintf("%s holds %d bytes", f, len(u.Data)))
			}
			for f, v := range values {
				set = append(set, f+"="+v)
			}
			slices.Sort(set)
			k.asked = append(k.asked, "decide "+name+" "+id+" "+strings.Join(set, " "))
			if values["status"] == "nonsense" {
				return nil, fmt.Errorf("Status is not one of its choices")
			}
			if values["status"] == "open" {
				return nil, nil
			}
			return []string{"status"}, nil
		},
		Let: func(name, id string, let bool, by Actor) error {
			k.asked = append(k.asked, fmt.Sprintf("let %s %s %v", name, id, let))
			return k.refuse
		},
		Erase: func(name, id string, by Actor) error {
			k.asked = append(k.asked, "erase "+name+" "+id)
			return nil
		},
	}
	return k
}

func (k *keptForMembers) did(prefix string) bool {
	return slices.ContainsFunc(k.asked, func(s string) bool { return strings.HasPrefix(s, prefix) })
}

// Staff find a claim by where it stands and by whose it is, read it, and
// decide on it; what is typed and refused is given back with why; and each
// page passes the accessibility checks.
func TestStaffWorkOnMembersRecords(t *testing.T) {
	srv, token := setup(t)
	k := wireMemberRecords(srv)
	id := k.records[0].ID
	for _, path := range []string{"/member-records", "/member-records/in/claims", "/member-records/in/claims/" + id} {
		w := get(t, srv, path, token)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Your claims") {
			t.Fatalf("%s: %d", path, w.Code)
		}
		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s may be kept: Cache-Control %q", path, got)
		}
		for _, f := range a11y.Check(path, w.Body.String()).Findings {
			if f.Severity == a11y.Blocking {
				t.Errorf("%s: %s (%s): %s", path, f.Rule, f.Criterion, f.Detail)
			}
		}
	}

	list := get(t, srv, "/member-records/in/claims", token).Body.String()
	if !strings.Contains(list, "Ada Lovelace") || !strings.Contains(list, ">Bo<") || strings.Contains(list, "broken") {
		t.Error("the list names whose each is, and shows nothing they wrote in words")
	}
	list = get(t, srv, "/member-records/in/claims?f.status=paid", token).Body.String()
	if !strings.Contains(list, "Ada Lovelace") || strings.Contains(list, ">Bo<") {
		t.Error("the list was not narrowed to what is paid")
	}
	get(t, srv, "/member-records/in/claims?member="+k.records[0].Owner, token)
	if !k.did("list claims " + k.records[0].Owner + " as ") {
		t.Errorf("one member's records were not asked for: %v", k.asked)
	}

	page := get(t, srv, "/member-records/in/claims/"+id, token).Body.String()
	if !strings.Contains(page, "A broken &lt;window&gt;") || !strings.Contains(page, `name="f.status"`) ||
		strings.Contains(page, `name="f.subject"`) {
		t.Error("the record's page shows what it says, escaped, and asks only for what staff may change")
	}
	w := postForm(t, srv, "/member-records/decide", token, "collection=claims&id="+id+
		"&asked=status&asked=notes&asked=urgent&f.status=paid&f.notes=Paid+on+the+3rd")
	if w.Code != http.StatusSeeOther || !strings.HasSuffix(w.Header().Get("Location"), id+"?said=decided") ||
		!k.did("decide claims "+id+" notes=Paid on the 3rd status=paid urgent=") {
		t.Errorf("deciding: %d %q %v", w.Code, w.Header().Get("Location"), k.asked)
	}
	w = postForm(t, srv, "/member-records/decide", token, "collection=claims&id="+id+"&asked=status&f.status=open")
	if !strings.HasSuffix(w.Header().Get("Location"), "?said=same") {
		t.Errorf("nothing changed, and it was said to be: %q", w.Header().Get("Location"))
	}
	w = postForm(t, srv, "/member-records/decide", token, "collection=claims&id="+id+
		"&asked=status&asked=notes&f.status=nonsense&f.notes=Kept+for+you")
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "not one of its choices") ||
		!strings.Contains(w.Body.String(), "Kept for you") {
		t.Errorf("a refused decision: %d, and what was typed is gone", w.Code)
	}

	// Erasing wants the word, and a change is never a GET's.
	postForm(t, srv, "/member-records/erase", token, "collection=claims&id="+id+"&confirm=yes")
	if k.did("erase") {
		t.Error("a record was erased without the word")
	}
	if w := postForm(t, srv, "/member-records/erase", token, "collection=claims&id="+id+"&confirm=erase"); w.Code != http.StatusSeeOther ||
		!k.did("erase claims "+id) {
		t.Errorf("erasing: %d %v", w.Code, k.asked)
	}
	for _, path := range []string{"/member-records/decide", "/member-records/erase", "/member-records/let"} {
		if w := get(t, srv, path, token); w.Code != http.StatusMethodNotAllowed {
			t.Errorf("GET %s: %d", path, w.Code)
		}
	}

	if w := get(t, srv, "/member-records/in/claims/"+strings.Repeat("f", 32), token); w.Code != http.StatusNotFound {
		t.Errorf("a record that is not there: %d", w.Code)
	}
	// One whose file is damaged is named, and can be erased.
	k.damaged = []memberdata.Unreadable{{Collection: "claims", Owner: strings.Repeat("b", 32), ID: strings.Repeat("c", 32)}}
	k.records = nil
	list = get(t, srv, "/member-records/in/claims", token).Body.String()
	if !strings.Contains(list, strings.Repeat("c", 32)) || strings.Contains(list, "Nobody has added one") {
		t.Error("a damaged record is not named, or the list says there is nothing")
	}
}

// memberWorker is somebody signed in with a passkey and what they are
// granted, on a server with the claims.
func memberWorker(t *testing.T, limits auth.Scope, bindings ...auth.Binding) (*Server, string, *keptForMembers) {
	t.Helper()
	srv, _ := fullyWired(t)
	k := wireMemberRecords(srv)
	pol, top := &auth.Policy{}, auth.RoleReader
	for _, b := range bindings {
		b.Principal = "worker"
		if err := pol.Grant(b); err != nil {
			t.Fatal(err)
		}
		if b.Role.AtLeast(top) {
			top = b.Role
		}
	}
	ts := &auth.TokenStore{}
	secret, tok, err := ts.IssueSession("test", "worker", top, "/", time.Hour, top, auth.MethodPasskey)
	if err != nil {
		t.Fatal(err)
	}
	for i := range ts.Tokens {
		if ts.Tokens[i].ID == tok.ID {
			ts.Tokens[i].Scope = limits
		}
	}
	srv.Policy, srv.Tokens = pol, ts
	return srv, secret, k
}

// Who works on members' records is whoever holds the edit permission on
// that collection's data: somebody granted one opens that one, a reader of
// the whole site opens none, an author erases none, and a session made
// from a read-only credential changes none.
func TestWhoWorksOnMembersRecords(t *testing.T) {
	as := func(limits auth.Scope, bindings ...auth.Binding) (*Server, string, *keptForMembers) {
		return memberWorker(t, limits, bindings...)
	}
	id := aClaim(2, "", "").ID
	one, decide, erase := "/member-records/in/claims/"+id, "collection=claims&id="+id+"&asked=status&f.status=paid",
		"collection=claims&id="+id+"&confirm=erase"

	srv, token, k := as(auth.Scope{}, auth.Binding{Role: auth.RoleReader, Resource: "/"})
	for _, path := range []string{"/member-records", "/member-records/in/claims", one} {
		if w := get(t, srv, path, token); w.Code == http.StatusOK {
			t.Errorf("a reader of the site opened %s", path)
		}
	}
	postForm(t, srv, "/member-records/decide", token, decide)
	if len(k.asked) != 0 {
		t.Errorf("a reader reached %v", k.asked)
	}
	if strings.Contains(get(t, srv, "/", token).Body.String(), `href="/member-records"`) {
		t.Error("a reader is offered Member records in the menu")
	}

	srv, token, k = as(auth.Scope{}, auth.Binding{Role: auth.RoleAuthor, Resource: auth.DataResource("claims")})
	if w := get(t, srv, "/member-records", token); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `href="/member-records"`) {
		t.Errorf("somebody granted claims cannot open the screen from the menu: %d", w.Code)
	}
	if w := get(t, srv, one, token); w.Code != http.StatusOK {
		t.Errorf("somebody granted claims cannot open one: %d", w.Code)
	}
	if w := get(t, srv, "/member-records/in/refunds", token); w.Code == http.StatusOK {
		t.Error("somebody granted claims opened refunds")
	}
	if w := postForm(t, srv, "/member-records/decide", token, decide); w.Code != http.StatusSeeOther {
		t.Errorf("somebody granted claims cannot decide on one: %d", w.Code)
	}
	postForm(t, srv, "/member-records/erase", token, erase)
	if k.did("erase") {
		t.Error("an author erased a member's record")
	}

	srv, token, k = as(auth.Scope{ReadOnly: true}, auth.Binding{Role: auth.RoleAdmin, Resource: "/"})
	postForm(t, srv, "/member-records/decide", token, decide)
	postForm(t, srv, "/member-records/erase", token, erase)
	if k.did("decide") || k.did("erase") {
		t.Errorf("a read-only session changed a member's record: %v", k.asked)
	}
}

// A sentence begun with a letter that is more than one byte keeps it.
func TestASentenceKeepsItsFirstLetter(t *testing.T) {
	for in, want := range map[string]string{"établir": "Établir", "to settle": "To settle", "": "", "日本": "日本"} {
		if got := sentenceCase(in); got != want {
			t.Errorf("%q became %q", in, got)
		}
	}
}

// What waits for a person is found from the list of apps' data and from
// what waits for them anywhere, and let from its own page.
func TestSomebodyLetsOthersSeeARecord(t *testing.T) {
	srv, token := setup(t)
	k := wireMemberRecords(srv)
	k.coll.SeenBy, k.coll.Waiting = "Other people with an account here can see “What it is about”.", 1
	k.coll.Shared = true
	k.records[0].Waiting, k.records[1].Seen = true, true
	waits, seen := k.records[0].ID, k.records[1].ID

	if page := get(t, srv, "/member-records", token).Body.String(); !strings.Contains(page, `/member-records/in/claims?waiting=yes`) ||
		!strings.Contains(page, "1 record waits") || !strings.Contains(page, "Other people with an account") {
		t.Error("the list does not say that one waits, or who sees them")
	}
	if page := get(t, srv, "/approvals", token).Body.String(); !strings.Contains(page, "Look at a record in “Your claims”") {
		t.Error("what waits for a person does not say so")
	}
	list := get(t, srv, "/member-records/in/claims?waiting=yes", token).Body.String()
	if !strings.Contains(list, waits) || strings.Contains(list, "/"+seen) {
		t.Error("the list was not narrowed to what waits")
	}
	page := get(t, srv, "/member-records/in/claims/"+waits, token).Body.String()
	if !strings.Contains(page, "Let others see it") || strings.Contains(page, "Stop showing it") {
		t.Error("one that waits is not offered to be let")
	}
	w := postForm(t, srv, "/member-records/let", token, "collection=claims&id="+waits+"&let=yes")
	if w.Code != http.StatusSeeOther || !strings.HasSuffix(w.Header().Get("Location"), waits+"?said=let") || !k.did("let claims "+waits+" true") {
		t.Errorf("letting: %d %q %v", w.Code, w.Header().Get("Location"), k.asked)
	}
	page = get(t, srv, "/member-records/in/claims/"+seen, token).Body.String()
	if !strings.Contains(page, "Stop showing it") || strings.Contains(page, "Let others see it") {
		t.Error("one others see is not offered to be kept from them")
	}
	if postForm(t, srv, "/member-records/let", token, "collection=claims&id="+seen+"&let=no"); !k.did("let claims " + seen + " false") {
		t.Errorf("keeping it from them: %v", k.asked)
	}
	for _, path := range []string{"/member-records", "/member-records/in/claims?waiting=yes", "/member-records/in/claims/" + waits, "/member-records/in/claims/" + seen} {
		for _, f := range a11y.Check(path, get(t, srv, path, token).Body.String()).Findings {
			if f.Severity == a11y.Blocking {
				t.Errorf("%s: %s (%s): %s", path, f.Rule, f.Criterion, f.Detail)
			}
		}
	}
}

// A draft page with an app's data is previewed as the site draws it: with
// the stylesheet the site links from it, which the admin serves too.
func TestAPreviewOfAnAppIsDrawnAsTheSiteDrawsIt(t *testing.T) {
	srv, token := setup(t)
	pages, err := site.PagesAt(srv.Store, srv.Store.GetRef(site.RefDraft))
	if err != nil {
		t.Fatal(err)
	}
	pages["board"] = map[string]any{"title": "Board", "sections": []any{map[string]any{"app_data": map[string]any{"name": "tasks"}}}}
	if _, err := site.SaveDraft(srv.Store, pages, "a board", "test"); err != nil {
		t.Fatal(err)
	}
	const link = `<link rel="stylesheet" href="/app.css">`
	if body := get(t, srv, "/preview/board", token).Body.String(); strings.Count(body, link) != 1 {
		t.Errorf("the preview is not given the app's styles")
	}
	if body := get(t, srv, "/preview/index", token).Body.String(); strings.Contains(body, link) {
		t.Error("a page with no app is given its styles")
	}
	if w := get(t, srv, "/app.css", token); w.Code != 200 || !strings.Contains(w.Body.String(), ".qz-app-board") {
		t.Errorf("the styles: %d", w.Code)
	}
}
