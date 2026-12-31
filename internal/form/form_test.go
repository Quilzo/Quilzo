// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package form

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func contact() *Form {
	return &Form{
		Name: "contact", Label: "Contact us",
		Notice: "We keep this for 90 days and use it only to reply.",
		Fields: []Field{
			{Name: "name", Label: "Your name", Kind: Line, Required: true},
			{Name: "email", Label: "Email", Kind: Email, Required: true},
			{Name: "topic", Label: "About", Kind: Choice,
				Choices: []string{"sales", "support"}},
			{Name: "message", Label: "Message", Kind: Para},
			{Name: "consent", Label: "You agree", Kind: Agree, Required: true},
		},
	}
}

// testKey is the key the tests' stamps are signed with, as a site's are.
var testKey = []byte("a key for signing the tests' stamps")

func filled(extra map[string]string) map[string]string {
	v := map[string]string{
		"name": "Dana", "email": "dana@example.org", "topic": "sales",
		"message": "Hello", "consent": "yes",
		StampField: Stamp(testKey, "/form/contact", time.Now().Add(-10*time.Second)),
	}
	for k, val := range extra {
		v[k] = val
	}
	return v
}

func TestAValidSubmissionIsAccepted(t *testing.T) {
	got, err := Accept(contact(), filled(nil), "203.0.113.7", time.Now(), testKey)
	if err != nil {
		t.Fatal(err)
	}
	if got.Values["name"] != "Dana" || got.Values["consent"] != "yes" {
		t.Errorf("values are wrong: %v", got.Values)
	}
	if got.ID == "" || got.At == 0 {
		t.Error("the submission has no identifier or no time")
	}
}

// The honeypot: a field people never see and scripts fill in.
func TestTheHoneypotRefusesWithoutSayingWhy(t *testing.T) {
	_, err := Accept(contact(), filled(map[string]string{
		Honeypot: "http://spam.example",
	}), "", time.Now(), testKey)
	if err == nil {
		t.Fatal("accepted a submission with the hidden field filled in")
	}
	// The message deliberately says nothing useful. Telling a script which
	// check caught it is telling it what to change.
	if strings.Contains(err.Error(), "honeypot") ||
		strings.Contains(err.Error(), Honeypot) {
		t.Errorf("the refusal names the check that caught it: %v", err)
	}
}

// A person cannot read a form and answer it in under two seconds.
func TestAnImpossiblyFastSubmissionIsRefused(t *testing.T) {
	now := time.Now()
	_, err := Accept(contact(), filled(map[string]string{
		StampField: Stamp(testKey, "/form/contact", now),
	}), "", now, testKey)
	if err == nil {
		t.Error("accepted a form answered in under a second")
	}
}

// Removing the timing field must not bypass the timing check, and nor must
// writing it: a time the sender wrote, whether alone, signed with another
// key, or carrying the signature of another time, is refused like none.
func TestAMissingOrForgedStampIsRefused(t *testing.T) {
	ago := time.Now().Add(-time.Minute)
	sig := Stamp(testKey, "/form/contact", time.Now())[strings.Index(Stamp(testKey, "/form/contact", time.Now()), "."):]
	for _, stamp := range []string{"", "not a number", "-1", "99999999999999",
		Stamp(testKey, "/form/contact", time.Unix(-1, 0)), Stamp(testKey, "/form/contact", time.Unix(99999999999999, 0)),
		fmt.Sprint(ago.Unix()), Stamp([]byte("somebody else's key"), "/form/contact", ago), fmt.Sprint(ago.Unix()) + sig,
		Stamp(testKey, "/form/feedback", ago),
		fmt.Sprint(ago.Unix()) + "."} {
		v := filled(nil)
		v[StampField] = stamp
		if _, err := Accept(contact(), v, "", time.Now(), testKey); err == nil {
			t.Errorf("accepted a submission with a stamp of %q; deleting the "+
				"field would be how the timing check is bypassed", stamp)
		}
	}
}

// A form left open for a week is answering questions that may have changed.
func TestAStaleFormIsRefused(t *testing.T) {
	now := time.Now()
	v := filled(map[string]string{
		StampField: Stamp(testKey, "/form/contact", now.Add(-48*time.Hour)),
	})
	if _, err := Accept(contact(), v, "", now, testKey); err == nil {
		t.Error("accepted a form opened two days ago")
	}
}

// CheckHuman is the one judgement a form, a booking and the newsletter's
// sign-up make of a page this server rendered. Each made it in a copy of its
// own; this pins what the one copy answers, so a route can tell a script
// (ErrSpam, told to the shield) from a page left open (ErrOld, not told)
// and from a person.
func TestCheckHumanTellsAScriptFromAnOldPageFromAPerson(t *testing.T) {
	now := time.Date(2026, 11, 4, 9, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) string { return Stamp(testKey, "/form/contact", now.Add(-d)) }
	for _, c := range []struct {
		what, honeypot, stamp string
		oldest                time.Duration
		want                  error
	}{
		{"a filled-in honeypot", "http://buy.example", ago(time.Minute), OldestPage, ErrSpam},
		{"a filled-in honeypot on an old page", "x", ago(48 * time.Hour), OldestPage, ErrSpam},
		{"a honeypot of spaces", " \t", ago(time.Minute), OldestPage, nil},
		{"no stamp", "", "", OldestPage, ErrSpam},
		{"a stamp that is not a number", "", "soon", OldestPage, ErrSpam},
		{"a stamp of a second ago", "", ago(time.Second), OldestPage, ErrSpam},
		{"a stamp from the future", "", ago(-time.Minute), OldestPage, ErrSpam},
		{"the smallest stamp there is", "", Stamp(testKey, "/form/contact", time.Unix(math.MinInt64, 0)), OldestPage, ErrSpam},
		{"a time the sender wrote", "", fmt.Sprint(now.Add(-time.Minute).Unix()), OldestPage, ErrSpam},
		{"a time the sender wrote, with no upper bound", "", fmt.Sprint(now.Add(-time.Minute).Unix()), 0, ErrSpam},
		{"a stamp signed with another key", "", Stamp([]byte("another key"), "/form/contact", now.Add(-time.Minute)), OldestPage, ErrSpam},
		{"a stamp of two seconds ago", "", ago(2 * time.Second), OldestPage, nil},
		{"a stamp in spaces", "", " " + ago(time.Minute) + " ", OldestPage, nil},
		{"a stamp of a day ago", "", ago(24 * time.Hour), OldestPage, nil},
		{"a stamp of a day and a second ago", "", ago(24*time.Hour + time.Second), OldestPage, ErrOld},
		{"a stamp of a year ago, with no upper bound", "", ago(365 * 24 * time.Hour), 0, nil},
		{"a stamp of a second ago, with no upper bound", "", ago(time.Second), 0, ErrSpam},
	} {
		if got := CheckHuman("/form/contact", c.honeypot, c.stamp, testKey, now, c.oldest); got != c.want {
			t.Errorf("%s: %v, not %v", c.what, got, c.want)
		}
	}
	// With no key nothing was signed, so nothing is taken.
	if got := CheckHuman("/form/contact", "", Stamp(nil, "/form/contact", now.Add(-time.Minute)), nil, now, OldestPage); got != ErrSpam {
		t.Errorf("a check with no key took a stamp: %v", got)
	}
}

// A form opened more than a day ago still says so in the words it always
// has, and the route can tell that from spam.
func TestAStaleFormSaysItWasOpenedMoreThanADayAgo(t *testing.T) {
	now := time.Now()
	_, err := Accept(contact(), filled(map[string]string{
		StampField: Stamp(testKey, "/form/contact", now.Add(-48*time.Hour)),
	}), "", now, testKey)
	if !errors.Is(err, ErrOld) || errors.Is(err, ErrSpam) {
		t.Fatalf("a form opened two days ago was answered %v", err)
	}
	if want := "this form was opened more than a day ago. Reload it and send again — " +
		"the questions may have changed since"; err.Error() != want {
		t.Errorf("a stale form says %q, not %q", err, want)
	}
}

// Values are checked against their declared kinds.
func TestValuesAreCheckedAgainstTheirKinds(t *testing.T) {
	for field, bad := range map[string]string{
		"email": "not-an-address",
		"topic": "something-not-offered",
	} {
		if _, err := Accept(contact(), filled(map[string]string{field: bad}),
			"", time.Now(), testKey); err == nil {
			t.Errorf("accepted %q for %s", bad, field)
		}
	}
}

// A field nobody declared is dropped, not stored and not refused.
func TestAnUndeclaredFieldIsDropped(t *testing.T) {
	got, err := Accept(contact(), filled(map[string]string{
		"admin": "true", "role": "administrator", "__proto__": "x",
	}), "", time.Now(), testKey)
	if err != nil {
		t.Fatalf("an extra field broke a valid submission: %v", err)
	}
	for _, sneaky := range []string{"admin", "role", "__proto__"} {
		if _, stored := got.Values[sneaky]; stored {
			t.Errorf("%q was stored; only declared fields may be", sneaky)
		}
	}
}

// Control characters are refused everywhere.
func TestControlCharactersAreRefused(t *testing.T) {
	for _, bad := range []string{"Dana\x00", "Dana\x1b[31m", "Dana\rSet-Cookie: x"} {
		if _, err := Accept(contact(), filled(map[string]string{"name": bad}),
			"", time.Now(), testKey); err == nil {
			t.Errorf("accepted %q, which breaks out of whatever renders it "+
				"later — a CSV, a terminal, a log line", bad)
		}
	}
}

// A one-line field cannot contain newlines.
func TestALineFieldCannotBeMultiline(t *testing.T) {
	if _, err := Accept(contact(),
		filled(map[string]string{"name": "Dana\nBcc: someone@else"}),
		"", time.Now(), testKey); err == nil {
		t.Error("accepted a newline in a single-line field")
	}
	// And a paragraph field may.
	if _, err := Accept(contact(),
		filled(map[string]string{"message": "line one\nline two"}),
		"", time.Now(), testKey); err != nil {
		t.Errorf("refused a newline in a paragraph field: %v", err)
	}
}

// A browser sends a textarea's line breaks as CR LF, as HTML form
// submission says it must. The control-character check refused the CR, so
// every multi-line message typed into a paragraph field in a browser came
// back "contains a control character" and was lost. The break is kept as
// the one line break the rest of the program writes, and a CR anywhere a
// line break is not allowed is still refused.
func TestAParagraphFromABrowserKeepsItsLineBreaks(t *testing.T) {
	for _, sent := range []string{
		"We would like 40 boxes.\r\nAlso a price list, please.",
		"We would like 40 boxes.\rAlso a price list, please.",
	} {
		got, err := Accept(contact(), filled(map[string]string{"message": sent}),
			"", time.Now(), testKey)
		if err != nil {
			t.Fatalf("refused %q, a two-line message as a browser sends it: %v", sent, err)
		}
		if want := "We would like 40 boxes.\nAlso a price list, please."; got.Values["message"] != want {
			t.Errorf("kept %q for %q, want %q", got.Values["message"], sent, want)
		}
	}
	// The limit counts the message as it is kept, one character a break.
	long := strings.Repeat("a\r\n", MaxValue/2)
	if _, err := Accept(contact(), filled(map[string]string{"message": long}),
		"", time.Now(), testKey); err != nil {
		t.Errorf("refused %d characters of lines as over the limit of %d: %v",
			len(strings.ReplaceAll(long, "\r\n", "\n")), MaxValue, err)
	}
	for _, bad := range []string{"line one\r\nline two\x00", "line one\r\n\x1b[31m"} {
		if _, err := Accept(contact(), filled(map[string]string{"message": bad}),
			"", time.Now(), testKey); err == nil {
			t.Errorf("accepted %q; only the line break is let through", bad)
		}
	}
	if _, err := Accept(contact(), filled(map[string]string{"name": "Dana\r\nBcc: x"}),
		"", time.Now(), testKey); err == nil {
		t.Error("accepted a CR LF in a single-line field")
	}
}

// A form without a privacy notice cannot be published.
func TestAFormWithoutAPrivacyNoticeIsRefused(t *testing.T) {
	f := contact()
	f.Notice = ""
	err := f.Validate()
	if err == nil {
		t.Fatal("accepted a form that collects personal data and says nothing " +
			"about what happens to it")
	}
	if !strings.Contains(err.Error(), "notice") {
		t.Errorf("the refusal does not say what is missing: %v", err)
	}
}

// A field cannot be named after the honeypot.
func TestAFieldCannotCollideWithTheHoneypot(t *testing.T) {
	f := contact()
	f.Fields = append(f.Fields, Field{Name: Honeypot, Label: "Website",
		Kind: Line})
	if err := f.Validate(); err == nil {
		t.Error("accepted a real field named after the hidden one; anybody " +
			"filling it in properly would be treated as a script")
	}
}

// Retention has a ceiling.
func TestRetentionHasACeiling(t *testing.T) {
	f := contact()
	f.RetentionDays = MaxRetentionDays + 1
	if err := f.Validate(); err == nil {
		t.Error("accepted a retention period past the ceiling")
	}
	f.RetentionDays = 0
	if got := f.Retention(); got != DefaultRetentionDays*24*time.Hour {
		t.Errorf("the default retention is %v", got)
	}
}

// The operation the content store cannot offer.
func TestSubmissionsCanBeDeletedAndExpire(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := contact()
	f.RetentionDays = 30
	set := &Set{Forms: []Form{*f}}
	now := time.Now()

	// Built directly rather than through Accept: a stamp sixty days old is
	// correctly refused as a stale form, which is a different test.
	old := Submission{ID: strings.Repeat("a", 32), Form: "contact",
		At:     now.Add(-60 * 24 * time.Hour).Unix(),
		Values: map[string]string{"name": "Older"}}
	recent, err := Accept(f, filled(nil), "", now, testKey)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []Submission{old, recent} {
		if err := st.Put(s); err != nil {
			t.Fatal(err)
		}
	}

	n, err := st.Expire(set, now)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("expired %d submissions, expected 1", n)
	}
	left, _ := st.List("contact")
	if len(left) != 1 || left[0].ID != recent.ID {
		t.Errorf("the wrong submission survived: %v", left)
	}

	if err := st.Delete("contact", recent.ID); err != nil {
		t.Fatal(err)
	}
	if left, _ := st.List("contact"); len(left) != 0 {
		t.Error("a deleted submission is still there")
	}
}

// An erasure request starts from an email address, not an identifier.
func TestSearchFindsWhatAnErasureRequestNames(t *testing.T) {
	st, _ := Open(t.TempDir())
	f := contact()
	set := &Set{Forms: []Form{*f}}
	mine, _ := Accept(f, filled(nil), "", time.Now(), testKey)
	theirs, _ := Accept(f, filled(map[string]string{
		"email": "someone@example.net"}), "", time.Now(), testKey)
	_ = st.Put(mine)
	_ = st.Put(theirs)

	got, err := st.Search(set, "dana@example.org")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != mine.ID {
		t.Errorf("found %d submissions, expected the one from dana", len(got))
	}
}

// An identifier from a request never becomes a path.
func TestATraversalInAnIdentifierIsRefused(t *testing.T) {
	st, _ := Open(t.TempDir())
	for _, id := range []string{
		"../../../etc/passwd", "..", "", strings.Repeat("f", 64),
	} {
		if err := st.Delete("contact", id); err == nil {
			t.Errorf("accepted %q as a submission identifier", id)
		}
	}
	for _, form := range []string{"../secrets", "a/b", ""} {
		if _, err := st.List(form); err == nil {
			t.Errorf("accepted %q as a form name", form)
		}
	}
}

// A closed form takes nothing more, and keeps what it has.
func TestAClosedFormAcceptsNothing(t *testing.T) {
	f := contact()
	f.Closed = true
	if _, err := Accept(f, filled(nil), "", time.Now(), testKey); err == nil {
		t.Error("a closed form accepted a submission")
	}
}

// A sweep carries on past a submission somebody else already removed.
//
// Two servers sweep now, and a person can delete one from the forms screen
// while a sweep is walking the directory. Expire used to return the first
// os.Remove error, so the loser of that race abandoned the rest of its sweep —
// over a file that had reached the state it was headed for anyway. With enough
// forms, retention would then hold for the first one and silently not for the
// others.
func TestExpireCarriesOnPastASubmissionAlreadyRemoved(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	other, err := Open(dir) // the same directory, as a second process sees it
	if err != nil {
		t.Fatal(err)
	}

	f := contact()
	f.RetentionDays = 30
	set := &Set{Forms: []Form{*f}}
	now := time.Now()
	stale := now.Add(-60 * 24 * time.Hour).Unix()

	ids := []string{strings.Repeat("a", 32), strings.Repeat("b", 32),
		strings.Repeat("c", 32)}
	for _, id := range ids {
		if err := st.Put(Submission{ID: id, Form: "contact", At: stale,
			Values: map[string]string{"name": "Older"}}); err != nil {
			t.Fatal(err)
		}
	}

	// The other sweep gets to one of them first.
	if err := other.Delete("contact", ids[0]); err != nil {
		t.Fatal(err)
	}

	n, err := st.Expire(set, now)
	if err != nil {
		t.Fatalf("Expire stopped on a submission that was already gone: %v", err)
	}
	if n != 2 {
		t.Errorf("removed %d; the two that were still there should have gone", n)
	}
	if left, _ := st.List("contact"); len(left) != 0 {
		t.Errorf("%d submissions outlived their period because the sweep "+
			"stopped early: %v", len(left), left)
	}
}

// Deleting something that is not there is still an error for a person.
//
// Expire treats it as work already done; a person who names a submission that
// does not exist has made a mistake and should be told so.
func TestDeletingSomethingThatIsNotThereStillSaysSo(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	err = st.Delete("contact", strings.Repeat("a", 32))
	if err == nil {
		t.Fatal("deleting a submission that does not exist succeeded")
	}
	if !strings.Contains(err.Error(), "no such submission") {
		t.Errorf("the error does not say what was wrong: %v", err)
	}
}

func TestAFormSaysWhyItCollectsAndOnWhatBasis(t *testing.T) {
	base := Form{Name: "contact", Notice: "Kept 90 days.", Fields: []Field{{Name: "email", Label: "Email", Kind: Email, Required: true}}}
	if base.Lawful() {
		t.Fatal("lawful with neither said")
	}
	f := base
	f.Purpose, f.Basis = "to reply to the enquiry", "legitimate-interests"
	if err := f.Validate(); err != nil || !f.Lawful() {
		t.Fatalf("%v", err)
	}
	f.Basis = "because we can"
	if err := f.Validate(); err == nil {
		t.Fatal("a basis Article 6 does not have")
	}
	// Consent is a box the person ticks, not something the form assumes.
	f.Basis = "consent"
	if err := f.Validate(); err == nil {
		t.Fatal("consent with no box to tick")
	}
	f.Fields = append(f.Fields, Field{Name: "agree", Label: "I agree to be contacted", Kind: Agree, Required: true})
	if err := f.Validate(); err != nil {
		t.Fatal(err)
	}
}

// What the person is told carries the purpose, the basis and the period the
// sweep enforces, after the notice as it was written.
func TestThePersonIsToldWhyOnWhatBasisAndForHowLong(t *testing.T) {
	f := Form{Name: "enquiry", Notice: "We reply within two days.",
		Purpose: "To answer your question.", Basis: "contract", RetentionDays: 30}
	got := f.Told()
	for _, want := range []string{"We reply within two days.", "What your answers are for: To answer your question.",
		"the need to do what you asked for (GDPR Article 6(1)(b))", "for 30 days, then delete them."} {
		if !strings.Contains(got, want) {
			t.Errorf("told %q; missing %q", got, want)
		}
	}
	two := Form{Name: "y", Notice: "N.", RetentionDays: 730}
	if y := two.Told(); !strings.HasSuffix(y, "for 2 years, then delete them.") {
		t.Errorf("two years: %q", y)
	}
	if strings.Contains(got, "..") {
		t.Errorf("doubled full stop: %q", got)
	}
	bare := Form{Name: "x", Notice: "N."}
	if got := bare.Told(); got != "N. We keep your answers for 90 days, then delete them." {
		t.Errorf("a form with no purpose or basis: %q", got)
	}
}

// The limit is on characters, as it says: counted in bytes, a message in a
// script of three bytes to the letter was refused at a third of it, and
// told a number of characters nobody had typed.
func TestTheLimitCountsLettersInAnyScript(t *testing.T) {
	if _, err := Accept(contact(), filled(map[string]string{"message": strings.Repeat("न", MaxValue)}),
		"", time.Now(), testKey); err != nil {
		t.Errorf("as many letters as are allowed: %v", err)
	}
	_, err := Accept(contact(), filled(map[string]string{"message": strings.Repeat("न", MaxValue+1)}), "", time.Now(), testKey)
	if err == nil || !strings.Contains(err.Error(), "is 4001 characters; the limit is 4000") {
		t.Errorf("one letter more: %v", err)
	}
	// And what a form says of itself, as its messages put it.
	f := contact()
	f.Purpose, f.Thanks = strings.Repeat("न", 500), strings.Repeat("न", MaxThanks)
	if err := f.Validate(); err != nil {
		t.Errorf("a purpose and a thanks of 500 letters: %v", err)
	}
}

// What is read as a number and cannot be added to one is refused: a total
// with one answer of NaN in it is NaN.
func TestANumberIsOneThatCanBeAdded(t *testing.T) {
	fl := Field{Name: "n", Label: "N", Kind: Number}
	for _, bad := range []string{"NaN", "nan", "Inf", "-inf", "+Infinity", "1e999"} {
		if _, err := check(fl, bad); err == nil {
			t.Errorf("%q is taken as a number", bad)
		}
	}
	for _, good := range []string{"0", "-3", "12.50", "1e3"} {
		if v, err := check(fl, good); err != nil || v != good {
			t.Errorf("%q: %q %v", good, v, err)
		}
	}
}
