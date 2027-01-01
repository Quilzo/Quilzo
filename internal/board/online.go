// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package board

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A board of a web app that is online is kept there, where its members write
// while this computer is off (internal/letterbox), and here is a copy of it.

// The fields of a post as it is kept there.
const (
	OnlinePage = "page"
	OnlineBody = "body"
)

// Online is a post as it is kept there, beside its number, its author's, and
// whether it waits.
type Online struct {
	Say map[string]string `json:"say"`
	// Open says that everybody reads it, as every post on every board.
	Open map[string][]string `json:"open"`
	// By is what its author was called when they wrote it.
	By string `json:"by"`
	// Up is when it was last changed, in milliseconds.
	Up int64 `json:"up"`
}

// Online is the post as it is to be kept there.
func (p Post) Online() Online {
	up := p.Created
	if !p.Edited.IsZero() {
		up = p.Edited
	}
	both := []string{OnlinePage, OnlineBody}
	return Online{Say: map[string]string{OnlinePage: p.Thread, OnlineBody: p.Body}, Open: map[string][]string{"visitor": both, "member": both},
		By: p.Name, Up: up.UnixMilli()}
}

// FromOnline is the post that is kept there as v.
func FromOnline(board, id, author string, at int64, held bool, v Online) Post {
	p := Post{ID: id, Board: board, Thread: v.Say[OnlinePage], Author: author, Name: v.By, Body: v.Say[OnlineBody],
		Created: time.UnixMilli(at).UTC(), State: Visible}
	if held {
		p.State = Held
	}
	// The letterbox numbers a new one by the time it came, which may be a
	// moment after the time it writes beside it.
	if up := time.UnixMilli(v.Up).UTC(); up.After(p.Created) {
		p.Edited = up
	}
	return p
}

// OnlineMark is what a post says that goes up, in a word: another one than when
// it was last the same there and here is a change made here.
func (p Post) OnlineMark() string {
	sum := sha256.Sum256([]byte(strings.Join([]string{p.Board, p.Thread, p.Author, p.Body, p.State}, "\x00")))
	return hex.EncodeToString(sum[:])[:16]
}

// Bring keeps a post as it is there, and answers whether that is anything new
// here. It is cleaned once more as any post is, since it is shown on the same
// pages, and how many a thread has is not asked: there is where it was.
func (s *Store) Bring(p Post) (bool, error) {
	clean, err := CleanBody(p.Body, MaxLength)
	switch {
	case err != nil:
		return false, err
	case p.Thread == "" || p.Author == "":
		return false, errors.New("a post needs a thread and an author")
	case p.State != Visible && p.State != Held:
		return false, fmt.Errorf("%q is not something a post is", p.State)
	}
	p.Body = clean
	done, err := s.hold()
	if err != nil {
		return false, err
	}
	defer done()
	at, had, err := s.find(p.ID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return false, err
	}
	if at != "" && had.OnlineMark() == p.OnlineMark() && had.Name == p.Name {
		return false, nil
	}
	if at != "" {
		p.Created = had.Created
	}
	if err := s.write(p); err != nil {
		return false, err
	}
	if dir, _ := s.threadDir(p.Board, p.Thread); at != "" && filepath.Dir(at) != dir {
		err = os.Remove(at)
	} else {
		err = nil
	}
	return true, err
}
