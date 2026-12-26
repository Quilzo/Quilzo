// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package agent

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/callrule"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// Program is an agent's own program: a coding agent's command line, a
// script, a runtime somebody built an agent in. It decides for itself
// instead of a model choosing from the manifest, and it runs in a box
// (internal/agentbox), reaching the store only through the run's own
// interface, so the manifest bounds it exactly as it bounds a model.
type Program struct {
	// Command is the program and its arguments; the program is an
	// absolute path.
	Command []string `json:"command"`
	// Backend is where the box is: "native" (the default) or "openshell".
	Backend string `json:"backend,omitempty"`
	// Read are further paths it may read, beyond the system's own: the
	// directory it is installed in, say.
	Read []string `json:"read,omitempty"`
	// Env are its settings. Never a secret: a secret here is a secret in
	// the store's history. The run's credential is handed in by Quilzo.
	Env map[string]string `json:"env,omitempty"`
	// Image is what an OpenShell sandbox is made from (its --from): a
	// community sandbox's name or an image reference. The native box runs
	// the program from this machine.
	Image string `json:"image,omitempty"`
	// MemoryMB and CPUSeconds bound it; zero is Quilzo's default (Memory,
	// CPU).
	MemoryMB   int `json:"memory_mb,omitempty"`
	CPUSeconds int `json:"cpu_seconds,omitempty"`
	// Digest is the SHA-256 of the program's file as it was when a person
	// reviewed it ("sha256:" and 64 hex digits), set when the program is
	// declared. A run whose file is not that one any more is refused. When
	// the command line names further files, a script an interpreter runs,
	// it pins those too: see DigestNow.
	//
	// The declaration named a path and nothing else, so the file could be
	// replaced between the review and the run with nothing recorded, while
	// a process integration was refused without a digest. A program in an
	// OpenShell sandbox runs from its image, which is what pins it there.
	Digest string `json:"digest,omitempty"`
}

// Box is where its box is, the default said by name.
func (p *Program) Box() string { return cmp.Or(p.Backend, "native") }

// Memory and CPU are what bounds it, in MiB and seconds.
func (p *Program) Memory() int { return cmp.Or(p.MemoryMB, 2048) }
func (p *Program) CPU() int    { return cmp.Or(p.CPUSeconds, 600) }

// Backends a program may run on.
var Backends = map[string]bool{"native": true, "openshell": true}

var reEnvName = lazyre.New(`^[A-Z][A-Z0-9_]{0,63}$`)

var reImage = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9._/:@-]{0,254}$`)

// reservedEnv are names Quilzo sets in the box, which a declaration may
// not set for it.
var reservedEnv = []string{"QUILZO_", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY",
	"OPENAI_", "ANTHROPIC_", "HOME", "TMPDIR", "PATH", "LD_", "SSL_CERT"}

// inBox says whether a path is a clean, absolute one in the box, which is
// Linux whatever system Quilzo runs on: a declaration means the same
// wherever it is read.
func inBox(p string) bool { return path.IsAbs(p) && path.Clean(p) == p }

func (p *Program) validate(name string) error {
	if p == nil {
		return nil
	}
	if len(p.Command) == 0 || !inBox(p.Command[0]) {
		return fmt.Errorf("%s's program is named by an absolute path, like /opt/agent/bin/run", name)
	}
	if len(p.Command) > 64 {
		return fmt.Errorf("%s's program has more than 64 arguments", name)
	}
	for _, a := range p.Command {
		if len(a) > 4096 || strings.ContainsRune(a, 0) {
			return fmt.Errorf("an argument of %s's program is not one", name)
		}
	}
	if p.Backend != "" && !Backends[p.Backend] {
		return fmt.Errorf("%q is not a backend; a program runs on native or openshell", p.Backend)
	}
	if len(p.Read) > 32 {
		return fmt.Errorf("%s's program reads more than 32 paths", name)
	}
	for _, r := range p.Read {
		if !inBox(r) || r == "/" {
			return fmt.Errorf("%q is not a path %s's program may read: an absolute path, below the root", r, name)
		}
	}
	if len(p.Env) > 64 {
		return fmt.Errorf("%s's program has more than 64 settings", name)
	}
	for k, v := range p.Env {
		if !reEnvName.MatchString(k) {
			return fmt.Errorf("%q is not a setting's name (capitals, digits and _)", k)
		}
		for _, r := range reservedEnv {
			if k == r || strings.HasPrefix(k, r) && strings.HasSuffix(r, "_") {
				return fmt.Errorf("%s is set by Quilzo in the box, not by the declaration", k)
			}
		}
		if len(v) > 1024 || strings.ContainsAny(v, "\x00\n\r") {
			return fmt.Errorf("the setting %s is longer than a line", k)
		}
	}
	if p.Image != "" && (p.Backend != "openshell" || !reImage.MatchString(p.Image)) {
		return fmt.Errorf("%q is not an image an OpenShell sandbox is made from (and only that backend takes one)", p.Image)
	}
	if p.MemoryMB < 0 || p.MemoryMB > 65536 || p.CPUSeconds < 0 || p.CPUSeconds > 86400 {
		return fmt.Errorf("%s's program asks for limits out of range", name)
	}
	if p.Digest != "" && !reDigest.MatchString(p.Digest) {
		return fmt.Errorf("%q is not a program's digest; it is sha256: and 64 hex digits", p.Digest)
	}
	if p.Digest != "" && !p.Pinnable() {
		return fmt.Errorf("%s's program runs from its OpenShell image, so the image is what pins it "+
			"(IMAGE@sha256:…), not a digest of a file on this machine", name)
	}
	return nil
}

// Pinnable reports whether the program is a file on this machine, which is
// what a digest pins.
func (p *Program) Pinnable() bool { return p != nil && p.Backend != "openshell" }

// FileDigest is a program file's SHA-256, written as a pin is.
func FileDigest(path string) (string, error) {
	f, err := atomicfile.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil {
		return "", err
	} else if !st.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a file", path)
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// pinnedFiles are the files a pin covers: the program, and each argument
// that names a file on this machine, in the order the command line gives
// them.
//
// The program alone was the command's first word, so "/usr/bin/python3
// /opt/agent/run.py" was pinned to python3: the script, which is what a
// person reviewed there, could be replaced after the review and still run.
// A path that names no file (a directory, an output not written yet, a
// word) is not one.
func (p *Program) pinnedFiles() []string {
	files := []string{p.Command[0]}
	for _, a := range p.Command[1:] {
		if !filepath.IsAbs(a) || filepath.Clean(a) != a {
			continue
		}
		if st, err := os.Stat(a); err == nil && st.Mode().IsRegular() {
			files = append(files, a)
		}
	}
	return files
}

// DigestNow is what the program's pin is as its files are now: the
// program file's own SHA-256 when its command line names no other file,
// which is what sha256sum says of it, and otherwise the SHA-256 of what
// sha256sum lists for each of them, in order ("sha256sum FILE... |
// sha256sum").
func (p *Program) DigestNow() (string, error) {
	files := p.pinnedFiles()
	if len(files) == 1 {
		return FileDigest(files[0])
	}
	var list strings.Builder
	for _, f := range files {
		d, err := FileDigest(f)
		if err != nil {
			return "", err
		}
		list.WriteString(strings.TrimPrefix(d, "sha256:") + "  " + f + "\n")
	}
	sum := sha256.Sum256([]byte(list.String()))
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// Pin sets the digest to the program's files as they are now: done where a
// person declares or reviews the program, never when it runs, since a run
// pinning what it found would pin whatever had replaced the file.
func (p *Program) Pin() error {
	if !p.Pinnable() || len(p.Command) == 0 {
		return nil
	}
	d, err := p.DigestNow()
	if err != nil {
		return fmt.Errorf("the program %s cannot be pinned to the file a person reviews: %w", p.Command[0], err)
	}
	p.Digest = d
	return nil
}

// Check says whether the program's file is still the one pinned when it
// was reviewed, and gives its digest as it is now, for the run's receipt.
// It is read as the run starts, a moment before the box executes it.
func (p *Program) Check(agentName string) (string, error) {
	if !p.Pinnable() || len(p.Command) == 0 {
		return "", nil
	}
	path := p.Command[0]
	again := "Review it, then pin it again: quilzo agent program " + agentName + " --pin"
	now, err := p.DigestNow()
	switch {
	case err != nil:
		return "", fmt.Errorf("%s's program %s cannot be read to check it is the one reviewed, so it is not run: %w",
			agentName, path, err)
	case p.Digest == "":
		return now, fmt.Errorf("%s's program %s was never pinned, so nothing records which file a person reviewed, "+
			"and it is not run. %s", agentName, path, again)
	case now != p.Digest:
		return now, fmt.Errorf("%s's program %s has changed since it was reviewed (pinned %s, now %s), "+
			"so it is not run. %s", agentName, path, p.Digest, now, again)
	}
	return now, nil
}

// MayConnect authorises a connection of a program's own to a host, through
// its proxy. The declaration names a host for the tools there, and a
// connection says neither which of them it is for nor with what: where one
// of them is under a rule, or a person is asked before it, the connection
// would be that call with nobody asked and nothing counted. Such a tool is
// called through the agent interface, which asks.
func (s *Session) MayConnect(host string) error {
	h := strings.TrimSpace(host)
	m := s.Manifest()
	for _, t := range m.Tools {
		if !strings.EqualFold(strings.TrimSpace(t.Host), h) {
			continue
		}
		why := ""
		if i := slices.IndexFunc(m.Rules, func(r callrule.Rule) bool { return r.On == t.Name }); i >= 0 {
			why = "is under the rule " + m.Rules[i].Name
		} else if s.AsksFirst(Action{Tool: t.Name}) {
			why = "waits for a person"
		}
		if why != "" {
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.refuse("fetch", fmt.Sprintf("%s at %s %s, and a connection of the program's own would not be asked: "+
				"it is called through the agent interface", t.Name, h, why))
		}
	}
	return s.MayReach(host)
}

// FromProgram is a run whose every decision was a program's.
const FromProgram SourceKind = "program"

// DecidedBy marks a run as decided by a program, the file whose digest is
// given. Like reading stored content, it taints the run from the start:
// what the program chose to do is not evidence anybody reviewed, so what
// the run produced goes live only when a person says so. The digest goes
// on the receipt with the path, so a run says which file decided it, not
// only where that file was.
func (s *Session) DecidedBy(program, digest string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tainted = true
	s.note(FromProgram, program, digest)
}
