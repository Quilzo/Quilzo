// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package activitypub

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Whatever another server sends to the inbox is read or refused, and who it
// says it is from is an https address with no name or password in it.
func FuzzParseActivity(f *testing.F) {
	for _, s := range []string{
		`{"@context":"https://www.w3.org/ns/activitystreams","id":"https://a.example/1","type":"Follow","actor":"https://a.example/u","object":"https://b.example/actor"}`,
		`{"type":"Undo","actor":"https://a.example/u","object":{"id":"https://a.example/1","type":"Follow"}}`,
		`{"type":"Delete","actor":"https://u:p@a.example/u","object":[[]]}`, `{"type":" ","actor":"http://a"}`, `[]`, `{"type":"Follow","actor":{"id":1}}`,
		`{"type":"Follow","actor":"httpS://a.example/u"}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		a, err := ParseActivity(body)
		if err != nil {
			return
		}
		// The host ends at a path, a question or a fragment, and an @ after
		// that signs nobody in.
		rest, ok := strings.CutPrefix(a.Actor, "https://")
		if i := strings.IndexAny(rest, "/?#"); i >= 0 {
			rest = rest[:i]
		}
		if !ok || strings.Contains(rest, "@") || strings.ContainsAny(a.Actor, " \t\r\n\x00") {
			t.Errorf("from %q was taken", a.Actor)
		}
		_, _ = a.ObjectID(), a.ObjectType()
		if _, err := json.Marshal(Accept("https://b.example/actor", a.ID, a.Actor, time.Unix(0, 0))); err != nil {
			t.Error(err)
		}
		// Kept as a follower, it is read back as it was.
		list := NewFollowers()
		if _, err := list.Add(Follower{Actor: a.Actor, Inbox: a.Actor}); err != nil {
			return
		}
		b, err := json.Marshal(list)
		if err != nil {
			t.Fatal(err)
		}
		again := NewFollowers()
		if err := json.Unmarshal(b, again); err != nil || again.Len() != 1 || !again.Remove(a.Actor) {
			t.Errorf("%q does not come back: %v", a.Actor, err)
		}
	})
}
