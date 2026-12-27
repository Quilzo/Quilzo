// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package scim

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// fixture is a handler whose sync is recorded: what each person would hold.
type fixture struct {
	h         *Handler
	held      map[string][]string
	suspended map[string]bool
	log       []string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{held: map[string][]string{}, suspended: map[string]bool{}}
	f.h = &Handler{
		Store:        &Store{Path: filepath.Join(t.TempDir(), "scim.json")},
		Authenticate: func(tok string) bool { return tok == "right-token" },
		Sync: func(name string, grants []string, suspended bool) error {
			if suspended {
				f.suspended[strings.ToLower(name)] = true
			} else {
				delete(f.suspended, strings.ToLower(name))
			}
			if suspended || len(grants) == 0 {
				delete(f.held, strings.ToLower(name))
			} else {
				f.held[strings.ToLower(name)] = grants
			}
			return nil
		},
		Audit: func(action, subject string, ok bool) { f.log = append(f.log, action+" "+subject) },
	}
	_ = f.h.Store.Update(func(st *State) error {
		st.Mapping["Security team"] = "analyst"
		st.Mapping["Editors"] = "publisher"
		return nil
	})
	return f
}

func (f *fixture) do(t *testing.T, method, path, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, "/scim/v2"+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer right-token")
	req.Header.Set("Content-Type", contentType)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestOnlyTheProvisioningTokenIsAccepted(t *testing.T) {
	f := newFixture(t)
	// The scheme is case-insensitive (RFC 9110 section 11.1); "bearer" was
	// once refused as no token at all.
	for _, auth := range []string{"Bearer right-token", "bearer right-token", "BEARER  right-token"} {
		req := httptest.NewRequest(http.MethodGet, "/scim/v2/Users", nil)
		req.Header.Set("Authorization", auth)
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Errorf("%q answered %d", auth, w.Code)
		}
	}
	for _, auth := range []string{"", "Bearer wrong", "Basic right-token", "right-token", "DPoP right-token"} {
		req := httptest.NewRequest(http.MethodGet, "/scim/v2/Users", nil)
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%q answered %d", auth, w.Code)
		}
	}
}

// The whole of an Okta lifecycle: create, put in a group, deactivate.
func TestOktaProvisionsAndDeprovisionsSomebody(t *testing.T) {
	f := newFixture(t)
	code, u := f.do(t, http.MethodPost, "/Users", `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],
		"userName":"ada@example.com","name":{"givenName":"Ada","familyName":"L"},
		"emails":[{"primary":true,"value":"ada@example.com","type":"work"}],"active":true}`)
	if code != http.StatusCreated {
		t.Fatalf("creating a user: %d %v", code, u)
	}
	id := u["id"].(string)
	if code, _ := f.do(t, http.MethodPost, "/Users", `{"userName":"ADA@example.com"}`); code != http.StatusConflict {
		t.Errorf("the same user name twice answered %d", code)
	}
	code, list := f.do(t, http.MethodGet, `/Users?filter=userName%20eq%20%22ada@example.com%22`, "")
	if code != 200 || list["totalResults"].(float64) != 1 {
		t.Errorf("looking the user up by name: %d %v", code, list)
	}

	code, g := f.do(t, http.MethodPost, "/Groups", `{"displayName":"Security team","members":[]}`)
	if code != http.StatusCreated {
		t.Fatalf("creating a group: %d", code)
	}
	gid := g["id"].(string)
	f.do(t, http.MethodPatch, "/Groups/"+gid, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],
		"Operations":[{"op":"add","path":"members","value":[{"value":"`+id+`"}]}]}`)
	if got := f.held["ada@example.com"]; len(got) != 1 || got[0] != "analyst" {
		t.Fatalf("joining the mapped group gave %v", got)
	}

	// Okta deactivates with a path-less replace.
	f.do(t, http.MethodPatch, "/Users/"+id, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],
		"Operations":[{"op":"replace","value":{"active":false}}]}`)
	if _, has := f.held["ada@example.com"]; has {
		t.Error("a deactivated person still holds access")
	}
	if !f.suspended["ada@example.com"] {
		t.Error("a deactivated person is not suspended")
	}
	// Reactivated, they are back as they were.
	f.do(t, http.MethodPatch, "/Users/"+id, `{"Operations":[{"op":"replace","value":{"active":true}}]}`)
	if f.suspended["ada@example.com"] || len(f.held["ada@example.com"]) != 1 {
		t.Errorf("reactivating left them suspended %v holding %v", f.suspended, f.held)
	}
	found := false
	for _, l := range f.log {
		if l == "scim.user-deactivated ada@example.com" {
			found = true
		}
	}
	if !found {
		t.Errorf("the deactivation is not on record: %v", f.log)
	}
}

// Entra writes PATCH differently: capitalised ops, a path, "False" as text,
// and removes a member by a filter in the path.
func TestEntraProvisionsAndDeprovisionsSomebody(t *testing.T) {
	f := newFixture(t)
	_, u := f.do(t, http.MethodPost, "/Users", `{"userName":"bo@contoso.com","externalId":"0a1b","active":true}`)
	id := u["id"].(string)
	_, g := f.do(t, http.MethodPost, "/Groups", `{"displayName":"Editors","externalId":"g1"}`)
	gid := g["id"].(string)
	f.do(t, http.MethodPatch, "/Groups/"+gid, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],
		"Operations":[{"op":"Add","path":"members","value":[{"value":"`+id+`"}]}]}`)
	if got := f.held["bo@contoso.com"]; len(got) != 1 || got[0] != "publisher" {
		t.Fatalf("Entra adding a member gave %v", got)
	}
	f.do(t, http.MethodPatch, "/Groups/"+gid, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],
		"Operations":[{"op":"Remove","path":"members[value eq \"`+id+`\"]"}]}`)
	if _, has := f.held["bo@contoso.com"]; has {
		t.Error("removed from the group, they still hold its access")
	}
	f.do(t, http.MethodPatch, "/Groups/"+gid, `{"Operations":[{"op":"Add","path":"members","value":[{"value":"`+id+`"}]}]}`)
	f.do(t, http.MethodPatch, "/Users/"+id, `{"Operations":[{"op":"Replace","path":"active","value":"False"}]}`)
	if _, has := f.held["bo@contoso.com"]; has {
		t.Error("Entra's \"False\" did not deactivate")
	}
	// And deleting removes them from every group.
	code, _ := f.do(t, http.MethodDelete, "/Users/"+id, "")
	if code != http.StatusNoContent {
		t.Fatalf("deleting: %d", code)
	}
	if !f.suspended["bo@contoso.com"] {
		t.Error("a deleted person is not suspended")
	}
	_, after := f.do(t, http.MethodGet, "/Groups/"+gid, "")
	if members, _ := after["members"].([]any); len(members) != 0 {
		t.Errorf("a deleted user is still a member: %v", members)
	}
}

// A group nobody mapped grants nothing, and provisioning cannot map one.
func TestAnUnmappedGroupGrantsNothing(t *testing.T) {
	f := newFixture(t)
	_, u := f.do(t, http.MethodPost, "/Users", `{"userName":"eve@example.com"}`)
	id := u["id"].(string)
	f.do(t, http.MethodPost, "/Groups", `{"displayName":"Domain Admins","members":[{"value":"`+id+`"}]}`)
	if got := f.held["eve@example.com"]; len(got) != 0 {
		t.Errorf("an unmapped group granted %v", got)
	}
	// Renaming a group to a mapped name is a change in what it means, and
	// moves its members with it — the provider can do that, because the
	// mapping a person made says what that name means.
	_, list := f.do(t, http.MethodGet, `/Groups?filter=displayName%20eq%20%22Domain%20Admins%22`, "")
	gid := list["Resources"].([]any)[0].(map[string]any)["id"].(string)
	f.do(t, http.MethodPatch, "/Groups/"+gid, `{"Operations":[{"op":"replace","value":{"displayName":"Editors"}}]}`)
	if got := f.held["eve@example.com"]; len(got) != 1 || got[0] != "publisher" {
		t.Errorf("renaming the group into a mapping gave %v", got)
	}
}

func TestAPersonInSeveralGroupsHoldsEachOnce(t *testing.T) {
	f := newFixture(t)
	_, u := f.do(t, http.MethodPost, "/Users", `{"userName":"cy@example.com"}`)
	id := u["id"].(string)
	for _, g := range []string{"Security team", "Editors", "Also editors"} {
		f.do(t, http.MethodPost, "/Groups", `{"displayName":"`+g+`","members":[{"value":"`+id+`"}]}`)
	}
	_ = f.h.Store.Update(func(st *State) error { st.Mapping["Also editors"] = "publisher"; return nil })
	f.h.SyncAll()
	got := append([]string(nil), f.held["cy@example.com"]...)
	sort.Strings(got)
	if strings.Join(got, ",") != "analyst,publisher" {
		t.Errorf("they hold %v", got)
	}
}

// A rename moves access to the new name. The old name is no longer anybody,
// so it loses what provisioning gave it and is not suspended: suspending it
// would lock out whoever is given that name next.
func TestARenameMovesAccessWithoutSuspendingTheOldName(t *testing.T) {
	f := newFixture(t)
	_, u := f.do(t, http.MethodPost, "/Users", `{"userName":"dee@example.com"}`)
	id := u["id"].(string)
	f.do(t, http.MethodPost, "/Groups", `{"displayName":"Editors","members":[{"value":"`+id+`"}]}`)
	f.do(t, http.MethodPatch, "/Users/"+id, `{"Operations":[{"op":"replace","path":"userName","value":"dee.smith@example.com"}]}`)
	if _, has := f.held["dee@example.com"]; has || f.suspended["dee@example.com"] {
		t.Errorf("the old name holds %v, suspended %v", f.held["dee@example.com"], f.suspended["dee@example.com"])
	}
	if got := f.held["dee.smith@example.com"]; len(got) != 1 {
		t.Errorf("the new name holds %v", got)
	}
}

func TestTheDiscoveryEndpointsAnswer(t *testing.T) {
	f := newFixture(t)
	for _, p := range []string{"/ServiceProviderConfig", "/ResourceTypes", "/Schemas"} {
		if code, _ := f.do(t, http.MethodGet, p, ""); code != 200 {
			t.Errorf("%s answered %d", p, code)
		}
	}
	if code, out := f.do(t, http.MethodGet, `/Users?filter=name.givenName%20sw%20%22A%22`, ""); code != 400 || out["scimType"] != "invalidFilter" {
		t.Errorf("an unsupported filter answered %d %v", code, out)
	}
}

// When access cannot be taken away, provisioning says so and keeps what
// it would need to try again: a deleted user is still there for the
// repeat, a deactivation is answered with an error, and a deleted group
// comes back so its members can lose what it gave them.
func TestProvisioningThatCannotRemoveAccessFailsAndCanBeRepeated(t *testing.T) {
	f := newFixture(t)
	_, u := f.do(t, http.MethodPost, "/Users", `{"userName":"ada@example.com","active":true}`)
	id := u["id"].(string)
	_, g := f.do(t, http.MethodPost, "/Groups", `{"displayName":"Editors","members":[{"value":"`+id+`"}]}`)
	gid := g["id"].(string)

	working := f.h.Sync
	f.h.Sync = func(string, []string, bool) error { return errors.New("the policy could not be written") }
	if code, _ := f.do(t, http.MethodPatch, "/Users/"+id, `{"Operations":[{"op":"replace","value":{"active":false}}]}`); code != http.StatusInternalServerError {
		t.Errorf("a deactivation that could not be applied answered %d", code)
	}
	if code, _ := f.do(t, http.MethodDelete, "/Groups/"+gid, ""); code != http.StatusInternalServerError {
		t.Errorf("a group deletion that could not be applied answered %d", code)
	}
	if code, _ := f.do(t, http.MethodDelete, "/Users/"+id, ""); code != http.StatusInternalServerError {
		t.Errorf("a user deletion that could not be applied answered %d", code)
	}

	f.h.Sync = working
	if code, _ := f.do(t, http.MethodDelete, "/Groups/"+gid, ""); code != http.StatusNoContent {
		t.Errorf("the repeated group deletion found nothing to delete: %d", code)
	}
	if code, _ := f.do(t, http.MethodDelete, "/Users/"+id, ""); code != http.StatusNoContent {
		t.Errorf("the repeated user deletion found nothing to delete: %d", code)
	}
	if !f.suspended["ada@example.com"] || len(f.held["ada@example.com"]) != 0 {
		t.Errorf("after the repeats the person still holds %v (suspended %v)", f.held, f.suspended)
	}
}

// Attribute names are case-insensitive (RFC 7643 section 2.1) and a path
// may name its schema in full (RFC 7644 section 3.10). PATCH once matched
// "active" exactly, so a deactivation spelled any other way was answered
// 200 and did nothing: the identity provider marked the person
// deprovisioned and never tried again, and they kept everything.
func TestADeactivationIsHeardHoweverItIsSpelled(t *testing.T) {
	f := newFixture(t)
	_, u := f.do(t, http.MethodPost, "/Users", `{"userName":"ada@example.com","active":true}`)
	id := u["id"].(string)
	f.do(t, http.MethodPost, "/Groups", `{"displayName":"Editors","members":[{"value":"`+id+`"}]}`)
	for _, op := range []string{
		`{"op":"replace","path":"Active","value":false}`,
		`{"op":"replace","path":"urn:ietf:params:scim:schemas:core:2.0:User:active","value":false}`,
		`{"op":"replace","path":"URN:IETF:PARAMS:SCIM:SCHEMAS:CORE:2.0:USER:ACTIVE","value":false}`,
		`{"op":"replace","value":{"Active":false}}`,
		`{"op":"replace","value":{"urn:ietf:params:scim:schemas:core:2.0:User:active":false}}`,
	} {
		code, out := f.do(t, http.MethodPatch, "/Users/"+id, `{"Operations":[`+op+`]}`)
		if code != 200 || out["active"] != false || !f.suspended["ada@example.com"] {
			t.Errorf("%s: %d active=%v suspended=%v", op, code, out["active"], f.suspended["ada@example.com"])
		}
		f.do(t, http.MethodPatch, "/Users/"+id, `{"Operations":[{"op":"replace","value":{"active":true}}]}`)
		if f.suspended["ada@example.com"] {
			t.Fatal("reactivating left them suspended")
		}
	}
	// The other attributes kept here are read the same way.
	code, out := f.do(t, http.MethodPatch, "/Users/"+id, `{"Operations":[
		{"op":"replace","path":"UserName","value":"ada.l@example.com"},
		{"op":"replace","path":"urn:ietf:params:scim:schemas:core:2.0:User:externalId","value":"x1"}]}`)
	if code != 200 || out["userName"] != "ada.l@example.com" || out["externalId"] != "x1" {
		t.Errorf("renaming by other spellings: %d %v", code, out)
	}
	// An operation SCIM does not have is refused, not answered as done.
	if code, out := f.do(t, http.MethodPatch, "/Users/"+id, `{"Operations":[{"op":"deactivate","path":"active"}]}`); code != 400 || out["scimType"] != "invalidSyntax" {
		t.Errorf("an op SCIM does not have answered %d %v", code, out)
	}
}

// A removal from a group is heard however its path is spelled, and one
// whose path cannot be read is refused rather than answered 200 with the
// person still a member and still holding what the group gives.
func TestAGroupRemovalIsHeardHoweverItIsSpelled(t *testing.T) {
	f := newFixture(t)
	_, u := f.do(t, http.MethodPost, "/Users", `{"userName":"bo@example.com"}`)
	id := u["id"].(string)
	_, g := f.do(t, http.MethodPost, "/Groups", `{"displayName":"Editors"}`)
	gid := g["id"].(string)
	add := `{"Operations":[{"op":"add","path":"members","value":[{"value":"` + id + `"}]}]}`
	for _, op := range []string{
		`{"op":"remove","path":"Members","value":[{"value":"` + id + `"}]}`,
		`{"op":"remove","path":"urn:ietf:params:scim:schemas:core:2.0:Group:members","value":[{"value":"` + id + `"}]}`,
		`{"op":"remove","path":"Members[Value EQ \"` + id + `\"]"}`,
		`{"op":"replace","path":"MEMBERS","value":[]}`,
		`{"op":"replace","value":{"Members":[]}}`,
	} {
		f.do(t, http.MethodPatch, "/Groups/"+gid, add)
		if len(f.held["bo@example.com"]) != 1 {
			t.Fatalf("joining the group gave %v", f.held["bo@example.com"])
		}
		code, _ := f.do(t, http.MethodPatch, "/Groups/"+gid, `{"Operations":[`+op+`]}`)
		if code != 200 || len(f.held["bo@example.com"]) != 0 {
			t.Errorf("%s: %d, they still hold %v", op, code, f.held["bo@example.com"])
		}
	}
	code, _ := f.do(t, http.MethodPatch, "/Groups/"+gid, `{"Operations":[{"op":"replace","path":"DisplayName","value":"Writers"}]}`)
	if _, after := f.do(t, http.MethodGet, "/Groups/"+gid, ""); code != 200 || after["displayName"] != "Writers" {
		t.Errorf("renaming by another spelling: %d %v", code, after["displayName"])
	}
	f.do(t, http.MethodPatch, "/Groups/"+gid, `{"Operations":[{"op":"replace","path":"displayName","value":"Editors"}]}`)
	f.do(t, http.MethodPatch, "/Groups/"+gid, add)
	for _, op := range []string{
		`{"op":"remove","path":"members[value eq \"` + id + `\" or value eq \"x\"]"}`,
		`{"op":"remove","path":"members[display eq \"bo\"]"}`,
		`{"op":"delete","path":"members"}`,
	} {
		code, out := f.do(t, http.MethodPatch, "/Groups/"+gid, `{"Operations":[`+op+`]}`)
		if code != 400 || out["scimType"] == nil {
			t.Errorf("%s answered %d %v", op, code, out)
		}
	}
	if len(f.held["bo@example.com"]) != 1 {
		t.Errorf("a refused change changed what they hold: %v", f.held["bo@example.com"])
	}
}

// Identity providers send requests in parallel. A sync once read what
// somebody should hold, let go of the lock, and only then applied it, so an
// ordinary change that had read "active, in Editors" could be applied after
// a concurrent deactivation, lift its suspension and give back what the
// group gives: both answered 200, the SCIM state said inactive, and the
// person could publish again.
func TestAStaleSyncCannotUndoAConcurrentDeactivation(t *testing.T) {
	f := newFixture(t)
	_, u := f.do(t, http.MethodPost, "/Users", `{"userName":"ada@example.com","active":true}`)
	id := u["id"].(string)
	f.do(t, http.MethodPost, "/Groups", `{"displayName":"Editors","members":[{"value":"`+id+`"}]}`)
	if len(f.held["ada@example.com"]) != 1 {
		t.Fatalf("the group gave %v", f.held["ada@example.com"])
	}

	// The first change's sync is held after it has read what she should
	// hold, as two net/http goroutines can be scheduled.
	var mu sync.Mutex
	recorded, entered, release := f.h.Sync, make(chan struct{}), make(chan struct{})
	var once sync.Once
	f.h.Sync = func(name string, grants []string, suspended bool) error {
		if name == "ada@example.com" && !suspended {
			held := false
			once.Do(func() { held = true })
			if held {
				close(entered)
				<-release
			}
		}
		mu.Lock()
		defer mu.Unlock()
		return recorded(name, grants, suspended)
	}
	changed, deactivated := make(chan int), make(chan int)
	go func() {
		code, _ := f.do(t, http.MethodPatch, "/Users/"+id, `{"Operations":[{"op":"replace","path":"externalId","value":"x1"}]}`)
		changed <- code
	}()
	<-entered
	go func() {
		code, _ := f.do(t, http.MethodPatch, "/Users/"+id, `{"Operations":[{"op":"replace","path":"active","value":false}]}`)
		deactivated <- code
	}()
	// The deactivation either finishes, or waits for the change's sync to.
	codes := map[string]int{}
	select {
	case codes["deactivated"] = <-deactivated:
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	codes["changed"] = <-changed
	if _, done := codes["deactivated"]; !done {
		codes["deactivated"] = <-deactivated
	}
	if codes["changed"] != 200 || codes["deactivated"] != 200 {
		t.Fatalf("answered %v", codes)
	}
	mu.Lock()
	defer mu.Unlock()
	if !f.suspended["ada@example.com"] || len(f.held["ada@example.com"]) != 0 {
		t.Errorf("deactivated, she is suspended=%v and holds %v", f.suspended["ada@example.com"], f.held["ada@example.com"])
	}
}

// A list filter's attribute name and operator are read in any case, as
// RFC 7644 section 3.4.2.2 has them and as PATCH already reads attribute
// names (attr). Matched exactly, a provider that writes `UserName eq` or
// `userName EQ` to look somebody up before creating them was refused as
// sending a filter not supported here, and did not provision them.
func TestAListFilterIsReadInAnyCase(t *testing.T) {
	f := newFixture(t)
	f.do(t, http.MethodPost, "/Users", `{"userName":"ada@example.com","externalId":"x1"}`)
	f.do(t, http.MethodPost, "/Groups", `{"displayName":"Editors"}`)
	for _, q := range []string{
		`/Users?filter=UserName%20eq%20%22ada@example.com%22`,
		`/Users?filter=userName%20EQ%20%22ADA@example.com%22`,
		`/Users?filter=USERNAME%20Eq%20%22ada@example.com%22`,
		`/Users?filter=EXTERNALID%20eq%20%22x1%22`,
		`/Groups?filter=DisplayName%20eq%20%22Editors%22`,
	} {
		code, list := f.do(t, http.MethodGet, q, "")
		if code != 200 || list["totalResults"] != float64(1) {
			t.Errorf("%s: %d %v", q, code, list)
		}
	}
	// What is not offered is still refused: another operator, or an
	// attribute a collection does not filter on.
	for _, q := range []string{`/Users?filter=userName%20ne%20%22x%22`, `/Groups?filter=userName%20eq%20%22x%22`} {
		if code, out := f.do(t, http.MethodGet, q, ""); code != 400 || out["scimType"] != "invalidFilter" {
			t.Errorf("%s: %d %v", q, code, out)
		}
	}
}

// A Store is made for each use, and the identity provider's requests and
// quilzo scim each change the one file, so a change through one waits for
// a change through another and neither is written over. Each held a lock of
// its own: a group mapped from the command line could write back a person
// the provider had just deactivated, active.
func TestAChangeWaitsForOneMadeThroughAnotherStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scim.json")
	provider, cli := &Store{Path: path}, &Store{Path: path}
	mapped := make(chan error, 1)
	err := provider.Update(func(st *State) error {
		go func() {
			mapped <- cli.Update(func(st *State) error { st.Mapping["staff"] = "author"; return nil })
		}()
		select {
		case err := <-mapped:
			t.Errorf("the other store's change did not wait: %v", err)
			mapped <- err
		case <-time.After(200 * time.Millisecond):
		}
		st.Mapping["admins"] = "admin"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-mapped; err != nil {
		t.Fatal(err)
	}
	st, err := provider.Load()
	if err != nil || st.Mapping["staff"] != "author" || st.Mapping["admins"] != "admin" {
		t.Fatalf("a change was written over: %v %v", err, st.Mapping)
	}
}

// A provisioning state that cannot be read is not an empty one. Answered as
// one, a deletion got "no such user", which a provider counts as done, and
// the person it had let go kept their access here.
func TestAStateThatCannotBeReadIsNotAnEmptyOne(t *testing.T) {
	f := newFixture(t)
	_, u := f.do(t, http.MethodPost, "/Users", `{"userName":"ada@example.com","active":true}`)
	id := u["id"].(string)
	_, g := f.do(t, http.MethodPost, "/Groups", `{"displayName":"Editors","members":[{"value":"`+id+`"}]}`)
	gid := g["id"].(string)
	path := f.h.Store.Path
	whole, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, whole[:len(whole)/2], 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][3]string{
		{http.MethodDelete, "/Users/" + id, ""},
		{http.MethodPatch, "/Users/" + id, `{"Operations":[{"op":"replace","value":{"active":false}}]}`},
		{http.MethodGet, "/Users", ""},
		{http.MethodDelete, "/Groups/" + gid, ""},
		{http.MethodGet, "/Groups", ""},
	} {
		if code, _ := f.do(t, c[0], c[1], c[2]); code != http.StatusInternalServerError {
			t.Errorf("%s %s with the state unreadable: %d", c[0], c[1], code)
		}
	}
	if err := f.h.SyncAll(); err == nil {
		t.Error("everybody's access was said to be applied again from a state nobody could read")
	}
	if err := os.WriteFile(path, whole, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _ := f.do(t, http.MethodDelete, "/Users/"+id, ""); code != http.StatusNoContent || !f.suspended["ada@example.com"] {
		t.Errorf("sent again once it can be read: %d, suspended %v", code, f.suspended)
	}
}

// A deactivation written in a way this cannot read is refused, so the
// provider shows it, and is not answered as done.
func TestADeactivationThatCannotBeReadIsRefused(t *testing.T) {
	f := newFixture(t)
	_, u := f.do(t, http.MethodPost, "/Users", `{"userName":"ada@example.com","active":true}`)
	id := u["id"].(string)
	for _, v := range []string{`"no"`, `null`, `[{"value":"False"}]`, `7`} {
		if code, out := f.do(t, http.MethodPatch, "/Users/"+id,
			`{"Operations":[{"op":"replace","path":"active","value":`+v+`}]}`); code != http.StatusBadRequest || out["scimType"] != "invalidValue" {
			t.Errorf("active set to %s: %d %v", v, code, out)
		}
	}
}
