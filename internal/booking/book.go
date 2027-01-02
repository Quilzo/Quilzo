// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package booking

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/mailaddr"
)

// Book is where bookings are kept: calendar/ the busy times, a file a
// month, and details/ who booked each, a file a booking.
//
//	bookings/calendar/2026-11.json   []Busy, by start
//	bookings/calendar.lock           held while the calendar changes
//	bookings/details/ID.json         Details, written once
type Book struct{ dir string }

// Open opens, and makes, a book.
func Open(dir string) (*Book, error) {
	for _, d := range []string{filepath.Join(dir, "calendar"), filepath.Join(dir, "details")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	return &Book{dir: dir}, nil
}

// Details is who booked: what the admin reads and nothing else does.
type Details struct {
	ID      string    `json:"id"`
	Service string    `json:"service"`
	Start   time.Time `json:"start"`
	// Name and Email are empty for a time that was blocked, and Email for a
	// booking somebody here wrote down for a person who gave none.
	Name  string    `json:"name"`
	Email string    `json:"email"`
	Phone string    `json:"phone,omitempty"`
	Note  string    `json:"note,omitempty"`
	At    time.Time `json:"at"`
	// Source is where it was made: "web", or Here.
	Source string `json:"source,omitempty"`
	// Page is where on the site it was made, and Token what whoever booked
	// holds to see and cancel it: for the link in a letter to them. The
	// calendar has the token only as a hash.
	Page  string `json:"page,omitempty"`
	Token string `json:"token,omitempty"`
	// Junk says why it was probably no person who booked, for one that came
	// from the letterbox of a web app that is online.
	Junk string `json:"junk,omitempty"`
}

// Booking is a booking as the admin sees it: when, and who.
type Booking struct {
	When Busy    `json:"when"`
	Who  Details `json:"who"`
}

// Errors a visitor is told.
var (
	ErrTaken    = errors.New("that time has just been taken, or is no longer offered; choose another")
	ErrNotFound = errors.New("there is no such booking")
	ErrPast     = errors.New("that booking has already started")
	ErrPaused   = errors.New("bookings are not being taken just now")
	// ErrAlready comes with the booking that the very same form made a moment
	// ago: a button pressed twice.
	ErrAlready = errors.New("that is booked already")
	// ErrDetails is what a visitor sent that is not enough to book with;
	// the error wrapping it says what.
	ErrDetails = errors.New("not enough to book with")
)

// Here is the source of a booking that somebody at the business wrote down.
const Here = "here"

var reID = lazyre.New(`^\d{8}-[0-9a-f]{12}$`)

// ValidID says whether a string is a booking's id.
func ValidID(id string) bool { return reID.MatchString(id) }

// Wrong is each thing that is wrong with what somebody sent: Fault.At is name,
// email, phone or note.
type Wrong []Fault

func (w Wrong) Error() string {
	var said []string
	for _, f := range w {
		said = append(said, f.Says)
	}
	return strings.Join(said, " ")
}

// Clean tidies what a visitor sent, and says everything that is wrong with it.
func (d *Details) Clean() error { return d.clean(true) }

// CleanHere is Clean for what somebody here writes down for a person, who may
// have given no address.
func (d *Details) CleanHere() error { return d.clean(false) }

func (d *Details) clean(mustReach bool) error {
	d.Name = strings.TrimSpace(oneLine(d.Name))
	d.Email = strings.TrimSpace(oneLine(d.Email))
	d.Phone = strings.TrimSpace(oneLine(d.Phone))
	d.Note = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\n' || !unicode.IsControl(r) {
			return r
		}
		return -1
	}, d.Note))
	var w Wrong
	bad := func(at, says string) { w = append(w, Fault{At: at, Service: -1, Says: says}) }
	switch {
	case d.Name == "":
		bad("name", "Write a name.")
	case utf8.RuneCountInString(d.Name) > 100:
		bad("name", "A name can be at most 100 letters long.")
	}
	switch {
	case d.Email == "" && mustReach:
		bad("email", "Write an email address, such as you@example.com.")
	case d.Email != "" && !mailaddr.Valid(d.Email):
		bad("email", "That is not an email address. Write one such as you@example.com.")
	}
	// A person reads it, so it is whatever tells them how to ring: "07700
	// 900123 after 5pm" was refused for its letters, and the booking was lost
	// over a box nobody has to fill in.
	if utf8.RuneCountInString(d.Phone) > maxPhone {
		bad("phone", fmt.Sprintf("A telephone number can be at most %d letters and figures long.", maxPhone))
	}
	if utf8.RuneCountInString(d.Note) > 1000 {
		bad("note", "A note can be at most 1000 letters long.")
	}
	if w == nil {
		return nil
	}
	return w
}

const maxPhone = 60

func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

// month is the calendar file a time falls in, by its UTC date.
func (b *Book) month(t time.Time) string {
	return filepath.Join(b.dir, "calendar", t.UTC().Format("2006-01")+".json")
}

func (b *Book) lock() (func(), error) { return atomicfile.Lock(filepath.Join(b.dir, "calendar.lock")) }

func (b *Book) readMonth(path string) ([]Busy, error) {
	body, err := atomicfile.Read(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Busy
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return out, nil
}

func (b *Book) writeMonth(path string, busy []Busy) error {
	if len(busy) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	sort.Slice(busy, func(i, j int) bool { return busy[i].Start.Before(busy[j].Start) })
	body, err := json.Marshal(busy)
	if err != nil {
		return err
	}
	return atomicfile.Write(path, body, 0o600)
}

// Busy is every booking, standing or cancelled, that starts from a day
// before from to a day after to.
func (b *Book) Busy(from, to time.Time) ([]Busy, error) {
	// A blocked day the clocks go back on is 25 hours long.
	const near = 26 * time.Hour
	var out []Busy
	for m := firstOfMonth(from.Add(-near)); !m.After(to.Add(near)); m = m.AddDate(0, 1, 0) {
		busy, err := b.readMonth(b.month(m))
		if err != nil {
			return nil, err
		}
		for _, x := range busy {
			if !x.Start.Before(from.Add(-near)) && !x.Start.After(to.Add(near)) {
				out = append(out, x)
			}
		}
	}
	return out, nil
}

func firstOfMonth(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// Window is the bookings Free needs: from now to as far ahead as bookings
// are taken.
func (b *Book) Window(s *Setup, now time.Time) ([]Busy, error) {
	return b.Busy(now, now.AddDate(0, 0, s.Ahead()+1))
}

// Reserve books a service at a time, if that time is still offered, and
// keeps who booked it apart from the calendar. It answers the booking and
// the token the visitor holds to see and cancel it: d.Token when that is given,
// made from what they sent, so that the same form sent twice is one booking
// (ErrAlready).
func (b *Book) Reserve(s *Setup, svc Service, start, now time.Time, d Details) (Busy, string, error) {
	return b.reserve(s, svc, start, now, d, nil)
}

func (b *Book) reserve(s *Setup, svc Service, start, now time.Time, d Details, hold *time.Time) (Busy, string, error) {
	if s.Paused {
		return Busy{}, "", ErrPaused
	}
	if err := d.Clean(); err != nil {
		return Busy{}, "", fmt.Errorf("%w: %w", ErrDetails, err)
	}
	return b.put(s, busyFor(svc, start, hold), d, now, func(busy []Busy) error {
		if !Offered(s, svc, busy, now, start) {
			return ErrTaken
		}
		return nil
	})
}

func busyFor(svc Service, start time.Time, hold *time.Time) Busy {
	return Busy{Service: svc.Name, Start: start, Minutes: svc.Minutes, Hold: hold,
		Until: start.Add(time.Duration(svc.Minutes+svc.Buffer) * time.Minute)}
}

// put writes a time in the calendar and who it is for beside it, when may
// says so of the calendar as it is under the lock: two people who read the
// same free time do not both get it.
func (b *Book) put(s *Setup, x Busy, d Details, now time.Time, may func(busy []Busy) error) (Busy, string, error) {
	unlock, err := b.lock()
	if err != nil {
		return Busy{}, "", err
	}
	defer unlock()
	busy, err := b.Busy(earlier(now, x.Start), later(x.Until, now.AddDate(0, 0, s.Ahead()+1)))
	if err != nil {
		return Busy{}, "", err
	}
	token := d.Token
	if token != "" {
		for _, b := range busy {
			if b.Live() && b.Start.Equal(x.Start) && b.Service == x.Service && b.Matches(token) {
				return b, token, ErrAlready
			}
		}
	}
	if err := may(busy); err != nil {
		return Busy{}, "", err
	}
	raw := make([]byte, 6)
	tok := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return Busy{}, "", err
	}
	if _, err := rand.Read(tok); err != nil {
		return Busy{}, "", err
	}
	if token == "" {
		token = base64.RawURLEncoding.EncodeToString(tok)
	}
	x.Start, x.Until = x.Start.UTC(), x.Until.UTC()
	x.ID, x.Token = x.Start.Format("20060102")+"-"+hex.EncodeToString(raw), tokenHash(token)
	d.ID, d.Service, d.Start, d.At, d.Token = x.ID, x.Service, x.Start, now.UTC(), token
	// Who first, then when: a calendar entry with nobody behind it would be
	// a time nobody can be told about, and details with no entry are swept
	// up as stale.
	if err := b.writeDetails(d); err != nil {
		return Busy{}, "", err
	}
	month, err := b.readMonth(b.month(x.Start))
	if err != nil {
		return Busy{}, "", err
	}
	if err := b.writeMonth(b.month(x.Start), append(month, x)); err != nil {
		_ = os.Remove(b.detailsPath(x.ID))
		return Busy{}, "", err
	}
	return x, token, nil
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte("quilzo booking " + token))
	return hex.EncodeToString(sum[:])
}

// FeedHash is how the owner's calendar feed token is kept.
func FeedHash(token string) string {
	sum := sha256.Sum256([]byte("quilzo booking feed " + token))
	return hex.EncodeToString(sum[:])
}

// Matches says, in constant time, whether a token is a booking's.
func (x Busy) Matches(token string) bool {
	return token != "" && subtle.ConstantTimeCompare([]byte(tokenHash(token)), []byte(x.Token)) == 1
}

// Find is a booking as the calendar holds it.
func (b *Book) Find(id string) (Busy, error) {
	if !ValidID(id) {
		return Busy{}, ErrNotFound
	}
	day, err := time.Parse("20060102", id[:8])
	if err != nil {
		return Busy{}, ErrNotFound
	}
	month, err := b.readMonth(b.month(day))
	if err != nil {
		return Busy{}, err
	}
	for _, x := range month {
		if x.ID == id {
			return x, nil
		}
	}
	return Busy{}, ErrNotFound
}

// Cancel cancels a booking for whoever holds its token, or, with an empty
// token, for the site: by names who. A booking already cancelled answers
// as it is.
func (b *Book) Cancel(id, token, by string, now time.Time) (Busy, error) {
	if !ValidID(id) {
		return Busy{}, ErrNotFound
	}
	unlock, err := b.lock()
	if err != nil {
		return Busy{}, err
	}
	defer unlock()
	day, _ := time.Parse("20060102", id[:8])
	path := b.month(day)
	month, err := b.readMonth(path)
	if err != nil {
		return Busy{}, err
	}
	for i, x := range month {
		if x.ID != id {
			continue
		}
		if by == "visitor" && !x.Matches(token) {
			return Busy{}, ErrNotFound
		}
		if !x.Live() {
			return x, nil
		}
		if by == "visitor" && !now.Before(x.Start) {
			return Busy{}, ErrPast
		}
		at := now.UTC()
		month[i].Cancelled, month[i].By = &at, by
		return month[i], b.writeMonth(path, month)
	}
	return Busy{}, ErrNotFound
}

// ErrNotMissed is said when a booking cannot be one nobody came to.
var ErrNotMissed = errors.New("that booking is cancelled, or not over yet")

// Missed writes down that nobody came to a booking, or, with back, that they
// did after all.
func (b *Book) Missed(id string, back bool, now time.Time) (Busy, error) {
	may := false
	x, err := b.update(id, func(x *Busy) bool {
		if may = x.Live() && !x.Blocked && !now.Before(x.Start); !may || back == (x.Missed == nil) {
			return false
		}
		at := now.UTC()
		if x.Missed = &at; back {
			x.Missed = nil
		}
		return true
	})
	if err == nil && !may {
		err = ErrNotMissed
	}
	return x, err
}

func (b *Book) detailsPath(id string) string { return filepath.Join(b.dir, "details", id+".json") }

// writeDetails writes who booked, once: an existing file is never
// overwritten, so the site can add a booking and not change one. Whole or
// not at all: with the disk full it left half a file, which nothing could
// read, so nobody's bookings could be found or erased until it was swept
// up a day later.
func (b *Book) writeDetails(d Details) error {
	body, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return atomicfile.CreateOnce(b.detailsPath(d.ID), body, 0o600)
}

// ReadDetails is who booked. For the admin: the site never calls it.
func (b *Book) ReadDetails(id string) (Details, error) {
	var d Details
	if !ValidID(id) {
		return d, ErrNotFound
	}
	body, err := atomicfile.Read(b.detailsPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return d, ErrNotFound
	}
	if err != nil {
		return d, err
	}
	return d, json.Unmarshal(body, &d)
}

// AllDetails is who made each booking the book holds, the calendar's or
// not, oldest first: for finding everything kept about one person (quilzo
// person). For the admin: the site never calls it.
func (b *Book) AllDetails() ([]Details, error) {
	names, err := filepath.Glob(filepath.Join(b.dir, "details", "*.json"))
	if err != nil {
		return nil, err
	}
	var out []Details
	for _, n := range names {
		id := strings.TrimSuffix(filepath.Base(n), ".json")
		if !ValidID(id) {
			continue
		}
		d, err := b.ReadDetails(id)
		if errors.Is(err, ErrNotFound) {
			continue // erased or swept while this was reading
		}
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out, nil
}

// List is every booking from a time to another, with who made it, by
// start. For the admin.
func (b *Book) List(from, to time.Time) ([]Booking, error) {
	busy, err := b.Busy(from, to)
	if err != nil {
		return nil, err
	}
	var out []Booking
	for _, x := range busy {
		if x.End().Before(from) || x.Start.After(to) {
			continue
		}
		d, err := b.ReadDetails(x.ID)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return nil, err
		}
		out = append(out, Booking{When: x, Who: d})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].When.Start.Before(out[j].When.Start) })
	return out, nil
}

// Erase removes who made a booking, and cancels it if it stands: what a
// visitor asking to be forgotten is owed.
func (b *Book) Erase(id, by string, now time.Time) error {
	if _, err := b.Cancel(id, "", by, now); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if err := os.Remove(b.detailsPath(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Expire forgets bookings whose appointment ended longer ago than keep:
// who made them, and then the time itself, which stays while money is owed
// for it, or may still come. It answers how many.
func (b *Book) Expire(keep time.Duration, now time.Time) (int, error) {
	unlock, err := b.lock()
	if err != nil {
		return 0, err
	}
	defer unlock()
	cutoff := now.Add(-keep)
	files, err := filepath.Glob(filepath.Join(b.dir, "calendar", "*.json"))
	if err != nil {
		return 0, err
	}
	gone := 0
	for _, path := range files {
		month, err := b.readMonth(path)
		if err != nil {
			return gone, err
		}
		kept := month[:0]
		for _, x := range month {
			if x.End().Before(cutoff) {
				if err := os.Remove(b.detailsPath(x.ID)); err != nil && !errors.Is(err, os.ErrNotExist) {
					return gone, err
				}
				if x.Owed() && now.Sub(x.End()) < owedFor || x.Awaited(now) {
					kept = append(kept, x)
					continue
				}
				gone++
				continue
			}
			kept = append(kept, x)
		}
		if len(kept) != len(month) {
			if err := b.writeMonth(path, kept); err != nil {
				return gone, err
			}
		}
	}
	// Details with no calendar entry: a booking whose entry was never
	// written, a day old or more.
	orphans, err := filepath.Glob(filepath.Join(b.dir, "details", "*.json"))
	if err != nil {
		return gone, err
	}
	for _, path := range orphans {
		id := strings.TrimSuffix(filepath.Base(path), ".json")
		if _, err := b.Find(id); errors.Is(err, ErrNotFound) {
			if fi, err := os.Stat(path); err == nil && now.Sub(fi.ModTime()) > 24*time.Hour {
				_ = os.Remove(path)
			}
		}
	}
	return gone, nil
}
