// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// Client asks one letterbox.
type Client struct {
	// At is its address, https://NAME-letterbox.ACCOUNT.workers.dev.
	At   string
	Keys *Keys
	// HTTP carries it, and nil is the guarded way out of this program.
	HTTP *http.Client
	Now  func() time.Time

	mu sync.Mutex
	// ahead is how far its clock is ahead of this one.
	ahead time.Duration
	// kept is the newest letter that it was told is on the disk here.
	kept int64
}

// Waits are the pauses taken with a letterbox, which a rehearsal makes short.
var Waits = struct {
	// Open is how long a page has to be open before it may send.
	Open time.Duration
	// Pause is the first pause of Ready, each is twice the one before up to
	// Longest, and Ready how long it tries in all.
	Pause, Longest, Ready time.Duration
}{2 * time.Second, time.Second, 10 * time.Second, 3 * time.Minute}

// askFor is how long one question may take: as much as it may hold, on a slow
// line.
const askFor = 2 * time.Minute

// farApart is how wrong the clock of this computer may be before its person
// is told.
const farApart = 5 * time.Minute

// Call asks once. Where the clocks are apart it asks once more by the clock
// there, and answers ErrClock with the answer when they are far apart.
//
// What of Own and Erase is too much for one question goes before, in
// questions of its own. Everything may be asked again that had no answer.
func (c *Client) Call(ctx context.Context, a Ask) (*Got, error) {
	parts := a.parts()
	for _, p := range parts[:len(parts)-1] {
		if _, err := c.call(ctx, p); err != nil && !errors.As(err, new(ErrClock)) {
			return nil, err
		}
	}
	return c.call(ctx, parts[len(parts)-1])
}

func (c *Client) call(ctx context.Context, a Ask) (*Got, error) {
	body, err := a.body()
	if err != nil {
		return nil, err
	}
	g, err := c.ask(ctx, a, body, 0)
	if off := (*offClock)(nil); errors.As(err, &off) {
		g, err = c.ask(ctx, a, body, c.setBy(off))
		if errors.As(err, &off) {
			return nil, errors.New("the letterbox did not take the time of this computer. Try again in a minute")
		}
	}
	if err != nil {
		return nil, err
	}
	there := time.UnixMilli(g.Now)
	c.mu.Lock()
	c.ahead = there.Sub(c.clock())
	c.kept = max(c.kept, a.Since)
	off := -c.ahead
	c.mu.Unlock()
	if off.Abs() > farApart {
		return g, ErrClock{Off: off}
	}
	return g, nil
}

func (c *Client) clock() time.Time {
	if c.Now == nil {
		return time.Now()
	}
	return c.Now()
}

// offClock is the letterbox refusing the time a question was signed with. now
// is its own clock, and at what it was asked with.
type offClock struct{ now, at int64 }

func (*offClock) Error() string { return "the letterbox's clock says another time" }

// setBy takes its clock over from a refusal, and answers with how much later
// than that the next question is to be signed.
//
// A time that was nearly right is refused as well when something was signed
// with a later one already: by this computer before its clock was put right.
// That was less than a minute later, so nearly a minute later will do.
func (c *Client) setBy(off *offClock) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ahead = time.UnixMilli(off.now).Sub(c.clock())
	const near = time.Minute
	if (time.Duration(off.at-off.now) * time.Millisecond).Abs() <= near {
		return near - time.Second
	}
	return 0
}

// signed is the time of the newest question to each letterbox, by its web app,
// for it takes none twice. Every look has a Client of its own, and the clock of
// some computers stands still for a hundredth of a second, so this is kept for
// as long as the program runs.
var signed = struct {
	sync.Mutex
	at map[string]int64
}{at: map[string]int64{}}

// signedAt is the time for a question, later than that of any before, whether
// or not that one was answered: it may have got there all the same. One more
// than a minute later was signed by a clock that was wrong, and not taken.
func (c *Client) signedAt(later time.Duration) int64 {
	c.mu.Lock()
	at := c.clock().Add(c.ahead + later).UnixMilli()
	c.mu.Unlock()
	signed.Lock()
	defer signed.Unlock()
	if last := signed.at[c.Keys.App]; last >= at && last-at <= time.Minute.Milliseconds() {
		at = last + 1
	}
	signed.at[c.Keys.App] = at
	return at
}

func (c *Client) ask(ctx context.Context, a Ask, body []byte, later time.Duration) (*Got, error) {
	if len(c.Keys.Sign) != ed25519.PrivateKeySize {
		return nil, errors.New("there is no key here to ask the letterbox with")
	}
	at := c.signedAt(later)
	sum := sha256.Sum256(body)
	words := "quilzo pc 1\n" + c.Keys.App + "\n" + strconv.FormatInt(at, 10) + "\n" + hex.EncodeToString(sum[:])
	ctx, stop := context.WithTimeout(ctx, askFor)
	defer stop()
	resp, err := c.send(ctx, http.MethodPost, "/pc", body, http.Header{
		"Content-Type":  {"application/octet-stream"},
		"X-Quilzo-Time": {strconv.FormatInt(at, 10)},
		"X-Quilzo-Sign": {base64.StdEncoding.EncodeToString(ed25519.Sign(c.Keys.Sign, []byte(words)))}})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		no := readRefusal(resp)
		if no.Status == http.StatusUnauthorized && no.No == "time" && isTime(no.Now) {
			return nil, &offClock{now: no.Now, at: at}
		}
		return nil, no.why()
	}
	return readGot(resp.Body, a.Since)
}

// send makes one request. It follows no detour: a letterbox makes none, and
// what is sent is for it alone.
func (c *Client) send(ctx context.Context, method, path string, body []byte, head http.Header) (*http.Response, error) {
	u, err := url.Parse(c.At)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" {
		return nil, errors.New("the address of the letterbox was not kept rightly. Put your web app online once more")
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://"+u.Host+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range head {
		req.Header[k] = v
	}
	req.Header.Set("User-Agent", "quilzo")
	through := c.HTTP
	if through == nil {
		through = guarded()
	}
	h := *through
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := h.Do(req)
	if err != nil {
		return nil, unreached(err)
	}
	return resp, nil
}

var guarded = sync.OnceValue(func() *http.Client { return fetch.Speaking("cloud", fetch.Public, askFor) })

// unreached says why nothing answered. An address that is new has no
// certificate at first. That it has no name yet looks the same as a computer
// without a line.
func unreached(err error) error {
	var (
		alert tls.AlertError
		cert  x509.CertificateInvalidError
		host  x509.HostnameError
	)
	switch {
	case errors.As(err, &cert) && cert.Reason == x509.Expired:
		return &plainly{"the letterbox could not show who it is. Look whether the day and the time of this computer are right", err}
	case errors.As(err, &alert), errors.As(err, &host):
		return &plainly{ErrNotThere.Error(), errors.Join(ErrNotThere, err)}
	}
	return &plainly{"the letterbox was not reached. Look whether this computer is online, and try again", err}
}

// refusal is an answer other than yes: in the letterbox's own words, or in
// Cloudflare's, which has a number for each of its own.
type refusal struct {
	Status int    `json:"-"`
	Code   int    `json:"-"`
	No     string `json:"no"`
	Now    int64  `json:"now"`
}

// reCode finds that number: "error code: 1027", or on a page for people
// "Error" and "1027" with what makes them look so between.
var reCode = lazyre.New(`(?i)\berror(?:\s+code)?:?\s*(?:<[^<>]*>\s*)*(1\d{3})\b`)

func readRefusal(resp *http.Response) refusal {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	no := refusal{}
	if json.Unmarshal(b, &no) != nil {
		no = refusal{}
	}
	if m := reCode.FindSubmatch(b); m != nil && no.No == "" {
		no.Code, _ = strconv.Atoi(string(m[1]))
	}
	no.Status = resp.StatusCode
	return no
}

// Cloudflare's numbers for a program that is asked too often for the free
// plan, and for an address with no program behind it.
const (
	codeUsedUp   = 1027
	codeNothing  = 1042
	codeNoOrigin = 1016
)

func (r refusal) why() error {
	switch {
	case r.Code == codeUsedUp, r.No == "full":
		return ErrFull
	case r.Status == http.StatusUnauthorized && r.No == "sign":
		return ErrOther
	case r.Status == http.StatusNotFound, r.Code == codeNothing, r.Code == codeNoOrigin:
		return ErrNotThere
	case r.Status == http.StatusTooManyRequests:
		return errors.New("the letterbox is asked too often just now. Try again in a few minutes")
	case r.Status >= 500:
		// It also gives up where an answer would take it too long.
		return cut(r)
	case r.Status/100 == 3:
		return errors.New("something else answered in the place of the letterbox. Look whether this computer is really online")
	}
	return &plainly{errOdd.Error(), errors.Join(errOdd, r)}
}

func (r refusal) Error() string {
	return fmt.Sprintf("the letterbox answered %d %s", r.Status, r.No)
}

// Ready waits until the letterbox answers, which a new one can take a few
// minutes to do, and says in the end why it did not.
func (c *Client) Ready(ctx context.Context) error {
	ctx, stop := context.WithTimeout(ctx, Waits.Ready)
	defer stop()
	var why error
	for pause := Waits.Pause; ; pause = min(2*pause, Waits.Longest) {
		_, err := c.Call(ctx, Ask{Max: 1})
		if err == nil || errors.As(err, new(ErrClock)) {
			return nil
		}
		// A question that the time ran out on says nothing about the letterbox.
		if why == nil || ctx.Err() == nil {
			why = err
		}
		if wait(ctx, pause) != nil {
			return why
		}
	}
}

func wait(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// The form that Test sends. The offer has it beside the web app's own, and a
// fetch that finds a letter of it throws it away.
const (
	testForm = "-test"
	testVer  = "0"
)

// Test sends a letter the way a visitor of origin does, fetches it and has it
// deleted.
//
// It asks for what came after the newest letter this Client was told is here,
// for asking further would tell the letterbox that the rest is here too. So
// it is called after a fetch.
func (c *Client) Test(ctx context.Context, origin string) error {
	stamp, err := c.hello(ctx, origin)
	if err != nil {
		return err
	}
	if err := wait(ctx, Waits.Open); err != nil {
		return err
	}
	raw := make([]byte, 16)
	_, _ = rand.Read(raw) // which never fails: Go ends the program first
	a := About{Kind: KindForm, Name: testForm, Ver: testVer, ID: hex.EncodeToString(raw)}
	const words = `{"values":{},"page":"/","trap":"","took":2000}`
	sealed, err := Seal(c.Keys, a, []byte(words))
	if err != nil {
		return err
	}
	n, _, err := c.Keys.Public()
	if err != nil {
		return err
	}
	if _, err := c.visit(ctx, origin, "/1/put", map[string]any{
		"name": a.Name, "ver": a.Ver, "id": a.ID, "key": n, "stamp": stamp}, sealed); err != nil {
		return err
	}
	c.mu.Lock()
	since := c.kept
	c.mu.Unlock()
	got, err := c.Call(ctx, Ask{Since: since})
	if err != nil && !errors.As(err, new(ErrClock)) {
		return err
	}
	came := errors.New("a message was sent as a visitor does, and did not come back. Try again")
	for _, l := range got.Letters {
		if l.ID == a.ID {
			if plain, err := Open(c.Keys, a, l.Sealed); err == nil && string(plain) == words {
				came = nil
			}
		}
	}
	if came != nil && got.More {
		came = errors.New("more waits in the letterbox than comes at once. Look for what is new first, and then try this again")
	}
	_, err = c.Call(ctx, Ask{Since: since, Erase: []string{a.ID}, Max: 1})
	if errors.As(err, new(ErrClock)) {
		err = nil
	}
	return errors.Join(came, err)
}

// hello asks as a page does that was just opened, without being counted, and
// answers with the page's stamp.
func (c *Client) hello(ctx context.Context, origin string) (string, error) {
	b, err := c.visit(ctx, origin, "/1/hello", map[string]any{"page": "/", "count": false}, nil)
	if err != nil {
		return "", err
	}
	var said struct{ Stamp string }
	if json.Unmarshal(b, &said) != nil || said.Stamp == "" {
		return "", errOdd
	}
	return said.Stamp, nil
}

// visit sends what a page of origin does, and looks whether a browser would
// let the page read the answer.
func (c *Client) visit(ctx context.Context, origin, path string, line any, sealed []byte) ([]byte, error) {
	b, err := json.Marshal(line)
	if err != nil {
		return nil, err
	}
	ctx, stop := context.WithTimeout(ctx, askFor)
	defer stop()
	resp, err := c.send(ctx, http.MethodPost, path, append(append(b, '\n'), sealed...), http.Header{"Origin": {origin}})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		no := readRefusal(resp)
		switch no.No {
		case "", "full", "later":
			return nil, no.why()
		}
		return nil, &plainly{"the letterbox takes no messages from your pages yet. Put your web app online once more", no}
	}
	if resp.Header.Get("Access-Control-Allow-Origin") != origin {
		return nil, errOdd
	}
	b, err = io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, cut(err)
	}
	return b, nil
}

// ErrClock is that this computer's clock is wrong by Off: ahead where that is
// more than nothing, and behind where it is less.
type ErrClock struct{ Off time.Duration }

func (e ErrClock) Error() string {
	way := "ahead"
	if e.Off < 0 {
		way = "behind"
	}
	off, n, unit := e.Off.Abs(), time.Duration(0), ""
	switch {
	case off < 2*time.Hour:
		n, unit = off.Round(time.Minute)/time.Minute, "minutes"
	case off < 48*time.Hour:
		n, unit = off.Round(time.Hour)/time.Hour, "hours"
	default:
		n, unit = off.Round(24*time.Hour)/(24*time.Hour), "days"
	}
	return fmt.Sprintf("the clock of this computer is about %d %s %s. Put it right, or bookings are shown at wrong times", n, unit, way)
}
