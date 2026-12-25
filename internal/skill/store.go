// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package skill

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// When a skill is used.
const (
	// Off is not at all.
	Off = "off"
	// Asked is when a person names it.
	Asked = "asked"
	// On is also when the agent sees that it fits.
	On = "on"
)

// MaxOn is how many the agent chooses between. Choosing is right nine times
// in ten with twenty and gets worse from thirty (arXiv 2601.04748), so the
// twenty-first waits for another to be turned down. One that is used when it
// is named takes no choosing, and there may be any number of those.
const MaxOn = 20

// maxSkills bounds how many are kept.
const maxSkills = 200

//go:embed builtin
var builtin embed.FS

// Store is the skills of one site: a folder for each, and beside them what
// was decided about it.
type Store struct {
	// Dir holds a folder for each skill, and State is the file of what was
	// decided.
	Dir, State string
}

// decided is what was decided about one skill.
type decided struct {
	When string `json:"when"`
	// Digest is the skill as it was read when it was turned on. One that
	// has another is not that skill.
	Digest string    `json:"digest,omitempty"`
	By     string    `json:"by,omitempty"`
	At     time.Time `json:"at,omitzero"`
	// From is where it was brought from.
	From string `json:"from,omitempty"`
}

type state struct {
	Skills map[string]decided `json:"skills"`
}

// Held is a skill the site has.
type Held struct {
	Skill
	When    string `json:"when"`
	Digest  string `json:"digest"`
	BuiltIn bool   `json:"built_in,omitempty"`
	// Changed says it was turned on and is not what it was then, so it is
	// off until somebody has read it again.
	Changed bool      `json:"changed,omitempty"`
	By      string    `json:"by,omitempty"`
	At      time.Time `json:"at,omitzero"`
	From    string    `json:"from,omitempty"`
	// Broken is why it cannot be read.
	Broken string    `json:"broken,omitempty"`
	Found  []Finding `json:"found,omitempty"`
}

// ErrNone says there is no such skill.
var ErrNone = errors.New("there is no such skill")

// decisions is what was decided so far.
func (s Store) decisions() (state, error) {
	var st state
	b, err := atomicfile.Read(s.State)
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return st, fmt.Errorf("%s cannot be read, so no skill is on: %w", filepath.Base(s.State), err)
	}
	return st, nil
}

func (s Store) decide(change func(*state) error) error {
	return atomicfile.Update(s.State, func(st *state) error {
		if st.Skills == nil {
			st.Skills = map[string]decided{}
		}
		return change(st)
	})
}

// Folder is a skill's files: the site's own of that name, or the built-in.
func (s Store) Folder(name string) (f Folder, own bool, err error) {
	if !ValidName(name) {
		return nil, false, ErrNone
	}
	dir := filepath.Join(s.Dir, name)
	if _, err := os.Lstat(dir); err == nil {
		f, err := ReadDir(dir)
		return f, true, err
	}
	sub, err := fs.Sub(builtin, path.Join("builtin", name))
	if err != nil {
		return nil, false, ErrNone
	}
	if f, err = read(sub); err != nil {
		return nil, false, ErrNone
	}
	return f, false, nil
}

// ReadDir reads a skill's folder. What is not a plain file in it is
// refused rather than followed: a link in a skill somebody sent would put
// whatever it points at on this machine into what an agent reads.
func ReadDir(dir string) (Folder, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return read(root.FS())
}

func read(from fs.FS) (Folder, error) {
	f, total := Folder{}, int64(0)
	err := fs.WalkDir(from, ".", func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case p != "." && skipped(p):
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		case d.IsDir():
			return nil
		case !d.Type().IsRegular():
			return fmt.Errorf("%s in it is a link or a device, and only plain files are read", p)
		case len(f) >= MaxFiles:
			return fmt.Errorf("it holds more than %d files", MaxFiles)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if total += info.Size(); info.Size() > MaxFile || total > MaxFolder {
			return fmt.Errorf("it is too large: a file in a skill is at most %d KB and all of it %d", MaxFile>>10, MaxFolder>>10)
		}
		b, err := fs.ReadFile(from, p)
		if err != nil {
			return err
		}
		f[p] = b
		return nil
	})
	if err != nil {
		return nil, err
	}
	return f, f.check()
}

// skipped are files of the machine a folder was on, not of the skill.
func skipped(p string) bool {
	base := path.Base(p)
	return base == ".git" || base == ".DS_Store" || base == "__MACOSX" || base == "node_modules" || base == "__pycache__" || base == "Thumbs.db"
}

// names are the skills there are, the site's own and the built-in.
func (s Store) names() (out []string, err error) {
	own, err := os.ReadDir(s.Dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	with, err := builtin.ReadDir("builtin")
	if err != nil {
		return nil, err
	}
	for _, e := range slices.Concat(own, with) {
		if e.IsDir() && ValidName(e.Name()) && !slices.Contains(out, e.Name()) {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out, nil
}

// List is every skill the site has, by name.
func (s Store) List() ([]Held, error) {
	names, err := s.names()
	if err != nil {
		return nil, err
	}
	st, err := s.decisions()
	if err != nil {
		return nil, err
	}
	out := make([]Held, 0, len(names))
	for _, name := range names {
		out = append(out, s.held(name, st))
	}
	return out, nil
}

// Get is one skill.
func (s Store) Get(name string) (Held, error) {
	st, err := s.decisions()
	if err != nil {
		return Held{}, err
	}
	if _, _, err := s.Folder(name); errors.Is(err, ErrNone) {
		return Held{}, err
	}
	return s.held(name, st), nil
}

func (s Store) held(name string, st state) Held {
	h := Held{Skill: Skill{Name: name}, When: Off}
	f, own, err := s.Folder(name)
	h.BuiltIn = !own
	d, known := st.Skills[name]
	h.By, h.At, h.From = d.By, d.At, d.From
	if err != nil {
		h.Broken = err.Error()
		return h
	}
	h.Digest = f.Digest()
	read, err := Read(f)
	if err != nil {
		h.Broken = err.Error()
		return h
	}
	if read.Name != name {
		h.Broken = fmt.Sprintf("it is in a folder called %s and calls itself %s", name, read.Name)
		return h
	}
	h.Skill, h.Found = *read, Look(f)
	switch {
	case !own && !known:
		// Written with this program and read with it.
		h.When = On
	case !own:
		h.When = d.When
	case d.When == Asked || d.When == On:
		if h.Changed = d.Digest != h.Digest; !h.Changed {
			h.When = d.When
		}
	}
	return h
}

// Put keeps a skill, off until somebody turns it on. One of the same name
// is replaced.
func (s Store) Put(f Folder, by, from string, now time.Time) (Held, error) {
	sk, err := Read(f)
	if err != nil {
		return Held{}, err
	}
	have, err := s.List()
	if err != nil {
		return Held{}, err
	}
	if len(have) >= maxSkills && !slices.ContainsFunc(have, func(h Held) bool { return h.Name == sk.Name }) {
		return Held{}, fmt.Errorf("there are %d skills here, which is as many as are kept: remove one first", len(have))
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return Held{}, err
	}
	// Written whole beside its place and then put there, so a folder that
	// was only half written is never one that is read.
	tmp, err := os.MkdirTemp(s.Dir, ".new-")
	if err != nil {
		return Held{}, err
	}
	defer os.RemoveAll(tmp)
	for name, b := range f {
		at := filepath.Join(tmp, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
			return Held{}, err
		}
		if err := os.WriteFile(at, b, 0o600); err != nil {
			return Held{}, err
		}
	}
	err = s.decide(func(st *state) error {
		at := filepath.Join(s.Dir, sk.Name)
		if err := os.RemoveAll(at); err != nil {
			return err
		}
		if err := os.Rename(tmp, at); err != nil {
			return err
		}
		st.Skills[sk.Name] = decided{When: Off, By: by, At: now, From: plaintext.Clip(from, 300, "…")}
		return nil
	})
	if err != nil {
		return Held{}, err
	}
	return s.Get(sk.Name)
}

// Set says when a skill is used. digest is the skill as whoever decides it
// read it: when it is not that any more, nothing is turned on.
func (s Store) Set(name, when, digest, by string, now time.Time) error {
	if when != Off && when != Asked && when != On {
		return fmt.Errorf("a skill is %s, %s or %s, not %q", On, Asked, Off, plaintext.Clip(when, 40, "…"))
	}
	return s.decide(func(st *state) error {
		h := s.held(name, *st)
		if _, _, err := s.Folder(name); errors.Is(err, ErrNone) {
			return err
		}
		d := decided{When: when, By: by, At: now, From: h.From}
		if when == Off {
			st.Skills[name] = d
			return nil
		}
		switch x, stops := Stops(h.Found); {
		case h.Broken != "":
			return errors.New(h.Broken)
		case h.Digest != digest:
			return errors.New("it has changed since you read it, so read it again")
		case stops:
			return fmt.Errorf("line %d of %s: %s", x.Line, x.File, x.Says)
		}
		if when == On && h.When != On {
			if err := s.room(h, *st); err != nil {
				return err
			}
		}
		d.Digest = h.Digest
		st.Skills[name] = d
		return nil
	})
}

// room reports why one more cannot be among those the agent chooses from.
func (s Store) room(h Held, st state) error {
	names, err := s.names()
	if err != nil {
		return err
	}
	var on []Skill
	for _, name := range names {
		if o := s.held(name, st); o.When == On && name != h.Name {
			on = append(on, o.Skill)
		}
	}
	if len(on) >= MaxOn {
		return fmt.Errorf("the agent chooses between %d already, and with more it picks the wrong one: "+
			"have this one used when it is named, or turn another down first", len(on))
	}
	if like, yes := Alike(h.Skill, on); yes {
		return fmt.Errorf("it says it is for the same thing as %s, so which one is used would be chance: "+
			"turn that one off, or change what this one says it is for", like)
	}
	return nil
}

// Remove takes one of the site's own away. A built-in is turned off.
func (s Store) Remove(name string) error {
	if _, own, err := s.Folder(name); !own {
		if err == nil {
			return errors.New("it came with Quilzo: turn it off")
		}
		return ErrNone
	}
	return s.decide(func(st *state) error {
		if err := os.RemoveAll(filepath.Join(s.Dir, name)); err != nil {
			return err
		}
		delete(st.Skills, name)
		return nil
	})
}

// Ready is the skills in use: those the agent may choose, and those used
// when they are named.
func (s Store) Ready() (on, asked []Skill, err error) {
	all, err := s.List()
	if err != nil {
		return nil, nil, err
	}
	for _, h := range all {
		switch h.When {
		case On:
			on = append(on, h.Skill)
		case Asked:
			asked = append(asked, h.Skill)
		}
	}
	return on, asked, nil
}

// Named splits a skill a person named off the start of what they said:
// "/minutes from this morning" is the skill minutes, and "from this
// morning". Only a skill there is; "/about" may be a page.
func Named(said string, among ...[]Skill) (*Skill, string) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(said), "/")
	if !ok {
		return nil, said
	}
	word := rest
	if i := strings.IndexAny(rest, " \t\n"); i >= 0 {
		word = rest[:i]
	}
	for _, list := range among {
		for _, s := range list {
			if s.Name == strings.ToLower(word) {
				return &s, strings.TrimSpace(rest[len(word):])
			}
		}
	}
	return nil, said
}
