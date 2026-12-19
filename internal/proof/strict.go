// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package proof

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// A bundle is read strictly, and scripts/verify/verify.py reads it by the
// same rules, so that one file cannot be read two ways.
//
// Go's decoder matches a key to a field without regard to case, takes the
// last of two keys that are the same, and reads bytes that are not UTF-8
// as U+FFFD; Python's does none of those. A file with "Action" in place of
// "action", or "action" twice, or a byte that is not UTF-8, was one record
// to Quilzo and another to the script, and a checker that verifies what the
// other refuses is a way round both. So a file that leans on any of them is
// refused here, and by the script, before either reads a record:
//
//   - it is not UTF-8;
//   - an object holds the same key twice;
//   - outside a record's detail, an object holds a key that is not one of
//     the names below and that Go would still read as one (strings.EqualFold:
//     "Action", "ACTION", or "kind" spelt with the Kelvin sign);
//   - it nests deeper than maxDepth, which Python's decoder cannot follow as
//     far as Go's;
//   - a number is longer than maxNumber characters, which Python's refuses to
//     read as an integer at all past a point Go's never reaches.
//
// A detail is a map, which Go reads by exact key, so only the duplicate rule
// holds in one. Keys that are not names at all are read by neither, and are
// allowed: a later bundle may carry more.

const (
	maxDepth  = 32
	maxNumber = 32
)

// names is every key a bundle, a receipt made before bundles, a record, a
// head, a timestamp or a key file has: the json tags of Bundle, legacy,
// Subject, Entry, audit.Event, audit.SignedHead, Timestamp and Keys.
var names = []string{
	// Bundle and legacy.
	"format", "subject", "made", "entries", "head", "cosignatures", "timestamps", "keys",
	"run", "agent", "connection", "app", "person",
	// Subject.
	"kind", "id", "label",
	// Entry.
	"entry", "index", "proof",
	// audit.Event.
	"seq", "at", "prev", "hash", "action", "resource", "source", "outcome",
	"principal", "verified", "detail", "model",
	// audit.SignedHead.
	"size", "root", "ed25519", "mldsa", "key_id", "algorithms", "checkpoint",
	// Keys.
	"note",
	// Timestamp.
	"authority", "token",
}

// strictJSON says what in data a strict reader refuses, or nil.
func strictJSON(data []byte) error {
	if !utf8.Valid(data) {
		return errors.New("it is not UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	type frame struct {
		object, detail, wantKey bool
		key                     string
		seen                    map[string]bool
	}
	var stack []*frame
	values := 0
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			if len(stack) > 0 {
				return io.ErrUnexpectedEOF
			}
			return nil
		}
		if err != nil {
			return err
		}
		var top *frame
		if len(stack) > 0 {
			top = stack[len(stack)-1]
		}
		if top == nil {
			if values++; values > 1 {
				return errors.New("it holds more than one value")
			}
		}
		if top != nil && top.object && top.wantKey {
			if tok == json.Delim('}') {
				stack = stack[:len(stack)-1]
				continue
			}
			key, _ := tok.(string)
			if top.seen[key] {
				return fmt.Errorf("an object holds the key %q twice", key)
			}
			top.seen[key] = true
			if !top.detail {
				for _, n := range names {
					if key != n && strings.EqualFold(key, n) {
						return fmt.Errorf("an object holds the key %q, which is not %q and would be read as it", key, n)
					}
				}
			}
			top.key, top.wantKey = key, false
			continue
		}
		// A value, in an object, an array or alone.
		if top != nil && top.object {
			top.wantKey = true
		}
		switch tok {
		case json.Delim('{'):
			detail := top != nil && top.object && top.key == "detail"
			stack = append(stack, &frame{object: true, detail: detail, wantKey: true, seen: map[string]bool{}})
		case json.Delim('['):
			stack = append(stack, &frame{})
		case json.Delim(']'):
			stack = stack[:len(stack)-1]
		default:
			if n, ok := tok.(json.Number); ok && len(n) > maxNumber {
				return fmt.Errorf("a number is %d characters long", len(n))
			}
		}
		if len(stack) > maxDepth {
			return fmt.Errorf("it nests deeper than %d", maxDepth)
		}
	}
}

// ReadKeys reads a published key file, head.pub.json, by the same rules as
// a bundle.
func ReadKeys(data []byte) (Keys, error) {
	var k Keys
	if err := strictJSON(data); err != nil {
		return k, fmt.Errorf("this is not a published key file: %w", err)
	}
	if err := json.Unmarshal(data, &k); err != nil {
		return k, fmt.Errorf("this is not a published key file: %w", err)
	}
	return k, nil
}
