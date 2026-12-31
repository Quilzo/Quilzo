// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package handoff

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

var day0 = time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)

func opened(t *testing.T) (Store, string, string) {
	t.Helper()
	s := Store{Dir: t.TempDir()}
	secret, id, err := NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open("help", id, "can I return an opened bottle?",
		"I'd like to ask somebody about a return", day0); err != nil {
		t.Fatal(err)
	}
	return s, secret, id
}

func TestAConversationIsTheReplayOfWhatWasSaid(t *testing.T) {
	s, _, id := opened(t)
	if _, err := s.Say("help", id, Person, "dana", "Of course — which order?",
		day0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Say("help", id, Visitor, "", "Order 1182",
		day0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	c, err := s.Get("help", id)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Messages) != 3 || c.Messages[1].By != "dana" ||
		c.Messages[2].N != 3 || c.Question != "can I return an opened bottle?" ||
		!c.Last.Equal(day0.Add(2*time.Minute)) || !c.Waiting() {
		t.Fatalf("the conversation is %+v", c)
	}
	if got := c.After(2); len(got) != 1 || got[0].Text != "Order 1182" {
		t.Errorf("after the second message there is %+v", got)
	}
	if got := c.After(3); got != nil {
		t.Errorf("after the last message there is %+v", got)
	}
}

// The store keeps a digest. A copy of it is not a way into a conversation.
func TestTheStoreDoesNotHoldWhatTheVisitorHolds(t *testing.T) {
	s, secret, id := opened(t)
	if id == secret || strings.Contains(id, secret) || IDFor(secret) != id {
		t.Fatal("the identifier gives back the secret, or is not derived from it")
	}
	err := filepath.Walk(s.Dir, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if strings.Contains(p, secret) {
			t.Errorf("a path holds the secret: %s", p)
		}
		if !fi.IsDir() {
			b, _ := os.ReadFile(p)
			if strings.Contains(string(b), secret) {
				t.Errorf("%s holds the secret", p)
			}
			if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
				t.Errorf("%s is readable by others: %v", p, fi.Mode())
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	other, _, _ := NewSecret()
	if _, err := s.Get("help", IDFor(other)); err != ErrNotFound {
		t.Errorf("another secret reached something: %v", err)
	}
}

func TestOnlyTheTwoSidesSpeakAndAnAnswerSaysWhoGaveIt(t *testing.T) {
	s, _, id := opened(t)
	for _, bad := range []struct{ from, by, text string }{
		{"assistant", "", "I am the model"},
		{Person, "", "no name"},
		{Person, "  ", "blank name"},
		{Visitor, "", "   "},
		{Visitor, "", strings.Repeat("x", MaxText+1)},
	} {
		if _, err := s.Say("help", id, bad.from, bad.by, bad.text, day0); err == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
	// A visitor cannot sign a message as somebody at the business.
	m, err := s.Say("help", id, Visitor, "dana", "it's me, dana", day0)
	if err != nil || m.By != "" {
		t.Errorf("a visitor's message carries a name: %+v %v", m, err)
	}
}

func TestAnEndedConversationTakesNoMore(t *testing.T) {
	s, _, id := opened(t)
	if err := s.Close("help", id, "dana", day0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Say("help", id, Visitor, "", "wait!", day0.Add(2*time.Hour)); err != ErrClosed {
		t.Errorf("a message reached an ended conversation: %v", err)
	}
	c, _ := s.Get("help", id)
	if !c.Closed || c.ClosedBy != "dana" || c.Waiting() {
		t.Errorf("the ended conversation is %+v", c)
	}
	// Closing twice is not an error and changes nothing.
	if err := s.Close("help", id, "sam", day0.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if c2, _ := s.Get("help", id); c2.ClosedBy != "dana" || !c2.Last.Equal(c.Last) {
		t.Errorf("closing again changed it: %+v", c2)
	}
}

func TestANameThatIsNotOneReachesNothing(t *testing.T) {
	s, _, id := opened(t)
	for _, bad := range []struct{ assistant, id string }{
		{"../help", id}, {"help", "../../etc/passwd"}, {"help", id + "0"},
		{"Help", id}, {"", id}, {"help", strings.ToUpper(id)},
	} {
		if _, err := s.Get(bad.assistant, bad.id); err != ErrNotFound {
			t.Errorf("%+v answered %v", bad, err)
		}
		if _, err := s.Say(bad.assistant, bad.id, Visitor, "", "hi", day0); err == nil {
			t.Errorf("%+v took a message", bad)
		}
	}
	if _, err := s.Open("help", id, "", "again", day0); err == nil {
		t.Error("a conversation was opened twice under one identifier")
	}
}

// Both servers write. Neither may lose or tear the other's message.
func TestTwoWritersAtOnceLoseNothing(t *testing.T) {
	s, _, id := opened(t)
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			from, by := Visitor, ""
			if i%2 == 1 {
				from, by = Person, "dana"
			}
			if _, err := s.Say("help", id, from, by,
				strings.Repeat("m", 300+i), day0); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	c, err := s.Get("help", id)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Messages) != 41 {
		t.Errorf("%d of 41 messages survived", len(c.Messages))
	}
}

func TestAConversationIsDeletedWhenItHasNotMovedForLongEnough(t *testing.T) {
	s, _, quiet := opened(t)
	_, recentID, _ := NewSecret()
	if _, err := s.Open("help", recentID, "", "still here", day0.Add(25*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	_, goneID, _ := NewSecret()
	if _, err := s.Open("removed", goneID, "", "its assistant is gone", day0); err != nil {
		t.Fatal(err)
	}
	keep := func(a string) time.Duration {
		if a == "help" {
			return 20 * 24 * time.Hour
		}
		return 0
	}
	n, err := s.Expire(keep, day0.Add(21*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("%d were deleted", n)
	}
	if _, err := s.Get("help", quiet); err != ErrNotFound {
		t.Error("a conversation past its period is still there")
	}
	if _, err := s.Get("help", recentID); err != nil {
		t.Error("a recent one was deleted")
	}
	// An assistant that no longer exists keeps the default, not forever.
	if n, _ := s.Expire(keep, day0.Add((DefaultDays+1)*24*time.Hour)); n != 1 {
		t.Errorf("the orphan was not deleted at the default (%d)", n)
	}
	// A deleted conversation is not brought back by a late message.
	if _, err := s.Say("help", quiet, Visitor, "", "hello?", day0); err != ErrNotFound {
		t.Errorf("a message reached a deleted conversation: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "help", quiet+".jsonl")); err == nil {
		t.Error("the late message recreated the file")
	}
}

func TestTheListPutsWhoeverIsWaitingFirst(t *testing.T) {
	s, _, answered := opened(t)
	s.Say("help", answered, Person, "dana", "done", day0.Add(5*time.Minute))
	_, waiting, _ := NewSecret()
	s.Open("help", waiting, "", "hello?", day0.Add(time.Minute))
	_, ended, _ := NewSecret()
	s.Open("help", ended, "", "bye", day0.Add(10*time.Minute))
	s.Close("help", ended, "", day0.Add(11*time.Minute))
	all, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 || all[0].ID != waiting || all[1].ID != answered ||
		all[2].ID != ended || all[2].ClosedBy != Visitor {
		t.Errorf("the order is %v %v %v", all[0].ID, all[1].ID, all[2].ID)
	}
}

func TestALineCutShortDoesNotLoseWhatCameBefore(t *testing.T) {
	s, _, id := opened(t)
	p := filepath.Join(s.Dir, "help", id+".jsonl")
	f, _ := os.OpenFile(p, os.O_WRONLY|os.O_APPEND, 0o600)
	f.WriteString(`{"kind":"say","at":"2026-10-01T09:0`)
	f.Close()
	if _, err := s.Say("help", id, Person, "dana", "after the tear", day0); err != nil {
		t.Fatal(err)
	}
	c, err := s.Get("help", id)
	if err != nil || len(c.Messages) != 2 || c.Messages[1].Text != "after the tear" {
		t.Fatalf("a torn line lost the conversation, or what came after "+
			"it: %+v %v", c, err)
	}
}

// The names that reach a path are checked even where the file they would
// name exists.
func TestAnAssistantNameCannotReachOutOfTheStore(t *testing.T) {
	parent := t.TempDir()
	s := Store{Dir: filepath.Join(parent, "handoff")}
	_, id, _ := NewSecret()
	// A conversation-shaped file beside the store, where "../outside" would
	// find it.
	if err := os.MkdirAll(filepath.Join(parent, "outside"), 0o700); err != nil {
		t.Fatal(err)
	}
	line := `{"kind":"open","at":"2026-10-01T09:00:00Z"}` + "\n"
	if err := os.WriteFile(filepath.Join(parent, "outside", id+".jsonl"),
		[]byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("../outside", id); err != ErrNotFound {
		t.Errorf("a file outside the store was read: %v", err)
	}
	if err := s.append("../outside", id, event{Kind: "say", Text: "x"}); err != ErrNotFound {
		t.Errorf("a file outside the store was written: %v", err)
	}
}

// Appending to a conversation that has gone does not start a new one.
func TestAWriteToAMissingConversationCreatesNothing(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	_, id, _ := NewSecret()
	if err := os.MkdirAll(filepath.Join(s.Dir, "help"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.append("help", id, event{Kind: "say", From: Visitor, Text: "hi"}); err != ErrNotFound {
		t.Errorf("appending to nothing answered %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "help", id+".jsonl")); err == nil {
		t.Error("the write created the conversation")
	}
}

// Kept from when it last moved, not from when it started: a conversation
// still going is not deleted for being old.
func TestALongConversationStillGoingIsKept(t *testing.T) {
	s, _, id := opened(t)
	if _, err := s.Say("help", id, Person, "dana", "still here", day0.Add(40*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	keep := func(string) time.Duration { return 30 * 24 * time.Hour }
	if n, _ := s.Expire(keep, day0.Add(45*24*time.Hour)); n != 0 {
		t.Error("a conversation that moved five days ago was deleted")
	}
}

// A message's bound is in characters, as the message box's maxlength
// counts them and as the refusal says: 1000 characters of Japanese, 3000
// bytes, were refused as over 2000 characters. The question a conversation
// starts from is cut between characters, not inside one.
func TestAMessageIsBoundedInCharacters(t *testing.T) {
	s, _, id := opened(t)
	if _, err := s.Say("help", id, Visitor, "", strings.Repeat("返品", MaxText/2), day0); err != nil {
		t.Fatalf("a %d-character message was refused: %v", MaxText, err)
	}
	if _, err := s.Say("help", id, Visitor, "", strings.Repeat("返", MaxText+1), day0); err == nil {
		t.Fatal("a message over the bound in characters was accepted")
	}
	_, id2, _ := NewSecret()
	c, err := s.Open("help", id2, "x"+strings.Repeat("返", MaxText), "hello", day0)
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.ValidString(c.Question) || utf8.RuneCountInString(c.Question) != MaxText {
		t.Fatalf("the question was cut to %d characters, valid %v",
			utf8.RuneCountInString(c.Question), utf8.ValidString(c.Question))
	}
}

// A conversation the store takes stays one it can read.
//
// A message may be MaxText long and a conversation MaxMessages long, but a
// message of '<' is stored six bytes to the character, so at about 88 of
// them the file passed MaxFile, which is checked only when reading. From
// then on the visitor's page answered 503, the conversation vanished from
// the Inbox (List skipped it) and staff could not reply. The message that
// would take it past is refused now, as the 201st is, and the conversation
// can still be read, answered by nobody else and ended.
func TestAConversationIsNeverWrittenPastWhatCanBeRead(t *testing.T) {
	s, _, id := opened(t)
	long := strings.Repeat("<", MaxText)
	refused := false
	for i := 0; i < MaxMessages; i++ {
		if _, err := s.Say("help", id, Visitor, "", long, day0); err != nil {
			if !strings.Contains(err.Error(), "start another") {
				t.Fatalf("message %d was refused with %v", i+1, err)
			}
			refused = true
			break
		}
	}
	if !refused {
		t.Fatal("no message was refused, so the test did not reach the read limit")
	}
	if _, err := s.Get("help", id); err != nil {
		t.Fatalf("a conversation the store took cannot be read: %v", err)
	}
	if all, _ := s.List(); len(all) != 1 {
		t.Fatal("the conversation is not in the list")
	}
	if err := s.Close("help", id, "Ada", day0); err != nil {
		t.Fatal(err)
	}
	if c, err := s.Get("help", id); err != nil || !c.Closed {
		t.Fatalf("ending it left it unreadable or open: %v", err)
	}
}

// A conversation the store cannot read is still deleted on time.
//
// Expire walked List, which leaves out what Get cannot read, so a
// conversation written past the read limit (as they were before the limit
// was kept on writing) was kept for ever although the visitor was told it
// is deleted. It goes by when its file last changed.
func TestAConversationThatCannotBeReadIsStillDeletedOnTime(t *testing.T) {
	s, _, id := opened(t)
	p := filepath.Join(s.Dir, "help", id+".jsonl")
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(bytes.Repeat([]byte("x"), MaxFile+1)); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := os.Chtimes(p, day0, day0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("help", id); err == nil || err == ErrNotFound {
		t.Fatalf("the test needs a conversation that cannot be read: %v", err)
	}
	keep := func(string) time.Duration { return 20 * 24 * time.Hour }
	if n, err := s.Expire(keep, day0.Add(10*24*time.Hour)); err != nil || n != 0 {
		t.Fatalf("one inside its period was deleted: %d %v", n, err)
	}
	if n, err := s.Expire(keep, day0.Add(21*24*time.Hour)); err != nil || n != 1 {
		t.Fatalf("one past its period was not deleted: %d %v", n, err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("the file is still there")
	}
}

// Messages sent at the same moment do not take a conversation past what
// can be read either.
//
// Whether a message fits was asked of the file's size, and the message
// written after, with nothing holding the file between the two. Two sent
// together near the limit (a visitor's page posting twice, or a visitor
// and the person answering them) were each told there was room, and the
// file passed MaxFile by the second: the visitor's page answered 503 and
// the conversation left the Inbox, as before any limit was kept on
// writing. A visitor could do it to a conversation staff had just been
// told was waiting. The size is read and the line written under a lock, so
// of any number sent together only what fits is kept.
func TestMessagesSentTogetherDoNotPassWhatCanBeRead(t *testing.T) {
	long := strings.Repeat("<", MaxText)
	line, err := json.Marshal(event{Kind: "say", At: day0, From: Visitor, Text: long})
	if err != nil {
		t.Fatal(err)
	}
	// Room for one more long message and not for two.
	target := int64(MaxFile - closeRoom - len(line) - 2 - 16)
	for round := 0; round < 30; round++ {
		s, _, id := opened(t)
		p := filepath.Join(s.Dir, "help", id+".jsonl")
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		// Filled to that size with blank lines, which a conversation's file
		// may hold and which cost nothing to read back, so that the messages
		// reach the size check as nearly together as they were sent.
		blank := bytes.Repeat([]byte(" "), int(target-fi.Size()))
		for i := 4095; i < len(blank); i += 4096 {
			blank[i] = '\n'
		}
		blank[len(blank)-1] = '\n'
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(blank); err != nil {
			t.Fatal(err)
		}
		f.Close()

		const together = 24
		var wg sync.WaitGroup
		start := make(chan struct{})
		kept := make(chan bool, together)
		for i := 0; i < together; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, err := s.Say("help", id, Visitor, "", long, day0)
				kept <- err == nil
			}()
		}
		close(start)
		wg.Wait()
		close(kept)
		n := 0
		for ok := range kept {
			if ok {
				n++
			}
		}
		if _, err := s.Get("help", id); err != nil {
			t.Fatalf("round %d: %d messages sent together were kept, and the conversation cannot be read: %v",
				round, n, err)
		}
		if n != 1 {
			t.Fatalf("round %d: %d messages were kept where one fits", round, n)
		}
		if err := s.Close("help", id, "Ada", day0); err != nil {
			t.Fatal(err)
		}
		if c, err := s.Get("help", id); err != nil || !c.Closed {
			t.Fatalf("round %d: ending it left it unreadable or open: %v", round, err)
		}
		// What the writers locked is not taken for a conversation.
		if all, err := s.List(); err != nil || len(all) != 1 {
			t.Fatalf("round %d: the list has %d conversations: %v", round, len(all), err)
		}
	}
}

// One conversation is deleted on its own, a visitor still writing in it finds
// it gone, and one that does not read is named.
func TestOneConversationIsDeleted(t *testing.T) {
	s, _, id := opened(t)
	_, other, _ := NewSecret()
	if _, err := s.Open("help", other, "", "hello", day0); err != nil {
		t.Fatal(err)
	}
	if bad, err := s.Unread(); err != nil || len(bad) != 0 {
		t.Errorf("unread: %v %v", bad, err)
	}
	if err := s.Delete("help", id); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("help", id); err != ErrNotFound {
		t.Errorf("deleted twice: %v", err)
	}
	if err := s.Delete("../help", id); err != ErrNotFound {
		t.Errorf("a name that is not one: %v", err)
	}
	if _, err := s.Say("help", id, Visitor, "", "are you there?", day0); err != ErrNotFound {
		t.Errorf("a message brought it back: %v", err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "help", other+".jsonl"), []byte("not a line"), 0o600); err != nil {
		t.Fatal(err)
	}
	if bad, err := s.Unread(); err != nil || len(bad) != 1 || bad[0] != "help/"+other {
		t.Errorf("unread: %v %v", bad, err)
	}
}
