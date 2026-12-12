// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package falco

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/falcosecurity/plugin-sdk-go/pkg/sdk/plugins/source"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auditstream"
	"github.com/quilzo/quilzo/internal/httpsig"
)

// keyFile is what `quilzo siem stream key --json` prints.
type keyFile struct {
	KeyID       string `json:"key_id"`
	Alg         string `json:"alg"`
	PublicKey   string `json:"public_key"`
	HeadKeyID   string `json:"head_key_id"`
	HeadEd25519 string `json:"head_ed25519"`
	HeadMLDSA   string `json:"head_mldsa"`
}

// newReceiver builds Quilzo's own receiver from the key file.
func newReceiver(path, origin string) (*auditstream.Receiver, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("quilzo: keys: %w", err)
	}
	var k keyFile
	if err := json.Unmarshal(raw, &k); err != nil {
		return nil, fmt.Errorf("quilzo: keys: %s is not what `quilzo siem stream key --json` prints: %w", path, err)
	}
	if k.Alg != "ed25519" || k.KeyID == "" {
		return nil, fmt.Errorf("quilzo: keys: %s names no ed25519 stream key", path)
	}
	pub, err := base64.StdEncoding.DecodeString(k.PublicKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("quilzo: keys: the stream's public key is not an ed25519 key")
	}
	if auditstream.KeyID(pub) != k.KeyID {
		return nil, fmt.Errorf("quilzo: keys: key_id %s does not name the public key beside it", k.KeyID)
	}
	ed, err := base64.StdEncoding.DecodeString(k.HeadEd25519)
	if err != nil {
		return nil, fmt.Errorf("quilzo: keys: head_ed25519: %w", err)
	}
	ml, err := base64.StdEncoding.DecodeString(k.HeadMLDSA)
	if err != nil {
		return nil, fmt.Errorf("quilzo: keys: head_mldsa: %w", err)
	}
	heads, err := audit.NewHeadVerifier(ed, ml)
	if err != nil {
		return nil, fmt.Errorf("quilzo: keys: %w", err)
	}
	if k.HeadKeyID != "" && heads.KeyID() != k.HeadKeyID {
		return nil, fmt.Errorf("quilzo: keys: head_key_id %s does not name the head keys beside it", k.HeadKeyID)
	}
	return &auditstream.Receiver{
		Keys:   []httpsig.PublicKey{{ID: k.KeyID, Alg: httpsig.Ed25519, Ed: ed25519.PublicKey(pub)}},
		Heads:  heads,
		Origin: strings.TrimRight(origin, "/"),
	}, nil
}

// held is what the plugin keeps in its state directory: each leaf it
// holds, one per line, and when it first started.
type held struct {
	dir   string
	since time.Time
}

func (h held) leavesPath() string { return filepath.Join(h.dir, "leaves") }
func (h held) sincePath() string  { return filepath.Join(h.dir, "since") }

// openHeld reads the state directory, making it on first use.
func openHeld(dir string, now time.Time) (held, []string, error) {
	h := held{dir: dir}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return h, nil, fmt.Errorf("quilzo: state: %w", err)
	}
	b, err := os.ReadFile(h.sincePath())
	switch {
	case errors.Is(err, os.ErrNotExist):
		// To the millisecond, as a record's time arrives (OCSF's time):
		// kept finer, a record written in the millisecond the plugin
		// first started read as written before it, and was held and
		// never handed on.
		h.since = now.UTC().Truncate(time.Millisecond)
		if err := os.WriteFile(h.sincePath(), []byte(h.since.Format(time.RFC3339Nano)+"\n"), 0o600); err != nil {
			return h, nil, fmt.Errorf("quilzo: state: %w", err)
		}
	case err != nil:
		return h, nil, fmt.Errorf("quilzo: state: %w", err)
	default:
		if h.since, err = time.Parse(time.RFC3339Nano, strings.TrimSpace(string(b))); err != nil {
			return h, nil, fmt.Errorf("quilzo: state: %s is not a time", h.sincePath())
		}
		h.since = h.since.Truncate(time.Millisecond)
	}
	f, err := os.Open(h.leavesPath())
	if errors.Is(err, os.ErrNotExist) {
		return h, nil, nil
	}
	if err != nil {
		return h, nil, fmt.Errorf("quilzo: state: %w", err)
	}
	defer f.Close()
	var leaves []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		// A leaf is 32 bytes. Anything else is the end of a write a crash
		// cut short, which was never answered as held: the sender still
		// has it, and sends it again.
		if len(l) != 64 {
			break
		}
		leaves = append(leaves, l)
	}
	if err := sc.Err(); err != nil {
		return h, nil, fmt.Errorf("quilzo: state: %w", err)
	}
	// Rewrite the file to exactly what is held, dropping a cut-short line,
	// so the next append starts on a line of its own.
	if err := h.rewrite(leaves); err != nil {
		return h, nil, err
	}
	return h, leaves, nil
}

func (h held) rewrite(leaves []string) error {
	tmp := h.leavesPath() + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("quilzo: state: %w", err)
	}
	w := bufio.NewWriter(f)
	for _, l := range leaves {
		w.WriteString(l)
		w.WriteByte('\n')
	}
	if err := w.Flush(); err != nil {
		f.Close()
		return fmt.Errorf("quilzo: state: %w", err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return fmt.Errorf("quilzo: state: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("quilzo: state: %w", err)
	}
	return os.Rename(tmp, h.leavesPath())
}

// add appends a batch's leaves and makes them durable.
func (h held) add(leaves []string) error {
	f, err := os.OpenFile(h.leavesPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	var b strings.Builder
	for _, l := range leaves {
		b.WriteString(l)
		b.WriteByte('\n')
	}
	if _, err := f.WriteString(b.String()); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// receiver is the address Quilzo pushes to.
type receiver struct {
	mu     sync.Mutex
	rc     *auditstream.Receiver
	held   held
	replay bool
	max    int64
	out    chan<- source.PushEvent
	log    func(format string, args ...any)
	// done ends a request waiting to hand an event on when the plugin
	// closes.
	done <-chan struct{}

	// Refusals of each kind not yet reported, and when that kind was last
	// reported: a request nobody signed is reported at most once a minute,
	// with how many it stands for, so that whoever can reach the address
	// cannot flood the rules.
	rmu      sync.Mutex
	pending  map[string]*event
	reported map[string]time.Time
	now      func() time.Time
}

// reportEvery is how often a kind of refusal is reported at most.
const reportEvery = time.Minute

func (rv *receiver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "POST a batch", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, rv.max))
	if err != nil {
		answer(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "the batch is larger than this receiver takes"})
		return
	}
	rv.mu.Lock()
	defer rv.mu.Unlock()
	b, take, err := rv.rc.Check(r, body, rv.now())
	if err != nil {
		var gap *auditstream.ErrGap
		if errors.As(err, &gap) {
			// Not a refusal: the sender moves to what is held, as its
			// protocol says, and sends from there.
			answer(w, http.StatusConflict, map[string]any{"holds": gap.Holds, "error": err.Error()})
			return
		}
		var unproven *auditstream.ErrUnproven
		signed := errors.As(err, &unproven)
		rv.refuse(r, err.Error(), signed)
		code := http.StatusUnauthorized
		if signed {
			code = http.StatusUnprocessableEntity
		}
		answer(w, code, map[string]any{"error": err.Error()})
		return
	}
	// Hand every record on before saying the batch is held: a batch held
	// and then lost would never be sent again. At least once: a record
	// handed on and then not held is sent again, and handed on twice.
	if err := rv.handOn(r.Context(), b); err != nil {
		answer(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	if err := rv.held.add(b.Leaves); err != nil {
		rv.log("cannot keep what it holds: %v", err)
		answer(w, http.StatusServiceUnavailable, map[string]any{"error": "the receiver cannot keep what it holds"})
		return
	}
	take()
	answer(w, http.StatusOK, map[string]any{"holds": rv.rc.Holds()})
}

func answer(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// handOn passes each record of a batch to Falco, and any refusals waiting
// to be reported.
func (rv *receiver) handOn(ctx context.Context, b *auditstream.Batch) error {
	rv.flushRefusals()
	batch := strconv.FormatInt(b.From, 10) + "-" + strconv.FormatInt(b.To, 10)
	for _, line := range strings.Split(b.OCSF, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			// The batch verified, so this is what Quilzo wrote: pass it on
			// as it is rather than drop a record the log holds.
			rec = map[string]any{"activity_name": "quilzo.unreadable", "raw": line}
		}
		e := &event{Verified: true, Batch: batch, Record: rec}
		if !rv.replay && e.timeOf().Before(rv.held.since) {
			continue
		}
		if err := rv.push(ctx, e); err != nil {
			return err
		}
	}
	return nil
}

func (rv *receiver) push(ctx context.Context, e *event) error {
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	select {
	case rv.out <- source.PushEvent{Data: data, Timestamp: e.timeOf()}:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("the request ended before its records were handed on: %w", ctx.Err())
	case <-rv.done:
		return errors.New("the plugin is closing")
	}
}

// refuse records a refused request: reported now if its kind was not
// reported in the last minute, and counted otherwise.
func (rv *receiver) refuse(r *http.Request, why string, signed bool) {
	kind := "unsigned"
	if signed {
		kind = "signed"
	}
	rv.rmu.Lock()
	p := rv.pending[kind]
	if p == nil {
		p = &event{Refused: why, Signed: signed, Remote: remoteOf(r),
			Record: map[string]any{"activity_name": refusedAction, "status": "denied"}}
		if signed {
			p.Record["severity_id"] = float64(4)
		} else {
			p.Record["severity_id"] = float64(3)
		}
		rv.pending[kind] = p
	}
	p.Count++
	p.Refused, p.Remote = why, remoteOf(r)
	p.Record["time"] = float64(rv.now().UnixMilli())
	rv.rmu.Unlock()
	rv.log("refused a batch from %s (signed by the stream: %t): %s", remoteOf(r), signed, why)
	rv.flushRefusals()
}

// flushRefusals reports each kind of refusal waiting whose minute is up,
// without waiting for Falco: a refusal that cannot be handed on now is
// kept and counted.
func (rv *receiver) flushRefusals() {
	rv.rmu.Lock()
	defer rv.rmu.Unlock()
	now := rv.now()
	for kind, p := range rv.pending {
		if last, ok := rv.reported[kind]; ok && now.Sub(last) < reportEvery {
			continue
		}
		data, err := json.Marshal(p)
		if err != nil {
			continue
		}
		select {
		case rv.out <- source.PushEvent{Data: data, Timestamp: p.timeOf()}:
			rv.reported[kind] = now
			delete(rv.pending, kind)
		default:
		}
	}
}

func remoteOf(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// parseOpen reads the open parameter: an address and path to serve, such
// as http://0.0.0.0:9655/quilzo or https://:9655/quilzo.
func parseOpen(params string) (addr, path string, tls bool, err error) {
	params = strings.TrimSpace(params)
	if params == "" {
		params = "http://127.0.0.1:9655/quilzo"
	}
	u, err := url.Parse(params)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", "", false, fmt.Errorf("quilzo: open_params %q is not http(s)://HOST:PORT/PATH", params)
	}
	if u.Port() == "" {
		return "", "", false, fmt.Errorf("quilzo: open_params %q names no port", params)
	}
	path = u.EscapedPath()
	if path == "" {
		path = "/"
	}
	return u.Host, path, u.Scheme == "https", nil
}

// Open starts serving the address in params and returns the events Falco
// reads.
func (p *Plugin) Open(params string) (source.Instance, error) {
	addr, path, useTLS, err := parseOpen(params)
	if err != nil {
		return nil, err
	}
	if useTLS && (p.Config.TLSCert == "" || p.Config.TLSKey == "") {
		return nil, fmt.Errorf("quilzo: an https:// address needs tls_cert and tls_key in init_config")
	}
	rc, err := newReceiver(p.Config.Keys, p.Config.Origin)
	if err != nil {
		return nil, err
	}
	h, leaves, err := openHeld(p.Config.State, time.Now())
	if err != nil {
		return nil, err
	}
	if err := rc.Restore(leaves); err != nil {
		return nil, fmt.Errorf("quilzo: state: %w", err)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("quilzo: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	out := make(chan source.PushEvent, 1024)
	rv := &receiver{rc: rc, held: h, replay: p.Config.Replay, max: p.Config.MaxBatchBytes,
		out: out, done: ctx.Done(), log: p.logger.Printf, now: time.Now,
		pending: map[string]*event{}, reported: map[string]time.Time{}}
	mux := http.NewServeMux()
	mux.Handle(path, rv)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		var err error
		if useTLS {
			err = srv.ServeTLS(ln, p.Config.TLSCert, p.Config.TLSKey)
		} else {
			err = srv.Serve(ln)
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			select {
			case out <- source.PushEvent{Err: fmt.Errorf("quilzo: %w", err)}:
			case <-ctx.Done():
			}
		}
	}()
	p.logger.Printf("receiving Quilzo's audit stream at %s (holding %d records)", params, rc.Holds())
	return source.NewPushInstance(out,
		source.WithInstanceContext(ctx),
		source.WithInstanceClose(func() {
			cancel()
			sctx, done := context.WithTimeout(context.Background(), 5*time.Second)
			defer done()
			srv.Shutdown(sctx)
		}))
}
