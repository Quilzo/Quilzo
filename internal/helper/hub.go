// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package helper

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/httpsig"
	"github.com/quilzo/quilzo/internal/listen"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/replay"
)

// Computer is one joined to the office.
type Computer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Key is the public half of the pair's key.
	Key []byte `json:"key"`
	// May is what the computer last said it was let do. It is for what is
	// offered and shown here; what is done is decided there.
	May    []string  `json:"may,omitempty"`
	Joined time.Time `json:"joined"`
	By     string    `json:"by"`
}

// Allowed is what it may do, for a sentence.
func (c Computer) Allowed() string { return Named(c.May) }

// book is the office's file.
type book struct {
	Code      *code      `json:"code,omitempty"`
	Computers []Computer `json:"computers,omitempty"`
}

// code is the one waiting to be used, kept as its hash.
type code struct {
	Hash    string    `json:"hash"`
	By      string    `json:"by"`
	Expires time.Time `json:"expires"`
}

// CodeLife is how long a code waits.
const CodeLife = 10 * time.Minute

// Hub is the office's end: who is joined, what is asked of them, and what they
// answered.
type Hub struct {
	Path string
	// Here says that somebody was working in the office within After, so a
	// computer is kept on the line. Nil is nobody.
	Here func() bool
	// Stay keeps the office from being put away until what it returns is
	// called. Nil is an office that never is.
	Stay func() func()
	// Site is the office's own name, for whoever holds a code.
	Site func() string
	// Record puts one line in the log.
	Record func(action string, c Computer, ok bool, detail map[string]string)
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// PickUp and Quiet are pickUp and quiet, shorter in tests.
	PickUp, Quiet time.Duration

	once   sync.Once
	mu     sync.Mutex
	began  time.Time
	last   int64
	lines  map[string]*line
	doors  map[int64]door
	proofs replay.Cache
	// turn is closed and made again whenever something changed that somebody
	// may be waiting for.
	turn chan struct{}
}

// line is one computer, as this program has seen it.
type line struct {
	seen  time.Time
	busy  time.Time // when a job of its last ended: the next of a run is close behind
	calls int       // the last question's number: an older one still held gives way
	queue []*work
	out   map[int64]*work
}

type work struct {
	job   Job
	done  chan answer // one answer, and only the first
	taken bool
	over  bool // nobody waits for it any more
}

// door is a site one computer may ask pages of while it draws them.
type door struct {
	on string
	h  http.Handler
}

func (h *Hub) start() {
	h.once.Do(func() {
		h.began = h.now()
		h.lines, h.doors, h.turn = map[string]*line{}, map[int64]door{}, make(chan struct{})
		// Numbers go on rising over a restart without being written down.
		h.last = h.began.UnixMicro()
	})
}

func (h *Hub) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

func (h *Hub) say(action string, c Computer, ok bool, detail map[string]string) {
	if h.Record != nil {
		h.Record(action, c, ok, detail)
	}
}

// changed wakes whoever waits; with mu held.
func (h *Hub) changed() { close(h.turn); h.turn = make(chan struct{}) }

func (h *Hub) line(id string) *line {
	l := h.lines[id]
	if l == nil {
		l = &line{out: map[int64]*work{}}
		h.lines[id] = l
	}
	return l
}

// letters are those of a code: none that is read for another.
const letters = "ABCDEFGHJKMNPQRSTVWXYZ23456789"

func hashed(secret string) string {
	plain := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' {
			r -= 'a' - 'A'
		}
		if !strings.ContainsRune(letters, r) {
			return -1
		}
		return r
	}, secret)
	sum := sha256.Sum256([]byte("quilzo computer " + plain))
	return hex.EncodeToString(sum[:])
}

// NewCode is a code to join one computer with, in place of any still waiting.
// Twelve of thirty letters are 58 bits: nobody finds one in the ten minutes it
// lasts, by asking or from its hash.
func (h *Hub) NewCode(by string) (string, time.Time, error) {
	var b strings.Builder
	for i := 0; i < 12; {
		var r [1]byte
		_, _ = rand.Read(r[:]) // which never fails
		if int(r[0]) >= 256-256%len(letters) {
			continue
		}
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(letters[int(r[0])%len(letters)])
		i++
	}
	ends := h.now().Add(CodeLife).UTC()
	err := atomicfile.Update(h.Path, func(k *book) error {
		if len(k.Computers) >= MaxComputers {
			return fmt.Errorf("%d computers are joined already; take one away first", len(k.Computers))
		}
		k.Code = &code{Hash: hashed(b.String()), By: by, Expires: ends}
		return nil
	})
	return b.String(), ends, err
}

// errCode is every way a code does not work; which one is not said.
var errCode = errors.New("that code does not work. It may have been used, or be more than ten minutes old. Make another one online")

func (k *book) takes(secret string, now time.Time) error {
	if k.Code == nil || !now.Before(k.Code.Expires) || subtle.ConstantTimeCompare([]byte(k.Code.Hash), []byte(hashed(secret))) != 1 {
		return errCode
	}
	return nil
}

func (h *Hub) book() (book, error) {
	var out book
	err := atomicfile.Update(h.Path, func(k *book) error { out = *k; return atomicfile.ErrUnchanged })
	return out, err
}

// join joins the computer that holds the code, which works once.
func (h *Hub) join(ask joining) (Computer, error) {
	if len(ask.Key) != ed25519.PublicKeySize {
		return Computer{}, errors.New("that is not a key")
	}
	sum := sha256.Sum256(ask.Key)
	c := Computer{ID: hex.EncodeToString(sum[:16]), Name: plainName(ask.Name), Key: ask.Key, May: Known(ask.May), Joined: h.now().UTC()}
	err := atomicfile.Update(h.Path, func(k *book) error {
		if err := k.takes(ask.Code, h.now()); err != nil {
			return err
		}
		if len(k.Computers) >= MaxComputers || slices.ContainsFunc(k.Computers, func(o Computer) bool { return o.ID == c.ID }) {
			return errCode
		}
		c.By = k.Code.By
		k.Code, k.Computers = nil, append(k.Computers, c)
		return nil
	})
	return c, err
}

func plainName(s string) string {
	s = strings.Join(strings.Fields(plaintext.Clean(s)), " ")
	if s = plaintext.Clip(s, MaxName, "…"); s == "" {
		return "A computer"
	}
	return s
}

// Remove takes a computer away, and ends what it was doing at once.
func (h *Hub) Remove(id string) (Computer, error) {
	h.start()
	var was Computer
	err := atomicfile.Update(h.Path, func(k *book) error {
		i := slices.IndexFunc(k.Computers, func(c Computer) bool { return c.ID == id })
		if i < 0 {
			return errors.New("that computer is not joined")
		}
		was, k.Computers = k.Computers[i], slices.Delete(k.Computers, i, i+1)
		return nil
	})
	if err != nil {
		return was, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if l := h.lines[id]; l != nil {
		for _, w := range l.queue {
			w.end(answer{Err: "that computer was taken away"})
		}
		for _, w := range l.out {
			w.end(answer{Err: "that computer was taken away"})
		}
		delete(h.lines, id)
	}
	for n, d := range h.doors {
		if d.on == id {
			delete(h.doors, n)
		}
	}
	h.changed()
	return was, nil
}

// end answers a job once; what comes after is dropped.
func (w *work) end(a answer) {
	select {
	case w.done <- a:
	default:
	}
}

// Shown is a computer for the screen: whether it is on the line, and when it
// last was, as far as this program has seen.
type Shown struct {
	Computer
	Now  bool
	Seen time.Time
	// Doing is how many jobs it has.
	Doing int
}

// List are the computers joined.
func (h *Hub) List() ([]Shown, error) {
	h.start()
	k, err := h.book()
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []Shown
	for _, c := range k.Computers {
		s := Shown{Computer: c}
		if l := h.lines[c.ID]; l != nil {
			s.Seen, s.Doing = l.seen, len(l.queue)+len(l.out)
			s.Now = !l.seen.IsZero() && h.now().Sub(l.seen) < Rest+15*time.Second
		}
		out = append(out, s)
	}
	return out, nil
}

// pick is a joined computer that may do what is needed: the one last heard
// from. One that has said nothing for as long as this program has been up,
// and longer than any may, is off.
func (h *Hub) pick(need string) (Computer, error) {
	h.start()
	k, err := h.book()
	if err != nil {
		return Computer{}, err
	}
	if len(k.Computers) == 0 {
		return Computer{}, ErrNone
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var best Computer
	var at time.Time
	let := false
	for _, c := range k.Computers {
		if !slices.Contains(c.May, need) {
			continue
		}
		let = true
		seen := h.began
		if l := h.lines[c.ID]; l != nil && l.seen.After(seen) {
			seen = l.seen
		}
		if h.now().Sub(seen) < h.pickUp() && (best.ID == "" || seen.After(at)) {
			best, at = c, seen
		}
	}
	switch {
	case best.ID != "":
		return best, nil
	case let:
		return best, NoAnswer{}
	}
	return best, NotLet{need}
}

func (h *Hub) pickUp() time.Duration {
	if h.PickUp > 0 {
		return h.PickUp
	}
	return pickUp
}

func (h *Hub) quiet() time.Duration {
	if h.Quiet > 0 {
		return h.Quiet
	}
	return quiet
}

// Can says why nothing here can do what is needed, or nil when something can.
func (h *Hub) Can(need string) error { _, err := h.pick(need); return err }

// Near says a computer that may do it is on the line at this moment, so
// asking it takes no wait.
func (h *Hub) Near(need string) bool {
	c, err := h.pick(need)
	if err != nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	l := h.lines[c.ID]
	return l != nil && h.now().Sub(l.seen) < Hold+10*time.Second
}

// Ask is one job: what it needs, on which computer when it has to be the one
// that has the rest of the run (any that may, when empty), and how long it may
// take.
type Ask struct {
	Need, Kind, On string
	Long           time.Duration
	// Detail is what the log says of it beside its kind: never what was sent.
	Detail map[string]string
	// Unsaid keeps it out of the log: a question that does nothing.
	Unsaid bool
}

// Do has a computer do one thing and waits for it, and says which one it was.
func (h *Hub) Do(ctx context.Context, a Ask, in, out any) (on string, err error) {
	h.start()
	c := Computer{ID: a.On}
	if a.On == "" {
		if c, err = h.pick(a.Need); err != nil {
			return "", err
		}
	} else if c, err = h.joined(a.On); err != nil {
		return "", err
	}
	body, err := json.Marshal(in)
	if err != nil {
		return "", err
	}
	if len(body) > MaxBody-(64<<10) {
		return "", errors.New("that is too much to send to your computer at once")
	}
	if h.Stay != nil {
		defer h.Stay()()
	}
	if !a.Unsaid {
		began := h.now()
		defer func() {
			detail := map[string]string{"kind": a.Kind, "took": h.now().Sub(began).Round(time.Millisecond).String()}
			for k, v := range a.Detail {
				detail[k] = v
			}
			if err != nil {
				detail["why"] = plaintext.Clip(strings.Join(strings.Fields(plaintext.Clean(err.Error())), " "), 200, "…")
			}
			h.say("computer.job", c, err == nil, detail)
		}()
	}
	long := min(max(a.Long, time.Second), MaxLong)
	ctx, cancel := context.WithTimeout(ctx, long+h.pickUp())
	defer cancel()
	w := &work{done: make(chan answer, 1)}
	h.mu.Lock()
	l := h.line(c.ID)
	if len(l.queue)+len(l.out) >= maxQueued {
		h.mu.Unlock()
		return c.ID, errors.New("your computer has more to do than it can take. Try again in a minute")
	}
	h.last++
	w.job = Job{N: h.last, By: h.now().Add(h.pickUp()).UTC(), Long: int(long / time.Second), Kind: a.Kind, In: body}
	l.queue = append(l.queue, w)
	h.changed()
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		w.over, l.busy = true, h.now()
		l.queue = slices.DeleteFunc(l.queue, func(o *work) bool { return o == w })
		h.changed()
		h.mu.Unlock()
	}()

	look := time.NewTicker(min(time.Second, h.quiet()/4))
	defer look.Stop()
	for {
		select {
		case got := <-w.done:
			if got.Err != "" {
				return c.ID, errors.New(plaintext.Clip(got.Err, 4000, "…"))
			}
			if out == nil {
				return c.ID, nil
			}
			if err := json.Unmarshal(got.Out, out); err != nil {
				return c.ID, errors.New("your computer gave an answer that cannot be read")
			}
			return c.ID, nil
		case <-ctx.Done():
			return c.ID, ctx.Err()
		case <-look.C:
			h.mu.Lock()
			taken, late, silent := w.taken, h.now().After(w.job.By), h.now().Sub(l.seen) > h.quiet()
			h.mu.Unlock()
			if !taken && late || taken && silent {
				return c.ID, NoAnswer{Begun: taken}
			}
		}
	}
}

func (h *Hub) joined(id string) (Computer, error) {
	k, err := h.book()
	if err != nil {
		return Computer{}, err
	}
	for _, c := range k.Computers {
		if c.ID == id {
			return c, nil
		}
	}
	return Computer{}, errors.New("the computer this was begun on is not joined any more")
}

// Open lets the computer that takes a job ask a site for its pages while it
// draws them, by the number it returns, until it is closed. on is settled
// before the job is, so nobody else's computer is answered.
func (h *Hub) Open(need string, site http.Handler) (n int64, on string, end func(), err error) {
	c, err := h.pick(need)
	if err != nil {
		return 0, "", nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.last++
	n = h.last
	h.doors[n] = door{c.ID, site}
	return n, c.ID, func() { h.mu.Lock(); delete(h.doors, n); h.mu.Unlock() }, nil
}

// ServeHTTP answers the computers. Every other address of the office wants
// somebody signed in; these want a code, or the signature of a pair's key.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.start()
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	// Whoever it is sends little, until it is known to be a computer that was
	// joined, bringing an answer.
	most := int64(64 << 10)
	var c Computer
	var by *httpsig.Signed
	if r.URL.Path != JoinPath {
		var no refusal
		var code int
		if c, by, no, code = h.whose(r); code != 0 {
			h.refuse(w, code, no)
			return
		}
		if r.URL.Path == AnswerPath {
			most = MaxBody
			listen.Receive(r)
		}
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, most))
	if err != nil {
		h.refuse(w, http.StatusRequestEntityTooLarge, refusal{Error: "that is too much at once"})
		return
	}
	if by == nil {
		h.serveJoin(w, body)
		return
	}
	if httpsig.CheckSignedDigest(r, body, by) != nil {
		h.refuse(w, http.StatusUnauthorized, refusal{Error: "that is not what was signed"})
		return
	}
	switch r.URL.Path {
	case NextPath:
		var ask asking
		if json.Unmarshal(body, &ask) != nil {
			h.refuse(w, http.StatusBadRequest, refusal{Error: "that cannot be read"})
			return
		}
		got, err := h.next(r.Context(), listen.Stopping(r), c, ask)
		if err != nil {
			h.refuse(w, http.StatusGone, refusal{Error: err.Error(), Gone: true})
			return
		}
		reply(w, http.StatusOK, got)
	case AnswerPath:
		var a answer
		if json.Unmarshal(body, &a) != nil {
			h.refuse(w, http.StatusBadRequest, refusal{Error: "that cannot be read"})
			return
		}
		h.take(c, a)
		reply(w, http.StatusOK, struct{}{})
	case PagePath:
		h.servePage(w, r, c, body)
	case LeavePath:
		if _, err := h.Remove(c.ID); err != nil {
			h.refuse(w, http.StatusInternalServerError, refusal{Error: err.Error()})
			return
		}
		h.say("computer.left", c, true, nil)
		reply(w, http.StatusOK, struct{}{})
	default:
		http.NotFound(w, r)
	}
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (h *Hub) refuse(w http.ResponseWriter, code int, no refusal) {
	no.Now = h.now().UTC()
	reply(w, code, no)
}

func (h *Hub) serveJoin(w http.ResponseWriter, body []byte) {
	var ask joining
	if json.Unmarshal(body, &ask) != nil {
		h.refuse(w, http.StatusBadRequest, refusal{Error: "that cannot be read"})
		return
	}
	site := Office{}
	if h.Site != nil {
		site.Site = h.Site()
	}
	if len(ask.Key) == 0 {
		k, err := h.book()
		if err == nil {
			err = k.takes(ask.Code, h.now())
		}
		if err != nil {
			h.guessed(k)
			h.refuse(w, http.StatusForbidden, refusal{Error: errCode.Error()})
			return
		}
		reply(w, http.StatusOK, site)
		return
	}
	c, err := h.join(ask)
	if err != nil {
		k, _ := h.book()
		h.guessed(k)
		h.refuse(w, http.StatusForbidden, refusal{Error: err.Error()})
		return
	}
	h.say("computer.joined", c, true, map[string]string{"may": strings.Join(c.May, ","), "by": c.By})
	site.ID = c.ID
	reply(w, http.StatusOK, site)
}

// guessed records a code that did not work, while there is one to find: any
// other time it is nothing, and anybody could fill the log with it.
func (h *Hub) guessed(k book) {
	if k.Code != nil && h.now().Before(k.Code.Expires) {
		h.say("computer.refused", Computer{Name: "a computer"}, false, map[string]string{"why": "the code does not work"})
	}
}

// signedParts are what every request's signature covers: the address it is
// for, everything in it, and a word that is used once.
var signedParts = []string{"@method", "@path", "content-digest", onceHeader}

const (
	onceHeader = "quilzo-once"
	// signedFor is how long a signature may take to arrive.
	signedFor = time.Minute
)

// whose is the computer that signed a request, or why it is not taken. The
// signature is looked at before the body is, which it covers by its digest.
func (h *Hub) whose(r *http.Request) (Computer, *httpsig.Signed, refusal, int) {
	k, err := h.book()
	if err != nil {
		return Computer{}, nil, refusal{Error: "the list of computers cannot be read"}, http.StatusInternalServerError
	}
	keys := make([]httpsig.PublicKey, 0, len(k.Computers))
	for _, c := range k.Computers {
		keys = append(keys, httpsig.PublicKey{ID: c.ID, Alg: httpsig.Ed25519, Ed: ed25519.PublicKey(c.Key)})
	}
	// A key nobody here knows is a computer that was taken away.
	id := keyNamed(r.Header.Get("Signature-Input"))
	if id == "" {
		return Computer{}, nil, refusal{Error: "a computer signs what it asks"}, http.StatusUnauthorized
	}
	at := slices.IndexFunc(k.Computers, func(c Computer) bool { return c.ID == id })
	if at < 0 {
		return Computer{}, nil, refusal{Error: ErrGone.Error(), Gone: true}, http.StatusGone
	}
	now := h.now()
	s, err := httpsig.Verify(r, keys, signedFor, now)
	if err != nil || s == nil || !slices.Equal(s.Covered, signedParts) {
		return Computer{}, nil, refusal{Error: "that signature does not hold", Again: true}, http.StatusUnauthorized
	}
	// One made before this program began may have been used with the program
	// before it, whose memory of that is gone.
	once := r.Header.Get(onceHeader)
	if !s.Created.After(h.began) || len(once) < 16 || !h.proofs.First(id+" "+once, now.Add(2*signedFor), now) {
		return Computer{}, nil, refusal{Error: "that was used already", Again: true}, http.StatusUnauthorized
	}
	return k.Computers[at], s, refusal{}, 0
}

// keyNamed is the key a signature says it was made with, which decides nothing
// but which refusal is given.
func keyNamed(input string) string {
	_, rest, ok := strings.Cut(input, `keyid="`)
	if !ok {
		return ""
	}
	id, _, _ := strings.Cut(rest, `"`)
	return id
}

// next is what a computer has to do now, waiting for it while somebody is
// here.
func (h *Hub) next(ctx context.Context, stopping <-chan struct{}, c Computer, ask asking) (given, error) {
	if may := Known(ask.May); !slices.Equal(may, c.May) {
		err := atomicfile.Update(h.Path, func(k *book) error {
			for i := range k.Computers {
				if k.Computers[i].ID == c.ID {
					k.Computers[i].May = may
					return nil
				}
			}
			return atomicfile.ErrUnchanged
		})
		if err == nil {
			h.say("computer.may", c, true, map[string]string{"may": strings.Join(may, ",")})
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	l := h.line(c.ID)
	l.calls++
	call, until := l.calls, h.now().Add(Hold)
	l.seen = h.now()
	h.changed()
	h.settle(l, ask)
	for {
		got := given{Now: h.now().UTC()}
		for _, w := range l.queue {
			if h.now().Before(w.job.By) {
				w.taken = true
				l.out[w.job.N] = w
				got.Jobs = append(got.Jobs, w.job)
			}
		}
		l.queue = nil
		for _, n := range ask.Doing {
			if w := l.out[n]; w == nil || w.over {
				delete(l.out, n)
				got.Stop = append(got.Stop, n)
			}
		}
		// Jobs nobody waits for, which it was told of or never had.
		for n, w := range l.out {
			if w.over && !slices.Contains(ask.Doing, n) {
				delete(l.out, n)
			}
		}
		if len(got.Jobs)+len(got.Stop) > 0 || !h.now().Before(until) {
			return got, nil
		}
		if len(l.out) == 0 && h.now().Sub(l.busy) > After && (h.Here == nil || !h.Here()) {
			got.Wait = int(Rest / time.Second)
			return got, nil
		}
		turn := h.turn
		h.mu.Unlock()
		wait := time.NewTimer(min(until.Sub(h.now()), 5*time.Second))
		var err error
		select {
		case <-turn:
		case <-wait.C:
		case <-ctx.Done():
			err = ctx.Err()
		case <-stopping:
			err = http.ErrServerClosed
		}
		wait.Stop()
		h.mu.Lock()
		if h.lines[c.ID] != l {
			return got, ErrGone
		}
		if err != nil || l.calls != call {
			return got, nil
		}
		l.seen = h.now()
	}
}

// settle finds the jobs a computer was given and does not have: one it never
// got is given again, and one it began is lost, since the program doing it was
// started again.
func (h *Hub) settle(l *line, ask asking) {
	for n, w := range l.out {
		if slices.Contains(ask.Doing, n) || w.over {
			continue
		}
		delete(l.out, n)
		if n > ask.Last {
			w.taken = false
			l.queue = append(l.queue, w)
			continue
		}
		w.end(answer{Err: "Quilzo was started again on your computer in the middle of this, so it may have been done and may not"})
	}
	slices.SortFunc(l.queue, func(a, b *work) int { return int(a.job.N - b.job.N) })
}

// take is a computer's answer to a job it was given. One to a job of another's,
// one answered already or one nobody asked is dropped.
func (h *Hub) take(c Computer, a answer) {
	h.mu.Lock()
	defer h.mu.Unlock()
	l := h.line(c.ID)
	l.seen = h.now()
	if w := l.out[a.N]; w != nil {
		delete(l.out, a.N)
		w.end(a)
	}
}

// pageAsk is a computer's browser asking the site it draws for something.
type pageAsk struct {
	Door int64  `json:"door"`
	Head bool   `json:"head,omitempty"`
	URL  string `json:"url"`
}

type pageSaid struct {
	Status int         `json:"status"`
	Head   http.Header `json:"head"`
	Body   []byte      `json:"body"`
}

func (h *Hub) servePage(w http.ResponseWriter, r *http.Request, c Computer, body []byte) {
	var ask pageAsk
	if json.Unmarshal(body, &ask) != nil || !strings.HasPrefix(ask.URL, "/") {
		h.refuse(w, http.StatusBadRequest, refusal{Error: "that cannot be read"})
		return
	}
	h.mu.Lock()
	d, ok := h.doors[ask.Door]
	h.line(c.ID).seen = h.now()
	h.mu.Unlock()
	if !ok || d.on != c.ID {
		h.refuse(w, http.StatusNotFound, refusal{Error: "nothing is being drawn for this computer"})
		return
	}
	method := http.MethodGet
	if ask.Head {
		method = http.MethodHead
	}
	req, err := http.NewRequestWithContext(r.Context(), method, ask.URL, nil)
	if err != nil {
		h.refuse(w, http.StatusBadRequest, refusal{Error: "that is not an address of the site"})
		return
	}
	req.RemoteAddr, req.RequestURI = "127.0.0.1:1", ask.URL
	rec := httptest.NewRecorder()
	d.h.ServeHTTP(rec, req)
	reply(w, http.StatusOK, pageSaid{Status: rec.Code, Head: rec.Header(), Body: rec.Body.Bytes()})
}
