// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"time"

	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/listing"
)

// The business behind the site, on its pages and for machines.
//
// People read it in a business section, wherever a page has one. A search
// engine, a map or an assistant reads the same in the head of the first page
// and of every page that shows it, in llms.txt, and in those pages' plain
// copies. All of it comes from one file, so none can say something else.

// business is the details, and whether there are any.
func (st *Site) business() (business.Details, bool) {
	if st.Business == nil {
		return business.Details{}, false
	}
	d, err := st.Business()
	if err != nil || d == nil {
		// One that cannot be read says nothing, and the Get found screen
		// says why. It takes no page down with it.
		return business.Details{}, false
	}
	return *d, true
}

// today is the clock on the business's own wall. The server's is somewhere
// else: by it a shop in Los Angeles that is closed for Christmas was open
// again at four in the afternoon.
func (st *Site) today() time.Time {
	if st.Zone != nil {
		return st.now().In(st.Zone())
	}
	return st.now().In(listing.Zone())
}

func (st *Site) businessData() map[string]any {
	d, ok := st.business()
	if !ok {
		return nil
	}
	out := d.Shown(st.Name, st.today())
	out["plain"] = d.Text(st.Name, st.today())
	return out
}

// shopRows is who sells here, for the foot of the page.
func (st *Site) shopRows() []any {
	if st.Shop == nil {
		return nil
	}
	var out []any
	for _, r := range st.Shop() {
		out = append(out, map[string]any{"label": r.Label, "text": r.Text, "href": r.Href, "plain": r.Href == ""})
	}
	return out
}

// businessLD is the details for the head of a page, "" where they are not
// what the page is about.
func (st *Site) businessLD(page string, body any) string {
	d, ok := st.business()
	if !ok || page != st.Index && !shows(body, "business") {
		return ""
	}
	return d.LD(st.Name, st.Description, st.BaseURL, st.today())
}

// shows says whether a page has a section of a kind.
func shows(body any, kind string) bool {
	m, _ := body.(map[string]any)
	list, _ := m["sections"].([]any)
	for _, s := range list {
		if sec, _ := s.(map[string]any); sec[kind] != nil {
			return true
		}
	}
	return false
}
