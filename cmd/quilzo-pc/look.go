// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/atomicfile"
)

// What people send to a web app waits online until this computer fetches it.
// The studio does that while it is open; while it is not, this program has it
// done by the studio's own command, which ends again and gives its memory
// back (look_windows.go).

// closedLookFile is where the studio writes whether anything can come, and
// whether the person wants it looked for while Quilzo is closed. The name and
// the words are the same there (closedLook in cmd/quilzo/onlinecmd.go).
const closedLookFile = "look-closed.json"

type closedLook struct {
	Online bool `json:"online"`
	Quiet  bool `json:"quiet"`
}

// fetching is the studio's command.
var fetching = []string{"online", "fetch", "--json"}

// wantsLook reads that file. It says as well whether that could be read: one
// that is not there says no, and one that is held for a moment says nothing.
func wantsLook(root string) (c closedLook, known bool) {
	b, err := atomicfile.Read(filepath.Join(root, closedLookFile))
	if errors.Is(err, os.ErrNotExist) {
		return c, true
	}
	return c, err == nil && json.Unmarshal(b, &c) == nil
}

// came is what one look brought. What anybody wrote is not in it.
type came struct {
	Messages  int `json:"messages"`
	Bookings  int `json:"bookings"`
	Cancelled int `json:"cancelled"`
}

// says is that for the corner of the screen, where others may read along: how
// many, and nothing of what is in them. It is empty when there is nothing.
func (c came) says() string {
	var out []string
	for _, n := range []struct {
		n         int
		one, many string
	}{{c.Messages, "new message", "new messages"}, {c.Bookings, "new booking", "new bookings"},
		{c.Cancelled, "booking cancelled", "bookings cancelled"}} {
		if n.n == 1 {
			out = append(out, "1 "+n.one)
		} else if n.n > 1 {
			out = append(out, strconv.Itoa(n.n)+" "+n.many)
		}
	}
	return strings.Join(out, ", ")
}

// heard reads what the studio's command printed.
func heard(out []byte) string {
	var c came
	if json.Unmarshal(out, &c) != nil {
		return ""
	}
	return c.says()
}
