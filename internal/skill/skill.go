// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package skill is how a kind of work is done, written down: a folder with
// a SKILL.md in it, which says in a line when it is for and below that how
// to go about it.
//
// It is the open format other agents read (agentskills.io), so a skill
// somebody has already works here, and one written here works elsewhere.
//
// # What a skill is not
//
// A skill is advice. It says how, and what may be done is the declaration's
// and the gate's: a skill that says "email the customer" gives nobody the
// means to. One that lists the tools it wants (allowed-tools) is showing its
// owner what it was written for, and is given none of them. So a skill from
// a stranger can waste a turn and cannot widen one.
//
// That it can waste a turn, or steer one, is why it is read before it is
// used (Look), is kept by the hash of all it holds, and is off again when
// that changes (Store).
package skill

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/yamlite"
)

// File is the file a skill is.
const File = "SKILL.md"

// The format's own bounds on a name and a description, and this package's
// on the rest. A body is read by a model whole, and paid for each time.
const (
	MaxName        = 64
	MaxDescription = 1024
	MaxBody        = 32 << 10
	MaxFiles       = 64
	MaxFile        = 256 << 10
	MaxFolder      = 2 << 20
	maxPath        = 200
)

var reName = lazyre.New(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ValidName reports whether a skill can be called that.
func ValidName(s string) bool { return len(s) <= MaxName && reName.MatchString(s) }

// Skill is one skill, read.
type Skill struct {
	Name string `json:"name"`
	// Description is what it does and when it is for: all a model is told
	// of it until it asks for the rest.
	Description   string            `json:"description"`
	License       string            `json:"license,omitempty"`
	Compatibility string            `json:"compatibility,omitempty"`
	Meta          map[string]string `json:"meta,omitempty"`
	// Wants are the tools it was written for, as it names them. It is given
	// none of them for asking.
	Wants []string `json:"wants,omitempty"`
	// Body is how the work is done.
	Body string `json:"body"`
	// Beside are the other files in its folder, by path.
	Beside []string `json:"beside,omitempty"`
}

// Folder is a skill's files by path, SKILL.md among them.
type Folder map[string][]byte

// Digest is the fingerprint of everything in the folder: a skill that is
// not what was read has another.
func (f Folder) Digest() string {
	h := sha256.New()
	for _, name := range f.paths() {
		sum := sha256.Sum256(f[name])
		fmt.Fprintf(h, "%d:%s %x\n", len(name), name, sum)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func (f Folder) paths() []string {
	names := make([]string, 0, len(f))
	for name := range f {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// check holds a folder to its bounds and its paths to the folder.
func (f Folder) check() error {
	if _, ok := f[File]; !ok {
		return fmt.Errorf("there is no %s in it, which is the file a skill is", File)
	}
	if len(f) > MaxFiles {
		return fmt.Errorf("it holds %d files, and a skill is at most %d", len(f), MaxFiles)
	}
	total := 0
	for name, b := range f {
		if !validPath(name) {
			return fmt.Errorf("%q is not a file inside the skill's own folder", plaintext.Clip(name, 80, "…"))
		}
		if len(b) > MaxFile {
			return fmt.Errorf("%s is %d KB, and a file in a skill is at most %d", name, len(b)>>10, MaxFile>>10)
		}
		total += len(b)
	}
	if total > MaxFolder {
		return fmt.Errorf("it is %d KB in all, and a skill is at most %d", total>>10, MaxFolder>>10)
	}
	return nil
}

func validPath(p string) bool {
	return p != "" && len(p) <= maxPath && utf8.ValidString(p) && p == path.Clean(p) && !path.IsAbs(p) &&
		p != ".." && !strings.HasPrefix(p, "../") && !strings.ContainsAny(p, "\\:") &&
		!strings.ContainsFunc(p, func(r rune) bool { return r < ' ' || r == 0x7f })
}

// Read reads a folder's skill.
func Read(f Folder) (*Skill, error) {
	if err := f.check(); err != nil {
		return nil, err
	}
	s, err := Parse(f[File])
	if err != nil {
		return nil, err
	}
	for _, name := range f.paths() {
		if name != File {
			s.Beside = append(s.Beside, name)
		}
	}
	return s, nil
}

// Parse reads a SKILL.md.
func Parse(b []byte) (*Skill, error) {
	if !utf8.Valid(b) {
		return nil, fmt.Errorf("%s is not text", File)
	}
	text := strings.TrimPrefix(strings.ReplaceAll(string(b), "\r\n", "\n"), "\ufeff")
	head, body, ok := front(text)
	if !ok {
		return nil, fmt.Errorf("%s starts with its name and description between two lines of ---, and this one does not", File)
	}
	v, err := yamlite.Parse([]byte(head))
	if err != nil {
		return nil, fmt.Errorf("the top of %s cannot be read: %w", File, err)
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("the top of %s is not a list of names and values", File)
	}
	s := &Skill{Name: text1(m["name"]), Description: text1(m["description"]), License: text1(m["license"]),
		Compatibility: text1(m["compatibility"]), Body: strings.TrimSpace(body)}
	if meta, ok := m["metadata"].(map[string]any); ok {
		for k, v := range meta {
			if t := text1(v); t != "" && len(k) <= 64 && len(t) <= 500 && len(s.Meta) < 32 {
				if s.Meta == nil {
					s.Meta = map[string]string{}
				}
				s.Meta[k] = t
			}
		}
	}
	s.Wants = wants(m["allowed-tools"])
	switch {
	case !ValidName(s.Name):
		return nil, fmt.Errorf("a skill's name is small letters, digits and single hyphens, at most %d, such as weekly-report; this one is %q",
			MaxName, plaintext.Clip(s.Name, 80, "…"))
	case s.Description == "":
		return nil, errors.New("it has no description, which is how it is known when to use it")
	case utf8.RuneCountInString(s.Description) > MaxDescription:
		return nil, fmt.Errorf("its description is %d characters, and at most %d are read every time",
			utf8.RuneCountInString(s.Description), MaxDescription)
	case s.Body == "":
		return nil, errors.New("it says when it is for and nothing about how: write that under the second ---")
	case len(s.Body) > MaxBody:
		return nil, fmt.Errorf("it is %d KB of instructions, and at most %d are read: put the detail in files beside it", len(s.Body)>>10, MaxBody>>10)
	}
	return s, nil
}

// front splits a file at the lines of --- round its head.
func front(text string) (head, body string, ok bool) {
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return "", "", false
	}
	for at := 0; at <= len(rest); {
		line, _, more := strings.Cut(rest[at:], "\n")
		if strings.TrimRight(line, " \t") == "---" {
			if !more {
				return rest[:at], "", true
			}
			return rest[:at], rest[at+len(line)+1:], true
		}
		if !more {
			break
		}
		at += len(line) + 1
	}
	return "", "", false
}

// text1 is a value as one line of text.
func text1(v any) string {
	switch t := v.(type) {
	case string:
		return strings.Join(strings.Fields(t), " ")
	case float64, bool:
		return fmt.Sprint(t)
	}
	return ""
}

// wants is allowed-tools: words with spaces or commas between them, or a
// list. "Bash(git add:*) Read" is two of them.
func wants(v any) []string {
	var parts []string
	switch t := v.(type) {
	case string:
		depth, from := 0, 0
		for i, r := range t {
			switch {
			case r == '(':
				depth++
			case r == ')' && depth > 0:
				depth--
			case depth == 0 && (r == ' ' || r == ',' || r == '\n' || r == '\t'):
				parts = append(parts, t[from:i])
				from = i + 1
			}
		}
		parts = append(parts, t[from:])
	case []any:
		for _, x := range t {
			parts = append(parts, text1(x))
		}
	}
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" && len(out) < 40 && !slices.Contains(out, p) {
			out = append(out, plaintext.Clip(p, 80, "…"))
		}
	}
	return out
}

// Write is a skill as its file.
func (s Skill) Write() ([]byte, error) {
	head := map[string]any{"name": s.Name, "description": s.Description}
	if s.License != "" {
		head["license"] = s.License
	}
	if s.Compatibility != "" {
		head["compatibility"] = s.Compatibility
	}
	if len(s.Meta) > 0 {
		meta := map[string]any{}
		for k, v := range s.Meta {
			meta[k] = v
		}
		head["metadata"] = meta
	}
	b, err := yamlite.Marshal(head)
	if err != nil {
		return nil, err
	}
	out := []byte("---\n" + strings.TrimSpace(string(b)) + "\n---\n\n" + strings.TrimSpace(s.Body) + "\n")
	if _, err := Parse(out); err != nil {
		return nil, err
	}
	return out, nil
}
