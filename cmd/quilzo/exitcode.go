// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/board"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/entity"
	"github.com/quilzo/quilzo/internal/handoff"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/member"
	"github.com/quilzo/quilzo/internal/memory"
	"github.com/quilzo/quilzo/internal/newsletter"
	"github.com/quilzo/quilzo/internal/note"
	"github.com/quilzo/quilzo/internal/oauthas"
	"github.com/quilzo/quilzo/internal/odp"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/research"
	"github.com/quilzo/quilzo/internal/schedule"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/shield"
)

// errNotFound marks a refusal because the thing the command was asked about
// is not there: no agent, page, entry or request by that name. It exits 4,
// which the help documents as "not found", rather than 1, which is a
// command that ran and failed.
type errNotFound struct{ error }

func (e errNotFound) Unwrap() error { return e.error }

// errUnavailable marks a refusal because something the command works with,
// and does not make, is not there to use: no template directory to render
// against. It exits 5, which the help documents as "a required dependency
// was missing".
//
// The help listed 5 and nothing returned it. `ipfs id`, `a11y`, `site` and
// `theme show` of a store with no templates exited 1, as a command that ran
// and failed does, so a deployment script could not tell "start a site
// first" from a render that broke.
type errUnavailable struct{ error }

func (e errUnavailable) Unwrap() error { return e.error }

// errSaid is an error in other words, and the same one to whatever asks what
// kind it is.
type errSaid struct {
	error
	words string
}

func (e errSaid) Error() string { return e.words }
func (e errSaid) Unwrap() error { return e.error }

// fileNotThere says in words that a file named on the command line is not there,
// and makes it exit 4 as anything else that is not there does.
//
// The commands hand on what the system said, which is "open prices.csv: no such
// file or directory" on one and "The system cannot find the file specified." on
// another, and each of them exited 1. typed is the command line: a file of the
// store's own that is missing is not one somebody mistyped, and says more with
// its whole path.
func fileNotThere(err error, typed []string) error {
	if err == nil || !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// A name that is empty is a variable somebody forgot to fill, and "open :
	// no such file or directory" names nothing.
	if slices.Contains(typed, "") && reNoName.MatchString(err.Error()) {
		return errMisused{errSaid{err, `the name of a file is wanted here, and "" is empty`}}
	}
	var p *fs.PathError
	if !errors.As(err, &p) || p.Path == "" {
		return err
	}
	// What is being written has another name until it is whole, in the folder
	// somebody typed.
	if !slices.ContainsFunc(typed, func(word string) bool {
		dir := filepath.Dir(word)
		return strings.HasSuffix(word, p.Path) || dir != "." && dir == filepath.Dir(p.Path) && !fileExists(dir)
	}) {
		return err
	}
	what, at, where := "file", p.Path, ""
	if dir := filepath.Dir(at); dir != "." {
		if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
			what, at = "folder", dir
		}
	}
	if !filepath.IsAbs(at) {
		where = " in this folder"
	}
	words := strings.Replace(err.Error(), p.Error(), fmt.Sprintf("there is no %s \"%s\"%s", what, at, where), 1)
	return errNotFound{errSaid{err, words}}
}

// reNoName is what the systems say of a file whose name is empty.
var reNoName = lazyre.New(`(?i)\b(?:open|stat|lstat|rename [^:]*) :`)

// reNoRoom is what they say of a disk that has no room for what is written:
// full, over somebody's share of it, or too small for one file.
var reNoRoom = lazyre.New(`no space left on device|disk quota exceeded|file too large|not enough space on the disk|disk is full`)

// noRoomLeft says so in words, and what to do. It was "write …/.tmp-20323309:
// no space left on device", at whichever file it was that did not fit.
func noRoomLeft(err error) error {
	if err == nil || !isNoRoom(err) && !reNoRoom.MatchString(err.Error()) {
		return err
	}
	return errSaid{err, "there is no room left on this disk, so it was not done. Make some room, and type it again"}
}

// isNoRoom is that in the system's number, which is the same in every language:
// a Windows that has no English says it in its own.
func isNoRoom(err error) bool {
	var no syscall.Errno
	if !errors.As(err, &no) {
		return false
	}
	const handleDiskFull, diskFull = 39, 112
	return no == syscall.ENOSPC || runtime.GOOS == "windows" && (no == handleDiskFull || no == diskFull)
}

// nobodyAnswers says in words that what a command asks over a network is not
// there: the systems say "dial tcp 127.0.0.1:2525: connect: connection refused",
// and "No connection could be made because the target machine actively refused
// it", and neither says what to do.
func nobodyAnswers(err error) error {
	var op *net.OpError
	var dns *net.DNSError
	if err == nil || !errors.As(err, &op) && !errors.As(err, &dns) || op != nil && op.Op != "dial" {
		return err
	}
	var said error = op
	if op == nil {
		said = dns
	}
	words := ""
	switch {
	case errors.As(err, &dns):
		words = dns.Name + " is not found: look whether the address is right, and whether this computer is on the internet"
	case op.Addr == nil:
		return err
	default:
		words = op.Addr.String() + " does not answer: look whether the address is right, and whether it is switched on"
	}
	return errSaid{err, strings.Replace(err.Error(), said.Error(), words, 1)}
}

// reNotJSON is where a file that is of another kind stops being read.
var reNotJSON = lazyre.New(`invalid character '[^']*' looking for beginning of value`)

// reNothingThere is what the libraries say of a file that ends before it says
// anything.
var reNothingThere = lazyre.New(`unexpected end of JSON input|\bEOF\b`)

// fileHasNothing says in words that a file named on the command line is empty,
// or is a folder, where the libraries say "EOF" and the system "is a directory".
func fileHasNothing(err error, typed []string) error {
	if err == nil {
		return nil
	}
	for _, word := range typed {
		for _, at := range []string{word, word[strings.Index(word, "=")+1:]} {
			fi, serr := os.Stat(at)
			switch {
			case serr != nil || strings.HasPrefix(at, "-"):
			case fi.IsDir() && (errors.Is(err, syscall.EISDIR) || strings.Contains(err.Error(), "Incorrect function")):
				return errMisused{errSaid{err, fmt.Sprintf("%q is a folder, and a file is wanted here", at)}}
			case fi.Mode().IsRegular() && fi.Size() == 0 && reNothingThere.MatchString(err.Error()):
				return errSaid{err, fmt.Sprintf("there is nothing in the file %q", at)}
			case fi.Mode().IsRegular() && reNotJSON.MatchString(err.Error()) && !beginsJSON(at):
				return errSaid{err, reNotJSON.Std().ReplaceAllString(err.Error(), "it is not JSON, and that is wanted here")}
			}
		}
	}
	return err
}

// beginsJSON is whether a file looks like JSON at all: one that does has a
// mistake in it, and where that is helps who wrote it.
func beginsJSON(at string) bool {
	f, err := atomicfile.Open(at)
	if err != nil {
		return false
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, 64))
	b, _ = asWords(b, nil)
	b = bytes.TrimSpace(b)
	return len(b) > 0 && (b[0] == '{' || b[0] == '[')
}

// exitCode is the code an error leaves the program with, and the one place
// an error becomes one of the codes `quilzo help` documents.
//
// Each exit in main picked its own, and most picked 1: a mistyped command,
// a subcommand nobody has and a flag a command does not take were 1, as
// were a reader refused publish by the access policy, an administrator
// approving their own request and `agent show` of an agent nobody
// declared. The help tells a script to branch on the code rather than on
// the wording, and on these the code said only that something went wrong.
//
// What a package says is not there, or refused, is named here once, so the
// commands that pass its error on need not each remember to.
func exitCode(err error) int {
	var blocked errBlocked
	var misused errMisused
	var missing errNotFound
	var unavailable errUnavailable
	switch {
	case err == nil:
		return out.OK
	case errors.As(err, &blocked), errors.Is(err, dual.ErrRefused),
		errors.Is(err, dual.ErrLastAdministrator), errors.Is(err, odp.ErrSameAdministrator),
		errors.Is(err, shield.ErrSameProposer), errors.Is(err, collection.ErrReserved),
		errors.Is(err, collection.ErrForMembers),
		errors.Is(err, register.ErrRefused), errors.Is(err, register.ErrModel):
		return out.ExitBlocked
	case errors.As(err, &misused):
		return out.ExitUsage
	case errors.As(err, &missing), errors.Is(err, errNoStore),
		errors.Is(err, dual.ErrNoRequest), errors.Is(err, member.ErrNotFound),
		errors.Is(err, board.ErrNotFound), errors.Is(err, booking.ErrNotFound),
		errors.Is(err, note.ErrNotFound), errors.Is(err, handoff.ErrNotFound),
		errors.Is(err, memory.ErrNoEntry), errors.Is(err, schedule.ErrNothingPending),
		errors.Is(err, research.ErrNotFound), errors.Is(err, research.ErrNoProject),
		errors.Is(err, auth.ErrNoToken), errors.Is(err, shield.ErrNoProtection),
		errors.Is(err, shield.ErrNoChange), errors.Is(err, shield.ErrNotTrusted),
		errors.Is(err, oauthas.ErrNoConnection),
		errors.Is(err, odp.ErrNoProposal), errors.Is(err, newsletter.ErrNoIssue),
		errors.Is(err, audit.ErrNoEntry), errors.Is(err, register.ErrNotFound),
		errors.Is(err, schema.ErrNoType), errors.Is(err, entity.ErrNoEntity):
		return out.ExitNotFound
	case errors.As(err, &unavailable):
		return out.ExitUnavailable
	}
	return out.ExitFailure
}
