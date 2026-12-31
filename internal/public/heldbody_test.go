// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/throttle"
)

// heldBody is what was sent, whose last part comes only when let go.
type heldBody struct {
	io.Reader
	reading func()
	let     chan struct{}
	once    sync.Once
}

func (b *heldBody) Read(p []byte) (int, error) {
	b.once.Do(func() { b.reading(); <-b.let })
	return b.Reader.Read(p)
}

// The limit on what one address sends holds for what it sends at once. It
// was asked before the body was read and counted after, so a hundred
// submissions whose last byte was held back were all let in together.
func TestSubmissionsHeldOpenAreLimitedTogether(t *testing.T) {
	policy := throttle.Default()
	policy.After = 3
	const sent = 40
	at := time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)

	forms, _ := rateSite(t, policy)
	books, _, _, now := bookingSite(t)
	books.Bookings.Limit, books.Bookings.Audit = throttle.New(policy), nil
	*now = at.Add(time.Minute)
	letters := newsletterSite(t).st
	letters.Newsletter.Limit, letters.Newsletter.Audit = throttle.New(policy), nil

	for name, c := range map[string]struct {
		st     *Site
		target string
		values url.Values
	}{
		"a form": {forms, "/form/enquiry", url.Values{"who": {"somebody"},
			form.StampField: {signed("/form/contact", time.Now().Add(-time.Hour))}}},
		"a booking": {books, "/book/cut", url.Values{"page": {"book"}, "slot": {"1"}, "name": {"Ann"},
			"email": {"ann@example.com"}, form.StampField: {signed("/book/cut", at)}}},
		"a sign-up": {letters, "/newsletter/subscribe", url.Values{"page": {"news"}, "email": {"nobody"}}},
	} {
		let := make(chan struct{})
		var reading, done sync.WaitGroup
		codes := make(chan int, sent)
		h := c.st.Handler()
		for range sent {
			reading.Add(1)
			done.Go(func() {
				r := httptest.NewRequest(http.MethodPost, c.target, &heldBody{
					Reader: strings.NewReader(c.values.Encode()), reading: reading.Done, let: let})
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				r.RemoteAddr = "203.0.113.7:5555"
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				codes <- w.Code
			})
		}
		reading.Wait()
		close(let)
		done.Wait()
		close(codes)
		taken := 0
		for code := range codes {
			if code != http.StatusTooManyRequests {
				taken++
			}
		}
		if taken == 0 || taken > policy.After+2 {
			t.Errorf("%s: %d of %d at once were taken, against %d free", name, taken, sent, policy.After)
		}
	}
}
