// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package logd is a log writer that runs as somebody else.
//
// # What this changes, precisely
//
// Without it, the process that publishes content is the process that writes the
// audit log, so anything that can execute code as the CMS can rewrite the
// record of what it did. That is a low bar: a template bug, a dependency, a
// mistake in this program.
//
// With it, the log file is owned by a different account and the CMS cannot open
// it at all. The CMS can submit a record over a socket and nothing else — it
// cannot seek, truncate, reorder or delete, because it does not hold a
// descriptor that could. Compromising the CMS no longer compromises the record
// of the compromise.
//
// It does not stop root. Nothing running on the machine can. What it does is
// move the requirement from "code execution as the web application" to "root",
// which is a large gap in practice — and root's rewrite is still caught by a
// published tree head, which is the layer above this one.
//
// # Why the writer computes the chain
//
// The submitting process sends what happened. It does not send a sequence
// number, a previous hash or an entry hash, and if it tries, they are
// discarded.
//
// This is the part that matters. If the CMS computed the chain, a compromised
// CMS could submit a self-consistent run of forged entries and the log would
// verify perfectly. Because the writer computes it, a compromised CMS can add
// records — which is unavoidable, it is the thing generating events — but
// cannot make the log say anything about what came before.
//
// # Why a socket and not a pipe
//
// A pipe would tie the writer's lifetime to one process. Content is published
// by the server, by the CLI, and by a scheduler on a timer, and all three have
// to reach the same log. A unix socket lets the writer outlive any of them, and
// the filesystem enforces who may connect — which is the same permission model
// as the log file itself rather than a second one to get wrong.
//
// # Why the writer also signs
//
// The key that signs the log's tree heads is the writer's too, and the CMS
// asks for a head over the same socket, naming how many entries it covers
// and nothing else: the writer computes the root over its own file. See
// sign.go for why the CMS can neither hold that key nor choose the root.
package logd

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
)

// MaxRecordBytes bounds one submission.
//
// An audit record is a few hundred bytes. Sixty-four kilobytes is far past any
// real one and short of the point where a client can make the writer allocate
// something worth noticing.
const MaxRecordBytes = 64 << 10

// SubmitTimeout bounds how long a client may hold a connection.
//
// A client that opens a connection and sends nothing would otherwise occupy the
// writer indefinitely, which is a denial of service against the log — and a log
// that stops recording is the precondition for everything else.
const SubmitTimeout = 5 * time.Second

// Submission is what a client sends.
//
// Deliberately not audit.Record: the fields that make an entry verifiable are
// absent from this type, so a client cannot supply them even by accident. A
// separate type is stronger than validation, because there is nothing to
// validate.
type Submission struct {
	Action    string            `json:"action"`
	Resource  string            `json:"resource"`
	Outcome   string            `json:"outcome"`
	Principal string            `json:"principal"`
	Kind      string            `json:"kind"`
	Model     string            `json:"model,omitempty"`
	Verified  bool              `json:"verified"`
	Detail    map[string]string `json:"detail,omitempty"`
	// People are named in the record's text without a detail of their own
	// (audit.Record.People). A writer older than this field ignores it.
	People []string `json:"people,omitempty"`
}

// Response is what the writer answers.
type Response struct {
	// Seq and Hash are assigned by the writer, so a client learns where its
	// record landed without having chosen.
	Seq   int64  `json:"seq,omitempty"`
	Hash  string `json:"hash,omitempty"`
	Error string `json:"error,omitempty"`
	// Head and Statement answer a signing request (sign.go).
	Head      *audit.SignedHead `json:"head,omitempty"`
	Statement *audit.Statement  `json:"statement,omitempty"`
}

// Server accepts submissions and appends them.
type Server struct {
	// Log is the only thing holding a descriptor on the file.
	Log *audit.Log
	// AllowUID restricts which accounts may submit. Empty means any account
	// that can reach the socket, which the socket's own mode already limits.
	AllowUID []int
	// OnRefusal is called when a submission is rejected, so a refusal is
	// visible rather than being a silent gap in the log.
	OnRefusal func(reason string, uid int)
	// Heads signs tree heads over Log, and statements, for the accounts
	// that submit records and may not hold the key (sign.go). Nil refuses
	// every signing request, saying HeadsWhy.
	Heads    *audit.HeadSigner
	HeadsWhy string
	// Statements are the contexts a statement may be signed under. Empty
	// signs none.
	Statements []string
	// SignUID and SignGID are who may ask for a head or a statement, of the
	// accounts AllowUID lets submit: by uid, and by the group the account
	// connected as. Empty SignUID is every account that may submit, and
	// empty SignGID any group, as before these existed.
	//
	// Records and signatures are not the same trust. Every process that
	// does something submits a record, the public site among them; a
	// signature is the log's key speaking, and a feature package or a
	// research plan the writer signs is taken as this site's own. In the
	// reference compose the site and the admin are one uid, so anything that
	// could run code as the public site could have the writer sign a feature
	// package. There the site connects in a group of its own and the writer
	// signs for the admin's (deploy/compose.yaml), which holds while the
	// site runs with no-new-privileges: a set-group-ID program of its own
	// would otherwise connect as the admin's group (peerCreds).
	SignUID []int
	SignGID []int

	mu sync.Mutex
	// headSlot is held by the one head being computed (oneHead), and made
	// once, on the first request for one.
	headOnce sync.Once
	headSlot chan struct{}
}

// askPeer is how the writer learns who connected: peerCreds, from the
// kernel. A variable so a test can be another account, or a platform where
// the kernel cannot say, which on Linux it always can.
var askPeer = peerCreds

// Serve accepts connections until the listener closes.
//
// A connection that cannot be taken for want of a file descriptor is tried
// again a moment later. It ended the writer: whoever could open connections
// and leave them, which is every account that may submit, could stop the
// log, and stopping the log is what this process is apart to prevent.
func (s *Server) Serve(l net.Listener) error {
	for {
		conn, err := l.Accept()
		if err != nil {
			if strings.Contains(err.Error(), "use of closed") {
				return nil
			}
			var passing interface{ Temporary() bool }
			if errors.As(err, &passing) && passing.Temporary() {
				time.Sleep(50 * time.Millisecond)
				continue
			}
			return err
		}
		go s.handle(conn)
	}
}

func (s *Server) handle(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(SubmitTimeout))

	uid, gid := -1, -1
	u, g, err := askPeer(conn)
	named := err == nil
	switch {
	case err == nil:
		uid, gid = u, g
		if !s.allowed(u) {
			// Refused before anything is read. A connection from an account
			// that should not be submitting is itself worth knowing about, and
			// reading its payload first would mean parsing bytes from somebody
			// already established as unauthorised.
			s.refuse(conn, fmt.Sprintf(
				"uid %d is not permitted to submit audit records", u), u)
			return
		}
	case len(s.AllowUID) > 0:
		// An account nobody could name, where only some may submit. Taken,
		// as it was, the list was one nobody was checked against, for
		// records and for signatures alike, while the writer said it
		// accepted submissions from those accounts only. Without a list
		// the account does not matter, and any that can reach the socket
		// may submit, as ever.
		s.refuse(conn, "the account connecting cannot be named here, so it cannot be told "+
			"from the accounts --allow-uid permits: "+err.Error(), uid)
		return
	}

	// Limited as it is read. The size was checked once the line was whole,
	// and ReadBytes keeps a line until its newline comes: a submitter sending
	// one without made the writer hold everything it sent until the deadline,
	// hundreds of megabytes a connection, enough for a compromised site to
	// have the writer killed for want of memory. Reading stops at the limit,
	// and what reaches it is refused below.
	r := bufio.NewReaderSize(io.LimitReader(conn, MaxRecordBytes), MaxRecordBytes)
	line, err := r.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return
	}
	if len(line) >= MaxRecordBytes {
		s.refuse(conn, "the submission is too large to be an audit record", uid)
		return
	}

	if s.signing(conn, line, uid, gid, named) {
		return
	}
	var sub Submission
	if err := json.Unmarshal(line, &sub); err != nil {
		s.refuse(conn, "the submission is not JSON", uid)
		return
	}

	// One writer at a time. The chain is a sequence and two goroutines
	// computing "the previous hash" concurrently would produce two entries
	// claiming the same predecessor.
	s.mu.Lock()
	event, err := s.Log.Append(audit.Record{
		Action: sub.Action, Resource: sub.Resource,
		Outcome:   audit.Outcome(sub.Outcome),
		Principal: sub.Principal, Kind: audit.Kind(sub.Kind),
		Model: sub.Model, Verified: sub.Verified, Detail: sub.Detail, People: sub.People,
	})
	s.mu.Unlock()

	if err != nil {
		s.refuse(conn, err.Error(), uid)
		return
	}
	_ = json.NewEncoder(conn).Encode(Response{Seq: event.Seq, Hash: event.Hash})
}

func (s *Server) allowed(uid int) bool {
	if len(s.AllowUID) == 0 {
		return true
	}
	for _, u := range s.AllowUID {
		if u == uid {
			return true
		}
	}
	return false
}

// maySign says why the account that connected may not ask for a head or a
// statement (SignUID, SignGID), or nothing when it may. named is whether
// the kernel could say who it is: where only some may ask, one nobody can
// name is refused, as it is where only some may submit.
func (s *Server) maySign(uid, gid int, named bool) string {
	if len(s.SignUID) == 0 && len(s.SignGID) == 0 {
		return ""
	}
	if !named {
		return "the account asking cannot be named here, so it cannot be told from the accounts " +
			"--sign-uid and --sign-gid let ask for a signature"
	}
	if len(s.SignUID) > 0 && !slices.Contains(s.SignUID, uid) {
		return fmt.Sprintf("uid %d may submit records and may not ask for a signature: only uid %v may",
			uid, s.SignUID)
	}
	if len(s.SignGID) > 0 && !slices.Contains(s.SignGID, gid) {
		return fmt.Sprintf("uid %d, connecting as group %d, may submit records and may not ask for a "+
			"signature: only group %v may", uid, gid, s.SignGID)
	}
	return ""
}

func (s *Server) refuse(conn net.Conn, reason string, uid int) {
	if s.OnRefusal != nil {
		s.OnRefusal(reason, uid)
	}
	_ = json.NewEncoder(conn).Encode(Response{Error: reason})
	// What was sent is taken and dropped before the connection is closed, a
	// few records of it and for a second at most. Closed with some of it
	// unread, the connection breaks, and the reason is lost with it.
	if c, ok := conn.(interface{ CloseWrite() error }); ok {
		_ = c.CloseWrite()
	}
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	_, _ = io.CopyN(io.Discard, conn, 4*MaxRecordBytes)
}

// Listen creates the socket with a mode that decides who may submit.
//
// 0660 and a group: the filesystem is the access control, which is the same
// mechanism protecting the log file rather than a second one to configure
// wrongly. A stale socket from a previous run is removed, because a writer that
// will not start after an unclean shutdown is a writer somebody disables.
func Listen(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	if info, err := os.Stat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf(
				"%s exists and is not a socket. Refusing to remove it: this "+
					"path is configuration, and deleting whatever happens to be "+
					"there is how a writer overwrites something it should not",
				path)
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o660); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

// Reachable reports whether a writer is listening at path, without
// submitting anything: a connection that sends nothing is closed by the
// writer without a word (see handle). It is the check made before an
// action that must be recorded, so the action is refused rather than
// performed while its record could not be written.
func Reachable(path string) error {
	conn, err := net.DialTimeout("unix", path, 2*time.Second)
	if err != nil {
		return fmt.Errorf("the log writer is not reachable at %s: %w", path, err)
	}
	return conn.Close()
}

// Submit sends one record to the writer.
//
// The client learns the sequence number it was given, which is what lets a
// caller report where something landed without ever holding the log.
func Submit(path string, sub Submission) (*Response, error) {
	return exchange(path, sub, SubmitTimeout)
}

// exchange sends one line to the writer and reads its answer: a record, or a
// request for a signature.
func exchange(path string, v any, timeout time.Duration) (*Response, error) {
	conn, err := net.DialTimeout("unix", path, 2*time.Second)
	if err != nil {
		return nil, fmt.Errorf("the log writer is not reachable at %s: %w",
			path, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	body, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if len(body) >= MaxRecordBytes {
		return nil, fmt.Errorf("this record is %d bytes, past the limit",
			len(body))
	}
	_, unsent := conn.Write(append(body, '\n'))

	// Read even when not all of it was taken: a writer that refuses says why
	// before it has read the record.
	var resp Response
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		if unsent != nil {
			return nil, unsent
		}
		return nil, fmt.Errorf("the writer did not answer: %w", err)
	}
	if resp.Error != "" {
		return nil, fmt.Errorf("the writer refused: %s", resp.Error)
	}
	return &resp, nil
}

// CheckOwnership reports whether the separation is actually in force.
//
// Configuration that is not in effect is worse than no configuration, because
// somebody believes it. This answers the only question that matters: can the
// account running the CMS write the log file directly, in which case the socket
// is a formality it can bypass.
func CheckOwnership(logPath string, cmsUID int) (bool, string) {
	info, err := os.Stat(logPath)
	if err != nil {
		return false, fmt.Sprintf("cannot inspect %s: %v", logPath, err)
	}
	return checkOwner(info, logPath, cmsUID)
}
