// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"strings"

	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/media"
)

// What somebody does who reads of a thing and wants it.
//
// Where it can be paid for there is a Buy button, and that is all there is to
// press. Elsewhere the page of it ended with its price, and whoever wanted it
// had to find the page with the telephone number on it: there is one button
// that leads to how the shop is reached.

// contactPage is the page that says how to get in touch, in every ready
// beginning.
const contactPage = "contact"

// nextStep is the way on for a thing nobody can buy by pressing a button, on a
// site of these pages: nil where its owner said no way to be reached.
func (st *Site) nextStep(pages map[string]any) func(map[string]any) (href, label string) {
	d, known := st.business()
	page, _ := pages[contactPage].(map[string]any)
	form, _ := page["form"].(string)
	var href, label string
	switch {
	case page != nil && (form != "" || known && shows(page, "business") && d.Says(business.OnlyReach)):
		href, label = "/"+contactPage, "Ask about it"
	case known && d.Phone != "":
		href, _ = d.Shown(st.Name, st.today())["call"].(string)
		label = "Call us about it"
	case known && d.Email != "":
		href, label = "mailto:"+d.Email, "Write to us about it"
	default:
		return nil
	}
	return func(map[string]any) (string, string) { return href, label }
}

// shareProduct has the page of a thing for sale say what it is to whoever is
// sent its address: a message with a link in it shows the name, the words and
// the picture, and showed the name of the shop over nothing.
func shareProduct(page any, rec map[string]any) {
	pg, _ := page.(map[string]any)
	name, _ := rec["name"].(string)
	if pg == nil || strings.TrimSpace(name) == "" {
		return
	}
	if t, _ := pg["title"].(string); strings.TrimSpace(t) == "" {
		rec["shared_as"] = name
	}
	if about, _ := rec["summary"].(string); pg["description"] == nil && strings.TrimSpace(about) != "" {
		pg["description"] = about
	}
	if img, _ := rec["image"].(string); pg["share_image"] == nil {
		if id, ok := media.IDIn(img); ok {
			pg["share_image"] = "/media/" + id
			if pg["share_image_alt"], _ = rec["alt"].(string); pg["share_image_alt"] == "" {
				pg["share_image_alt"] = name
			}
		}
	}
}
