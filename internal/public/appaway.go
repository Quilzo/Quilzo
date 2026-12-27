// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/memberdata"
)

// Adding to an app without a connection, where a collection says it may be
// (memberdata.Collection.Offline).
//
// A page with what an app's people keep is drawn for whoever asks and never
// kept on a device, so with no network there was nothing to add from, and
// what somebody had just written was refused with "check your connection".
//
// # What a device keeps
//
// The page with an empty form and none of the records: the worker asks for it
// so (awayHeader) whenever such a page is opened with a connection. What a
// form lets somebody choose is in it, which is the names of the records one
// may belong to. And what they wrote and has not gone, until it has, for
// thirty days at the most, fifty at a time. Both leave the device when they
// sign out, which first sends what waits and asks before losing any.
//
// New records and nothing else. A change made without a connection is to
// something that others may have changed since; that is refused, as it was.
//
// # Whose it is
//
// What waits is marked with whose account it was written under (appMark), and
// is sent, shown and taken back under no other: the site refuses one marked
// for somebody else, whoever is signed in by then.
//
// # Once
//
// A form that could not be sent may have arrived with only its answer lost.
// Each carries a word made on the device, and a record already kept under it
// is the answer to being sent again (memberdata.Store.AddOnce). So a slow
// connection may be given up on.
//
// The site's word is final on every one: what waits is checked as any other
// when it arrives, and one that is refused is shown on the device with why,
// to be put right or taken back.

const (
	appOnce = "app-once" // the word a device marks one sending with
	appWho  = "app-who"  // whose account it was written under
	appName = "app-name" // the field a waiting one is called by

	// awayHeader is set by the worker: awayPage asks for a page as a device
	// may keep it, and awaySend sends one that waited, which is answered in
	// a word and not with a page. Its answer says whose page it is.
	awayHeader = "Quilzo-Away"
	awayPage   = "page"
	awaySend   = "send"
	awayWhose  = "Quilzo-Who"
)

//go:embed appaway.js
var awayJS string

//go:embed appawayworker.js
var awayWorkerJS string

var awayHash = hashSource(awayJS)

func awayScript() string { return "<script>" + awayJS + "</script>\n" }

// appMark is an account as a device is told it: enough to tell one from
// another, and not the account's id.
func appMark(id string) string {
	if id == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("quilzo app " + id))
	return hex.EncodeToString(sum[:12])
}

// awayOn reports whether a page has a part that may be added to without a
// connection.
func (st *Site) awayOn(body any) bool {
	return st.Offline && slices.ContainsFunc(appOn(body), func(name string) bool {
		c, ok := st.ownedCollection(name)
		return ok && c.Offline
	})
}

// awayWorker is the worker's part that keeps and sends them. It is there for
// any app that reads offline, since what waits on a device is sent whether or
// not more may be added that way.
func (st *Site) awayWorker() string {
	pages, _, err := st.pages()
	if err != nil {
		pages = nil
	}
	taken, at := []string{}, []string{}
	add := func(name string, body any) {
		if len(at) >= 12 || !st.awayOn(body) {
			return
		}
		at = append(at, PagePath(name))
		for _, coll := range appOn(body) {
			if c, ok := st.ownedCollection(coll); ok && c.Offline && !slices.Contains(taken, "/app/"+coll) {
				taken = append(taken, "/app/"+coll)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		add(name, pages[name])
	}
	if set, err := st.decoded(st.served()); err == nil && st.membersOn() {
		own, _ := set.membersAt(time.Now())
		for _, name := range slices.Sorted(maps.Keys(own)) {
			add(name, own[name])
		}
	}
	slices.Sort(at)
	slices.Sort(taken)
	places, _ := json.Marshal(at)
	colls, _ := json.Marshal(taken)
	return strings.NewReplacer("AWAY_PAGES_LIST", string(places), "AWAY_TAKEN_LIST", string(colls)).Replace(awayWorkerJS)
}

// awayForm is what a part of a page is on a device that keeps it: the form,
// and nothing of anybody's.
func (st *Site) awayForm(v *appView, c *memberdata.Collection, l appLook, who memberdata.Reader, links *linker) bool {
	fields := c.Creates(who)
	if !c.Offline || !l.add || len(l.asks.Figures) > 0 || who.ID == "" || len(fields) == 0 {
		return false
	}
	v.Away = true
	v.Add = &appForm{Button: l.button, Told: c.TellingOf(st.MemberData.sentOn(c)), SeenBy: c.SeenBy(), Open: true,
		Fields: appAsked(l.key+"-add", links.choices(c, appFields(c, fields, nil)))}
	return true
}

// nameFrom is the field one that waits is called by: the first that is
// words, since what a record is called is worked out where records are.
func nameFrom(fields []appField) string {
	for _, f := range fields {
		if f.Kind == string(form.Line) || f.Kind == string(form.Para) {
			return f.Name
		}
	}
	return ""
}

// awayAnswer is what became of one that waited, for a device.
type awayAnswer struct {
	Done string `json:"done"`
}

type awayKey struct{}

// waited reports whether this is one that waited on a device.
func waited(r *http.Request) bool { return r.Header.Get(awayHeader) == awaySend }

// answerAway answers a device that what waited is kept.
func answerAway(w http.ResponseWriter, done string) {
	privately(w)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(awayAnswer{Done: done})
}

// forDevice is a request for a page as a device may keep it.
func forDevice(ctx context.Context) context.Context { return context.WithValue(ctx, awayKey{}, true) }

func isForDevice(r *http.Request) bool { return r.Context().Value(awayKey{}) != nil }

// -- a hand with a field ----------------------------------------------------

//go:embed appfield.js
var fieldJS string

var fieldHash = hashSource(fieldJS)

// helpsOn is how a page's parts have the device help fill a field in.
func (st *Site) helpsOn(body any) map[string]bool {
	out := map[string]bool{}
	for _, name := range appOn(body) {
		if c, ok := st.ownedCollection(name); ok {
			for _, fl := range c.Fields {
				if fl.By != "" {
					out[fl.By] = true
				}
			}
		}
	}
	return out
}

// allowDevice lets a page ask for the camera and for where somebody is, when
// a field on it is filled in so. The browser asks the person as well.
func allowDevice(h http.Header, helps map[string]bool) {
	may := h.Get("Permissions-Policy")
	if helps[memberdata.ByScan] {
		may = strings.Replace(may, "camera=()", "camera=(self)", 1)
	}
	if helps[memberdata.ByPlace] {
		may = strings.Replace(may, "geolocation=()", "geolocation=(self)", 1)
	}
	h.Set("Permissions-Policy", may)
}

// Map is where a place is shown on a map, opened by whoever presses it and by
// nothing before.
func (f appField) Map() string {
	lat, lon, _ := strings.Cut(f.Value, ", ")
	return "https://www.openstreetmap.org/?mlat=" + url.QueryEscape(lat) + "&mlon=" + url.QueryEscape(lon) + "#map=17/" +
		url.PathEscape(lat) + "/" + url.PathEscape(lon)
}
