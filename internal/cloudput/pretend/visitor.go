// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package pretend

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"github.com/quilzo/quilzo/internal/letterbox"
)

// Visitor is somebody who has a page of a web app open, and does what its
// script does (internal/letterbox/js/page.js).
type Visitor struct {
	Sky *Cloudflare
	// At is the letterbox's address, and Origin the one of the page.
	At, Origin string
	// Keys are those of the web app. A browser is given only the public half
	// of the newest.
	Keys *letterbox.Keys
	// From is the internet address they ask from. Without one, each thing
	// they send comes from another.
	From string
	// Stamp is what a page was given that is open already. Without one, a page
	// is opened for each thing that is sent.
	Stamp string
	// Line is how they get there. nil is Sky.
	Line http.RoundTripper
}

// Said is what the letterbox answered.
type Said struct {
	// Status is 0 where the line broke.
	Status int `json:"-"`
	// No is why not.
	No                            string
	OK, Again, Paused             bool
	Stamp, Number, State, Service string
	// Title and When are the service and the time in words.
	Title, When string
	Closed      []string
	Away, Start int64
	Minutes     int
	Zone, Next  string
	Days        []FreeDay
}

// Open opens a page, and is counted. site is where they came from, and code
// the printed code they followed, or nothing.
func (v *Visitor) Open(page, site, code string) Said {
	return v.Ask("/1/hello", map[string]any{"page": page, "first": true, "from": site, "code": code, "count": true}, nil)
}

// stamp is what a page is given as it opens, without being counted again.
func (v *Visitor) stamp() string {
	if v.Stamp != "" {
		return v.Stamp
	}
	return v.Ask("/1/hello", map[string]any{"page": "/", "count": false}, nil).Stamp
}

// Write fills in a form of that version and sends it.
func (v *Visitor) Write(form, ver string, values map[string]string) (id string, s Said) {
	a := letterbox.About{Kind: letterbox.KindForm, Name: form, Ver: ver, ID: hexOf(16)}
	sealed := v.lock(a, map[string]any{"values": values, "page": "/", "trap": "", "took": 8000})
	return a.ID, v.Ask("/1/put", map[string]any{"name": form, "ver": ver, "id": a.ID, "key": v.key(), "stamp": v.stamp()}, sealed)
}

// Book books a service. who is name, email, phone and note.
func (v *Visitor) Book(service string, start int64, who map[string]string) (code string, s Said) {
	code = hexOf(16)
	a := letterbox.About{Kind: letterbox.KindBook, Name: service, ID: hexOf(16), Start: start, Code: letterbox.CodeHash(code)}
	inside := map[string]any{"name": "", "email": "", "phone": "", "note": "", "page": "/", "code": code, "trap": "", "took": 8000}
	for k, x := range who {
		inside[k] = x
	}
	return code, v.Ask("/1/book", map[string]any{"service": service, "start": start, "id": a.ID, "code": a.Code, "key": v.key(), "stamp": v.stamp()}, v.lock(a, inside))
}

// Mine looks at a booking, and Cancel takes it back.
func (v *Visitor) Mine(number, code string) Said {
	return v.Ask("/1/mine", map[string]any{"number": number, "code": code}, nil)
}

// Cancel takes a booking back.
func (v *Visitor) Cancel(number, code string) Said {
	return v.Ask("/1/cancel", map[string]any{"number": number, "code": code}, nil)
}

// Free is the free times of a service from a date on, or from now.
func (v *Visitor) Free(service, from string) Said {
	return v.do(http.MethodGet, "/1/free?"+url.Values{"s": {service}, "from": {from}}.Encode(), nil)
}

func (v *Visitor) key() uint32 {
	n, _, err := v.Keys.Public()
	if err != nil {
		v.Sky.T.Error(err)
	}
	return n
}

func (v *Visitor) lock(a letterbox.About, inside any) []byte {
	plain, err := json.Marshal(inside)
	if err != nil {
		v.Sky.T.Error(err)
	}
	sealed, err := letterbox.Seal(v.Keys, a, plain)
	if err != nil {
		v.Sky.T.Error(err)
	}
	return sealed
}

// Ask sends a line and what is locked after it, whatever they are.
func (v *Visitor) Ask(path string, line any, sealed []byte) Said {
	b, err := json.Marshal(line)
	if err != nil {
		v.Sky.T.Error(err)
	}
	return v.do(http.MethodPost, path, append(append(b, '\n'), sealed...))
}

func (v *Visitor) do(method, path string, body []byte) (s Said) {
	r, err := http.NewRequest(method, v.At+path, bytes.NewReader(body))
	if err != nil {
		v.Sky.T.Error(err)
		return s
	}
	r.Header = http.Header{"Origin": {v.Origin}, "Cf-Connecting-Ip": {v.From}}
	if v.From == "" {
		r.Header.Set("Cf-Connecting-Ip", v.Sky.another())
	}
	var line http.RoundTripper = v.Sky
	if v.Line != nil {
		line = v.Line
	}
	resp, err := line.RoundTrip(r)
	if err != nil {
		return s
	}
	defer resp.Body.Close()
	if json.NewDecoder(resp.Body).Decode(&s) == nil {
		s.Status = resp.StatusCode
	}
	return s
}

// another is an internet address nobody asked from yet.
func (s *Cloudflare) another() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n++
	return fmt.Sprintf("10.%d.%d.%d", s.n>>16&255, s.n>>8&255, s.n&255)
}

// HoursFrom is the opening hours as they arrive there.
func (s *Cloudflare) HoursFrom(h *letterbox.Hours) *Hours {
	out := &Hours{}
	b, err := json.Marshal(h)
	if err == nil {
		err = json.Unmarshal(b, out)
	}
	if err != nil {
		s.T.Error(err)
	}
	return out
}

// Put is how a test that is not about putting online has a letterbox there,
// with its address open and taking what offer and hours say. It answers with
// where it is.
func (s *Cloudflare) Put(name string, k *letterbox.Keys, offer *letterbox.Offer, hours *letterbox.Hours) (at string, b *Box) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Home == "" {
		s.Home = "mine"
	}
	b = newBox(s)
	b.Offer = offer
	if hours != nil {
		b.Hours = s.HoursFrom(hours)
	}
	pub, _ := k.Sign.Public().(ed25519.PublicKey)
	it := &Script{Tags: []string{"quilzo", "quilzo-app-" + k.App}, Open: true, Migration: "v1", Box: b, Versions: []map[string]string{nil}, Build: []string{""},
		Programs: []Program{{Metadata: []byte("{}"), Vars: map[string]string{"APP": k.App, "PC": base64.StdEncoding.EncodeToString(pub)}}}}
	it.runs(0)
	s.Scripts[name] = it
	return "https://" + name + "." + s.Home + ".workers.dev", b
}
