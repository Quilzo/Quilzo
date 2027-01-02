// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"github.com/quilzo/quilzo/internal/atomicfile"
)

// Reading and writing the store's own small files, shared by the commands.

func agentsDir(root string) string { return filepath.Join(root, "agents") }

// maxLine is the longest line a JSON Lines file may have: one record, of
// whatever a person or a program wrote, never the whole file on one line.
const maxLine = 1 << 20

// loadJSONL reads a file of one object per line. Blank lines and lines
// starting with # are skipped; a missing file is empty.
func loadJSONL(path string, each func([]byte) error) error {
	f, err := atomicfile.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	return eachLine(path, f, each)
}

func eachLine(path string, r io.Reader, each func([]byte) error) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), maxLine)
	for line := 1; sc.Scan(); line++ {
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		if err := each([]byte(text)); err != nil {
			return fmt.Errorf("%s line %d: %w", path, line, err)
		}
	}
	return sc.Err()
}

// loadGivenJSONL is loadJSONL for a file somebody named on the command
// line, which is refused when it is not there. Read as an empty file, a
// mistyped path to an evaluation's cases was reported as a file that
// "holds no cases", and a decider's evaluation went on with none.
func loadGivenJSONL(path string, each func([]byte) error) error {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return errNotFound{fmt.Errorf("there is no file %s", path)}
	}
	b, err := asWords(atomicfile.Read(path))
	if err != nil {
		return err
	}
	return eachLine(path, bytes.NewReader(b), each)
}

// asWords is a file somebody wrote, in the letters everything here is read in.
//
// The prompt most people have on Windows writes two bytes a letter with ">",
// and its editor puts a mark in front. What the help says to type, quilzo type
// example > FILE.json and then quilzo type add FILE.json, was refused there
// with "invalid character 'ÿ' looking for beginning of value".
func asWords(b []byte, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}
	little, big := bytes.HasPrefix(b, []byte{0xff, 0xfe}), bytes.HasPrefix(b, []byte{0xfe, 0xff})
	if !little && !big {
		return bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), nil
	}
	units := make([]uint16, 0, len(b)/2)
	for at := 2; at+1 < len(b); at += 2 {
		if little {
			units = append(units, binary.LittleEndian.Uint16(b[at:]))
		} else {
			units = append(units, binary.BigEndian.Uint16(b[at:]))
		}
	}
	return []byte(string(utf16.Decode(units))), nil
}

// stdio is "-", which a command line takes for standard input where a file
// is read and standard output where one is written. It was a file name like
// any other: `quilzo add about=-` was "open -: no such file", and `records
// export -o -` wrote a file called "-", which is awkward to remove and never
// what was meant, while a script piping the export into gzip got nothing.
const stdio = "-"

// readInput reads a file a person named, or standard input for "-",
// refusing more than limit bytes.
func readInput(path string, limit int64) ([]byte, error) {
	if path != stdio {
		return readBounded(path, limit)
	}
	b, err := io.ReadAll(io.LimitReader(os.Stdin, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("standard input is larger than %d bytes", limit)
	}
	return b, nil
}

// toStdout reports whether a command's output goes to standard output: no
// file was named, or "-" was. A command says where it wrote only when that
// was a file, so the stream piped on carries the output and nothing else.
func toStdout(path string) bool { return path == "" || path == stdio }

// notStdio refuses "-" where a directory is written: `export json --to -`
// made a directory of that name.
func notStdio(path, flag string) error {
	if path == stdio {
		return errMisused{fmt.Errorf("%s is a directory to write into, and - is standard output; name a directory", flag)}
	}
	return nil
}

// readBounded reads a file, refusing one larger than limit.
func readBounded(path string, limit int64) ([]byte, error) {
	f, err := atomicfile.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, limit)
	}
	return b, nil
}

// multiFlag is a flag that may be given more than once.
type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }
