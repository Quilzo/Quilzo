// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package falco

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/falcosecurity/plugin-sdk-go/pkg/sdk/plugins/source"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auditstream"
	"github.com/quilzo/quilzo/internal/httpsig"
)

// rig is a Quilzo audit log streaming to the plugin's receiver, over HTTP,
// signed as Quilzo signs it: the plugin is tested against the sender it
// receives from, not a copy of its format.
type rig struct {
	dir    string
	log    *audit.Log
	sender *auditstream.Sender
	key    ed25519.PrivateKey
	keys   string
	rv     *receiver
	out    chan source.PushEvent
	srv    *httptest.Server
	clock  time.Time
}

func newRig(t *testing.T, replay bool) *rig {
	t.Helper()
	dir := t.TempDir()
	pseudonyms, err := audit.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	l, err := audit.New(audit.Options{Path: filepath.Join(dir, "audit.jsonl"), Source: "test-host", Key: pseudonyms})
	if err != nil {
		t.Fatal(err)
	}
	ed, ml, err := audit.GenerateHeadSeeds()
	if err != nil {
		t.Fatal(err)
	}
	heads, err := audit.NewHeadSigner(ed, ml)
	if err != nil {
		t.Fatal(err)
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	// The key file as `quilzo siem stream key --json` prints it.
	hed, hml := heads.Verifier().PublicKeys()
	kf, _ := json.Marshal(map[string]string{"key_id": auditstream.KeyID(pub), "alg": "ed25519",
		"public_key":  base64.StdEncoding.EncodeToString(pub),
		"head_key_id": heads.Verifier().KeyID(), "head_ed25519": base64.StdEncoding.EncodeToString(hed),
		"head_mldsa": base64.StdEncoding.EncodeToString(hml)})
	r := &rig{dir: dir, log: l, key: key, keys: filepath.Join(dir, "keys.json"), clock: time.Now()}
	if err := os.WriteFile(r.keys, kf, 0o600); err != nil {
		t.Fatal(err)
	}
	r.start(t, replay, r.clock)
	r.sender = &auditstream.Sender{URL: r.srv.URL + "/quilzo", Key: key, Client: r.srv.Client(),
		Read:  func() ([]audit.Event, error) { return audit.Read(filepath.Join(dir, "audit.jsonl")) },
		Heads: heads, CursorPath: filepath.Join(dir, "stream.json")}
	return r
}

// start starts (or restarts) the receiver over the rig's state directory,
// first started at since, as Open does.
func (r *rig) start(t *testing.T, replay bool, since time.Time) {
	t.Helper()
	if r.srv != nil {
		r.srv.Close()
	}
	rc, err := newReceiver(r.keys, "")
	if err != nil {
		t.Fatal(err)
	}
	h, leaves, err := openHeld(filepath.Join(r.dir, "state"), since)
	if err != nil {
		t.Fatal(err)
	}
	if err := rc.Restore(leaves); err != nil {
		t.Fatal(err)
	}
	r.out = make(chan source.PushEvent, 64)
	r.rv = &receiver{rc: rc, held: h, replay: replay, max: 32 << 20, out: r.out, done: make(chan struct{}),
		log: log.New(io.Discard, "", 0).Printf, now: func() time.Time { return r.clock },
		pending: map[string]*event{}, reported: map[string]time.Time{}}
	url := ""
	if r.sender != nil {
		url = r.sender.URL
	}
	r.srv = httptest.NewServer(r.rv)
	t.Cleanup(r.srv.Close)
	if r.sender != nil && url != "" {
		r.sender.URL, r.sender.Client = r.srv.URL+"/quilzo", r.srv.Client()
	}
}

func (r *rig) write(t *testing.T, recs ...audit.Record) {
	t.Helper()
	for _, rec := range recs {
		if _, err := r.log.Append(rec); err != nil {
			t.Fatal(err)
		}
	}
}

func (r *rig) push(t *testing.T) int {
	t.Helper()
	n, err := r.sender.Push(context.Background(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// events are the events handed to Falco so far.
func (r *rig) events(t *testing.T) []*event {
	t.Helper()
	var out []*event
	for {
		select {
		case pe := <-r.out:
			if pe.Err != nil {
				t.Fatalf("an error event: %v", pe.Err)
			}
			var e event
			if err := json.Unmarshal(pe.Data, &e); err != nil {
				t.Fatal(err)
			}
			out = append(out, &e)
		default:
			return out
		}
	}
}

// field is one field of an event, as Falco would extract it.
type field struct {
	name, key string
	val       any
	set       bool
}

func (f *field) Field() string          { return f.name }
func (f *field) ArgKey() string         { return f.key }
func (f *field) SetValue(v interface{}) { f.val, f.set = v, true }

func get(t *testing.T, e *event, name string) any {
	t.Helper()
	f := &field{name: name}
	if k, ok := strings.CutSuffix(name, "]"); ok {
		f.name, f.key, _ = strings.Cut(k, "[")
	}
	if err := extract(f, e); err != nil {
		t.Fatal(err)
	}
	return f.val
}

var grant = audit.Record{Action: "auth.granted", Resource: "/", Outcome: audit.Success, Principal: "dana",
	Kind: audit.KindHuman, Verified: true, Detail: map[string]string{"role": "admin"}}

var refusedCall = audit.Record{Action: "mcp.call", Resource: "/blog/launch", Outcome: audit.Denied,
	Principal: "agent/drafter", Kind: audit.KindAI, Model: "agent/drafter",
	Detail: map[string]string{"tool": "write_page", "reason": "agent/drafter may not publish"}}

// A record written in the millisecond the plugin first started is handed
// on: its time arrives to the millisecond, and the start was kept finer, so
// it read as history.
func TestARecordInTheFirstMillisecondIsHandedOn(t *testing.T) {
	r := newRig(t, false)
	os.RemoveAll(filepath.Join(r.dir, "state"))
	start := time.Now().Truncate(time.Millisecond).Add(999 * time.Microsecond)
	r.start(t, false, start)
	ev := &event{Verified: true, Record: map[string]any{"time": float64(start.Truncate(time.Millisecond).UnixMilli())}}
	if ev.timeOf().Before(r.rv.held.since) {
		t.Errorf("a record of %s read as before the start %s", ev.timeOf(), r.rv.held.since)
	}
}

// What Quilzo writes arrives as events, in order, each from a batch that
// verified, with the fields rules read; and the receiver holds it, so the
// sender sends on from there.
func TestTheLogArrivesAsVerifiedEvents(t *testing.T) {
	r := newRig(t, false)
	r.write(t, grant, refusedCall)
	if n := r.push(t); n != 2 {
		t.Fatalf("sent %d records, want 2", n)
	}
	evs := r.events(t)
	if len(evs) != 2 {
		t.Fatalf("%d events, want 2", len(evs))
	}
	for i, want := range []map[string]any{
		{"quilzo.action": "auth.granted", "quilzo.outcome": "success", "quilzo.actor.verified": "true",
			"quilzo.detail[role]": "admin", "quilzo.seq": uint64(1), "quilzo.stream.verified": "true",
			"quilzo.stream.batch": "1-2", "quilzo.stream.signed": nil},
		{"quilzo.action": "mcp.call", "quilzo.outcome": "denied", "quilzo.resource": "/blog/launch",
			"quilzo.model": "agent/drafter", "quilzo.tool": "write_page",
			"quilzo.detail[reason]": "agent/drafter may not publish", "quilzo.seq": uint64(2)},
	} {
		for name, v := range want {
			if got := get(t, evs[i], name); got != v {
				t.Errorf("event %d: %s = %#v, want %#v", i+1, name, got, v)
			}
		}
	}
	// Who and where are pseudonymised as the stream sends them, unless it
	// is set to reveal them: rules match by the pseudonym the log keeps.
	if got, _ := get(t, evs[0], "quilzo.source").(string); !strings.HasPrefix(got, "p_") {
		t.Errorf("quilzo.source = %q, not the host's pseudonym", got)
	}
	if got, _ := get(t, evs[0], "quilzo.hash").(string); len(got) < 32 {
		t.Errorf("quilzo.hash = %q, not the record's hash", got)
	}
	if r.rv.rc.Holds() != 2 {
		t.Errorf("holds %d records, want 2", r.rv.rc.Holds())
	}
	// Nothing new, nothing sent; one more, and only it.
	if n := r.push(t); n != 0 {
		t.Errorf("sent %d records again", n)
	}
	r.write(t, grant)
	r.push(t)
	if evs := r.events(t); len(evs) != 1 || get(t, evs[0], "quilzo.stream.batch") != "3-3" {
		t.Errorf("after one more record, events %v", evs)
	}
}

// Off by default, the history before the plugin first started is checked
// and held and not handed to the rules, which would otherwise raise every
// old alert at once; with replay it is.
func TestHistoryIsHeldAndPassedOnOnlyWithReplay(t *testing.T) {
	for _, replay := range []bool{false, true} {
		r := newRig(t, replay)
		r.write(t, grant, grant)
		// Restarted as though first started after those were written.
		os.RemoveAll(filepath.Join(r.dir, "state"))
		r.start(t, replay, time.Now().Add(time.Second))
		r.push(t)
		want := 0
		if replay {
			want = 2
		}
		if evs := r.events(t); len(evs) != want {
			t.Errorf("replay %t: %d events, want %d", replay, len(evs), want)
		}
		if r.rv.rc.Holds() != 2 {
			t.Errorf("replay %t: holds %d, want 2: the history is checked either way", replay, r.rv.rc.Holds())
		}
	}
}

// A restart keeps its place: what was held is held again from the state
// directory, a line a crash cut short is dropped and sent again, and the
// rules do not see the history a second time.
func TestARestartKeepsItsPlace(t *testing.T) {
	r := newRig(t, false)
	r.write(t, grant, grant)
	r.push(t)
	r.events(t)
	f, err := os.OpenFile(filepath.Join(r.dir, "state", "leaves"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("abc123")
	f.Close()
	r.start(t, false, r.clock)
	if r.rv.rc.Holds() != 2 {
		t.Fatalf("after a restart holds %d, want 2", r.rv.rc.Holds())
	}
	r.write(t, refusedCall)
	r.push(t)
	evs := r.events(t)
	if len(evs) != 1 || get(t, evs[0], "quilzo.seq") != uint64(3) {
		t.Fatalf("after a restart the events were %d, want only record 3", len(evs))
	}
	b, _ := os.ReadFile(filepath.Join(r.dir, "state", "leaves"))
	if lines := strings.Count(string(b), "\n"); lines != 3 || strings.Contains(string(b), "abc123") {
		t.Errorf("the state holds %d lines (%q), want the 3 leaves alone", lines, b)
	}
}

// A sender behind what the receiver holds, or ahead of it, is told what it
// holds and sends from there: not a refusal, and nothing for the rules.
func TestAGapIsAnsweredWithWhatIsHeld(t *testing.T) {
	r := newRig(t, false)
	r.write(t, grant, grant)
	r.push(t)
	r.events(t)
	// The sender forgot it sent them: told what is held, it moves there
	// and the next round sends on from it.
	os.Remove(filepath.Join(r.dir, "stream.json"))
	r.write(t, grant)
	if n := r.push(t); n != 0 {
		t.Errorf("a sender behind the receiver had %d records taken", n)
	}
	if evs := r.events(t); len(evs) != 0 {
		t.Errorf("a gap made %d events", len(evs))
	}
	r.push(t)
	evs := r.events(t)
	if len(evs) != 1 || get(t, evs[0], "quilzo.seq") != uint64(3) {
		t.Errorf("after the gap, %d events; want record 3 alone", len(evs))
	}
}

// post sends body to the receiver, signed over Quilzo's components by key
// when key is set.
func (r *rig) post(t *testing.T, body []byte, key ed25519.PrivateKey) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, r.srv.URL+"/quilzo", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	httpsig.SetContentDigest(req, body)
	if key != nil {
		pub := key.Public().(ed25519.PublicKey)
		if err := httpsig.Sign(req, auditstream.KeyID(pub), httpsig.Ed25519, key, auditstream.Covered, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	resp, err := r.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// batch is the next batch as the sender would send it.
func (r *rig) batch(t *testing.T) *auditstream.Batch {
	t.Helper()
	evs, err := audit.Read(filepath.Join(r.dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := r.sender.Batch(evs, r.rv.rc.Holds(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A batch the stream's own key signed whose records do not rebuild the
// signed tree head is the log on the sending side changed or forked: an
// event of high severity, saying so, and nothing of it is held or passed
// on. A request nobody signed is an event too, of medium severity.
func TestABatchThatDoesNotProveItselfIsAnEvent(t *testing.T) {
	r := newRig(t, false)
	r.write(t, grant, grant)
	b := r.batch(t)
	b.Leaves[1] = strings.Repeat("0", 64)
	body, _ := json.Marshal(b)
	if code := r.post(t, body, r.key); code != http.StatusUnprocessableEntity {
		t.Errorf("a forked batch was answered %d, want 422", code)
	}
	evs := r.events(t)
	if len(evs) != 1 {
		t.Fatalf("%d events for a forked batch, want 1", len(evs))
	}
	e := evs[0]
	for name, want := range map[string]any{"quilzo.action": refusedAction, "quilzo.stream.verified": "false",
		"quilzo.stream.signed": "true", "quilzo.severity": uint64(4), "quilzo.stream.count": uint64(1),
		"quilzo.stream.remote": "127.0.0.1"} {
		if got := get(t, e, name); got != want {
			t.Errorf("%s = %#v, want %#v", name, got, want)
		}
	}
	if !strings.Contains(e.Refused, "rebuild") {
		t.Errorf("refused because %q", e.Refused)
	}
	if r.rv.rc.Holds() != 0 {
		t.Errorf("a forked batch was held: %d", r.rv.rc.Holds())
	}
	// Somebody else's key: unsigned as far as the stream goes.
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	// A kind of refusal of its own, reported apart from the other.
	body, _ = json.Marshal(r.batch(t))
	if code := r.post(t, body, other); code != http.StatusUnauthorized {
		t.Errorf("a batch another key signed was answered %d, want 401", code)
	}
	evs = r.events(t)
	if len(evs) != 1 || get(t, evs[0], "quilzo.stream.signed") != "false" || get(t, evs[0], "quilzo.severity") != uint64(3) {
		t.Errorf("a batch another key signed made events %+v", evs)
	}
	// The real batch still goes in: nothing refused changed what is held.
	if r.push(t) != 2 || len(r.events(t)) != 2 {
		t.Error("the sender's batch was not taken after the refusals")
	}
}

// Whoever can reach the address cannot flood the rules: refusals of a kind
// are reported at most once a minute, the next one saying how many it
// stands for.
func TestRefusalsAreReportedOnceAMinute(t *testing.T) {
	r := newRig(t, false)
	for range 5 {
		if code := r.post(t, []byte(`{}`), nil); code != http.StatusUnauthorized {
			t.Fatalf("an unsigned request was answered %d", code)
		}
	}
	if evs := r.events(t); len(evs) != 1 {
		t.Fatalf("five unsigned requests in a minute made %d events, want 1", len(evs))
	}
	r.clock = r.clock.Add(61 * time.Second)
	r.post(t, []byte(`{}`), nil)
	evs := r.events(t)
	if len(evs) != 1 || get(t, evs[0], "quilzo.stream.count") != uint64(5) {
		t.Fatalf("a minute on, events %+v; want one standing for the 5 since", evs)
	}
}

func TestOnlyAPostIsTakenAndNoMoreThanTheLimit(t *testing.T) {
	r := newRig(t, false)
	resp, err := r.srv.Client().Get(r.srv.URL + "/quilzo")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("a GET was answered %d", resp.StatusCode)
	}
	r.rv.max = 10
	if code := r.post(t, bytes.Repeat([]byte("x"), 11), nil); code != http.StatusRequestEntityTooLarge {
		t.Errorf("a body over the limit was answered %d", code)
	}
}

func TestTheConfigurationAndTheAddressAreChecked(t *testing.T) {
	p := &Plugin{}
	for cfg, want := range map[string]string{
		``:                                    "needs keys",
		`{"keys":"k"}`:                        "needs keys",
		`{"keys":"k","state":"s","other":1}`:  "unknown field",
		`{"keys":"k","state":"s","replay":1}`: "cannot unmarshal",
	} {
		if err := p.Init(cfg); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Init(%s) = %v, want %q", cfg, err, want)
		}
	}
	if err := p.Init(`{"keys":"k","state":"s"}`); err != nil || p.Config.MaxBatchBytes != 32<<20 {
		t.Errorf("Init with keys and state: %v, max %d", err, p.Config.MaxBatchBytes)
	}
	for params, want := range map[string][3]string{
		"":                              {"127.0.0.1:9655", "/quilzo", "false"},
		"https://:9655/in":              {":9655", "/in", "true"},
		"http://0.0.0.0:9000":           {"0.0.0.0:9000", "/", "false"},
		"ftp://h:1/x":                   {"error"},
		"http://localhost/quilzo":       {"error"},
		"http://[::1]:9655/quilzo/feed": {"[::1]:9655", "/quilzo/feed", "false"},
	} {
		addr, path, tls, err := parseOpen(params)
		if want[0] == "error" {
			if err == nil {
				t.Errorf("parseOpen(%q) took it", params)
			}
			continue
		}
		if err != nil || addr != want[0] || path != want[1] || (tls != (want[2] == "true")) {
			t.Errorf("parseOpen(%q) = %s %s %t %v", params, addr, path, tls, err)
		}
	}
	if _, err := newReceiver(filepath.Join(t.TempDir(), "none"), ""); err == nil {
		t.Error("a missing key file was taken")
	}
	bad := filepath.Join(t.TempDir(), "k.json")
	os.WriteFile(bad, []byte(`{"key_id":"x","alg":"ed25519","public_key":"`+base64.StdEncoding.EncodeToString(make([]byte, 32))+`"}`), 0o600)
	if _, err := newReceiver(bad, ""); err == nil || !strings.Contains(err.Error(), "does not name") {
		t.Errorf("a key id that does not name its key: %v", err)
	}
}
