// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package compress

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// The compressed copy of a body everybody is sent, kept.
//
// Under fifty visitors at once this server spent two fifths of its time
// compressing the same few pages again. What a body compresses to depends on
// the body alone, so it is kept by the body's own hash: nothing has to say
// when it is out of date, because another body has another hash, and hashing
// is a tenth of the work of compressing.
//
// Only for an answer that says it is public. One visitor's page is nobody
// else's to be given, so keeping it saves nothing and holds in memory what
// had no reason to be there.

// keptMost is how many bytes of compressed bodies are kept.
const keptMost = 8 << 20

// kept is compressed bodies, by the hash of what they were.
type kept struct {
	mu   sync.Mutex
	by   map[[sha256.Size]byte][]byte
	size int
}

// of is body compressed, from what is kept or made now.
func (k *kept) of(body []byte) ([]byte, error) {
	name := sha256.Sum256(body)
	k.mu.Lock()
	have := k.by[name]
	k.mu.Unlock()
	if have != nil {
		return have, nil
	}
	var b bytes.Buffer
	zw := pool.Get().(*gzip.Writer)
	defer func() {
		zw.Reset(nil)
		pool.Put(zw)
	}()
	zw.Reset(&b)
	if _, err := zw.Write(body); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	out := bytes.Clone(b.Bytes())
	if len(out) > keptMost/8 {
		return out, nil
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.by == nil {
		k.by = map[[sha256.Size]byte][]byte{}
	}
	if k.by[name] == nil {
		for old, b := range k.by {
			if k.size+len(out) <= keptMost {
				break
			}
			k.size -= len(b)
			delete(k.by, old)
		}
		k.by[name] = out
		k.size += len(out)
	}
	return out, nil
}

// whole reports whether body is all of an answer that is everybody's, so
// that its compressed copy may be kept.
func (c *writer) whole(body []byte) bool {
	h := c.Header()
	return c.kept != nil && c.code == http.StatusOK &&
		h.Get("Content-Length") == strconv.Itoa(len(body)) &&
		strings.HasPrefix(h.Get("Cache-Control"), "public")
}
