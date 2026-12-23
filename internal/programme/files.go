// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package programme

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/quilzo/quilzo/internal/assurance"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/crosswalk"
)

// The files beside the store.
//
// Before the register held a programme, an organisation declared its
// controls in a JSON file and kept evidence, a framework's requirements and
// the mappings between them as JSON lines. Those files are still read, and a
// store that has none of its programme in the register goes on as it was.
// Move (move.go) takes what they hold into the register.
//
// One file outlives the move. Quilzo's own controls are built in and not
// the organisation's, and what its checks find is written many times a day;
// their evidence stays in the evidence file, beside the audit log that
// holds every line of it.

// Files is the programme's files beside a store.
type Files struct {
	// Root is the store's directory.
	Root string
}

func (f Files) dir() string { return filepath.Join(f.Root, "assurance") }

// ControlsPath, EvidencePath, RequirementsPath and MappingsPath are where
// each is kept.
func (f Files) ControlsPath() string     { return filepath.Join(f.dir(), "controls.json") }
func (f Files) EvidencePath() string     { return filepath.Join(f.dir(), "evidence.jsonl") }
func (f Files) RequirementsPath() string { return filepath.Join(f.dir(), "requirements.jsonl") }
func (f Files) MappingsPath() string     { return filepath.Join(f.dir(), "mappings.jsonl") }

// maxLine is the longest a line of a file may be: one record, never a whole
// file on one line.
const maxLine = 1 << 20

// line is one record of a file: the line it is on, counted from one, and
// what it says.
type line[T any] struct {
	N    int
	Raw  []byte
	Rec  T
	from int // which record of a JSON list it is
}

// checked is a record that says whether it is one.
type checked interface{ Validate() error }

// linesOf reads JSON lines: one record on each, blank lines and lines
// beginning with # left out. A file that is not there holds nothing.
func linesOf[T checked](path string) (body []byte, out []line[T], err error) {
	body, err = atomicfile.Read(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	sc := bufio.NewScanner(bytes.NewReader(body))
	sc.Buffer(make([]byte, 0, 64<<10), maxLine)
	n := 0
	for sc.Scan() {
		n++
		text := bytes.TrimSpace(sc.Bytes())
		if len(text) == 0 || text[0] == '#' {
			continue
		}
		l := line[T]{N: n, Raw: bytes.Clone(text)}
		if err := json.Unmarshal(text, &l.Rec); err != nil {
			return nil, nil, fmt.Errorf("%s line %d: %w", path, n, err)
		}
		if err := l.Rec.Validate(); err != nil {
			return nil, nil, fmt.Errorf("%s line %d: %w", path, n, err)
		}
		out = append(out, l)
	}
	if err := sc.Err(); err != nil {
		return nil, nil, fmt.Errorf("%s line %d: %w", path, n+1, err)
	}
	return body, out, nil
}

// controls reads the declared controls, a JSON list.
func (f Files) controls() (body []byte, out []line[assurance.Control], err error) {
	body, err = atomicfile.Read(f.ControlsPath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var raws []json.RawMessage
	if err := json.Unmarshal(body, &raws); err != nil {
		return nil, nil, fmt.Errorf("%s is unreadable: %w", f.ControlsPath(), err)
	}
	for i, raw := range raws {
		l := line[assurance.Control]{Raw: raw, from: i + 1}
		if err := json.Unmarshal(raw, &l.Rec); err != nil {
			return nil, nil, fmt.Errorf("%s is unreadable: %w", f.ControlsPath(), err)
		}
		if err := l.Rec.Validate(); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", f.ControlsPath(), err)
		}
		out = append(out, l)
	}
	return body, out, nil
}

func records[T any](lines []line[T]) []T {
	var out []T
	for _, l := range lines {
		out = append(out, l.Rec)
	}
	return out
}

// Controls is the controls declared in the file.
func (f Files) Controls() ([]assurance.Control, error) {
	_, lines, err := f.controls()
	return records(lines), err
}

// Evidence is the evidence in the file, oldest line first.
func (f Files) Evidence() ([]assurance.Evidence, error) {
	_, lines, err := linesOf[assurance.Evidence](f.EvidencePath())
	return records(lines), err
}

// Requirements is the frameworks' requirements in the file.
func (f Files) Requirements() ([]crosswalk.Requirement, error) {
	_, lines, err := linesOf[crosswalk.Requirement](f.RequirementsPath())
	return records(lines), err
}

// Mappings is the mappings in the file, every judgement of a pair, oldest
// first.
func (f Files) Mappings() ([]crosswalk.Mapping, error) {
	_, lines, err := linesOf[crosswalk.Mapping](f.MappingsPath())
	return records(lines), err
}

// locked runs fn while nothing else writes the files. A move takes lines
// out of them, and a line a running server added meanwhile would be lost
// with them.
func (f Files) locked(fn func() error) error {
	if err := os.MkdirAll(f.dir(), 0o700); err != nil {
		return err
	}
	release, err := atomicfile.Lock(filepath.Join(f.dir(), ".lock"))
	if err != nil {
		return err
	}
	defer release()
	return fn()
}

// AddEvidence adds evidence to the file, a line for each. Each is held to
// what evidence is before any is written.
func (f Files) AddEvidence(evidence ...assurance.Evidence) error {
	return add(f, f.EvidencePath(), evidence)
}

// AddMapping adds a mapping to the file.
func (f Files) AddMapping(m crosswalk.Mapping) error {
	return add(f, f.MappingsPath(), []crosswalk.Mapping{m})
}

func add[T checked](f Files, path string, recs []T) error {
	var b bytes.Buffer
	for _, r := range recs {
		if err := r.Validate(); err != nil {
			return err
		}
		raw, err := json.Marshal(r)
		if err != nil {
			return err
		}
		b.Write(append(raw, '\n'))
	}
	if b.Len() == 0 {
		return nil
	}
	return f.locked(func() error {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		if _, err := file.Write(b.Bytes()); err != nil {
			file.Close()
			return err
		}
		return file.Close()
	})
}

// leave writes a file again with only the lines that stay in it, or takes
// it away when none does. A list of controls is written as a list.
func leave(path string, list bool, stay [][]byte) error {
	if len(stay) == 0 {
		err := os.Remove(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	var b strings.Builder
	if list {
		b.WriteString("[\n")
	}
	for i, raw := range stay {
		b.Write(raw)
		if list && i < len(stay)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	if list {
		b.WriteString("]\n")
	}
	return atomicfile.Write(path, []byte(b.String()), 0o600)
}
