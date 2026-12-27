// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package chatact

import (
	"os/signal"
	"syscall"
	"testing"
	"time"
)

// A claim is there whole or not at all, and is made once.
//
// It was made in place: where the disk was full it stayed as an empty file,
// which is neither pending nor being worked on, and the visitor waited for
// good.
func TestAClaimThatCannotBeWrittenIsNotHalfThere(t *testing.T) {
	q := Queue{Dir: t.TempDir()}
	now := time.Date(2026, 11, 13, 9, 0, 0, 0, time.UTC)
	id, err := NewID()
	if err != nil {
		t.Fatal(err)
	}
	if err := q.Put(Request{ID: id, Chatbot: "help", Action: "booking", At: now}); err != nil {
		t.Fatal(err)
	}
	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		t.Skip(err)
	}
	signal.Ignore(syscall.SIGXFSZ)
	defer signal.Reset(syscall.SIGXFSZ)
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 0, Max: old.Max}); err != nil {
		t.Skip(err)
	}
	mine, err := q.Claim(id, now)
	if rerr := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old); rerr != nil {
		t.Fatal(rerr)
	}
	if mine || err == nil {
		t.Fatalf("a claim nothing could be written of: %v, %v", mine, err)
	}
	if p, err := q.Pending(); err != nil || len(p) != 1 {
		t.Fatalf("the request is no longer waiting: %+v, %v", p, err)
	}
	if mine, err := q.Claim(id, now); !mine || err != nil {
		t.Fatalf("it could not be taken afterwards: %v, %v", mine, err)
	}
	if mine, err := q.Claim(id, now); mine || err != nil {
		t.Fatalf("it was taken twice: %v, %v", mine, err)
	}
}
