// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package witness asks witnesses to cosign the checkpoints of Quilzo's log,
// by the protocol in c2sp.org/tlog-witness.
//
// A log's own signature proves what the log said. A witness's proves that it
// said the same to the witness as to everybody else the witness has spoken
// for: a witness keeps the last checkpoint it cosigned for each log, and
// cosigns a new one only with a proof that the new tree holds the old one as
// it was. A log that shows one history to an auditor and another to a court
// has to get every witness to sign both, and a witness that has signed one
// signs no other.
//
// The old size sent must be the size the witness last cosigned; otherwise it
// answers 409 with that size, so a log that lost count, or that has never
// been there, learns where to start.
package witness

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/checkpoint"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// maxAnswer bounds a witness's answer: a few signature lines.
const maxAnswer = 1 << 16

// Request is an add-checkpoint request.
type Request struct {
	Old   int64
	Proof [][]byte
	Note  []byte
}

// Body is the request as it is sent.
func (r Request) Body() []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "old %d\n", r.Old)
	for _, h := range r.Proof {
		b.WriteString(base64.StdEncoding.EncodeToString(h) + "\n")
	}
	b.WriteString("\n")
	b.Write(r.Note)
	return b.Bytes()
}

// Conflict is a witness that last cosigned another size than the one sent:
// Size is that size.
type Conflict struct{ Size int64 }

func (c *Conflict) Error() string {
	return fmt.Sprintf("the witness last cosigned this log at %d entries", c.Size)
}

// Ask sends an add-checkpoint request to the witness at base, and returns
// the signature lines it answers with, unverified: the caller checks them
// against the witness's keys. A 409 is a *Conflict.
func Ask(ctx context.Context, client *http.Client, base string, req Request) ([]checkpoint.Signature, error) {
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(base, "/")+"/add-checkpoint",
		bytes.NewReader(req.Body()))
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(hr)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusConflict:
		s := strings.TrimSuffix(string(body), "\n")
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 0 || s != strconv.FormatInt(n, 10) {
			return nil, fmt.Errorf("the witness answered 409 without a size it last cosigned")
		}
		return nil, &Conflict{Size: n}
	default:
		return nil, fmt.Errorf("the witness answered %d: %s", resp.StatusCode, oneLine(string(body)))
	}
	var sigs []checkpoint.Signature
	for rest := string(body); rest != ""; {
		line, after, found := strings.Cut(rest, "\n")
		if !found {
			return nil, errors.New("the witness's answer does not end its last line")
		}
		s, err := checkpoint.ParseSignature(line + "\n")
		if err != nil {
			return nil, fmt.Errorf("the witness answered with something that is not a signature: %w", err)
		}
		sigs = append(sigs, s)
		rest = after
	}
	if len(sigs) == 0 {
		return nil, errors.New("the witness answered with no signature")
	}
	return sigs, nil
}

// oneLine is a reply's first line, bounded, for an error message.
func oneLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return strings.ToValidUTF8(plaintext.Clip(s, 200, ""), "?")
}
