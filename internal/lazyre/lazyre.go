// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package lazyre is regular expressions that are compiled when they are first
// used.
//
// A package's expressions used to be compiled as the program started, all of
// them and every time, whatever it was started for: some 450, a twentieth of
// a second on a computer and several times that as WebAssembly, before a visitor
// was answered. Few are used by any one page or command.
//
// One that does not compile would now be found by whoever first needs it, so
// each is kept in a list, and a test compiles them all (Check).
package lazyre

import (
	"fmt"
	"regexp"
	"sync"
)

// Regexp is a regular expression compiled when it is first used. Its methods
// are regexp.Regexp's, and it is safe to use from several goroutines at once.
type Regexp struct {
	src  string
	once sync.Once
	re   *regexp.Regexp
}

var all []*Regexp

// New is the expression src, for a package's variable: it is kept for as long
// as the program runs.
func New(src string) *Regexp {
	r := &Regexp{src: src}
	all = append(all, r)
	return r
}

// Check compiles every expression made so far, and says which do not.
func Check() (n int, err error) {
	for _, r := range all {
		if _, cerr := regexp.Compile(r.src); cerr != nil {
			return len(all), fmt.Errorf("%q: %w", r.src, cerr)
		}
	}
	return len(all), nil
}

// Std is the expression itself, for what takes a regexp.Regexp.
func (r *Regexp) Std() *regexp.Regexp {
	r.once.Do(func() { r.re = regexp.MustCompile(r.src) })
	return r.re
}

func (r *Regexp) String() string                       { return r.src }
func (r *Regexp) Match(b []byte) bool                  { return r.Std().Match(b) }
func (r *Regexp) MatchString(s string) bool            { return r.Std().MatchString(s) }
func (r *Regexp) Find(b []byte) []byte                 { return r.Std().Find(b) }
func (r *Regexp) FindIndex(b []byte) []int             { return r.Std().FindIndex(b) }
func (r *Regexp) FindString(s string) string           { return r.Std().FindString(s) }
func (r *Regexp) FindStringIndex(s string) []int       { return r.Std().FindStringIndex(s) }
func (r *Regexp) FindSubmatch(b []byte) [][]byte       { return r.Std().FindSubmatch(b) }
func (r *Regexp) FindStringSubmatch(s string) []string { return r.Std().FindStringSubmatch(s) }
func (r *Regexp) FindStringSubmatchIndex(s string) []int {
	return r.Std().FindStringSubmatchIndex(s)
}
func (r *Regexp) FindSubmatchIndex(b []byte) []int           { return r.Std().FindSubmatchIndex(b) }
func (r *Regexp) FindAll(b []byte, n int) [][]byte           { return r.Std().FindAll(b, n) }
func (r *Regexp) FindAllIndex(b []byte, n int) [][]int       { return r.Std().FindAllIndex(b, n) }
func (r *Regexp) FindAllString(s string, n int) []string     { return r.Std().FindAllString(s, n) }
func (r *Regexp) FindAllStringIndex(s string, n int) [][]int { return r.Std().FindAllStringIndex(s, n) }
func (r *Regexp) FindAllSubmatch(b []byte, n int) [][][]byte { return r.Std().FindAllSubmatch(b, n) }
func (r *Regexp) FindAllSubmatchIndex(b []byte, n int) [][]int {
	return r.Std().FindAllSubmatchIndex(b, n)
}
func (r *Regexp) FindAllStringSubmatch(s string, n int) [][]string {
	return r.Std().FindAllStringSubmatch(s, n)
}
func (r *Regexp) FindAllStringSubmatchIndex(s string, n int) [][]int {
	return r.Std().FindAllStringSubmatchIndex(s, n)
}
func (r *Regexp) ReplaceAll(b, with []byte) []byte       { return r.Std().ReplaceAll(b, with) }
func (r *Regexp) ReplaceAllString(s, with string) string { return r.Std().ReplaceAllString(s, with) }
func (r *Regexp) ReplaceAllLiteralString(s, w string) string {
	return r.Std().ReplaceAllLiteralString(s, w)
}
func (r *Regexp) ReplaceAllFunc(b []byte, f func([]byte) []byte) []byte {
	return r.Std().ReplaceAllFunc(b, f)
}
func (r *Regexp) ReplaceAllStringFunc(s string, f func(string) string) string {
	return r.Std().ReplaceAllStringFunc(s, f)
}
func (r *Regexp) Split(s string, n int) []string { return r.Std().Split(s, n) }
func (r *Regexp) SubexpIndex(name string) int    { return r.Std().SubexpIndex(name) }
func (r *Regexp) SubexpNames() []string          { return r.Std().SubexpNames() }
func (r *Regexp) NumSubexp() int                 { return r.Std().NumSubexp() }
