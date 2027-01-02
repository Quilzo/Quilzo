// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
)

// The box the public part leaves its records for the audit log in.
//
// Where Quilzo runs as two programs that share no files (cloud/share.js), the
// log is the owner's part's, and the part the internet talks to cannot open
// it. What that part has to put on the record it leaves here, and the owner's
// part takes it in: every few seconds while it is awake, and when it is woken
// for it. What has been taken in is out of reach of a public part somebody has
// taken over, which is more than a site that writes the log itself can say.
//
// Each record has a number of its own, which goes into the log with it: a
// stop between writing it there and emptying the box is found out by it, and
// it is not written twice.

func logBoxPath(root string) string { return filepath.Join(root, "logbox", "records.jsonl") }

const (
	// logBoxMost is how much may wait. A box nobody empties is a fault to be
	// told of, and an action whose record must exist is refused from here on
	// (auditReady).
	logBoxMost = 8 << 20
	// logBoxLate is how long a record may wait before the log says when what
	// it is about happened, beside when it was written.
	logBoxLate = 2 * time.Second
	// logBoxLook is how far back in the log a record's number is looked for.
	logBoxLook = 20_000

	logBoxNumber = "site_record"
	logBoxTime   = "happened"
)

type logBoxed struct {
	Number string       `json:"n"`
	At     time.Time    `json:"at"`
	Record audit.Record `json:"record"`
}

var errLogBoxFull = errors.New("the records waiting for the audit log are more than may wait: " +
	"the part of Quilzo that keeps the log has not taken them in")

// putInLogBox leaves a record for the log. One the log would refuse is
// refused now, while whoever made it is there to be told.
func putInLogBox(root string, r audit.Record) error {
	if err := r.Check(); err != nil {
		return err
	}
	n := make([]byte, 8)
	if _, err := rand.Read(n); err != nil {
		return err
	}
	line, err := json.Marshal(logBoxed{Number: hex.EncodeToString(n), At: time.Now().UTC(), Record: r})
	if err != nil {
		return err
	}
	path := logBoxPath(root)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	unlock, err := atomicfile.Lock(path + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	if err := logBoxReady(root); err != nil {
		return err
	}
	f, err := atomicfile.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(line, '\n'))
	return errors.Join(err, f.Sync(), f.Close())
}

// logBoxReady says why the box takes no more, or nothing.
func logBoxReady(root string) error {
	fi, err := os.Stat(logBoxPath(root))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err == nil && fi.Size() >= logBoxMost {
		return errLogBoxFull
	}
	return err
}

// logBox takes the records left in root's box into the log. It is one
// program's, for as long as it runs.
type logBox struct {
	root string
	// began is what was already in the log when this program first took any:
	// only a program that stopped half way leaves some of the box there.
	began map[string]bool
}

// take writes what is in the box to the log and empties it, and says how many
// records there were.
func (l *logBox) take() (int, error) {
	path := logBoxPath(l.root)
	if fi, err := os.Stat(path); errors.Is(err, os.ErrNotExist) || err == nil && fi.Size() == 0 {
		return 0, nil
	} else if err != nil {
		return 0, err
	}
	unlock, err := atomicfile.Lock(path + ".lock")
	if err != nil {
		return 0, err
	}
	defer unlock()
	b, err := atomicfile.Read(path)
	if err != nil {
		return 0, err
	}
	if l.began == nil {
		if l.began, err = numbersInLog(l.root); err != nil {
			return 0, err
		}
	}
	n, bad := 0, 0
	lines := bufio.NewScanner(bytes.NewReader(b))
	lines.Buffer(nil, logBoxMost+1<<20)
	for lines.Scan() {
		var x logBoxed
		if json.Unmarshal(lines.Bytes(), &x) != nil || x.Number == "" || x.Record.Check() != nil {
			bad++
			continue
		}
		if l.began[x.Number] {
			continue
		}
		detail := map[string]string{logBoxNumber: x.Number}
		for k, v := range x.Record.Detail {
			detail[k] = v
		}
		if time.Since(x.At) > logBoxLate {
			detail[logBoxTime] = x.At.UTC().Format(time.RFC3339)
		}
		x.Record.Detail = detail
		if err := recordE(l.root, x.Record); err != nil {
			// What was written is known by its number, so the rest is taken
			// next time and none of it twice.
			return n, err
		}
		l.began[x.Number] = true
		n++
	}
	if err := lines.Err(); err != nil {
		return n, err
	}
	if bad > 0 {
		// Only a site that is not itself writes one that cannot be read.
		if err := recordE(l.root, audit.Record{Action: "auditlog.unreadable", Resource: "/", Outcome: audit.Failure,
			Principal: "quilzo", Kind: audit.KindService, Verified: true,
			Detail: map[string]string{"records": fmt.Sprint(bad), "from": "the public site"}}); err != nil {
			return n, err
		}
	}
	if err := os.Truncate(path, 0); err != nil {
		return n, err
	}
	// Emptied: nothing that was in it comes again.
	clear(l.began)
	return n, nil
}

// numbersInLog is the numbers of the records the log's end took from the box.
func numbersInLog(root string) (map[string]bool, error) {
	seen := map[string]bool{}
	events, err := auditEntries(root)
	if errors.Is(err, os.ErrNotExist) {
		return seen, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range events[max(0, len(events)-logBoxLook):] {
		if n := e.Detail[logBoxNumber]; n != "" {
			seen[n] = true
		}
	}
	return seen, nil
}
