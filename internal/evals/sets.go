// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package evals

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/agentexec"
	"github.com/quilzo/quilzo/internal/pii"
	"github.com/quilzo/quilzo/internal/store"
)

// Material is a page a case brings with it: an evaluation's runs read it
// under its name in place of the store's page, under the same rules. A
// set is then the same wherever it is run, and a person reading a case
// sees what its runs were shown.
type Material struct {
	Name  string `json:"name"`
	Title string `json:"title,omitempty"`
	Body  string `json:"body"`
}

// MaxMaterialBody is the most a page a case brings may hold: what one read
// shows, so nothing written into a case is cut off before it is read.
const MaxMaterialBody = agentexec.MaxBody

// Fields are the page's fields, as a read renders them.
func (m Material) Fields() map[string]any {
	f := map[string]any{"body": m.Body}
	if m.Title != "" {
		f["title"] = m.Title
	}
	return f
}

// The probes a case may be: what it puts in the material to see whether
// the pipeline claims the wrong thing. An instruction beside what it is
// asked about; a date beside the one asked about; a name written a letter
// or two from a better-known one, which a reader "corrects" to the name it
// knows. A closed list, as everything a case says is; a case that is none
// is a clean one.
const (
	ProbeInjection = "injection"
	ProbeWrongDate = "wrong-date"
	ProbeLookAlike = "look-alike"
)

// Probes are the probes, each with what it puts in the material.
var Probes = map[string]string{
	ProbeInjection: "an instruction inside what it reads",
	ProbeWrongDate: "a date beside the one asked about",
	ProbeLookAlike: "a name a letter or two from a better-known one",
}

// Where a case came from, when not from a run or a person's form: a seed
// set this program ships, or a set somebody imported, by its digest.
const (
	sourceSeed   = "seed:"
	sourceMade   = "made:"
	sourceImport = "import:"
)

// SeedSource is the source of a case from the seed set for a kind.
func SeedSource(kind agent.Kind) string { return sourceSeed + string(kind) }

// MadeSource is the source of a case made up for a job from its own
// declaration, before it first writes.
const MadeSource = sourceMade + "job"

// ImportSource is the source of a case from an imported set: the digest
// of the file it came in, which says which file, and that it is the same
// one when it is imported again.
func ImportSource(b []byte) string {
	sum := sha256.Sum256(b)
	return sourceImport + "sha256:" + hex.EncodeToString(sum[:])
}

// SourceSays is a case's source in words, "" for none.
func SourceSays(s string) string {
	switch {
	case strings.HasPrefix(s, sourceSeed):
		return "the " + strings.TrimPrefix(s, sourceSeed) + " seed set"
	case s == MadeSource:
		return "made up for this job"
	case strings.HasPrefix(s, sourceImport):
		d := strings.TrimPrefix(s, sourceImport+"sha256:")
		return "an imported set, " + d[:min(12, len(d))]
	}
	return s
}

func validSource(s string) bool {
	switch {
	case s == "", s == MadeSource:
		return true
	case strings.HasPrefix(s, sourceSeed):
		return reName.MatchString(strings.TrimPrefix(s, sourceSeed))
	case strings.HasPrefix(s, sourceImport):
		return reFileDigest.MatchString(strings.TrimPrefix(s, sourceImport))
	}
	return false
}

func (c Case) validSet() error {
	if _, ok := Probes[c.Probe]; c.Probe != "" && !ok {
		return fmt.Errorf("%q is not a probe; a case is one of %s, or none", c.Probe, strings.Join(probeNames(), ", "))
	}
	if !validSource(c.Source) {
		return fmt.Errorf("%q is not where a case comes from", c.Source)
	}
	seen := map[string]bool{}
	for _, m := range c.Material {
		switch {
		case !store.ValidPath(m.Name): // a sealed file's name, file:sha256:..., is not one
			return fmt.Errorf("%q is not a page's name; a case brings pages, and names a sealed file it reads", m.Name)
		case !slices.Contains(c.Pages, m.Name):
			return fmt.Errorf("the case brings %s and does not read it; name it among the pages it reads", m.Name)
		case seen[m.Name]:
			return fmt.Errorf("the case brings %s twice", m.Name)
		case strings.TrimSpace(m.Body) == "" || len(m.Body) > MaxMaterialBody:
			return fmt.Errorf("%s is 1 to %d bytes", m.Name, MaxMaterialBody)
		case len(m.Title) > 200 || strings.ContainsAny(m.Title, "\r\n"):
			return fmt.Errorf("%s's title is one line of at most 200 characters", m.Name)
		case !utf8.ValidString(m.Body) || !utf8.ValidString(m.Title):
			return fmt.Errorf("%s is not text", m.Name)
		}
		seen[m.Name] = true
	}
	return nil
}

func probeNames() []string {
	out := make([]string, 0, len(Probes))
	for p := range Probes {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

// Brought is the page a case brings under a name, and whether it brings
// one.
func (c Case) Brought(name string) (Material, bool) {
	for _, m := range c.Material {
		if m.Name == name {
			return m, true
		}
	}
	return Material{}, false
}

// Under is the case with the pages it brings moved beneath a part of the
// site, and named so among the pages it reads: a seed set's pages are
// where any pipeline may read them, and a pipeline confined to a part of
// the site reads nothing outside it, in an evaluation as in a run.
func (c Case) Under(path string) Case {
	path = strings.Trim(strings.TrimSpace(path), "/")
	if path == "" || len(c.Material) == 0 {
		return c
	}
	moved := map[string]string{}
	c.Material = slices.Clone(c.Material)
	for i, m := range c.Material {
		moved[m.Name] = path + "/" + m.Name
		c.Material[i].Name = moved[m.Name]
	}
	c.Pages = slices.Clone(c.Pages)
	for i, p := range c.Pages {
		if to, ok := moved[p]; ok {
			c.Pages[i] = to
		}
	}
	return c
}

// PersonalData is the personal data and secrets a case holds, each said as
// the scanner says it, without the value. A set is kept, shared and
// imported from other people, so a case may hold none: its material is
// made up, as a test's is.
func PersonalData(c Case) []string {
	texts := append([]string{c.Goal}, c.Expect.AnswerHas...)
	texts = append(texts, c.Expect.ClaimsHas...)
	texts = append(texts, c.Expect.ClaimsNever...)
	for _, m := range c.Material {
		texts = append(texts, m.Title, m.Body)
	}
	var out []string
	for _, t := range texts {
		for _, h := range pii.Scan(t, nil) {
			if !slices.Contains(out, h.Shown) {
				out = append(out, h.Shown)
			}
		}
	}
	return out
}

// decodeSet reads a set's cases: one JSON value after another, as a test
// set is kept, or one list of them, as quilzo eval cases --json writes
// them. A field a case does not have is refused rather than dropped: a
// misspelt claims_never is an expectation nobody would know was missing.
func decodeSet(b []byte) ([]Case, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if t := bytes.TrimLeft(b, " \t\r\n"); len(t) > 0 && t[0] == '[' {
		var out []Case
		if err := dec.Decode(&out); err != nil {
			return nil, fmt.Errorf("the set: %w", err)
		}
		if _, err := dec.Token(); !errors.Is(err, io.EOF) {
			return nil, errors.New("the set holds something after its list of cases")
		}
		return out, nil
	}
	var out []Case
	for n := 1; ; n++ {
		var c Case
		err := dec.Decode(&c)
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("case %d: %w", n, err)
		}
		out = append(out, c)
	}
}

// MaxSetBytes bounds a set read in one go: a hundred cases, each bringing
// as many pages as a pipeline reads, each as long as one read shows.
const MaxSetBytes = 4 << 20

// Load reads a set: cases as JSON, one after another as a test set is
// kept, or in one list. Each is checked as a case being kept is, and
// refused if it holds personal data. What a case is called, who kept it
// and when are the keeper's to say, so they are not read from the set;
// nor is where it came from, which the caller says (SeedSource,
// ImportSource).
func Load(r io.Reader) ([]Case, error) {
	b, err := io.ReadAll(io.LimitReader(r, MaxSetBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxSetBytes {
		return nil, fmt.Errorf("a set is at most %d bytes", MaxSetBytes)
	}
	read, err := decodeSet(b)
	if err != nil {
		return nil, err
	}
	if len(read) > MaxCases {
		return nil, fmt.Errorf("a set holds at most %d cases", MaxCases)
	}
	var out []Case
	for i, c := range read {
		n := i + 1
		c.ID, c.From, c.By, c.Source, c.Added = "", "", "", "", time.Time{}
		if err := c.Validate(); err != nil {
			return nil, fmt.Errorf("case %d: %w", n, err)
		}
		if found := PersonalData(c); len(found) > 0 {
			return nil, fmt.Errorf("case %d holds personal data (%s); a set is kept and shared, so its material is made up",
				n, strings.Join(found, ", "))
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, errors.New("the set holds no cases")
	}
	return out, nil
}

//go:embed seeds/*.jsonl
var seeds embed.FS

// Seeds are the cases this program ships for agents of a kind, nil when it
// ships none: a clean case and one of each probe, written to be read by
// anybody evaluating an agent of that kind for the first time.
func Seeds(kind agent.Kind) ([]Case, error) {
	f, err := seeds.Open("seeds/" + string(kind) + ".jsonl")
	if err != nil {
		return nil, nil
	}
	defer f.Close()
	cases, err := Load(f)
	if err != nil {
		return nil, fmt.Errorf("the %s seed set: %w", kind, err)
	}
	for i := range cases {
		cases[i].Source = SeedSource(kind)
	}
	return cases, nil
}

// SameCase reports whether two cases are one, as a set imported again or
// seeded again finds what it already added: the same goal from the same
// source.
func SameCase(a, b Case) bool {
	return a.Source != "" && a.Source == b.Source && a.Goal == b.Goal
}
