// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package assist

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"strings"

	"github.com/quilzo/quilzo/internal/plaintext"
)

// Amazon Bedrock streams an answer in AWS's own framing, not as server-sent
// events: each frame is its length, its headers' length and a checksum of
// both, then headers (a name, a type and a value each), the payload, and a
// checksum of the whole frame. The headers say what a frame is
// (:message-type event or exception, and :event-type or :exception-type).
// InvokeModel's frames carry the Messages API's own events, base64 in a
// JSON object; Converse's carry its events as they are.

// eventStreamType is the media type of AWS's framing.
const eventStreamType = "application/vnd.amazon.eventstream"

// eventFrameMax is the largest frame read: AWS's own limit.
const eventFrameMax = 16 << 20

// readEventStream hands each frame's headers and payload to fn, checking
// both checksums. A frame AWS calls an exception is a StatusError.
func readEventStream(r io.Reader, fn func(event string, payload []byte) error) error {
	br := bufio.NewReader(r)
	var prelude [12]byte
	for {
		if _, err := io.ReadFull(br, prelude[:]); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("a frame is cut short: %w", err)
		}
		total := binary.BigEndian.Uint32(prelude[0:4])
		headLen := binary.BigEndian.Uint32(prelude[4:8])
		if crc32.ChecksumIEEE(prelude[:8]) != binary.BigEndian.Uint32(prelude[8:12]) {
			return errors.New("a frame's length does not match its checksum")
		}
		if total < 16 || total > eventFrameMax || headLen > total-16 {
			return fmt.Errorf("a frame says it is %d bytes", total)
		}
		rest := make([]byte, total-12)
		if _, err := io.ReadFull(br, rest); err != nil {
			return fmt.Errorf("a frame is cut short: %w", err)
		}
		crc := crc32.NewIEEE()
		crc.Write(prelude[:])
		crc.Write(rest[:len(rest)-4])
		if crc.Sum32() != binary.BigEndian.Uint32(rest[len(rest)-4:]) {
			return errors.New("a frame does not match its checksum")
		}
		headers, err := eventHeaders(rest[:headLen])
		if err != nil {
			return err
		}
		payload := rest[headLen : len(rest)-4]
		switch headers[":message-type"] {
		case "event":
			if err := fn(headers[":event-type"], payload); err != nil {
				return err
			}
		case "exception", "error":
			return eventException(headers, payload)
		}
	}
}

// eventHeaders reads a frame's headers, keeping those whose value is a
// string; the others are stepped over.
func eventHeaders(b []byte) (map[string]string, error) {
	out := map[string]string{}
	for len(b) > 0 {
		n := int(b[0])
		if len(b) < 1+n+1 {
			return nil, errors.New("a frame's headers are cut short")
		}
		name := string(b[1 : 1+n])
		kind := b[1+n]
		b = b[2+n:]
		size := 0
		switch kind {
		case 0, 1: // true, false
		case 2:
			size = 1
		case 3:
			size = 2
		case 4:
			size = 4
		case 5, 8: // a long, a timestamp
			size = 8
		case 9: // a UUID
			size = 16
		case 6, 7: // bytes, a string: a two-byte length first
			if len(b) < 2 {
				return nil, errors.New("a frame's headers are cut short")
			}
			size = int(binary.BigEndian.Uint16(b))
			b = b[2:]
		default:
			return nil, fmt.Errorf("a frame's header %s is of a type (%d) this does not read", name, kind)
		}
		if len(b) < size {
			return nil, errors.New("a frame's headers are cut short")
		}
		if kind == 7 {
			out[name] = string(b[:size])
		}
		b = b[size:]
	}
	return out, nil
}

// eventStatus is the HTTP status Bedrock answers each of its exceptions
// with before a stream begins, so the gateway judges one in a stream as it
// would have judged it then.
var eventStatus = map[string]int{
	"validationException":           400,
	"accessDeniedException":         403,
	"resourceNotFoundException":     404,
	"modelTimeoutException":         408,
	"throttlingException":           429,
	"serviceQuotaExceededException": 429,
	"internalServerException":       500,
	"modelStreamErrorException":     500,
	"modelErrorException":           500,
	"serviceUnavailableException":   503,
}

func eventException(headers map[string]string, payload []byte) error {
	kind := headers[":exception-type"]
	if kind == "" {
		kind = headers[":error-code"]
	}
	code := eventStatus[kind]
	if code == 0 {
		code = 500
	}
	var e struct {
		Message string `json:"message"`
	}
	msg := headers[":error-message"]
	if json.Unmarshal(payload, &e) == nil && e.Message != "" {
		msg = e.Message
	}
	return &StatusError{Code: code, Body: plaintext.Clip(strings.TrimSpace(kind+": "+msg), 300, "")}
}

// readBedrockInvokeStream reads InvokeModel's stream: each chunk is one of
// the Messages API's events, read as readAnthropicStream reads them.
func readBedrockInvokeStream(r io.Reader) (anthropicReply, error) {
	var sse bytes.Buffer
	err := readEventStream(r, func(event string, payload []byte) error {
		if event != "chunk" {
			return nil
		}
		var c struct {
			Bytes string `json:"bytes"`
		}
		if err := json.Unmarshal(payload, &c); err != nil {
			return fmt.Errorf("a chunk is not JSON: %w", err)
		}
		raw, err := base64.StdEncoding.DecodeString(c.Bytes)
		if err != nil {
			return errors.New("a chunk's bytes are not base64")
		}
		var one bytes.Buffer
		if err := json.Compact(&one, raw); err != nil {
			return fmt.Errorf("an event is not JSON: %w", err)
		}
		sse.WriteString("data: ")
		sse.Write(one.Bytes())
		sse.WriteString("\n\n")
		return nil
	})
	if err != nil {
		return anthropicReply{}, err
	}
	return readAnthropicStream(&sse)
}

// awsPathEscape is a value as AWS's SDKs put it into an address: every
// byte but letters, digits and -._~ escaped, a model's ARN with its colons
// and slashes among them.
func awsPathEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '-' || c == '.' || c == '_' || c == '~' {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}
