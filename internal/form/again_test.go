// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package form

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A second press of the button, or a browser that asks again as no answer
// came, sends the same words from the same page: they are kept once. Other
// words, another page and another sender are others.
func TestOneSubmissionSentTwiceIsKeptOnce(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	key, now := []byte("0123456789abcdef0123456789abcdef"), time.Unix(1_800_000_000, 0)
	f := &Form{Name: "contact", Label: "Contact", Fields: []Field{{Name: "words", Label: "Words", Kind: Para}}}
	send := func(words, from string, served time.Time) error {
		s, err := Accept(f, map[string]string{"words": words, StampField: Stamp(key, f.Action(), served)}, from, now, key)
		if err != nil {
			t.Fatal(err)
		}
		return st.Put(s)
	}
	page := now.Add(-time.Minute)
	var kept, again atomic.Int32
	var all sync.WaitGroup
	for range 20 {
		all.Go(func() {
			switch err := send("hello", "a", page); {
			case err == nil:
				kept.Add(1)
			case errors.Is(err, ErrAlready):
				again.Add(1)
			default:
				t.Error(err)
			}
		})
	}
	all.Wait()
	if kept.Load() != 1 || again.Load() != 19 {
		t.Errorf("kept %d times, and %d were the same again", kept.Load(), again.Load())
	}
	for _, x := range []struct {
		words, from string
		served      time.Time
	}{{"hello again", "a", page}, {"hello", "b", page}, {"hello", "a", page.Add(time.Second)}} {
		if err := send(x.words, x.from, x.served); err != nil {
			t.Errorf("%v: %v", x, err)
		}
	}
	if l, err := st.List("contact"); err != nil || len(l) != 4 {
		t.Errorf("%d are kept, not 4: %v", len(l), err)
	}
}
