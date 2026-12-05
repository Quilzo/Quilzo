// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/posture"
)

// `quilzo logd` asked for help after its flags prints the help, as root or
// not, and starts nothing; a word it does not take is refused rather than
// ignored.
//
// Main answers `logd help` itself, but not `logd --log-dir /srv/audit
// help`, the service's own command with help put after it: the word was
// left over and ignored, so as root the writer refused to run, and as any
// other account it started, the help never printed. So did `quilzo logd
// anything`.
func TestLogdHelpAfterItsFlagsPrintsTheHelp(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := filepath.Join(t.TempDir(), "st")
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "audit")

	saved := os.Stdout
	r, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = wr
	herr := cmdLogd(root, []string{"--log-dir", dir, "help"})
	os.Stdout = saved
	_ = wr.Close()
	said, _ := io.ReadAll(r)
	if herr != nil {
		t.Fatalf("logd --log-dir DIR help: %v", herr)
	}
	if !strings.Contains(string(said), "quilzo logd") {
		t.Errorf("logd --log-dir DIR help printed %q", said)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("asking for help made the log directory: %v", err)
	}

	if err := cmdLogd(root, []string{"--log-dir", dir, "frobnicate"}); err == nil ||
		!strings.Contains(err.Error(), "frobnicate") {
		t.Errorf("logd with a word it does not take: %v", err)
	}
}

// Moving the audit log says that what was signed before the move is checked
// against the head.pub.json it leaves behind.
//
// The writer in the new directory makes a key of its own, so a head, a
// receipt or a statement signed before the move no longer checks against
// the head.pub.json beside the log, and nothing said where the one that
// checks it is.
func TestMovingTheAuditLogSaysWhichKeysCheckWhatWasSignedBefore(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	saved := w
	t.Cleanup(func() { w = saved })
	root := filepath.Join(t.TempDir(), "st")
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	if _, err := localHeadSigner(root); err != nil {
		t.Fatal(err)
	}
	old := headKeysPath(root)
	if !fileExists(old) {
		t.Fatalf("no head keys at %s to move away from", old)
	}
	logs := filepath.Join(t.TempDir(), "audit")
	if err := os.Mkdir(logs, 0o750); err != nil {
		t.Fatal(err)
	}
	var said bytes.Buffer
	w = &out.Writer{Out: &said, Err: &bytes.Buffer{}}
	if err := cmdAuditDir(root, []string{logs}); err != nil {
		t.Fatal(err)
	}
	if auditDir(root) != logs {
		t.Fatalf("the log did not move: %s", auditDir(root))
	}
	if !strings.Contains(said.String(), old) || !strings.Contains(said.String(), "before") {
		t.Errorf("moving the log does not say what was signed before it checks against %s:\n%s", old, said.String())
	}
}

// A socket left behind by a writer that is no longer running is said to
// be one: status said "log writer at" it, and every record sent to it was
// refused.
func TestLogdStatusSaysASocketNothingAnswersIsNotAWriter(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	saved := w
	t.Cleanup(func() { w = saved })
	root := filepath.Join(t.TempDir(), "st")
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", logSocketPath(root))
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = ln.Close()
	t.Cleanup(func() { _ = os.Remove(logSocketPath(root)) })

	var said bytes.Buffer
	w = &out.Writer{Out: &said, Err: &bytes.Buffer{}}
	if err := cmdLogdStatus(root); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(said.String(), "nothing answers on it") {
		t.Errorf("status with a socket nothing answers on:\n%s", said.String())
	}
}

// The administrator who approves a move of the audit log is told the same:
// it is their approval that moves it.
func TestApprovingAMoveOfTheAuditLogSaysWhichKeysCheckWhatWasSignedBefore(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	saved := w
	t.Cleanup(func() { w = saved })
	root, boss, lee := twoAdmins(t)
	if _, err := localHeadSigner(root); err != nil {
		t.Fatal(err)
	}
	old := headKeysPath(root)
	logs := filepath.Join(t.TempDir(), "audit")
	if err := os.Mkdir(logs, 0o750); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QUILZO_TOKEN", boss)
	if err := cmdAuditDir(root, []string{logs}); err != nil {
		t.Fatal(err)
	}
	var said bytes.Buffer
	w = &out.Writer{Out: &said, Err: &bytes.Buffer{}}
	t.Setenv("QUILZO_TOKEN", lee)
	if err := approvePending(root, waiting(t, root).ID); err != nil {
		t.Fatal(err)
	}
	if auditDir(root) != logs {
		t.Fatalf("approved, and the log did not move: %s", auditDir(root))
	}
	if !strings.Contains(said.String(), old) {
		t.Errorf("approving the move does not say what was signed before it checks against %s:\n%s", old, said.String())
	}
}

// Approved on People, a move of the audit log says the same: the screen's
// approval moves the log as surely as the command line's does.
//
// The command line said which head.pub.json checks what was signed before
// the move, and the People screen, where an administrator approves it as
// often, said only "move the audit log to DIR: approved by lee."
func TestApprovingAMoveOfTheAuditLogOnPeopleSaysWhichKeysCheckWhatWasSignedBefore(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, boss, _ := twoAdmins(t)
	if _, err := localHeadSigner(root); err != nil {
		t.Fatal(err)
	}
	old := headKeysPath(root)
	logs := filepath.Join(t.TempDir(), "audit")
	if err := os.Mkdir(logs, 0o750); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QUILZO_TOKEN", boss)
	if err := cmdAuditDir(root, []string{logs}); err != nil {
		t.Fatal(err)
	}
	id := waiting(t, root).ID

	// lee approves it on People with a passkey, through the wiring the
	// server uses.
	lee := signoffFor(t, root, "lee")
	lee.srv.Dual = dualHooks(root)
	rec := lee.ceremony("/people/pending/challenge?id="+id, "/people/pending/approve?id="+id)
	var done struct{ Said string }
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &done) != nil {
		t.Fatalf("approving on People: %d %s", rec.Code, rec.Body.String())
	}
	if auditDir(root) != logs {
		t.Fatalf("approved on People, and the log did not move: %s (%s)", auditDir(root), done.Said)
	}
	if !strings.Contains(done.Said, old) {
		t.Errorf("approving the move on People does not say what was signed before it checks against %s: %q",
			old, done.Said)
	}
}

// A socket left behind that nothing answers on is reported by the posture
// scan as a writer that is not answering, the state its rule has for it,
// and not as a writer in force.
//
// The scan asked only whether the socket was there, so with the writer
// gone and its socket left behind it found the separation in force and
// said nothing, while every record sent to it was refused.
func TestPostureSaysASocketNothingAnswersIsAWriterNotAnswering(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := filepath.Join(t.TempDir(), "st")
	if err := cmdInit(root); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", logSocketPath(root))
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = ln.Close()
	t.Cleanup(func() { _ = os.Remove(logSocketPath(root)) })

	if got := Observe(root, "", posture.ServerFacts{}).Extra["log_writer"]; got != "unreachable" {
		t.Errorf("with nothing answering on the writer's socket, the posture scan reads the writer as %q", got)
	}
}
