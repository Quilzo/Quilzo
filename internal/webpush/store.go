// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package webpush

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// Store keeps a site's subscriptions.
//
// A subscription is personal data: its address reaches one person's
// browser, and nobody else's. So it is kept as the site's members are
// (internal/member): not in the content store, which is append-only and
// cannot erase anything, but one plain file each, readable by the store's
// owner only, removed whole when the browser unsubscribes, when its push
// service says it is gone, or when the person asks. A small interface, so
// the place personal data is kept can change without the senders and the
// site changing with it.
type Store interface {
	// Add keeps a subscription, replacing one with the same address.
	Add(Subscription) error
	// Change is one step over the one with this address, which is nil when
	// there is none: what fn answers is kept in its place, and nil drops it.
	Change(endpoint string, fn func(had *Subscription) *Subscription) error
	// Remove drops the subscription with this address, and says whether
	// there was one.
	Remove(endpoint string) (bool, error)
	// All is every subscription, the oldest first.
	All() ([]Subscription, error)
	// Count is how many there are.
	Count() (int, error)
	// Has says whether a subscription with this address is kept.
	Has(endpoint string) (bool, error)
	// Get is the one with this address, or nil.
	Get(endpoint string) (*Subscription, error)
}

// MaxSubscriptions is the most subscriptions a site keeps. Anybody may
// subscribe, a few times a minute from each address, and one file each
// is small, but an address that changes is not limited: past this, a new
// one is refused, and a browser already subscribed may still renew.
const MaxSubscriptions = 50_000

// Dir is a Store in a directory: one file a subscription, named by the
// SHA-256 of its address, so a name says nothing about whose it is.
type Dir struct {
	Path string
}

var _ Store = Dir{}

var reFile = lazyre.New(`^[0-9a-f]{64}\.json$`)

func (d Dir) file(endpoint string) string {
	sum := sha256.Sum256([]byte(endpoint))
	return filepath.Join(d.Path, hex.EncodeToString(sum[:])+".json")
}

// hold holds the directory against every process that has it open: the
// public site adds, a sender removes.
func (d Dir) hold() (func(), error) {
	if err := os.MkdirAll(d.Path, 0o700); err != nil {
		return nil, err
	}
	return atomicfile.Lock(filepath.Join(d.Path, ".lock"))
}

// Add keeps a subscription.
func (d Dir) Add(s Subscription) error {
	if strings.TrimSpace(s.Endpoint) == "" {
		return errors.New("a subscription has an address")
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	done, err := d.hold()
	if err != nil {
		return err
	}
	defer done()
	return atomicfile.Write(d.file(s.Endpoint), b, 0o600)
}

// Change is one step over a subscription.
func (d Dir) Change(endpoint string, fn func(had *Subscription) *Subscription) error {
	if strings.TrimSpace(endpoint) == "" {
		return errors.New("a subscription has an address")
	}
	done, err := d.hold()
	if err != nil {
		return err
	}
	defer done()
	path := d.file(endpoint)
	had, err := d.Get(endpoint)
	if err != nil {
		return err
	}
	next := fn(had)
	if next == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(next)
	if err != nil {
		return err
	}
	return atomicfile.Write(path, b, 0o600)
}

// Get is the subscription with an address, or nil. One that cannot be read is
// as good as none: its browser asks again.
func (d Dir) Get(endpoint string) (*Subscription, error) {
	b, err := atomicfile.Read(d.file(endpoint))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s Subscription
	if json.Unmarshal(b, &s) != nil || s.Endpoint != endpoint {
		return nil, nil
	}
	return &s, nil
}

// ForAll is the browsers that asked for what a person sends everybody.
func ForAll(subs []Subscription) []Subscription {
	return slices.DeleteFunc(subs, func(s Subscription) bool { return s.Only })
}

// Remove drops a subscription.
func (d Dir) Remove(endpoint string) (bool, error) {
	done, err := d.hold()
	if err != nil {
		return false, err
	}
	defer done()
	err = os.Remove(d.file(endpoint))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// All reads every subscription. One that cannot be read is left out.
func (d Dir) All() ([]Subscription, error) {
	entries, err := os.ReadDir(d.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Subscription
	for _, e := range entries {
		if !reFile.MatchString(e.Name()) {
			continue
		}
		b, err := atomicfile.Read(filepath.Join(d.Path, e.Name()))
		if err != nil {
			continue
		}
		var s Subscription
		if json.Unmarshal(b, &s) == nil && s.Endpoint != "" {
			out = append(out, s)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Since.Before(out[j].Since) })
	return out, nil
}

// Count counts the subscriptions without reading them.
func (d Dir) Count() (int, error) {
	entries, err := os.ReadDir(d.Path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	n := 0
	for _, e := range entries {
		if reFile.MatchString(e.Name()) {
			n++
		}
	}
	return n, err
}

// Has says whether a subscription with this address is kept.
func (d Dir) Has(endpoint string) (bool, error) {
	_, err := os.Stat(d.file(endpoint))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
