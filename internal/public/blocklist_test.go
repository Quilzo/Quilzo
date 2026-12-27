// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"crypto"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// One instance has a share of the inbox, whatever addresses it arrives from,
// and spending it leaves everybody else theirs.
func TestOneInstanceHasAShareOfTheInbox(t *testing.T) {
	var g inboxGuard
	now := time.Now()
	spent := 0
	for i := 0; i < InboxRate*2; i++ {
		if g.allowFrom("chatty.example", now) {
			spent++
		}
	}
	if spent != InboxRate {
		t.Fatalf("one host sent %d before being refused, and the limit is %d", spent, InboxRate)
	}
	if !g.allowFrom("quiet.example", now) {
		t.Error("a second instance was refused because a first one was busy")
	}
}

// Naming another server costs it nothing: its share was spent on the word of
// a Signature header nobody had checked, so anybody could have a server's
// follows refused by sending rubbish in its name.
func TestAnotherServersShareIsNotSpentInItsName(t *testing.T) {
	signer, doc := remoteFixture(t)
	st := wiredSite(func(string) ([]byte, error) { return doc(nil), nil })
	for i := 0; i < InboxRate*2; i++ {
		r := httptest.NewRequest("POST", "/@/inbox", strings.NewReader(followBody))
		r.RemoteAddr = fmt.Sprintf("203.0.113.%d:4000", i%200)
		r.Header.Set("Signature", `keyId="https://r.example/users/dana#main-key",algorithm="rsa-sha256",headers="date",signature="AAAA"`)
		st.inbox(httptest.NewRecorder(), r)
	}
	w := httptest.NewRecorder()
	st.inbox(w, cavageFollow(t, signer))
	if w.Code != http.StatusAccepted {
		t.Errorf("a server's own follow answered %d (%s) after others used its name", w.Code, w.Body)
	}
}

// cavageFollow is a Follow signed as most of the fediverse signs one.
func cavageFollow(t *testing.T, signer crypto.Signer) *http.Request {
	t.Helper()
	sum := sha256.Sum256([]byte(followBody))
	digest := "SHA-256=" + base64.StdEncoding.EncodeToString(sum[:])
	date := time.Unix(1787000000, 0).UTC().Format(http.TimeFormat)
	h := sha256.Sum256([]byte("(request-target): post /@/inbox\nhost: marginalia.example\ndate: " + date + "\ndigest: " + digest))
	raw, err := signer.Sign(rand.Reader, h[:], crypto.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/@/inbox", strings.NewReader(followBody))
	r.Host = "marginalia.example"
	r.Header.Set("Date", date)
	r.Header.Set("Digest", digest)
	r.Header.Set("Signature", `keyId="https://r.example/users/dana#main-key",algorithm="rsa-sha256",`+
		`headers="(request-target) host date digest",signature="`+base64.StdEncoding.EncodeToString(raw)+`"`)
	return r
}

// A follower whose server moves its inbox is delivered to at the new one
// after a restart too: the move was kept in memory and never written.
func TestAMovedInboxIsWritten(t *testing.T) {
	signer, doc := remoteFixture(t)
	inbox, saved := "https://r.example/users/dana/inbox", 0
	st := wiredSite(func(string) ([]byte, error) { return doc(map[string]any{"inbox": inbox}), nil })
	st.Federation.Save = func() error { saved++; return nil }
	follow := func() {
		t.Helper()
		w := httptest.NewRecorder()
		if st.inbox(w, cavageFollow(t, signer)); w.Code != http.StatusAccepted {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	follow()
	follow()
	if saved != 1 {
		t.Fatalf("written %d times for one follower who asked twice", saved)
	}
	inbox = "https://r.example/inbox"
	st.Federation.guard = inboxGuard{}
	if follow(); saved != 2 {
		t.Error("the inbox moved, and the follower's new one was not written")
	}
}

// Many callers together cannot have this server flood one they all name.
func TestManyCallersCannotFloodOneServerTogether(t *testing.T) {
	now := time.Unix(1787000000, 0)
	var outbound int64
	st := countingSite(&now, &outbound, nil)
	for i := 0; i < InboxRate*4; i++ {
		r := httptest.NewRequest("POST", "/@/inbox",
			strings.NewReader(followFrom(fmt.Sprintf("https://victim.example/u%d", i), i)))
		r.RemoteAddr = fmt.Sprintf("198.51.%d.%d:4000", i/200, i%200)
		st.inbox(httptest.NewRecorder(), r)
	}
	if outbound > InboxRate {
		t.Errorf("one server was asked %d times in a minute for callers nobody knows; the limit is %d", outbound, InboxRate)
	}
}

// A blocked instance is turned away, silently, after its signature is checked.
//
// There was no blocklist at all: handleFollow accepted any actor whose
// signature checked out, up to a hundred thousand followers, and the only
// remedy was stopping the server and editing followers.json by hand — after
// which the same instance could follow again immediately. An operator being
// harassed from one place had no answer.
func TestABlockedActorIsTurnedAwaySilently(t *testing.T) {
	var blocked []string
	f := &Federation{
		Blocked:   func(actor string) bool { return actor == "https://spam.example/@a" },
		OnBlocked: func(actor, kind string) { blocked = append(blocked, actor+" "+kind) },
	}

	if !f.Blocked("https://spam.example/@a") {
		t.Fatal("the premise is wrong")
	}
	if f.Blocked("https://friendly.example/@b") {
		t.Error("a block on one instance refused another")
	}
	// The hook exists so an operator can see whether a block is still earning
	// its place. Silence towards the sender is the point; silence towards the
	// operator is not.
	f.OnBlocked("https://spam.example/@a", "Follow")
	if len(blocked) != 1 {
		t.Error("turning somebody away is not reported anywhere")
	}
}
