// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/board"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/mailaddr"
	"github.com/quilzo/quilzo/internal/meeting"
	"github.com/quilzo/quilzo/internal/memberdata"
	"github.com/quilzo/quilzo/internal/newsletter"
	"github.com/quilzo/quilzo/internal/rated"
	"github.com/quilzo/quilzo/internal/webauthn"
)

// Ana is the person these tests find, export and erase: how she typed her
// address, the address as it is kept, her name and her telephone number.
const (
	anaTyped = "Ana@Example.COM"
	anaAddr  = "ana@example.com"
	anaName  = "Ana Pereira"
	anaPhone = "+44 20 7946 0123"
	// joana's address ends as Ana's does, and she is somebody else.
	joanaAddr = "joana@example.com"
	// anaClaim is what a claim she keeps on the site is about.
	anaClaim = "The boiler in the flat above"
)

// withAna is a store where Ana sent the contact form, booked a visit,
// joined the newsletter and has an account on the site, linked to her by
// `person link`, which keeps a claim; and where Joana sent the form too,
// and another account keeps a claim of its own. It answers the store,
// the administrator's token and Ana's account.
func withAna(t *testing.T) (root, token, account string) {
	t.Helper()
	root, token = accessStore(t)
	now := time.Now()

	// The contact form, and what Ana and Joana sent it.
	set := &form.Set{}
	if err := set.Add(form.Form{Name: "contact", Label: "Contact", Notice: "we reply and then delete",
		Purpose: "to answer what you ask", Basis: "contract", RetentionDays: 30,
		Fields: []form.Field{
			{Name: "name", Label: "Name", Kind: form.Line},
			{Name: "email", Label: "Email", Kind: form.Email, Required: true},
			{Name: "phone", Label: "Telephone", Kind: form.Line},
			{Name: "message", Label: "Message", Kind: form.Para},
		}}); err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(formsPath(root), set); err != nil {
		t.Fatal(err)
	}
	st, err := openSubmissions(root)
	if err != nil {
		t.Fatal(err)
	}
	for i, values := range []map[string]string{
		{"name": anaName, "email": anaTyped, "phone": anaPhone, "message": "Is the shop open on Sunday?"},
		{"name": "Joana Silva", "email": joanaAddr, "message": "Do you deliver?"},
	} {
		if err := st.Put(form.Submission{Form: "contact", ID: "0123456789abcdef0123456789abcde" + string(rune('0'+i)),
			At: now.Unix(), Values: values}); err != nil {
			t.Fatal(err)
		}
	}

	// A visit Ana booked.
	setup := bookingExample()
	body, _ := json.Marshal(setup)
	if err := os.WriteFile(bookingSetupPath(root), body, 0o600); err != nil {
		t.Fatal(err)
	}
	book, err := openBookings(root)
	if err != nil {
		t.Fatal(err)
	}
	visit, _ := setup.Service("visit")
	free, err := booking.Free(setup, visit, nil, now)
	if err != nil || len(free) == 0 {
		t.Fatalf("no free times: %v", err)
	}
	if _, _, err := book.Reserve(setup, visit, free[0].Slots[0].Start, now, booking.Details{Name: anaName,
		Email: anaTyped, Phone: anaPhone, Note: "the side door, please"}); err != nil {
		t.Fatal(err)
	}

	// The newsletter, which she confirmed.
	list, err := openNewsletter(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := list.Add(newsletter.Subscriber{Email: anaTyped, Name: anaName, Source: "import",
		Consent: "the monthly letter"}, now); err != nil {
		t.Fatal(err)
	}

	// Her account, which holds no address until she is linked to it.
	members, err := openMembers(root)
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := members.Create(anaName, webauthn.Credential{ID: []byte("ana-key"), PublicKey: []byte("spki-ana"), Algorithm: -7})
	if err != nil {
		t.Fatal(err)
	}
	if _, e, code := cliRun(t, root, token, "person", "link", anaTyped, "--member", m.ID); code != 0 {
		t.Fatalf("person link: %d %s", code, e)
	}

	// A claim her account keeps on the site, and one another account
	// keeps, which is not hers.
	claims := claimsDeclared()
	if err := memberdata.Save(root, &memberdata.Set{Collections: []memberdata.Collection{claims}}); err != nil {
		t.Fatal(err)
	}
	md, err := openMemberData(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := md.Create(&claims, m.ID, map[string]string{"subject": anaClaim, "details": "it leaks at night"}); err != nil {
		t.Fatal(err)
	}
	if _, err := md.Create(&claims, strings.Repeat("b", 32), map[string]string{"subject": "A gate that sticks"}); err != nil {
		t.Fatal(err)
	}
	return root, token, m.ID
}

// found is what `person find --json` answered.
type found struct {
	Address string
	Held    []personHeld
	Counts  map[string]int
}

func findAna(t *testing.T, root, token string, extra ...string) found {
	t.Helper()
	o, e, code := cliRun(t, root, token, append([]string{"--json", "person", "find", anaTyped}, extra...)...)
	if code != 0 {
		t.Fatalf("person find: %d %s", code, e)
	}
	var f found
	if err := json.Unmarshal([]byte(o), &f); err != nil {
		t.Fatalf("person find answered %s (%v)", firstLines(o, 4), err)
	}
	return f
}

// PD1: a person who sent a form, booked, joined the newsletter and has an
// account is one subject across the store. `person find` lists all four,
// and the subject map's entry their account is linked by; `person export`
// holds what each says; `person erase` erases each through its own
// erasure, with the subject map's entry decided by a second person as
// every erasure from it is; and afterwards nothing is found, nothing on
// the disk names her, and the audit log still verifies.
func TestAPersonIsFoundExportedAndErasedInEveryStore(t *testing.T) {
	root, token, account := withAna(t)

	f := findAna(t, root, token)
	if f.Address != anaAddr {
		t.Errorf("Ana@Example.COM was found as %q", f.Address)
	}
	for _, store := range []string{"forms", "bookings", "newsletter", "memberdata", "members", "register"} {
		if f.Counts[store] != 1 {
			t.Errorf("person find lists %d in %s: %+v", f.Counts[store], store, f.Held)
		}
	}
	for _, h := range f.Held {
		if h.Values != nil {
			t.Errorf("a find without --values shows what %s %s holds", h.Store, h.Ref)
		}
		if h.Store == "members" && h.Ref != account {
			t.Errorf("the account found is %s, not %s", h.Ref, account)
		}
		if h.Store == "forms" && h.Until == nil {
			t.Errorf("a submission's retention says no end: %+v", h)
		}
	}
	// Joana's submission is not Ana's, though her address ends the same.
	if o, _, _ := cliRun(t, root, token, "--json", "person", "find", anaAddr, "--values"); strings.Contains(o, "Joana") ||
		!strings.Contains(o, anaPhone) {
		t.Errorf("person find --values: %s", firstLines(o, 40))
	}

	// The export holds what each store keeps, and is not written twice.
	dir := t.TempDir()
	file := filepath.Join(dir, "ana.json")
	if _, e, code := cliRun(t, root, token, "person", "export", anaTyped, "-o", file); code != 0 {
		t.Fatalf("person export: %d %s", code, e)
	}
	exported, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var doc personExported
	if err := json.Unmarshal(exported, &doc); err != nil {
		t.Fatalf("the export does not read: %v", err)
	}
	stores := map[string]bool{}
	for _, h := range doc.Held {
		stores[h.Store] = true
		if h.Values == nil || h.Why == "" || h.Kept == "" {
			t.Errorf("the export's %s %s says too little: %+v", h.Store, h.Ref, h)
		}
	}
	for _, s := range []string{"forms", "bookings", "newsletter", "memberdata", "members", "register"} {
		if !stores[s] {
			t.Errorf("the export holds nothing from %s", s)
		}
	}
	for _, v := range []string{anaPhone, anaName, "the side door, please", "Is the shop open on Sunday?", "the monthly letter", anaClaim} {
		if !strings.Contains(string(exported), v) {
			t.Errorf("the export does not hold %q", v)
		}
	}
	if strings.Contains(string(exported), joanaAddr) || strings.Contains(string(exported), "A gate that sticks") {
		t.Error("the export holds somebody else's submission or record")
	}
	if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0o600 && modesSayWho {
		t.Errorf("the export is %v (%v)", fi.Mode(), err)
	}
	if _, e, code := cliRun(t, root, token, "person", "export", anaAddr, "-o", file); code != 2 {
		t.Errorf("an export over a file that is there exited %d: %s", code, firstLines(e, 3))
	}
	if again, _ := os.ReadFile(file); !bytes.Equal(again, exported) {
		t.Error("an export was written over a file that was there")
	}

	// The scan finds her before: it is looking in the right places, the
	// subject map's entry among them.
	before := namesOnDisk(t, root, anaAddr, anaName, anaPhone, "the side door, please", anaClaim)
	if !strings.Contains(strings.Join(before, "\n"), "/side/subjects/") || !strings.Contains(strings.Join(before, "\n"), "/memberdata/") ||
		len(before) < 6 {
		t.Fatalf("before the erasure the scan finds only %q; it is looking in the wrong places", before)
	}

	// Erased in one act: every store at once, the subject map's entry asked
	// for and waiting.
	o, e, code := cliRun(t, root, token, "--json", "person", "erase", anaTyped, "--basis", "request", "--yes")
	if code != 0 {
		t.Fatalf("person erase: %d %s", code, e)
	}
	var erased struct {
		Erased   []personErased
		Complete bool
	}
	if err := json.Unmarshal([]byte(o), &erased); err != nil || !erased.Complete {
		t.Fatalf("person erase answered %s (%v)", firstLines(o, 20), err)
	}
	var waits *raisedErasure
	got := map[string]int{}
	for _, x := range erased.Erased {
		got[x.Store] = x.Erased
		if x.Waits != nil {
			waits = x.Waits
		}
	}
	for _, s := range []string{"forms", "bookings", "newsletter", "memberdata", "members"} {
		if got[s] != 1 {
			t.Errorf("person erase erased %d in %s", got[s], s)
		}
	}
	if waits == nil || !waits.Yours {
		t.Fatalf("the subject map's erasure was not asked for: %s", firstLines(o, 20))
	}
	after := findAna(t, root, token)
	if len(after.Held) != 1 || after.Held[0].Store != "register" || !strings.Contains(after.Held[0].What, "waiting") {
		t.Fatalf("before the subject map's erasure is decided, person find lists %+v", after.Held)
	}
	// The owner, the only person who may decide an erasure, decides it.
	if _, e, code := cliRun(t, root, token, "approval", "approve", string(waits.Erasure), "--surface",
		string(waits.Surface)); code != 0 {
		t.Fatalf("deciding the erasure: %d %s", code, firstLines(e, 3))
	}
	if after := findAna(t, root, token); len(after.Held) != 0 {
		t.Errorf("after the erasure, person find lists %+v", after.Held)
	}
	// Joana's submission is still there.
	st, _ := openSubmissions(root)
	set, _ := loadForms(root)
	if left, _ := st.Search(set, joanaAddr); len(left) != 1 {
		t.Errorf("erasing Ana erased %d of Joana's submissions", 1-len(left))
	}

	// Nothing on the disk names her: not her address, her name or her
	// telephone number, in any file of the store, the audit log included.
	for _, hit := range namesOnDisk(t, root, anaAddr, anaName, anaPhone, "the side door, please", anaClaim, "it leaks at night") {
		t.Error(hit)
	}
	// Nor a directory named for her account among the records: the
	// other account's claim is all that is left there.
	_ = filepath.WalkDir(memberDataDir(root), func(path string, d fs.DirEntry, err error) error {
		if strings.Contains(path, account) {
			t.Errorf("%s is left", path)
		}
		return nil
	})
	if md, _ := openMemberData(root); md != nil {
		if left, _ := md.All("claims"); len(left) != 1 || left[0].Values["subject"] != "A gate that sticks" {
			t.Errorf("erasing Ana left %+v of the claims", left)
		}
	}
	if _, e, code := cliRun(t, root, token, "auditlog", "verify"); code != 0 {
		t.Errorf("the audit log does not verify after the erasure: %d %s", code, firstLines(e, 4))
	}
	// And the log says what was done, naming her by a digest alone.
	events, _ := audit.Read(auditPath(root))
	seen := map[string]bool{}
	for _, ev := range events {
		if strings.HasPrefix(ev.Action, "person.") {
			seen[ev.Action] = true
			if !strings.HasPrefix(ev.Detail["person"], "p_") {
				t.Errorf("%s names the person by %q", ev.Action, ev.Detail["person"])
			}
		}
		if ev.Action == "person.erase" && ev.Detail["basis"] != "request" {
			t.Errorf("the erasure's basis is %q", ev.Detail["basis"])
		}
	}
	for _, a := range []string{"person.link", "person.find", "person.export", "person.erase"} {
		if !seen[a] {
			t.Errorf("the audit log has no %s", a)
		}
	}
}

// namesOnDisk is every file under root that holds one of the values as
// somebody reading the disk would find it: in its bytes, in any case, or
// in a string of its JSON that is bytes written as base64, as a side
// entry's words are on a store that is not encrypted. The scan is the one
// TestErasedIdentifiersUnrecoverable makes of the register's store, made
// of every store at the root.
func namesOnDisk(t *testing.T, root string, values ...string) []string {
	t.Helper()
	var found []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, v := range values {
			if heldIn(body, v) {
				found = append(found, filepath.ToSlash(strings.TrimPrefix(path, root))+" holds "+v)
			}
		}
		return nil
	})
	return found
}

func heldIn(body []byte, s string) bool {
	// An address as an address of its own: Joana's, kept, ends with Ana's.
	if addr, ok := mailaddr.Normal(s); ok {
		if mailaddr.In(string(body), addr) {
			return true
		}
	} else if bytes.Contains(bytes.ToLower(body), bytes.ToLower([]byte(s))) {
		return true
	}
	var v any
	if json.Unmarshal(body, &v) != nil {
		return false
	}
	var walk func(v any) bool
	walk = func(v any) bool {
		switch x := v.(type) {
		case string:
			b, err := base64.StdEncoding.DecodeString(x)
			return err == nil && len(b) > 0 && heldIn(b, s)
		case map[string]any:
			for _, e := range x {
				if walk(e) {
					return true
				}
			}
		case []any:
			for _, e := range x {
				if walk(e) {
					return true
				}
			}
		}
		return false
	}
	return walk(v)
}

// Each store's own erasure is the one `person erase` uses: a submission
// erased with `form erase`, a booking with `booking cancel --erase`, an
// address with `newsletter remove` and an account with `member remove`
// are gone from what `person find` lists, and each writes the audit entry
// the person's erasure writes for that store.
// One store failing does not keep what the others hold: every store is
// erased that can be, the one that failed is named, in the answer and the
// log, and erasing again once it is mended finishes the erasure.
func TestAStoreThatFailsDoesNotKeepTheRest(t *testing.T) {
	root, token, _ := withAna(t)
	details := filepath.Join(bookingsDir(root), "details")
	mend := keepFilesIn(t, details)
	o, _, code := cliRun(t, root, token, "--json", "person", "erase", anaTyped, "--basis", "request", "--yes")
	if code == 0 {
		t.Fatalf("an erasure a store failed answered as done: %s", firstLines(o, 20))
	}
	var erased struct {
		Erased   []personErased
		Complete bool
		Failed   []string
	}
	if err := json.Unmarshal([]byte(o), &erased); err != nil {
		t.Fatalf("person erase answered %s (%v)", firstLines(o, 20), err)
	}
	if erased.Complete || len(erased.Failed) != 1 || erased.Failed[0] != "bookings" {
		t.Fatalf("complete %v, failed %v", erased.Complete, erased.Failed)
	}
	got := map[string]int{}
	for _, x := range erased.Erased {
		got[x.Store] = x.Erased
	}
	for _, s := range []string{"forms", "newsletter", "memberdata", "members"} {
		if got[s] != 1 {
			t.Errorf("with bookings failing, %s erased %d", s, got[s])
		}
	}
	events, _ := audit.Read(auditPath(root))
	var last audit.Event
	for _, ev := range events {
		if ev.Action == "person.erase" {
			last = ev
		}
	}
	if last.Outcome != audit.Failure || last.Detail["failed"] != "bookings" {
		t.Errorf("the log says %s, failed %q", last.Outcome, last.Detail["failed"])
	}
	// Mended, and asked again: what is left is the booking and the subject
	// map's entry, and the erasure finishes.
	mend()
	left := findAna(t, root, token)
	stores := map[string]bool{}
	for _, h := range left.Held {
		stores[h.Store] = true
	}
	if !stores["bookings"] || stores["forms"] || stores["newsletter"] || stores["memberdata"] || stores["members"] {
		t.Fatalf("after the partial erasure, person find lists %+v", left.Held)
	}
	if _, e, code := cliRun(t, root, token, "person", "erase", anaTyped, "--basis", "request", "--yes"); code != 0 {
		t.Fatalf("erasing again: %d %s", code, firstLines(e, 4))
	}
	for _, h := range findAna(t, root, token).Held {
		if h.Store == "bookings" {
			t.Errorf("the booking is left: %+v", h)
		}
	}
}

// keepFilesIn makes removing a file of a folder fail until what it returns
// is called: the folder takes no changes, or, on Windows, where a mode does
// not say so, another program has its files open.
func keepFilesIn(t *testing.T, dir string) (mend func()) {
	t.Helper()
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		mend = func() { _ = os.Chmod(dir, 0o700) }
		t.Cleanup(mend)
		return mend
	}
	names, err := filepath.Glob(filepath.Join(dir, "*"))
	if err != nil || len(names) == 0 {
		t.Fatalf("%v %v", names, err)
	}
	var open []*os.File
	for _, name := range names {
		f, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		open = append(open, f)
	}
	mend = func() {
		for _, f := range open {
			f.Close()
		}
	}
	t.Cleanup(mend)
	return mend
}

func TestEachStoresOwnErasureIsThePersonsErasure(t *testing.T) {
	root, token, account := withAna(t)
	f := findAna(t, root, token)
	var bookingID, subscriber, claim string
	for _, h := range f.Held {
		switch h.Store {
		case "bookings":
			bookingID = h.Ref
		case "newsletter":
			subscriber = h.Ref
		case "memberdata":
			claim = strings.TrimPrefix(h.Ref, "claims/")
		}
	}
	for _, line := range [][]string{
		{"form", "erase", anaAddr, "--yes"},
		{"booking", "cancel", bookingID, "--erase", "--yes"},
		{"newsletter", "remove", anaAddr, "--yes"},
		{"memberdata", "erase", "claims", claim, "--yes"},
		{"member", "remove", account, "--yes"},
	} {
		if _, e, code := cliRun(t, root, token, line...); code != 0 {
			t.Fatalf("quilzo %s: %d %s", strings.Join(line, " "), code, firstLines(e, 3))
		}
	}
	after := findAna(t, root, token)
	for _, h := range after.Held {
		if h.Store != "register" {
			t.Errorf("after each store's own erasure, person find lists %+v", h)
		}
	}
	events, _ := audit.Read(auditPath(root))
	want := map[string]bool{"form.erase": false, "booking.erased": false, "newsletter.removed": false,
		"memberdata.erase": false, "member.removed": false}
	for _, ev := range events {
		if _, ok := want[ev.Action]; ok {
			want[ev.Action] = true
		}
		if ev.Action == "newsletter.removed" && ev.Detail["subscriber"] != subscriber {
			t.Errorf("newsletter remove took off %q, not %q", ev.Detail["subscriber"], subscriber)
		}
	}
	for a, ok := range want {
		if !ok {
			t.Errorf("no %s entry", a)
		}
	}
}

// What is kept about a person is read and erased by somebody who decides
// who has an account, and by a person: a reader is refused, and so is an
// agent's token and a program's, whatever they are granted; each refusal
// exits 3 and erases nothing.
func TestOnlyAPersonWhoGrantsFindsOrErasesAPerson(t *testing.T) {
	root, token, _ := withAna(t)
	issue := func(name string, args ...string) string {
		t.Helper()
		o, e, code := cliRun(t, root, token, append([]string{"token", "issue", name, "--json"}, args...)...)
		if code != 0 {
			t.Fatalf("token issue %s: %s", name, e)
		}
		var tok struct{ Token string }
		_ = json.Unmarshal([]byte(o), &tok)
		return tok.Token
	}
	if _, e, code := cliRun(t, root, token, "auth", "grant", "rita", "reader"); code != 0 {
		t.Fatalf("auth grant: %s", e)
	}
	reader := issue("rita", "--principal", "rita", "--role", "reader", "--person")
	if _, e, code := cliRun(t, root, token, "auth", "grant", "agent/helper", "admin"); code != 0 {
		t.Fatalf("auth grant agent: %s", e)
	}
	agentToken := issue("helper", "--principal", "agent/helper", "--role", "admin")
	program := issue("ci", "--principal", "owner", "--role", "admin")
	for who, tok := range map[string]string{"a reader": reader, "an agent's token": agentToken, "a program's token": program} {
		for _, line := range [][]string{
			{"person", "find", anaAddr},
			{"person", "export", anaAddr, "-o", filepath.Join(t.TempDir(), "x.json")},
			{"person", "erase", anaAddr, "--basis", "request", "--yes"},
		} {
			if _, e, code := cliRun(t, root, tok, line...); code != 3 {
				t.Errorf("%s ran `quilzo %s`: exit %d %s", who, strings.Join(line, " "), code, firstLines(e, 3))
			}
		}
	}
	if f := findAna(t, root, token); len(f.Held) != 6 {
		t.Errorf("after the refusals, %d things are kept about Ana, not 6", len(f.Held))
	}
}

// A person is found by their address however it was typed, and a word
// that is not an address is the command line's mistake.
func TestAPersonIsFoundByTheirAddressHoweverItIsTyped(t *testing.T) {
	root, token, _ := withAna(t)
	for _, typed := range []string{anaTyped, anaAddr, "  ANA@example.com "} {
		o, e, code := cliRun(t, root, token, "--json", "person", "find", typed)
		if code != 0 {
			t.Fatalf("person find %q: %d %s", typed, code, e)
		}
		var f found
		_ = json.Unmarshal([]byte(o), &f)
		if f.Address != anaAddr || len(f.Held) != 6 {
			t.Errorf("person find %q found %q with %d things", typed, f.Address, len(f.Held))
		}
	}
	if _, _, code := cliRun(t, root, token, "person", "find", "ana"); code != 2 {
		t.Errorf("a word that is not an address exited %d", code)
	}
	if _, _, code := cliRun(t, root, token, "person", "erase", anaAddr, "--basis", "whim", "--yes"); code != 2 {
		t.Errorf("a basis that is none exited %d", code)
	}
	if f := findAna(t, root, token); len(f.Held) != 6 {
		t.Errorf("a refused erasure erased something: %d left", len(f.Held))
	}
}

// A meeting holds a person where somebody in it was said to be their
// address (meeting who): `person find` lists it, and `person erase` takes
// their words out through the meeting's own erasure and the link to their
// address with them, so the meeting's file no longer holds either.
func TestAPersonIsFoundAndErasedInAMeeting(t *testing.T) {
	root, token := accessStore(t)
	id := importStandup(t, root, token)
	const grace = "grace.hopper@example.com"
	if _, e, code := cliRun(t, root, token, "meeting", "who", id, "Grace Hopper", grace); code != 0 {
		t.Fatalf("meeting who: %d %s", code, e)
	}
	o, e, code := cliRun(t, root, token, "--json", "person", "find", "Grace.Hopper@Example.com")
	var f found
	if code != 0 || json.Unmarshal([]byte(o), &f) != nil || f.Counts["meetings"] != 1 || len(f.Held) != 1 ||
		!strings.HasPrefix(f.Held[0].Ref, id+" as Grace Hopper") {
		t.Fatalf("person find in a meeting: %d %s %s", code, e, firstLines(o, 20))
	}
	if _, e, code := cliRun(t, root, token, "person", "erase", grace, "--basis", "objection", "--yes"); code != 0 {
		t.Fatalf("person erase: %d %s", code, e)
	}
	m, err := meeting.At(root).Get(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range m.People {
		if p.Name == "Grace Hopper" && (p.Is != "" || p.Erased.IsZero()) {
			t.Errorf("after the erasure Grace is %+v", p)
		}
	}
	for _, hit := range namesOnDisk(t, root, grace, "I will write the migration by Thursday") {
		t.Error(hit)
	}
	if o, _, _ := cliRun(t, root, token, "--json", "person", "find", grace); !strings.Contains(o, `"held": []`) {
		t.Errorf("after the erasure person find answers %s", firstLines(o, 10))
	}
}

// A record kept for the person's account that cannot be read is listed,
// as one that could not be read, and erased with the rest: skipped, it
// was left on the disk of a person told everything of theirs had gone.
// One in another account's directory is said too, since whether it names
// them cannot be known.
func TestAPersonsRecordThatCannotBeReadIsListedAndErased(t *testing.T) {
	root, token, account := withAna(t)
	theirs := damagedRecord(t, root, "claims", account, strings.Repeat("c", 32))
	other := damagedRecord(t, root, "claims", strings.Repeat("e", 32), strings.Repeat("d", 32))

	f := findAna(t, root, token)
	if f.Counts["memberdata"] != 3 {
		t.Errorf("person find lists %d in memberdata: %+v", f.Counts["memberdata"], f.Held)
	}
	said, others := false, false
	for _, h := range f.Held {
		if h.Store != "memberdata" {
			continue
		}
		said = said || h.Ref == "claims/"+strings.Repeat("c", 32) && strings.Contains(h.What, "could not be read")
		others = others || strings.Contains(h.What, "other accounts that could not be read")
	}
	if !said || !others {
		t.Errorf("person find does not say what could not be read: %+v", f.Held)
	}
	// The other account's may name her, so it is not complete while it is there.
	erase := []string{"person", "erase", anaTyped, "--basis", "request", "--yes"}
	if _, e, code := cliRun(t, root, token, erase...); code == 0 || !strings.Contains(e, "not complete: something in memberdata") {
		t.Errorf("person erase beside a record nobody can read: %d %s", code, firstLines(e, 4))
	}
	if _, err := os.Stat(filepath.Dir(theirs)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Ana is erased and a record of her account is left on the disk: %v", err)
	}
	if err := os.RemoveAll(filepath.Dir(other)); err != nil {
		t.Fatal(err)
	}
	if _, e, code := cliRun(t, root, token, erase...); code != 0 {
		t.Errorf("person erase once it is gone: %d %s", code, firstLines(e, 4))
	}
}

// A post that cannot be read may be the person's: an export names it, an
// erasure says it is there and is not complete, and it is once the post is
// taken away. It was passed over in silence.
func TestADamagedPostLeavesAnErasureUnfinished(t *testing.T) {
	root, token, account := withAna(t)
	posts, err := openPosts(root)
	if err != nil {
		t.Fatal(err)
	}
	p, err := posts.Add(board.Board{Name: "letters", Title: "Letters"}, "index", account, anaName, "a letter")
	if err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(posts.Dir, "letters", "*", p.ID+".json"))
	if len(files) != 1 {
		t.Fatalf("the post is in %v", files)
	}
	if err := os.Truncate(files[0], 20); err != nil {
		t.Fatal(err)
	}
	if o, _, _ := cliRun(t, root, token, "person", "find", anaTyped); !strings.Contains(o, p.ID) || !strings.Contains(o, " things kept\n") {
		t.Errorf("finding her does not name it, or counts badly: %s", o)
	}
	o, stderr, code := cliRun(t, root, token, "--json", "person", "erase", anaTyped, "--basis", "request", "--yes")
	var erased struct {
		Complete bool
		Failed   []string
		Erased   []personErased
		Unread   []personHeld
	}
	if err := json.Unmarshal([]byte(o), &erased); err != nil {
		t.Fatalf("person erase answered %s (%v)", o, err)
	}
	if code == 0 || erased.Complete || len(erased.Failed) != 0 || len(erased.Unread) != 1 || erased.Unread[0].Ref != p.ID {
		t.Errorf("answered %d, complete %v, failed %v, unread %+v: %s", code, erased.Complete, erased.Failed, erased.Unread, stderr)
	}
	got := map[string]int{}
	for _, x := range erased.Erased {
		got[x.Store] = x.Erased
	}
	if got["members"] != 1 || got["forms"] != 1 {
		t.Errorf("what could be read was erased: %v", got)
	}
	var last audit.Event
	events, _ := audit.Read(auditPath(root))
	for _, ev := range events {
		if ev.Action == "person.erase" {
			last = ev
		}
	}
	if last.Outcome != audit.Failure || last.Detail["unread"] != "members" {
		t.Errorf("the log says %s, unread %q", last.Outcome, last.Detail["unread"])
	}
	if _, stderr, code := cliRun(t, root, token, "board", "delete", p.ID); code != 0 {
		t.Fatalf("taking the damaged post away: %s", stderr)
	}
	o, stderr, code = cliRun(t, root, token, "--json", "person", "find", anaTyped)
	if code != 0 || strings.Contains(o, p.ID) {
		t.Errorf("finding her after that: %d %s %s", code, o, stderr)
	}
}

// What somebody said how it was is theirs as well: found, given to them and
// forgotten, with the link they never used and what was answered.
func TestAPersonsReviewsAreTheirs(t *testing.T) {
	root, token, _ := withAna(t)
	st, now := saidStore(root), time.Now()
	for i, of := range []string{"service:cut", "offer:mug"} {
		who, err := reviewWho(root, anaTyped)
		if err != nil {
			t.Fatal(err)
		}
		end, err := st.Ask("booking-"+of, "Haircut", of, who, now, now)
		if err != nil {
			t.Fatal(err)
		}
		id, tok, _ := strings.Cut(end, "/")
		if i > 0 {
			continue
		}
		if _, _, err := st.Say(id, tok, rated.Said{Stars: 2, Words: "The chair wobbled.", Name: anaName}, now); err != nil {
			t.Fatal(err)
		}
		if err := changeReviewAnswer(root, id, func(a *rated.Answer) error { a.Words, a.At = "We mended it.", now; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if f := findAna(t, root, token); f.Counts["reviews"] != 2 {
		t.Errorf("%d reviews: %+v", f.Counts["reviews"], f.Counts)
	}
	if o, _, _ := cliRun(t, root, token, "--json", "person", "find", anaTyped, "--values"); !strings.Contains(o, "The chair wobbled.") || !strings.Contains(o, "We mended it.") {
		t.Errorf("what they said is not given to them: %s", firstLines(o, 60))
	}
	if n, err := forgetReviews(root, []string{rated.ID("booking-service:cut"), rated.ID("booking-offer:mug")}, asAdmin("dana")); n != 2 || err != nil {
		t.Errorf("forgot %d: %v", n, err)
	}
	if b, _ := os.ReadFile(reviewAnswersPath(root)); strings.Contains(string(b), "mended") {
		t.Error("the answer to it is still kept")
	}
	if f := findAna(t, root, token); f.Counts["reviews"] != 0 {
		t.Errorf("still found: %+v", f.Counts)
	}
}
