// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package business

import "strings"

// What a part of a page shows of the details. Most show all of them. The page
// that says when a shop is open shows the hours, and the one on privacy says
// who runs it.

// The choices of Only. An empty one is everything.
const (
	OnlyReach = "reach" // how to call, write and come by
	OnlyHours = "hours" // when it is open
	OnlyOwner = "owner" // who runs it, and where to write about your data
)

// Only is what a part that shows one thing of the details has of what Shown
// gives, nil where there is nothing of it to show. Its layout draws nothing
// then, as it does where nothing was said at all.
func Only(what string, shown map[string]any) map[string]any {
	keys := map[string][]string{
		OnlyReach: {"address", "area", "phone", "call", "email", "map", "links"},
		OnlyHours: {"week", "special"},
		OnlyOwner: {"owner", "email"},
	}[what]
	if shown == nil {
		return nil
	}
	if keys == nil {
		// Its name alone is over every page already.
		for _, k := range []string{"address", "area", "phone", "email", "map", "links", "week", "special"} {
			if shown[k] != nil {
				return shown
			}
		}
		return nil
	}
	out := map[string]any{}
	for _, k := range keys {
		if v, ok := shown[k]; ok {
			out[k] = v
		}
	}
	if len(out) == 0 || what == OnlyOwner && out["owner"] == nil {
		return nil
	}
	if out["only_"+what] = true; what == OnlyReach {
		// Drawn as all of them are, under the name.
		out["name"] = shown["name"]
	}
	out["plain"] = plainly(out)
	return out
}

// plainly is what such a part shows, in lines to read aloud.
func plainly(shown map[string]any) string {
	var b strings.Builder
	say := func(label, v string) {
		if v != "" {
			b.WriteString(label + ": " + v + "\n")
		}
	}
	str := func(k string) string { s, _ := shown[k].(string); return s }
	say("Run by", str("owner"))
	say("Name", str("name"))
	lines, _ := shown["address"].([]any)
	var at []string
	for _, l := range lines {
		if s, ok := l.(string); ok {
			at = append(at, s)
		}
	}
	say("Address", strings.Join(at, ", "))
	say("Comes to customers in", str("area"))
	say("Telephone", str("phone"))
	say("Email", str("email"))
	for _, k := range []string{"week", "special"} {
		rows, _ := shown[k].([]any)
		for _, r := range rows {
			m, _ := r.(map[string]any)
			days, _ := m["days"].(string)
			hours, _ := m["hours"].(string)
			say(days, hours)
		}
	}
	return b.String()
}

// Says is whether the details say anything to show in such a part.
func (d Details) Says(what string) bool {
	reach := d.Phone != "" || d.Email != "" || len(d.lines()) > 0 || d.Area != "" || d.Map != "" || len(d.Links) > 0
	switch what {
	case OnlyReach:
		return reach
	case OnlyHours:
		return d.Hours != nil || len(d.Special) > 0
	case OnlyOwner:
		return d.Owner != ""
	}
	return reach || d.Hours != nil || len(d.Special) > 0
}
