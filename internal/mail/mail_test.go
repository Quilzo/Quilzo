// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package mail

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"fmt"
	"io"
	"math/big"
	"mime"
	"mime/multipart"
	"net"
	netmail "net/mail"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// A scripted SMTP server, so the STARTTLS refusal is tested against a real
// dialogue rather than against a mock of one. The behaviour under test is
// what this program does when a server does not offer encryption, and a fake
// that was told to say no proves nothing about the code that asks.
type fakeSMTP struct {
	ln        net.Listener
	tlsConf   *tls.Config
	offerTLS  bool
	mu        sync.Mutex
	delivered []string
	rcpts     []string
	sawAuth   bool
	overTLS   bool
	// hangsUp closes the connection once it has a message, with no answer
	// to QUIT.
	hangsUp bool
	// early encrypts from the first byte, as port 465 is, and slips says
	// something in the clear behind the answer to STARTTLS.
	early bool
	slips string
}

func certFor(t *testing.T, host string) tls.Certificate {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: host},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     []string{host},
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IsCA:         true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k,
		Leaf: mustParse(t, der)}
}

func mustParse(t *testing.T, der []byte) *x509.Certificate {
	t.Helper()
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func newFakeSMTP(t *testing.T, offerTLS bool) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cert := certFor(t, "localhost")
	f := &fakeSMTP{ln: ln, offerTLS: offerTLS,
		tlsConf: &tls.Config{Certificates: []tls.Certificate{cert},
			MinVersion: tls.VersionTLS12}}
	go f.serve()
	t.Cleanup(func() { ln.Close() })
	return f
}

func (f *fakeSMTP) addr() string { return f.ln.Addr().String() }

func (f *fakeSMTP) roots(t *testing.T) *x509.CertPool {
	t.Helper()
	pool := x509.NewCertPool()
	pool.AddCert(f.tlsConf.Certificates[0].Leaf)
	return pool
}

func (f *fakeSMTP) serve() {
	for {
		conn, err := f.ln.Accept()
		if err != nil {
			return
		}
		go f.handle(conn)
	}
}

func (f *fakeSMTP) handle(conn net.Conn) {
	defer func() { conn.Close() }()
	f.mu.Lock()
	early := f.early
	f.overTLS = f.overTLS || early
	f.mu.Unlock()
	if early {
		conn = tls.Server(conn, f.tlsConf)
	}
	r := bufio.NewReader(conn)
	say := func(s string) { fmt.Fprintf(conn, "%s\r\n", s) }
	say("220 fake ESMTP")

	var inData bool
	var body strings.Builder
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		if inData {
			if line == "." {
				inData = false
				f.mu.Lock()
				f.delivered = append(f.delivered, body.String())
				f.mu.Unlock()
				body.Reset()
				say("250 Ok")
				if f.hangsUp {
					return
				}
				continue
			}
			body.WriteString(line + "\n")
			continue
		}
		verb, rest, _ := strings.Cut(line, " ")
		switch strings.ToUpper(verb) {
		case "EHLO", "HELO":
			if f.offerTLS {
				say("250-fake")
				say("250-STARTTLS")
				say("250 AUTH PLAIN")
				continue
			}
			say("250-fake")
			say("250 AUTH PLAIN")
		case "STARTTLS":
			if !f.offerTLS {
				say("502 not implemented")
				continue
			}
			fmt.Fprintf(conn, "220 Ready\r\n%s", f.slips)
			tconn := tls.Server(conn, f.tlsConf)
			if err := tconn.Handshake(); err != nil {
				return
			}
			f.mu.Lock()
			f.overTLS = true
			f.mu.Unlock()
			conn = tconn
			r = bufio.NewReader(conn)
			say = func(s string) { fmt.Fprintf(conn, "%s\r\n", s) }
		case "AUTH":
			f.mu.Lock()
			f.sawAuth = true
			f.mu.Unlock()
			say("235 Ok")
		case "MAIL":
			say("250 Ok")
		case "RCPT":
			_, addr, _ := strings.Cut(rest, ":")
			f.mu.Lock()
			f.rcpts = append(f.rcpts, strings.Trim(addr, "<>"))
			f.mu.Unlock()
			say("250 Ok")
		case "DATA":
			inData = true
			say("354 End with .")
		case "QUIT":
			say("221 Bye")
			return
		default:
			say("250 Ok")
		}
	}
}

func mailerFor(t *testing.T, f *fakeSMTP) Mailer {
	t.Helper()
	return Mailer{
		Host: f.addr(), From: "security@example.test",
		Username: "u", Password: "p",
		At: func() time.Time { return time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC) },
		TLS: &tls.Config{ServerName: "localhost", RootCAs: f.roots(t),
			MinVersion: tls.VersionTLS12},
	}
}

// The line most mail libraries make a warning.
func TestMailIsNotSentToAServerThatWillNotEncrypt(t *testing.T) {
	f := newFakeSMTP(t, false)
	m := mailerFor(t, f)
	err := m.Send("someone@example.test", "An account was taken over", "body")
	if err == nil {
		t.Fatal("a message was sent over a plaintext connection")
	}
	if !strings.Contains(err.Error(), "STARTTLS") || !strings.Contains(err.Error(), "no flag to permit that") {
		t.Errorf("the refusal does not say what is wrong, or invites a search for the flag: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.delivered) != 0 {
		t.Fatal("something was delivered anyway")
	}
	if f.sawAuth {
		t.Fatal("credentials were sent over a plaintext connection")
	}
}

func TestMailGoesOverTLSToExactlyOneRecipient(t *testing.T) {
	f := newFakeSMTP(t, true)
	m := mailerFor(t, f)
	if err := m.Send("someone@example.test", "Quilzo: a sign-in was stepped up", "body"); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.overTLS {
		t.Fatal("the message crossed the network unencrypted")
	}
	if !f.sawAuth {
		t.Error("the credentials were never offered")
	}
	if len(f.rcpts) != 1 || f.rcpts[0] != "someone@example.test" {
		t.Fatalf("recipients were %v", f.rcpts)
	}
	if len(f.delivered) != 1 {
		t.Fatalf("%d messages delivered", len(f.delivered))
	}
	got := f.delivered[0]
	for _, forbidden := range []string{"Bcc:", "Cc:", "List-Unsubscribe:"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("the message carries a %s header", forbidden)
		}
	}
	if !strings.Contains(got, "Auto-Submitted: auto-generated") {
		t.Error("no Auto-Submitted header, so vacation responders will reply")
	}
}

func TestTheBodySurvivesBeingAnyLanguage(t *testing.T) {
	body := strings.Repeat("Ihre Daten waren betroffen. 日本語もです。\n", 8)
	m := Message{From: "security@example.test", To: "one@example.test",
		Subject: "Zugriff auf Sicherungsspeicher — Maßnahmen", Body: body,
		Date: time.Now(), ID: "x@example.test"}
	raw, err := m.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	_, encoded, found := strings.Cut(text, "\r\n\r\n")
	if !found {
		t.Fatal("no body")
	}
	decoded, err := base64.StdEncoding.DecodeString(
		strings.ReplaceAll(strings.TrimSpace(encoded), "\r\n", ""))
	if err != nil {
		t.Fatalf("the body does not decode: %v", err)
	}
	if string(decoded) != body {
		t.Error("the body did not survive the round trip")
	}
	if strings.Contains(text, "Subject: Zugriff") {
		t.Error("the subject is not header-encoded")
	}
}

// A subject and an address pass the header checks before anything is
// dialled.
func TestAMessageCannotInjectAHeader(t *testing.T) {
	dialled := false
	m := Mailer{Host: "relay.example.com:587", From: "security@acme.com",
		Dial: func(string, string) (net.Conn, error) {
			dialled = true
			return nil, fmt.Errorf("no network in this test")
		}}
	for _, c := range []struct{ to, subject string }{
		{"sam@acme.com", "Tasks\r\nBcc: everyone@acme.com"},
		{"sam@acme.com\r\nBcc: everyone@acme.com", "Tasks"},
		{"", "Tasks"},
	} {
		if err := m.Send(c.to, c.subject, "body"); err == nil {
			t.Errorf("%q / %q was sent", c.to, c.subject)
		}
	}
	if dialled {
		t.Error("the relay was dialled for a message that should have been refused")
	}
}

// An issue of a newsletter: the sender's name, the list it is from, the
// one-click unsubscribe of RFC 8058, and the same words as a page.
func TestANewsletterCarriesItsListAndItsWayOut(t *testing.T) {
	m := Message{From: "news@crumb.example", To: "ann@example.test", FromName: "Crumb, the bakery",
		Subject: "October", Body: "Rye is back.", HTML: "<p>Rye is back.</p>",
		ListID: "Crumb <newsletter.crumb.example>", Unsubscribe: "https://crumb.example/newsletter/leave?s=a&t=b",
		Date: time.Now(), ID: "x@crumb.example"}
	raw, err := m.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	msg, err := netmail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	h := msg.Header
	from, err := netmail.ParseAddress(h.Get("From"))
	if err != nil || from.Name != "Crumb, the bakery" || from.Address != "news@crumb.example" {
		t.Errorf("From: %q %v", h.Get("From"), err)
	}
	if h.Get("List-Unsubscribe") != "<https://crumb.example/newsletter/leave?s=a&t=b>" ||
		h.Get("List-Unsubscribe-Post") != "List-Unsubscribe=One-Click" || h.Get("List-Id") != m.ListID {
		t.Errorf("list headers: %v", h)
	}
	mt, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil || mt != "multipart/alternative" {
		t.Fatalf("content type %q: %v", h.Get("Content-Type"), err)
	}
	mr := multipart.NewReader(msg.Body, params["boundary"])
	var kinds, bodies []string
	for {
		p, err := mr.NextPart()
		if err != nil {
			break
		}
		b, _ := io.ReadAll(base64.NewDecoder(base64.StdEncoding, p))
		kinds = append(kinds, p.Header.Get("Content-Type"))
		bodies = append(bodies, string(b))
	}
	if len(kinds) != 2 || !strings.HasPrefix(kinds[0], "text/plain") || !strings.HasPrefix(kinds[1], "text/html") ||
		bodies[0] != m.Body || bodies[1] != m.HTML {
		t.Fatalf("parts: %v %q", kinds, bodies)
	}
	m.Unsubscribe = "http://crumb.example/leave"
	if _, err := m.Bytes(); err == nil {
		t.Error("a one-click unsubscribe over plain http was accepted; RFC 8058 requires https")
	}
	for _, bad := range []Message{
		{From: "a@b.example", To: "c@d.example", FromName: "Crumb\r\nBcc: everyone@example.test"},
		{From: "a@b.example", To: "c@d.example", ListID: "x\nBcc: y@example.test"},
		{From: "a@b.example", To: "c@d.example", Unsubscribe: "https://x.example/\r\nBcc: y@example.test"},
	} {
		if _, err := bad.Bytes(); err == nil {
			t.Errorf("a header was injected through %+v", bad)
		}
	}
}

// A relay that takes a message and hangs up has it. That was a failure, so
// an issue of a newsletter was sent to the same people again.
func TestAMessageTheRelayTookIsSent(t *testing.T) {
	f := newFakeSMTP(t, true)
	f.hangsUp = true
	if err := mailerFor(t, f).Send("someone@example.test", "October", "Rye is back."); err != nil {
		t.Errorf("the relay took it, and it is called a failure: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.delivered) != 1 {
		t.Errorf("%d messages delivered", len(f.delivered))
	}
}

// A relay that answers nothing is given up on. It held the message, and
// everything waiting behind it, for ever.
func TestASilentRelayIsGivenUpOn(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	old := patience
	patience = 50 * time.Millisecond
	defer func() { patience = old }()
	done := make(chan error, 1)
	go func() {
		done <- Mailer{Host: ln.Addr().String(), From: "news@crumb.example"}.Send("ann@example.test", "October", "Hi")
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a message nobody took was sent")
		}
	case <-time.After(10 * time.Second):
		t.Error("still waiting for a relay that says nothing")
	}
}

// A name in any language is encoded in the list's header, as it is in the
// sender's: a relay may refuse a header that is not ASCII.
func TestAListsNameIsEncoded(t *testing.T) {
	raw, err := Message{From: "a@b.example", To: "c@d.example", ListID: "Café <newsletter.cafe.example>"}.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range string(raw) {
		if r > 126 {
			t.Fatalf("the headers have %q in them: %s", r, raw)
		}
	}
	msg, err := netmail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if name, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("List-Id")); err != nil || name != "Café <newsletter.cafe.example>" {
		t.Errorf("the list is %q, %v", name, err)
	}
}

// sealing is a connection the platform holds and encrypts, as the copy of
// Quilzo on somebody's Cloudflare account has (internal/egress/out_js.go).
type sealing struct {
	net.Conn
	conf   *tls.Config
	sealed int
}

func (s *sealing) Seal() error {
	s.sealed++
	c := tls.Client(s.Conn, s.conf)
	s.Conn = c
	return c.Handshake()
}

// Where the platform encrypts, the same is held to: nothing but the asking
// for encryption goes before it, and there is no letter without it.
func TestMailGoesWhereThePlatformEncrypts(t *testing.T) {
	for _, early := range []bool{false, true} {
		f := newFakeSMTP(t, !early)
		f.mu.Lock()
		f.early = early
		f.mu.Unlock()
		m := mailerFor(t, f)
		var made *sealing
		if early {
			m.Host = "relay.example.test:465"
		}
		m.Dial = func(network, _ string) (net.Conn, error) {
			c, err := net.Dial(network, f.addr())
			if err != nil {
				return nil, err
			}
			made = &sealing{Conn: c, conf: m.TLS}
			if early {
				err = made.Seal()
			}
			return made, err
		}
		if err := m.Send("ann@example.test", "Booked", "See you on Tuesday."); err != nil {
			t.Fatalf("early %v: %v", early, err)
		}
		f.mu.Lock()
		if len(f.delivered) != 1 || !f.overTLS || !f.sawAuth || made.sealed != 1 || !slices.Equal(f.rcpts, []string{"ann@example.test"}) {
			t.Errorf("early %v: %d letters to %v, encrypted %v (%d times), signed in %v", early, len(f.delivered), f.rcpts, f.overTLS, made.sealed, f.sawAuth)
		}
		f.mu.Unlock()
	}
}

func TestNothingGoesWhereThePlatformCannotEncrypt(t *testing.T) {
	for name, c := range map[string]struct {
		offers bool
		slips  string
		other  bool // a server that is not the one it says
		says   string
	}{
		"no encryption offered": {says: "does not offer STARTTLS"},
		"words slipped in":      {offers: true, slips: "250 and one more\r\n", says: "said more than it was asked"},
		"another's certificate": {offers: true, other: true, says: "certificate"},
	} {
		f := newFakeSMTP(t, c.offers)
		f.slips = c.slips
		m := mailerFor(t, f)
		m.Dial = func(network, address string) (net.Conn, error) {
			nc, err := net.Dial(network, address)
			conf := m.TLS.Clone()
			if c.other {
				conf.ServerName = "relay.example.test"
			}
			return &sealing{Conn: nc, conf: conf}, err
		}
		err := m.Send("ann@example.test", "Booked", "See you on Tuesday.")
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
		f.mu.Lock()
		if f.sawAuth || len(f.rcpts)+len(f.delivered) > 0 {
			t.Errorf("%s: a password or a letter went all the same", name)
		}
		f.mu.Unlock()
	}
}
