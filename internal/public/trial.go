// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/letterbox"
)

// The app as it is on its owner's own computer.
//
// Somebody tries their new app: they write in its form, and they press a time
// and Book. That was a real message and a real booking, and the time was gone
// for their customers. So on the owner's computer the pages have the script
// and the markup they have online, this answers it with the same words as the
// letterbox does, and none of it is kept: not in a file, and not past the
// moment Quilzo is closed.
//
// It answers in the same order as well: what is refused first there is refused
// first here (cmd/quilzo, TestATrialAnswersAsTheLetterboxDoes). Only how much
// one place may send in a day is not counted.

// trial is what was sent and booked while it runs, so that what comes twice is
// there once, and the link somebody is given shows them what they did.
type trial struct {
	mu     sync.Mutex
	sent   []string
	booked []tried
}

type tried struct {
	booking.Busy
	// id is the page's own number for what it sent, and code the hash of the
	// private code in the link.
	id, code string
}

// trialMost is how many of each it remembers, the newest.
const trialMost = 50

// Trial is a letterbox for the owner's own computer. Its key is thrown away as
// it is made: what is locked to it nobody reads, and nobody has to.
func Trial() (*Letterbox, error) {
	k, err := letterbox.NewKeys(strings.Repeat("0", 24))
	if err != nil {
		return nil, err
	}
	n, pub, err := k.Public()
	return &Letterbox{App: "trial", Key: n, Pub: pub, trial: &trial{}}, err
}

// trialPatterns are the letterbox's addresses, answered here.
func (st *Site) trialPatterns(add func(string, http.HandlerFunc)) {
	add("POST /1/hello", st.trialHello)
	add("GET /1/free", st.trialFree)
	add("POST /1/put", st.trialPut)
	add("POST /1/book", st.trialBook)
	add("POST /1/mine", st.trialMine)
	add("POST /1/cancel", st.trialMine)
}

// trialSays answers as the letterbox does.
func trialSays(w http.ResponseWriter, code int, v any) {
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// mostLine is the longest line of JSON that the letterbox reads.
const mostLine = 2 << 10

func trialNo(w http.ResponseWriter, code int, why string) {
	trialSays(w, code, map[string]string{"no": why})
}

// trialAsked reads what a page sent: one line of JSON, and after it what it
// locked, which nobody here can open.
func trialAsked(w http.ResponseWriter, r *http.Request, line any) (locked []byte, ok bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, letterbox.MostWritten))
	if err != nil {
		trialNo(w, http.StatusRequestEntityTooLarge, "size")
		return nil, false
	}
	said, locked, _ := bytes.Cut(body, []byte("\n"))
	if err := json.Unmarshal(said, line); err != nil || len(said) > mostLine {
		trialNo(w, http.StatusBadRequest, "words")
		return nil, false
	}
	return locked, true
}

// trialStamp is the time a page was opened. Nobody here needs to be kept from
// writing one.
func trialStamp(at time.Time) string { return strconv.FormatInt(at.Unix(), 10) + ".trial" }

// trialStale is what is wrong with one: a form is not filled in within two
// seconds, and a page of yesterday may ask other things by now.
func trialStale(stamp string) string {
	n, ours := strings.CutSuffix(stamp, ".trial")
	unix, err := strconv.ParseInt(n, 10, 64)
	switch age := time.Since(time.Unix(unix, 0)); {
	case !ours || err != nil:
		return "stamp"
	case age < 2*time.Second:
		return "soon"
	case age > 24*time.Hour+time.Second:
		return "old"
	}
	return ""
}

func (st *Site) trialHello(w http.ResponseWriter, r *http.Request) {
	var asked struct{}
	if _, ok := trialAsked(w, r, &asked); !ok {
		return
	}
	paused, closed, now := false, []string{}, time.Now()
	if setup := st.calendar(); setup != nil {
		paused = setup.Paused
	}
	if st.Forms != nil && st.Forms.Set != nil {
		if set, err := st.Forms.Set(); err == nil && set != nil {
			for _, f := range set.Forms {
				if f.Closed {
					closed = append(closed, f.Name)
				}
			}
		}
	}
	slices.Sort(closed)
	trialSays(w, http.StatusOK, map[string]any{"stamp": trialStamp(now), "closed": closed, "paused": paused, "away": 0, "heard": now.Unix()})
}

// calendar is how the owner's calendar is set up, nil where there is none.
func (st *Site) calendar() *booking.Setup {
	if !st.bookingsOn() {
		return nil
	}
	setup, err := st.Bookings.Setup()
	if err != nil {
		return nil
	}
	return setup
}

// trialBusy is the owner's own calendar with what was tried on top.
func (st *Site) trialBusy(setup *booking.Setup) ([]booking.Busy, error) {
	busy, err := st.Bookings.Book.Window(setup, st.bookingNow())
	for _, x := range st.Letterbox.trial.booked {
		busy = append(busy, x.Busy)
	}
	return busy, err
}

func (st *Site) trialFree(w http.ResponseWriter, r *http.Request) {
	t, setup := st.Letterbox.trial, st.calendar()
	svc, ok := st.service(r.URL.Query().Get("s"))
	if setup == nil || !ok {
		trialNo(w, http.StatusNotFound, "gone")
		return
	}
	if setup.Paused {
		trialNo(w, http.StatusConflict, "paused")
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	busy, err := st.trialBusy(setup)
	var days []booking.Day
	if err == nil {
		days, err = booking.Free(setup, svc, busy, st.bookingNow())
	}
	if err != nil {
		trialNo(w, http.StatusServiceUnavailable, "later")
		return
	}
	from := r.URL.Query().Get("from")
	if at := slices.IndexFunc(days, func(d booking.Day) bool { return d.Date >= from }); at > 0 {
		days = days[at:]
	}
	next, out := "", []map[string]any{}
	for i, d := range days {
		if i == bookingDays {
			next = d.Date
			break
		}
		times := [][2]any{}
		for _, s := range d.Slots {
			times = append(times, [2]any{s.Start.Unix(), s.Label})
		}
		out = append(out, map[string]any{"date": d.Date, "words": d.Label, "times": times})
	}
	trialSays(w, http.StatusOK, map[string]any{"zone": zoneLabel(setup.Zone), "ahead": setup.Ahead(), "days": out, "next": next})
}

// trialTold is a booking as whoever made it may see it.
func (st *Site) trialTold(w http.ResponseWriter, x tried, now time.Time) {
	out := map[string]any{"ok": true, "number": x.ID, "service": x.Service, "start": x.Start.Unix(), "minutes": x.Minutes, "state": "booked"}
	switch {
	case !x.Live():
		out["state"] = "cancelled"
	case !now.Before(x.Start):
		out["state"] = "past"
	}
	if setup := st.calendar(); setup != nil {
		out["zone"] = zoneLabel(setup.Zone)
		if loc, err := setup.Location(); err == nil {
			out["when"] = x.Start.In(loc).Format("Monday 2 January at 15:04")
		}
	}
	if svc, ok := st.service(x.Service); ok {
		out["title"] = svc.Title
	}
	trialSays(w, http.StatusOK, out)
}

var (
	reTrialID   = lazyre.New(`^[0-9a-f]{32}$`)
	reTrialCode = lazyre.New(`^[0-9a-f]{64}$`)
)

// bookingLetter is the longest letter with a booking in it.
const bookingLetter = 8<<10 + letterbox.Over

func (st *Site) trialPut(w http.ResponseWriter, r *http.Request) {
	var asked struct {
		ID, Name, Ver, Stamp string
		Key                  *uint32
	}
	locked, ok := trialAsked(w, r, &asked)
	if !ok {
		return
	}
	if !reTrialID.MatchString(asked.ID) || asked.Key == nil || !letterbox.IsSealedLen(len(locked)) {
		trialNo(w, http.StatusRequestEntityTooLarge, "size")
		return
	}
	t := st.Letterbox.trial
	t.mu.Lock()
	defer t.mu.Unlock()
	if slices.Contains(t.sent, asked.ID) {
		trialSays(w, http.StatusOK, map[string]any{"ok": true, "again": true})
		return
	}
	if stale := trialStale(asked.Stamp); stale != "" {
		trialNo(w, http.StatusBadRequest, stale)
		return
	}
	f := st.formNamed(asked.Name)
	switch {
	case f == nil || asked.Ver != f.Version():
		trialNo(w, http.StatusNotFound, "gone")
		return
	case f.Closed:
		trialNo(w, http.StatusServiceUnavailable, "closed")
		return
	}
	if len(t.sent) == trialMost {
		t.sent = slices.Clone(t.sent[1:])
	}
	t.sent = append(t.sent, asked.ID)
	trialSays(w, http.StatusOK, map[string]any{"ok": true})
}

func (st *Site) trialBook(w http.ResponseWriter, r *http.Request) {
	var asked struct {
		ID, Service, Code, Stamp string
		Start                    int64
		Key                      *uint32
	}
	locked, ok := trialAsked(w, r, &asked)
	if !ok {
		return
	}
	if !reTrialID.MatchString(asked.ID) || !reTrialCode.MatchString(asked.Code) || asked.Key == nil ||
		!letterbox.IsSealedLen(len(locked)) || len(locked) > bookingLetter {
		trialNo(w, http.StatusRequestEntityTooLarge, "size")
		return
	}
	t, start := st.Letterbox.trial, time.Unix(asked.Start, 0)
	t.mu.Lock()
	defer t.mu.Unlock()
	// What came twice is there once.
	if at := slices.IndexFunc(t.booked, func(x tried) bool { return x.id == asked.ID }); at >= 0 {
		if t.booked[at].code != asked.Code {
			trialNo(w, http.StatusRequestEntityTooLarge, "size")
			return
		}
		st.trialTold(w, t.booked[at], st.bookingNow())
		return
	}
	if stale := trialStale(asked.Stamp); stale != "" {
		trialNo(w, http.StatusBadRequest, stale)
		return
	}
	setup := st.calendar()
	svc, have := st.service(asked.Service)
	if setup == nil || !have {
		trialNo(w, http.StatusNotFound, "gone")
		return
	}
	if setup.Paused {
		trialNo(w, http.StatusConflict, "paused")
		return
	}
	busy, err := st.trialBusy(setup)
	if err != nil {
		trialNo(w, http.StatusServiceUnavailable, "later")
		return
	}
	if !booking.Offered(setup, svc, busy, st.bookingNow(), start) {
		trialNo(w, http.StatusConflict, "taken")
		return
	}
	var some [6]byte
	_, _ = rand.Read(some[:])
	x := tried{id: asked.ID, code: asked.Code, Busy: booking.Busy{ID: start.UTC().Format("20060102") + "-" + hex.EncodeToString(some[:]), Service: svc.Name,
		Start: start, Minutes: svc.Minutes, Until: start.Add(time.Duration(svc.Minutes+svc.Buffer) * time.Minute)}}
	if len(t.booked) == trialMost {
		t.booked = slices.Clone(t.booked[1:])
	}
	t.booked = append(t.booked, x)
	st.trialTold(w, x, st.bookingNow())
}

// trialMine shows what was booked, and cancels it where that is asked.
func (st *Site) trialMine(w http.ResponseWriter, r *http.Request) {
	var asked struct{ Number, Code string }
	if _, ok := trialAsked(w, r, &asked); !ok {
		return
	}
	// The page sends the code itself, and what is kept is what it is known by.
	code := letterbox.CodeHash(asked.Code)
	t, now := st.Letterbox.trial, st.bookingNow()
	t.mu.Lock()
	defer t.mu.Unlock()
	at := slices.IndexFunc(t.booked, func(x tried) bool { return x.ID == asked.Number && x.code == code })
	if at < 0 {
		trialNo(w, http.StatusNotFound, "booking")
		return
	}
	x := &t.booked[at]
	if x.Live() && strings.HasSuffix(r.URL.Path, "/cancel") {
		if !now.Before(x.Start) {
			trialNo(w, http.StatusConflict, "past")
			return
		}
		x.Cancelled = &now
	}
	st.trialTold(w, *x, now)
}
