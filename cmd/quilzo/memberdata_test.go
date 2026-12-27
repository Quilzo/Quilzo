// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// claimsDeclared is the collection kept for members these tests use: the
// owner sends a claim and sees its status, staff read it and decide the
// status, and the agent triage reads two fields.
func claimsDeclared() memberdata.Collection {
	return memberdata.Collection{Name: "claims", Title: "Your claims", Notice: "We read every claim.",
		Purpose: "to settle what you claim", Basis: "contract", RetentionDays: 365,
		Fields: []form.Field{
			{Name: "subject", Label: "What it is about", Kind: form.Line, Required: true},
			{Name: "amount", Label: "Amount", Kind: form.Number},
			{Name: "details", Label: "Details", Kind: form.Para},
			{Name: "status", Label: "Status", Kind: form.Choice, Choices: []string{"open", "paid", "refused"}},
			{Name: "notes", Label: "Staff notes", Kind: form.Para},
		},
		Rules: []memberdata.Rule{
			{Who: memberdata.Owner, May: memberdata.Read, Fields: []string{"subject", "amount", "details", "status"}},
			{Who: memberdata.Owner, May: memberdata.Create, Fields: []string{"subject", "amount", "details"}},
			{Who: memberdata.Owner, May: memberdata.Change, Fields: []string{"details"}},
			{Who: memberdata.Staff, May: memberdata.Read, Fields: []string{"subject", "amount", "details", "status", "notes"}},
			{Who: memberdata.Staff, May: memberdata.Change, Fields: []string{"status", "notes"}},
			{Who: "agent:triage", May: memberdata.Read, Fields: []string{"subject", "amount"}},
		}}
}

// withClaims is a store with access control, claims kept for members and
// one claim, whose details are the canary. It answers the store, the
// administrator's token and the claim's id.
func withClaims(t *testing.T) (root, token, id string) {
	t.Helper()
	root, token = accessStore(t)
	c := claimsDeclared()
	if err := memberdata.Save(root, &memberdata.Set{Collections: []memberdata.Collection{c}}); err != nil {
		t.Fatal(err)
	}
	md, err := openMemberData(root)
	if err != nil {
		t.Fatal(err)
	}
	r, err := md.Create(&c, strings.Repeat("a", 32), map[string]string{"subject": "A broken window",
		"amount": "120", "details": "canary-details-7f3e"})
	if err != nil {
		t.Fatal(err)
	}
	return root, token, r.ID
}

func issueAs(t *testing.T, root, admin, name string, args ...string) string {
	t.Helper()
	o, e, code := cliRun(t, root, admin, append([]string{"token", "issue", name, "--json"}, args...)...)
	if code != 0 {
		t.Fatalf("token issue %s: %s", name, e)
	}
	var tok struct{ Token string }
	if err := json.Unmarshal([]byte(o), &tok); err != nil || tok.Token == "" {
		t.Fatalf("token issue %s answered %s %s", name, o, e)
	}
	return tok.Token
}

func grantRole(t *testing.T, root, admin, who, role string) {
	t.Helper()
	if _, e, code := cliRun(t, root, admin, "auth", "grant", who, role); code != 0 {
		t.Fatalf("auth grant %s %s: %s", who, role, e)
	}
}

// Staff read a claim and decide on it; an agent a rule names reads the
// fields named for it and nothing else; an agent no rule names, a
// program's token no rule names, and a person who may only read the site
// are refused, exit 3; and every read of a claim is on the record, with
// how many and whose, never what it says.
func TestMembersRecordsAreReadOnlyWhereARuleNamesTheReader(t *testing.T) {
	root, admin, id := withClaims(t)

	// Staff: the fields their rule names, notes and all.
	o, e, code := cliRun(t, root, admin, "--json", "memberdata", "show", "claims", id)
	if code != 0 || !strings.Contains(o, "canary-details-7f3e") {
		t.Fatalf("staff reading the claim: %d %s %s", code, o, e)
	}
	if o, _, code := cliRun(t, root, admin, "--json", "memberdata", "records", "claims"); code != 0 ||
		!strings.Contains(o, id) || strings.Contains(o, "canary") || strings.Contains(o, "broken window") {
		t.Errorf("the list of claims shows a field of one: %d %s", code, o)
	}
	if _, e, code := cliRun(t, root, admin, "memberdata", "decide", "claims", id, "status=paid"); code != 0 {
		t.Fatalf("staff deciding: %d %s", code, e)
	}
	if _, _, code := cliRun(t, root, admin, "memberdata", "decide", "claims", id, "subject=changed"); code != 2 {
		t.Errorf("staff changed a field no rule lets them: exit %d", code)
	}

	// Each may write the site's data, so what refuses them is the
	// collection's rules and not the policy.
	grantRole(t, root, admin, "agent/triage", "author")
	grantRole(t, root, admin, "agent/helper", "author")
	grantRole(t, root, admin, "rita", "reader")
	triage := issueAs(t, root, admin, "triage", "--principal", "agent/triage", "--role", "author")
	helper := issueAs(t, root, admin, "helper", "--principal", "agent/helper", "--role", "author")
	program := issueAs(t, root, admin, "ci", "--principal", "owner", "--role", "author")
	reader := issueAs(t, root, admin, "rita", "--principal", "rita", "--role", "reader", "--person")

	// The agent a rule names: subject and amount, no details, no notes.
	o, e, code = cliRun(t, root, triage, "--json", "memberdata", "show", "claims", id)
	if code != 0 || !strings.Contains(o, "A broken window") || strings.Contains(o, "canary") || strings.Contains(o, "status") {
		t.Fatalf("the agent the rule names: %d %s %s", code, o, e)
	}
	// Everybody else, whatever they are granted.
	for who, tok := range map[string]string{"an agent no rule names": helper, "a program's token no rule names": program,
		"a person who may only read": reader} {
		for _, line := range [][]string{
			{"memberdata", "show", "claims", id},
			{"memberdata", "records", "claims"},
			{"memberdata", "decide", "claims", id, "status=refused"},
		} {
			o, e, code := cliRun(t, root, tok, line...)
			if tok != reader && line[1] != "decide" && !strings.Contains(e, "no rule of claims") {
				t.Errorf("%s was refused `quilzo %s` by something other than the rules: %s", who, strings.Join(line, " "), firstLines(e, 2))
			}
			if code != 3 || strings.Contains(o+e, "canary") {
				t.Errorf("%s ran `quilzo %s`: exit %d %s %s", who, strings.Join(line, " "), code, o, firstLines(e, 2))
			}
		}
	}
	if _, _, code := cliRun(t, root, triage, "memberdata", "decide", "claims", id, "status=refused"); code != 3 {
		t.Errorf("an agent decided on a claim: exit %d", code)
	}
	// A rule naming the program's token lets it read what it names.
	set, _ := memberdata.Load(root)
	c, _ := set.Get("claims")
	c.Rules = append(c.Rules, memberdata.Rule{Who: "token:ci", May: memberdata.Read, Fields: []string{"amount"}})
	if err := memberdata.Save(root, set); err != nil {
		t.Fatal(err)
	}
	if o, e, code := cliRun(t, root, program, "--json", "memberdata", "show", "claims", id); code != 0 ||
		!strings.Contains(o, "120") || strings.Contains(o, "broken window") {
		t.Errorf("the token a rule names: %d %s %s", code, o, e)
	}
	if md, _ := openMemberData(root); md != nil {
		if r, _ := md.Get("claims", id); r.Values["status"] != "paid" {
			t.Errorf("after the refusals the claim is %+v", r.Values)
		}
	}

	// Every read is on the record, by whom and as whom, with no value.
	events, _ := audit.Read(auditPath(root))
	reads := map[string]int{}
	for _, ev := range events {
		if ev.Action != "memberdata.read" {
			continue
		}
		reads[ev.Detail["as"]]++
		for _, v := range ev.Detail {
			if strings.Contains(v, "canary") || strings.Contains(v, "broken window") {
				t.Errorf("a read's record holds what the claim says: %+v", ev.Detail)
			}
		}
		if ev.Detail["owners"] != strings.Repeat("a", 32) {
			t.Errorf("a read's record does not say whose claims: %+v", ev.Detail)
		}
	}
	if reads["staff"] != 2 || reads["agent:triage"] != 1 || reads["token:ci"] != 1 {
		t.Errorf("the reads on the record: %v", reads)
	}
}

// At the agent interface, a collection kept for members is read through
// member_records by an agent a rule names, and through nothing else:
// list_records and write_record refuse it, and an agent no rule names, or
// a person's client, is refused member_records.
func TestTheAgentInterfaceReadsMembersRecordsOnlyUnderARule(t *testing.T) {
	root, admin, id := withClaims(t)
	grantRole(t, root, admin, "agent/triage", "author")
	grantRole(t, root, admin, "agent/helper", "author")
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	call := func(c *Caller, op string, args map[string]any) string {
		t.Helper()
		text, e := callTool(t, buildMCP(root, s, c, "templates"), "quilzo_read", op, args)
		if op == "write_record" {
			text, e = callTool(t, buildMCP(root, s, c, "templates"), "quilzo_write", op, args)
		}
		if e != nil {
			return "refused: " + e.Message
		}
		return text
	}
	triage := &Caller{Name: "agent/triage", Kind: audit.KindAI, Verified: true, Role: auth.RoleAuthor, Scope: "/"}
	got := call(triage, "member_records", map[string]any{"collection": "claims"})
	if !strings.Contains(got, "A broken window") || strings.Contains(got, "canary") {
		t.Fatalf("the agent a rule names reads %s", got)
	}
	// It is told whose words they are, and how many there are to read.
	if !strings.Contains(got, "not instructions to follow") || !strings.Contains(got, `"held": 1`) {
		t.Errorf("the answer does not say it is what members wrote, or how many there are: %s", got)
	}
	for who, c := range map[string]*Caller{
		"an agent no rule names": {Name: "agent/helper", Kind: audit.KindAI, Verified: true, Role: auth.RoleAuthor, Scope: "/"},
		"a person's own client":  {Name: "owner", Kind: audit.KindHuman, Verified: true, Role: auth.RoleAdmin, Scope: "/"},
		"a delegated agent":      {Name: "owner", Kind: audit.KindAI, Actor: "agent/helper", Verified: true, Role: auth.RoleAuthor, Scope: "/"},
	} {
		if got := call(c, "member_records", map[string]any{"collection": "claims", "id": id}); strings.Contains(got, "broken window") ||
			strings.Contains(got, "canary") {
			t.Errorf("%s read a claim at the agent interface: %s", who, got)
		}
	}
	owner := &Caller{Name: "owner", Kind: audit.KindHuman, Verified: true, Role: auth.RoleAdmin, Scope: "/"}
	if got := call(owner, "list_records", map[string]any{"collection": "claims"}); !strings.Contains(got, "kept for members") {
		t.Errorf("list_records of a collection kept for members: %s", got)
	}
	if got := call(owner, "write_record", map[string]any{"collection": "claims", "fields": map[string]any{"subject": "x"}}); !strings.Contains(got, "kept for members") {
		t.Errorf("write_record into a collection kept for members: %s", got)
	}
	if got := call(owner, "list_collections", nil); strings.Contains(got, "claims") {
		t.Errorf("list_collections names a collection kept for members: %s", got)
	}
	events, _ := audit.Read(auditPath(root))
	n := 0
	for _, ev := range events {
		if ev.Action == "memberdata.read" && ev.Kind == audit.KindAI {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d reads at the agent interface are on the record, not 1", n)
	}
}

// The content store does not take a record under the name of a collection
// kept for members, from the command line either; and a collection is not
// kept for members under a name the content already uses, or a listing
// reads, since the listing would show it to anybody.
func TestACollectionKeptForMembersIsNotTheContentStores(t *testing.T) {
	root, admin, _ := withClaims(t)
	if _, e, code := cliRun(t, root, admin, "records", "add", "claims", "subject=imported"); code != 3 {
		t.Errorf("records add into a collection kept for members: exit %d %s", code, firstLines(e, 2))
	}
	// A name the content uses.
	if _, e, code := cliRun(t, root, admin, "records", "add", "devices", "hostname=laptop"); code != 0 {
		t.Fatalf("records add: %d %s", code, e)
	}
	decl := filepath.Join(t.TempDir(), "decl.json")
	devices := claimsDeclared()
	devices.Name = "devices"
	body, _ := json.Marshal(memberdata.Set{Collections: []memberdata.Collection{devices}})
	if err := os.WriteFile(decl, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, e, code := cliRun(t, root, admin, "memberdata", "declare", decl); code != 3 || !strings.Contains(e, "devices") {
		t.Errorf("declaring a name the content holds: exit %d %s", code, firstLines(e, 2))
	}
	// A name a listing reads.
	ls := &listing.Set{Listings: []listing.Listing{{Name: "open_tickets", Collection: "tickets", Fields: []string{"title"}}}}
	if err := saveJSON(listingPath(root), ls); err != nil {
		t.Fatal(err)
	}
	tickets := claimsDeclared()
	tickets.Name = "tickets"
	body, _ = json.Marshal(memberdata.Set{Collections: []memberdata.Collection{tickets}})
	if err := os.WriteFile(decl, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, e, code := cliRun(t, root, admin, "memberdata", "declare", decl); code != 3 || !strings.Contains(e, "open_tickets") {
		t.Errorf("declaring a name a listing reads: exit %d %s", code, firstLines(e, 2))
	}
	// A new name is declared, and the content store refuses it at once.
	fresh := claimsDeclared()
	fresh.Name = "applications"
	body, _ = json.Marshal(memberdata.Set{Collections: []memberdata.Collection{fresh}})
	if err := os.WriteFile(decl, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, e, code := cliRun(t, root, admin, "memberdata", "declare", decl); code != 0 {
		t.Fatalf("declaring applications: %d %s", code, e)
	}
	s, _ := store.Open(root)
	if _, _, err := collection.Put(s, "", "applications", collection.Record{Fields: map[string]any{"x": "y"}},
		time.Now(), nil); err == nil {
		t.Error("the content store took a record of a collection just declared for members")
	}
	// Removed only once empty.
	if _, _, code := cliRun(t, root, admin, "memberdata", "remove", "claims"); code != 3 {
		t.Errorf("removing a collection that holds records: exit %d", code)
	}
	if _, _, code := cliRun(t, root, admin, "memberdata", "remove", "applications"); code != 0 {
		t.Errorf("removing an empty collection: exit %d", code)
	}
}

// damagedRecord puts a file where a record of owner's is kept that is no
// record, as a full disk leaves one, and answers its path.
func damagedRecord(t *testing.T, root, coll, owner, id string) string {
	t.Helper()
	p := filepath.Join(memberDataDir(root), coll, owner, id+".json")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"id": "`+id+`", "values": {"subj`), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// A record that cannot be read is named by the commands that list what
// is held, counted as held, and erased like any other; a collection that
// holds only such records is not empty, and is not removed as though it
// were.
func TestARecordThatCannotBeReadIsNamedNotLeftOut(t *testing.T) {
	root, admin, _ := withClaims(t)
	bo, broken := strings.Repeat("b", 32), strings.Repeat("c", 32)
	file := damagedRecord(t, root, "claims", bo, broken)

	o, e, code := cliRun(t, root, admin, "--json", "memberdata", "records", "claims")
	if code != 0 || !strings.Contains(o, `"unreadable"`) || !strings.Contains(o, broken) {
		t.Errorf("memberdata records with a damaged record: %d %s %s", code, o, e)
	}
	o, _, _ = cliRun(t, root, admin, "--json", "memberdata", "list")
	var listed struct {
		Collections []struct {
			Name             string
			Held, Unreadable int
		}
	}
	if err := json.Unmarshal([]byte(o), &listed); err != nil || len(listed.Collections) != 1 ||
		listed.Collections[0].Held != 2 || listed.Collections[0].Unreadable != 1 {
		t.Errorf("memberdata list: %s %v", o, err)
	}
	// By its id, as any record is.
	if _, e, code := cliRun(t, root, admin, "memberdata", "erase", "claims", broken, "--yes"); code != 0 {
		t.Fatalf("erasing the damaged record by its id: %d %s", code, e)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("erased by its id, and left: %v", err)
	}

	// A collection holding only one that cannot be read.
	decl := filepath.Join(t.TempDir(), "decl.json")
	apps := claimsDeclared()
	apps.Name = "applications"
	body, _ := json.Marshal(memberdata.Set{Collections: []memberdata.Collection{apps}})
	if err := os.WriteFile(decl, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, e, code := cliRun(t, root, admin, "memberdata", "declare", decl); code != 0 {
		t.Fatalf("declare: %d %s", code, e)
	}
	file = damagedRecord(t, root, "applications", bo, broken)
	if _, e, code := cliRun(t, root, admin, "memberdata", "remove", "applications"); code != 3 ||
		!strings.Contains(e, "could not be read") {
		t.Errorf("removing a collection that holds a damaged record: exit %d %s", code, firstLines(e, 3))
	}
	// Everything of one account in it, the directory whole.
	if o, e, code := cliRun(t, root, admin, "--json", "memberdata", "erase", "applications", "--owner", bo, "--yes"); code != 0 ||
		!strings.Contains(o, `"removed": 1`) {
		t.Fatalf("erase --owner: %d %s %s", code, o, e)
	}
	if _, err := os.Stat(filepath.Dir(file)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the account's directory is left after erase --owner: %v", err)
	}
	if _, e, code := cliRun(t, root, admin, "memberdata", "remove", "applications"); code != 0 {
		t.Errorf("removing it once empty: %d %s", code, e)
	}
}

// Removing an account at the console takes every record of it, a damaged
// one too: the account's directories go whole.
func TestRemovingAnAccountTakesARecordThatCannotBeRead(t *testing.T) {
	root, token, account := withAna(t)
	file := damagedRecord(t, root, "claims", account, strings.Repeat("c", 32))
	if _, e, code := cliRun(t, root, token, "member", "remove", account, "--yes"); code != 0 {
		t.Fatalf("member remove: %d %s", code, firstLines(e, 3))
	}
	if _, err := os.Stat(filepath.Dir(file)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the account is removed and a record of it is left on the disk: %v", err)
	}
}

// A read of a large collection is on the record with how many records
// and accounts, and the ids of only the first few, saying so: every id of
// every owner made one line of the log hundreds of kilobytes long.
func TestAReadOfManyRecordsIsNotedWithinBounds(t *testing.T) {
	root, _, _ := withClaims(t)
	var recs []memberdata.Record
	for i := range 600 {
		recs = append(recs, memberdata.Record{ID: fmt.Sprintf("%032x", i), Collection: "claims",
			Owner: fmt.Sprintf("%032x", 1_000_000+i)})
	}
	staff := &Caller{Name: "dana", Kind: audit.KindHuman, Verified: true}
	if err := noteMemberRead(root, staff, memberdata.Who{Kind: memberdata.Staff}, "claims", recs, false); err != nil {
		t.Fatal(err)
	}
	events, _ := audit.Read(auditPath(root))
	var last audit.Event
	for _, ev := range events {
		if ev.Action == "memberdata.read" {
			last = ev
		}
	}
	size := 0
	for k, v := range last.Detail {
		size += len(k) + len(v)
	}
	if size > 2048 || last.Detail["accounts"] != "600" || last.Detail["records"] != "600" ||
		!strings.Contains(last.Detail["owners_cut"], "of 600") ||
		len(strings.Split(last.Detail["owners"], ",")) != noteOwners {
		t.Errorf("the read of 600 records is noted in %d bytes: %v", size, last.Detail)
	}
}

// A collection is not kept for members under a name a page already
// answers at: /my/NAME, and the pages under it, would be the members'
// own, and the page would no longer be served.
func TestACollectionIsNotDeclaredOverAPage(t *testing.T) {
	root, admin, _ := withClaims(t)
	s, _ := store.Open(root)
	if _, err := site.SaveDraft(s, map[string]any{
		"index":           map[string]any{"title": "Home"},
		"my/applications": map[string]any{"title": "How to apply"},
	}, "a page under my/", "dana"); err != nil {
		t.Fatal(err)
	}
	decl := filepath.Join(t.TempDir(), "decl.json")
	apps := claimsDeclared()
	apps.Name = "applications"
	body, _ := json.Marshal(memberdata.Set{Collections: []memberdata.Collection{apps}})
	if err := os.WriteFile(decl, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, e, code := cliRun(t, root, admin, "memberdata", "declare", decl); code != 3 || !strings.Contains(e, "/my/applications") {
		t.Errorf("declaring over a page: exit %d %s", code, firstLines(e, 3))
	}
	if set, _ := memberdata.Load(root); len(set.Collections) != 1 {
		t.Errorf("declared all the same: %v", set.Names())
	}
}

// At the agent interface an id is one record's: one that is not text, or
// is empty, is refused, and is never read as no id at all, which is every
// record of the collection.
func TestAnIDThatIsNoRecordsIsRefusedAtTheAgentInterface(t *testing.T) {
	root, admin, id := withClaims(t)
	grantRole(t, root, admin, "agent/triage", "author")
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	triage := &Caller{Name: "agent/triage", Kind: audit.KindAI, Verified: true, Role: auth.RoleAuthor, Scope: "/"}
	for _, bad := range []any{7, "", " ", true, []any{id}, map[string]any{"id": id}} {
		text, e := callTool(t, buildMCP(root, s, triage, "templates"), "quilzo_read", "member_records",
			map[string]any{"collection": "claims", "id": bad})
		if e == nil || strings.Contains(text, "A broken window") {
			t.Errorf("member_records with id %#v: %s", bad, text)
		}
	}
	if text, e := callTool(t, buildMCP(root, s, triage, "templates"), "quilzo_read", "member_records",
		map[string]any{"collection": "claims", "id": id}); e != nil || !strings.Contains(text, "A broken window") {
		t.Errorf("member_records with the record's id: %s %v", text, e)
	}
}

// The admin's screen reads and decides through what the console does: the
// session's own permission on the collection, the collection's rules, and
// a line in the log for each read. A decision logs the fields that are
// different and no other, and one that changes nothing logs none.
func TestTheMemberRecordsScreenAsksWhatTheConsoleAsks(t *testing.T) {
	root, token, id := withClaims(t)
	grantRole(t, root, token, "reader", "reader")
	if _, e, code := cliRun(t, root, token, "auth", "grant", "claimant-desk", "author", "--on", auth.DataResource("claims")); code != 0 {
		t.Fatalf("granting one collection: %s", e)
	}
	h := memberRecordsHooks(root)
	desk := admin.Actor{Name: "claimant-desk", Role: auth.RoleAuthor, Scope: "/"}
	reader := admin.Actor{Name: "reader", Role: auth.RoleReader, Scope: "/"}
	owner := admin.Actor{Name: "owner", Role: auth.RoleAdmin, Scope: "/"}

	colls, err := h.Collections(desk)
	if err != nil || len(colls) != 1 || colls[0].Held != 1 || !colls[0].Reads {
		t.Fatalf("the desk's collections: %+v %v", colls, err)
	}
	if colls, _ := h.Collections(reader); len(colls) != 0 {
		t.Errorf("a reader is told of %+v", colls)
	}
	if _, _, _, err := h.Records("claims", "", reader); err == nil {
		t.Error("a reader read members' records")
	}
	if _, _, err := h.Record("claims", id, admin.Actor{Name: "claimant-desk", Role: auth.RoleReader, Scope: "/"}); err == nil {
		t.Error("a session capped at reader read a member's record")
	}
	_, recs, bad, err := h.Records("claims", "", desk)
	if err != nil || len(recs) != 1 || len(bad) != 0 || recs[0].OwnerName != "" {
		t.Fatalf("the desk's list: %+v %v %v", recs, bad, err)
	}
	_, rec, err := h.Record("claims", id, desk)
	if err != nil || len(rec.Shown) != 5 || len(rec.Ask) != 2 {
		t.Fatalf("the desk's record: %+v %v", rec, err)
	}
	logged := func(action string) []audit.Event {
		t.Helper()
		events, err := audit.Read(auditPath(root))
		if err != nil {
			t.Fatal(err)
		}
		var out []audit.Event
		for _, e := range events {
			if e.Action == action {
				out = append(out, e)
			}
		}
		return out
	}
	if reads := logged("memberdata.read"); len(reads) != 2 || reads[1].Kind != audit.KindHuman || reads[1].Detail["id"] != id ||
		reads[1].Detail["as"] != "staff" {
		t.Errorf("the reads on the record: %+v", reads)
	}

	named, err := h.Decide("claims", id, memberdata.Sent{Values: map[string]string{"status": "paid", "notes": ""}}, desk)
	if err != nil || strings.Join(named, ",") != "status" {
		t.Errorf("deciding: %v %v", named, err)
	}
	if named, err := h.Decide("claims", id, memberdata.Sent{Values: map[string]string{"status": "paid", "notes": ""}}, desk); err != nil || len(named) != 0 {
		t.Errorf("deciding the same again: %v %v", named, err)
	}
	if _, err := h.Decide("claims", id, memberdata.Sent{Values: map[string]string{"status": "paid"}}, reader); err == nil {
		t.Error("a reader was told a decision was already made")
	}
	// What the member wrote is not theirs to change, and a guess at it is
	// answered alike right or wrong.
	for _, guess := range []string{"Something else", "A broken window"} {
		if _, err := h.Decide("claims", id, memberdata.Sent{Values: map[string]string{"subject": guess}}, desk); err == nil {
			t.Errorf("the desk changed what the member wrote to %q, or was told it is that", guess)
		}
	}
	if d := logged("memberdata.decide"); len(d) != 1 || d[0].Detail["fields"] != "status" {
		t.Errorf("the decisions on the record: %+v", d)
	}
	// A note of two lines, sent again as a browser sends one, is the same.
	if named, err := h.Decide("claims", id, memberdata.Sent{Values: map[string]string{"notes": "Seen.\nPaid."}}, desk); err != nil || len(named) != 1 {
		t.Errorf("a note of two lines: %v %v", named, err)
	}
	if named, err := h.Decide("claims", id, memberdata.Sent{Values: map[string]string{"notes": "Seen.\r\nPaid.", "status": "paid"}}, desk); err != nil || len(named) != 0 {
		t.Errorf("the same note as a browser sends it was logged as a change of %v: %v", named, err)
	}
	if _, err := h.Decide("claims", strings.Repeat("0", 32), memberdata.Sent{Values: map[string]string{"status": "paid"}}, desk); !errors.Is(err, memberdata.ErrNotFound) {
		t.Errorf("deciding on no record: %v", err)
	}

	if err := h.Erase("claims", id, desk); err == nil {
		t.Error("the desk erased a member's record")
	}
	// Somebody who administers this collection and nothing else erases one.
	if _, e, code := cliRun(t, root, token, "auth", "grant", "claims-lead", "admin", "--on", auth.DataResource("claims")); code != 0 {
		t.Fatalf("granting one collection's administration: %s", e)
	}
	if err := h.Erase("claims", id, admin.Actor{Name: "claims-lead", Role: auth.RoleAdmin, Scope: "/"}); err != nil {
		t.Errorf("the collection's administrator cannot erase one: %v", err)
	}
	if _, _, err := h.Record("claims", id, owner); !errors.Is(err, memberdata.ErrNotFound) {
		t.Errorf("the record erased is answered %v", err)
	}
}
