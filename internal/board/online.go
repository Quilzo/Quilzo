// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package board

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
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
	dir, ok := s.threadDir(p.Board, p.Thread)
	if !ok || !reID.MatchString(p.ID) {
		return false, errors.New("a post needs a board and a number")
	}
	at, err := s.keptAt(dir, p.ID)
	if err != nil {
		return false, err
	}
	if at != "" {
		var had Post
		b, err := atomicfile.Read(at)
		if err != nil {
			return false, err
		}
		// One that cannot be read is put right by what is there.
		if json.Unmarshal(b, &had) == nil && had.ID == p.ID {
			if had.OnlineMark() == p.OnlineMark() && had.Name == p.Name {
				return false, nil
			}
			p.Created = had.Created
		}
	}
	if err := s.write(p); err != nil {
		return false, err
	}
	if at != "" && filepath.Dir(at) != dir {
		return true, os.Remove(at)
	}
	return true, nil
}

// keptAt is the file of a post of a board, which is under dir unless it was
// moved to another page, and "" where it is not kept. Only the names of files
// are read: a look may bring hundreds of posts to a board of thousands.
func (s *Store) keptAt(dir, id string) (string, error) {
	all, err := os.ReadDir(filepath.Dir(dir))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	dirs := []string{dir}
	for _, e := range all {
		if at := filepath.Join(filepath.Dir(dir), e.Name()); e.IsDir() && at != dir {
			dirs = append(dirs, at)
		}
	}
	for _, d := range dirs {
		at := filepath.Join(d, id+".json")
		if _, err := os.Stat(at); err == nil {
			return at, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	return "", nil
}

// everyDir is what one thread's folder held when it was read.
type everyDir struct {
	mod   time.Time
	posts []Post
	bad   []string
}

// sureAfter is how old a folder's last change has to be before what was read of
// it is good for the next time: two changes within one tick of the disk's clock
// leave it saying the same.
const sureAfter = 2 * time.Second

// Every is every post of every board, and the numbers of those that cannot be
// read. A folder that did not change since the last time is not read again, for
// this is asked with each look at what is online.
func (s *Store) Every() (posts []Post, unread []string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, now := map[string]everyDir{}, time.Now()
	folder := func(at string) []os.DirEntry {
		list, ferr := os.ReadDir(at)
		if ferr != nil && !errors.Is(ferr, os.ErrNotExist) {
			err = errors.Join(err, ferr)
		}
		return list
	}
	for _, b := range folder(s.Dir) {
		if !b.IsDir() || !reName.MatchString(b.Name()) {
			continue
		}
		for _, t := range folder(filepath.Join(s.Dir, b.Name())) {
			dir := filepath.Join(s.Dir, b.Name(), t.Name())
			fi, serr := os.Stat(dir)
			if serr != nil || !fi.IsDir() {
				continue // gone since it was listed
			}
			had, known := s.every[dir]
			if !known || !had.mod.Equal(fi.ModTime()) || now.Sub(had.mod) < sureAfter {
				had = everyDir{mod: fi.ModTime()}
				var damaged []string
				var rerr error
				had.posts, damaged, rerr = s.readDir(dir)
				had.bad, err = idsOf(damaged), errors.Join(err, rerr)
			}
			if now.Sub(had.mod) >= sureAfter {
				next[dir] = had
			}
			posts, unread = append(posts, had.posts...), append(unread, had.bad...)
		}
	}
	s.every = next
	return posts, unread, err
}
