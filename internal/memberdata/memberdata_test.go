// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/form"
)

// claims is a collection of the shape the tests use: the owner sends a
// claim and sees its status, changes only its details, staff read it and
// decide its status, and one agent reads two fields.
func claims() Collection {
	return Collection{Name: "claims", Title: "Your claims", Notice: "We read every claim.",
		Purpose: "to settle what you claim", Basis: "contract", RetentionDays: 365,
		Fields: []form.Field{
			{Name: "subject", Label: "What it is about", Kind: form.Line, Required: true},
			{Name: "amount", Label: "Amount", Kind: form.Number},
			{Name: "details", Label: "Details", Kind: form.Para},
			{Name: "status", Label: "Status", Kind: form.Choice, Choices: []string{"open", "paid", "refused"}},
			{Name: "notes", Label: "Staff notes", Kind: form.Para},
		},
		Rules: []Rule{
			{Who: Owner, May: Read, Fields: []string{"subject", "amount", "details", "status"}},
			{Who: Owner, May: Create, Fields: []string{"subject", "amount", "details"}},
			{Who: Owner, May: Change, Fields: []string{"details"}},
			{Who: Staff, May: Read, Fields: []string{"subject", "amount", "details", "status", "notes"}},
			{Who: Staff, May: Change, Fields: []string{"status", "notes"}},
			{Who: "agent:triage", May: Read, Fields: []string{"subject", "amount"}},
		}}
}

// The rules deny unless one allows: nobody named is allowed nothing, and
// each of those named is allowed only the fields named for them.
func TestTheRulesDenyUnlessOneAllows(t *testing.T) {
	c := claims()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		who  Who
		may  string
		want string
	}{
		{Who{Kind: Owner}, Read, "subject amount details status"},
		{Who{Kind: Owner}, Create, "subject amount details"},
		{Who{Kind: Owner}, Change, "details"},
		{Who{Kind: Staff}, Read, "subject amount details status notes"},
		{Who{Kind: Staff}, Change, "status notes"},
		{Who{Kind: Staff}, Create, ""},
		{Who{Kind: Agent, Name: "triage"}, Read, "subject amount"},
		{Who{Kind: Agent, Name: "triage"}, Change, ""},
		{Who{Kind: Agent, Name: "other"}, Read, ""},
		{Who{Kind: Token, Name: "triage"}, Read, ""},
		{Who{Kind: Token, Name: "ci"}, Read, ""},
		{Who{}, Read, ""},
	} {
		if got := strings.Join(c.FieldsFor(x.who, x.may), " "); got != x.want {
			t.Errorf("%+v may %s %q, want %q", x.who, x.may, got, x.want)
		}
	}
	// A collection with no rules is one nobody can use.
	bare := claims()
	bare.Rules = nil
	if err := bare.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, who := range []Who{{Kind: Owner}, {Kind: Staff}, {Kind: Agent, Name: "triage"}} {
		for _, may := range []string{Read, Create, Change} {
			if bare.Allows(who, may) {
				t.Errorf("with no rules, %+v may %s", who, may)
			}
		}
	}
}

// A declaration that would allow what no rule may is refused: an agent
// that changes, staff that create, a field nobody declared, a rule naming
// no fields or nobody, a field changed and not read, a file a job would
// write, a question asked only on an answer, and a collection that says nothing of why.
func TestADeclarationThatWouldNotDenyIsRefused(t *testing.T) {
	for _, x := range []struct {
		change func(*Collection)
		says   string
	}{
		{func(c *Collection) {
			c.Rules = append(c.Rules, Rule{Who: "agent:triage", May: Change, Fields: []string{"status"}})
		}, "change status and not read it"},
		{func(c *Collection) {
			c.Rules = append(c.Rules, Rule{Who: "token:ci", May: Change, Fields: []string{"status"}})
		}, "change nothing"},
		{func(c *Collection) {
			c.Rules = append(c.Rules, Rule{Who: Staff, May: Create, Fields: []string{"subject"}})
		}, "somebody creates a record as the member it belongs to"},
		{func(c *Collection) {
			c.Rules = append(c.Rules, Rule{Who: Owner, May: Read, Fields: []string{"secret"}})
		}, "not one of its fields"},
		{func(c *Collection) { c.Rules = append(c.Rules, Rule{Who: Owner, May: Read}) }, "names no fields"},
		{func(c *Collection) {
			c.Rules = append(c.Rules, Rule{Who: Anyone, May: Change, Fields: []string{"subject"}})
		}, "change nothing"},
		{func(c *Collection) {
			c.Rules = append(c.Rules, Rule{Who: Anyone, May: Read, Fields: []string{"notes"}})
		}, "not to the one who wrote it"},
		{func(c *Collection) {
			c.Rules = append(c.Rules, Rule{Who: Member, May: Change, Fields: []string{"status"}})
		}, "change status and not read it"},
		{func(c *Collection) {
			c.Rules = append(c.Rules, Rule{Who: Member, May: Create, Fields: []string{"subject"}})
		}, "somebody creates a record as the member it belongs to"},
		{func(c *Collection) {
			c.Rules = append(c.Rules, Rule{Who: Member, May: Delete})
		}, "deleted by its owner"},
		{func(c *Collection) { c.UntilErased, c.RetentionDays = true, 0 }, "no rule lets them"},
		{func(c *Collection) {
			c.UntilErased = true
			c.Rules = append(c.Rules, Rule{Who: Owner, May: Delete})
		}, "one or the other"},
		{func(c *Collection) { c.Signed = true }, "no name to show"},
		{func(c *Collection) {
			c.Rules = append(c.Rules, Rule{Who: "members", May: Read, Fields: []string{"subject"}})
		}, "nobody a rule may name"},
		{func(c *Collection) {
			c.Rules = append(c.Rules, Rule{Who: "agent:", May: Read, Fields: []string{"subject"}})
		}, "nobody a rule may name"},
		{func(c *Collection) {
			c.Rules = append(c.Rules, Rule{Who: Owner, May: Delete, Fields: []string{"subject"}})
		}, "names no fields"},
		{func(c *Collection) {
			c.Rules = append(c.Rules, Rule{Who: Owner, May: "publish", Fields: []string{"subject"}})
		}, "not something a rule allows"},
		{func(c *Collection) {
			c.Rules = append(c.Rules, Rule{Who: Owner, May: Change, Fields: []string{"notes"}})
		}, "change notes and not read it"},
		{func(c *Collection) {
			c.Fields = append(c.Fields, form.Field{Name: "scan", Label: "Scan", Kind: form.File})
			c.Rules = append(c.Rules, Rule{Who: "agent:triage", May: Read, Fields: []string{"scan"}},
				Rule{Who: "agent:triage", May: Change, Fields: []string{"scan"}})
		}, "a job writes words"},
		{func(c *Collection) {
			c.Fields = append(c.Fields, form.Field{Name: "why", Label: "Why", Kind: form.Line, When: &form.When{Field: "status", Is: "refused"}})
		}, "asks every field"},
		{func(c *Collection) { c.Purpose = "" }, "what for"},
		{func(c *Collection) { c.Notice = "" }, "privacy notice"},
		{func(c *Collection) { c.Name = "sec_claims" }, "security register"},
		{func(c *Collection) { c.Name = "Claims" }, "not a usable collection name"},
	} {
		c := claims()
		x.change(&c)
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), x.says) {
			t.Errorf("want a refusal saying %q, got %v", x.says, err)
		}
	}
}

// A member's records are read from their own directory, so another
// member's id finds nothing: the address of somebody else's record is the
// same "no such record" as an address that names none.
func TestAMemberReadsAndChangesOnlyTheirOwn(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := claims()
	ana, bo := strings.Repeat("a", 32), strings.Repeat("b", 32)
	key := []byte("0123456789abcdef0123456789abcdef")
	stamp := form.Stamp(key, "/my/claims", time.Now().Add(-10*time.Second))
	taken, err := c.Accept("/my/claims", c.FieldsFor(Who{Kind: Owner}, Create), Sent{Values: map[string]string{
		"subject": "A broken window", "amount": "120", "details": "the back one",
		"status": "paid", form.StampField: stamp}}, nil, time.Now(), key)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := taken.Values["status"]; ok {
		t.Fatal("a member set the status, which no rule lets them create")
	}
	r, err := s.Add(&c, ana, taken)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.Mine("claims", ana, r.ID); err != nil || got.Values["subject"] != "A broken window" {
		t.Fatalf("the owner reads %+v, %v", got, err)
	}
	if _, err := s.Mine("claims", bo, r.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("another member read it: %v", err)
	}
	if mine, _ := s.Owned("claims", bo); len(mine) != 0 {
		t.Errorf("another member's list holds %d", len(mine))
	}
	if _, err := s.Change("claims", bo, r.ID, []string{"details"}, map[string]string{"details": "mine now"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("another member changed it: %v", err)
	}
	changed, err := s.Change("claims", ana, r.ID, []string{"details"}, map[string]string{"details": "the back one, and the frame"})
	if err != nil || changed.Values["details"] != "the back one, and the frame" || changed.Values["subject"] != "A broken window" {
		t.Fatalf("the owner's change: %+v %v", changed, err)
	}
	// Staff decide by the record's id, the fields their rule names and no
	// other.
	if _, _, err := c.Decide(c.FieldsFor(Who{Kind: Staff}, Change), map[string]string{"subject": "something else"}); err == nil {
		t.Error("staff changed a field no rule lets them")
	}
	if _, _, err := c.Decide(c.FieldsFor(Who{Kind: Staff}, Change), map[string]string{"status": "lost"}); err == nil {
		t.Error("staff set a choice that is not one")
	}
	named, set, err := c.Decide(c.FieldsFor(Who{Kind: Staff}, Change), map[string]string{"status": "paid"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.Change("claims", "", r.ID, named, set); err != nil || got.Values["status"] != "paid" || got.Values["details"] == "" {
		t.Fatalf("the decision: %+v %v", got, err)
	}
	// A member at the limit keeps no more.
	c.PerMember = 1
	if _, err := s.Create(&c, ana, taken.Values); !errors.Is(err, ErrFull) {
		t.Errorf("a member past the limit: %v", err)
	}
	// A script's, with no stamp, is refused as a form refuses it.
	if _, err := c.Accept("/my/claims", c.FieldsFor(Who{Kind: Owner}, Create), Sent{Values: map[string]string{"subject": "x"}}, nil, time.Now(), key); !errors.Is(err, form.ErrSpam) {
		t.Errorf("a create with no stamp: %v", err)
	}
}

// Erasing a member's records leaves nothing of them on the disk: no file
// and no directory named for their account.
func TestErasingLeavesNothingOfTheOwner(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := claims()
	ana, bo := strings.Repeat("a", 32), strings.Repeat("b", 32)
	for _, owner := range []string{ana, ana, bo} {
		if _, err := s.Create(&c, owner, map[string]string{"subject": "about " + owner[:1]}); err != nil {
			t.Fatal(err)
		}
	}
	mine, err := s.OfOwners(ana)
	if err != nil || len(mine) != 2 {
		t.Fatalf("Ana's records: %d %v", len(mine), err)
	}
	if n, err := s.Erase(mine); err != nil || n != 2 {
		t.Fatalf("erased %d: %v", n, err)
	}
	_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if strings.Contains(p, ana) {
			t.Errorf("%s is left", p)
		}
		return nil
	})
	if left, _ := s.All("claims"); len(left) != 1 || left[0].Owner != bo {
		t.Errorf("erasing Ana left %+v", left)
	}
}

// A record is kept for as long as its collection says after it last
// changed, and no longer.
func TestARecordExpiresAfterItsCollectionKeepsIt(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := claims()
	c.RetentionDays = 30
	now := time.Now()
	s.Now = func() time.Time { return now.Add(-31 * 24 * time.Hour) }
	if _, err := s.Create(&c, strings.Repeat("a", 32), map[string]string{"subject": "old"}); err != nil {
		t.Fatal(err)
	}
	s.Now = func() time.Time { return now.Add(-29 * 24 * time.Hour) }
	if _, err := s.Create(&c, strings.Repeat("a", 32), map[string]string{"subject": "recent"}); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Expire(&Set{Collections: []Collection{c}}, now); err != nil || n != 1 {
		t.Fatalf("expired %d: %v", n, err)
	}
	if left, _ := s.All("claims"); len(left) != 1 || left[0].Values["subject"] != "recent" {
		t.Errorf("left %+v", left)
	}
}

// damage puts a file where a record of owner's is kept that is no record:
// cut short by a full disk, say.
func damage(t *testing.T, s *Store, coll, owner, id string) string {
	t.Helper()
	p := filepath.Join(s.Dir, coll, owner, id+".json")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"id": "`+id+`", "values": {"subj`), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// A record that cannot be read is said, with the rest, not left out: a
// reader that skipped it let an erasure, an export and a check that a
// collection is empty each answer as though it were not on the disk. And
// erasing an owner takes their directories whole, that one too.
func TestARecordThatCannotBeReadIsSaidAndErasedWithItsOwner(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := claims()
	ana, bo := strings.Repeat("a", 32), strings.Repeat("b", 32)
	if _, err := s.Create(&c, ana, map[string]string{"subject": "a boiler"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(&c, bo, map[string]string{"subject": "a gate"}); err != nil {
		t.Fatal(err)
	}
	broken := damage(t, s, "claims", ana, strings.Repeat("c", 32))

	for what, read := range map[string]func() ([]Record, error){
		"Owned":    func() ([]Record, error) { return s.Owned("claims", ana) },
		"All":      func() ([]Record, error) { return s.All("claims") },
		"OfOwners": func() ([]Record, error) { return s.OfOwners(ana) },
		"Every":    func() ([]Record, error) { return s.Every() },
	} {
		recs, err := read()
		var bad *UnreadError
		if !errors.As(err, &bad) || len(bad.Records) != 1 || bad.Records[0].Owner != ana ||
			bad.Records[0].ID != strings.Repeat("c", 32) {
			t.Errorf("%s with a damaged record: %v", what, err)
		}
		if len(recs) == 0 {
			t.Errorf("%s answered none of the records that could be read", what)
		}
	}
	if n, err := s.EraseOwner(ana); err != nil || n != 2 {
		t.Fatalf("EraseOwner: %d %v", n, err)
	}
	if _, err := os.Stat(broken); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the damaged record is left after its owner was erased: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(broken)); !errors.Is(err, os.ErrNotExist) {
		t.Error("the owner's directory is left")
	}
	if left, err := s.All("claims"); err != nil || len(left) != 1 || left[0].Owner != bo {
		t.Errorf("erasing Ana left %+v %v", left, err)
	}

	// And one collection of one owner, the same way.
	damage(t, s, "claims", bo, strings.Repeat("d", 32))
	if n, err := s.EraseOwned("claims", bo); err != nil || n != 2 {
		t.Errorf("EraseOwned: %d %v", n, err)
	}
	if left, err := s.Every(); err != nil || len(left) != 0 {
		t.Errorf("left %+v %v", left, err)
	}
}

// A damaged record is not kept for ever: retention ages it by when its
// file last changed, as it cannot be read for when the record did.
func TestADamagedRecordExpiresByItsFile(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := claims()
	c.RetentionDays = 30
	old := damage(t, s, "claims", strings.Repeat("a", 32), strings.Repeat("c", 32))
	recent := damage(t, s, "claims", strings.Repeat("a", 32), strings.Repeat("d", 32))
	then := time.Now().Add(-31 * 24 * time.Hour)
	if err := os.Chtimes(old, then, then); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Expire(&Set{Collections: []Collection{c}}, time.Now()); err != nil || n != 1 {
		t.Fatalf("expired %d: %v", n, err)
	}
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Error("the old damaged record is kept")
	}
	if _, err := os.Stat(recent); err != nil {
		t.Errorf("the recent damaged record went: %v", err)
	}
}

// A record written as its owner's account was deleted is erased after
// the deletion as well as before it. The deletion here writes one, which
// is what a request already signed in did between the erasure and the
// account's going; erasing only before left it for an account that no
// longer exists.
func TestForgettingAnAccountErasesWhatWasWrittenAsItWent(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := claims()
	ana := strings.Repeat("a", 32)
	if _, err := s.Create(&c, ana, map[string]string{"subject": "first"}); err != nil {
		t.Fatal(err)
	}
	deleted := false
	n, err := s.Forget(ana, func() error {
		if _, err := s.Create(&c, ana, map[string]string{"subject": "sent as the account went"}); err != nil {
			return err
		}
		deleted = true
		return nil
	})
	if err != nil || !deleted || n != 2 {
		t.Fatalf("Forget: %d %v (deleted %v)", n, err, deleted)
	}
	if left, err := s.OfOwners(ana); err != nil || len(left) != 0 {
		t.Errorf("left after the account went: %+v %v", left, err)
	}
	// An account whose records cannot be erased is not deleted.
	called := false
	if _, err := s.Forget("not-an-account", func() error { called = true; return nil }); err == nil || called {
		t.Errorf("Forget of what cannot be erased: %v, deleted %v", err, called)
	}
}

// Expiry decides a record's age on the record as it is when it erases,
// not as it was when it listed: a record changed in between (here by
// another process, which holds the store's lock while it writes) is kept.
// Listing and then erasing without looking again erased it as old.
func TestARecordChangedAsItExpiresIsKept(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := claims()
	c.RetentionDays = 30
	ana := strings.Repeat("a", 32)
	s.Now = func() time.Time { return time.Now().Add(-31 * 24 * time.Hour) }
	r, err := s.Create(&c, ana, map[string]string{"subject": "old"})
	if err != nil {
		t.Fatal(err)
	}
	s.Now = nil

	// The other process, mid-change.
	unlock, err := atomicfile.Lock(filepath.Join(s.Dir, ".lock"))
	if err != nil {
		t.Fatal(err)
	}
	expired := make(chan int, 1)
	go func() {
		n, _ := s.Expire(&Set{Collections: []Collection{c}}, time.Now())
		expired <- n
	}()
	// Long enough for an expiry that reads without the lock to have read
	// the record as old and be waiting to erase it.
	time.Sleep(300 * time.Millisecond)
	r.Values["subject"] = "changed just now"
	r.Updated = time.Now().UTC()
	if err := s.write(r); err != nil {
		t.Fatal(err)
	}
	unlock()
	if n := <-expired; n != 0 {
		t.Errorf("expiry erased %d record(s), one of them changed as it ran", n)
	}
	if got, err := s.Mine("claims", ana, r.ID); err != nil || got.Values["subject"] != "changed just now" {
		t.Errorf("the changed record: %+v %v", got, err)
	}
}

// Two declarations at once both land: each is made under the file's
// lock, to what is stored at that moment.
func TestDeclarationsMadeAtOnceAreAllKept(t *testing.T) {
	root := t.TempDir()
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := claims()
			c.Name = "claims" + strconv.Itoa(i)
			errs <- Update(root, func(s *Set) error { return s.Put(c) })
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	set, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Collections) != 8 {
		t.Errorf("8 declared at once, %d kept: %v", len(set.Collections), set.Names())
	}
}

// A record is its owner's by what it says, and not only by the directory it
// is in: a file copied under another account, by a restore gone wrong or by
// hand, is not that member's record.
func TestARecordUnderAnotherAccountIsNotTheirs(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := claims()
	ana, bo := strings.Repeat("a", 32), strings.Repeat("b", 32)
	r, err := st.Create(&c, ana, map[string]string{"subject": "A broken window"})
	if err != nil {
		t.Fatal(err)
	}
	from, err := st.path("claims", ana, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	to, err := st.path("claims", bo, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := st.Mine("claims", bo, r.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Bo opened Ana's record from under their own account: %+v %v", got, err)
	}
	if got, _ := st.Owned("claims", bo); len(got) != 0 {
		t.Errorf("Bo's list holds Ana's record: %+v", got)
	}
}
