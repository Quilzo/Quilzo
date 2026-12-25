// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/render"
)

// A page as it was drawn, and one drawing for everybody who asks at once.
//
// # What names a page
//
// What it says. The tag was the hash of the page's own content, with more
// mixed in for each thing somebody noticed it left out: listings, comments,
// scripts, a chatbot's button. It never had the menu or the layout. A site
// published a new layout, and a browser that had been there before asked
// whether its copy was still good and was told that it was, so the people who
// know a site best were the ones who did not see it change. A list of what a
// page is drawn from is always one entry short; the drawing is not.
//
// # Why that costs nothing
//
// Naming a page by its drawing means drawing it to answer "has it changed".
// So one drawing answers everybody for a second. Four hundred people arriving
// together are one page drawn, not four hundred.
//
// Publishing still takes effect at once, because the content's hash is in the
// key and a publish changes it. What the key leaves out, a menu or a form's
// wording, is a second old at most.
//
// Only what is the same for everybody is shared (page says which): never a
// member's page, a booking, a variant, or anything drawn for one visitor.

const (
	// drawnFor is how long one drawing answers for.
	drawnFor = time.Second
	// drawnMost is how many are kept at once, and the most a flood of
	// addresses could make this hold. A key is only ever a page that exists.
	drawnMost = 256
)

// errNotDrawn is what somebody waiting for a drawing gets when drawing it
// panicked: the panic is the drawer's own.
var errNotDrawn = errors.New("the page could not be drawn")

// drawing is one page drawn, or being drawn until done is closed.
type drawing struct {
	done chan struct{}
	at   time.Time
	html string
	tag  string
	err  error
}

// drawings is the pages drawn in the last second, by what they were drawn
// from.
type drawings struct {
	mu sync.Mutex
	by map[string]*drawing
}

// get is the drawing under key, made by draw unless there is one from the
// last second or somebody is making one, which is waited for.
func (d *drawings) get(key string, draw func() (string, string, error)) (string, string, error) {
	d.mu.Lock()
	if have := d.by[key]; have != nil {
		select {
		case <-have.done:
			if time.Since(have.at) < drawnFor {
				d.mu.Unlock()
				return have.html, have.tag, have.err
			}
		default:
			d.mu.Unlock()
			<-have.done
			return have.html, have.tag, have.err
		}
	}
	if d.by == nil {
		d.by = map[string]*drawing{}
	}
	if len(d.by) >= drawnMost {
		for k, old := range d.by {
			select {
			case <-old.done:
				if time.Since(old.at) >= drawnFor {
					delete(d.by, k)
				}
			default:
			}
		}
	}
	mine := &drawing{done: make(chan struct{}), err: errNotDrawn}
	kept := len(d.by) < drawnMost
	if kept {
		d.by[key] = mine
	}
	d.mu.Unlock()

	defer func() {
		// Set before anybody is let through, and a failure not kept: the
		// next visitor tries again.
		mine.at = time.Now()
		if kept && mine.err != nil {
			d.mu.Lock()
			if d.by[key] == mine {
				delete(d.by, key)
			}
			d.mu.Unlock()
		}
		close(mine.done)
	}()
	mine.html, mine.tag, mine.err = draw()
	return mine.html, mine.tag, mine.err
}

// stampsIn is src keeping the form stamps it hands out.
func stampsIn(src render.Sources) (render.Sources, *[]string) {
	stamps := &[]string{}
	if mint := src.Stamp; mint != nil {
		src.Stamp = func(at time.Time) string {
			s := mint(at)
			*stamps = append(*stamps, s)
			return s
		}
	}
	return src, stamps
}

// drawnTag names a page by what it says. A form's stamp says when the page
// was drawn, which is not something it says to anybody, so it is left out;
// the classification banner goes round the page after this, so it is put in.
func (st *Site) drawnTag(html string, stamps []string) string {
	for _, s := range stamps {
		html = strings.ReplaceAll(html, s, "")
	}
	h := sha256.New()
	if policy := st.markingPolicy(); policy.Enabled() {
		banner, _ := policy.BannerHTML()
		h.Write([]byte(banner + "\x00"))
	}
	h.Write([]byte(html))
	return `"` + hex.EncodeToString(h.Sum(nil))[:32] + `"`
}
