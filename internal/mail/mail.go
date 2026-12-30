// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package mail sends one plain message to one person over SMTP: the
// security contact told that the shield acted or a sign-in was stepped up,
// an agent's sponsor told it is about to stop.
//
// # No option to send it in the clear
//
// STARTTLS is required and there is no flag to disable it. Opportunistic
// STARTTLS — try it, carry on without it if the server does not offer it —
// is the default in most mail libraries, and it is how a message saying
// which account was taken over gets read by whoever runs a relay in the
// middle. Credentials are sent only after the connection is encrypted,
// which is the other half of the same rule.
//
// # One recipient, and headers that cannot be added to
//
// A Message has one To and no Cc or Bcc field to fill in. Every header
// value is refused if it holds a line break, because a newline in a
// subject ends that header and starts another, and the one an attacker
// picks is Bcc.
//
// # A newsletter is still one message to one person
//
// An issue of a site's newsletter is sent the same way: one message to each
// address, never a list in Bcc. What it adds are fields, not headers: the
// sender's name, an HTML alternative to the text, the list it belongs to
// (RFC 2919), and the address that ends a subscription in one step (RFC
// 8058), each checked like every other value.
//
// # Accepted is not delivered
//
// An SMTP server accepting a message means it took responsibility for it,
// not that anybody read it. What is recorded is what was accepted.
package mail

import (
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net"
	netmail "net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"
)

// Message is one message to exactly one person.
type Message struct {
	From    string
	To      string
	Subject string
	Body    string
	Date    time.Time
	// ID is the Message-ID, without angle brackets.
	ID string
	// FromName is the sender's name, shown beside its address.
	FromName string
	// ReplyTo is where an answer goes, when it is not where this came from.
	ReplyTo string
	// HTML is the same message as a page, sent as the alternative to Body,
	// which every reader can show.
	HTML string
	// ListID names the list a message was sent to (RFC 2919), such as
	// "Bakery news <news.bakery.example>", so a reader can file and filter it.
	ListID string
	// Unsubscribe is the https address that ends the subscription with one
	// POST (RFC 8058): List-Unsubscribe and List-Unsubscribe-Post.
	Unsubscribe string
}

// headerSafe refuses a value that could inject a header.
func headerSafe(name, value string) error {
	if strings.ContainsAny(value, "\r\n") {
		return fmt.Errorf(
			"the %s contains a line break. In a mail header that ends this "+
				"header and starts another one, and the one an attacker "+
				"picks is Bcc", name)
	}
	return nil
}

// Bytes renders the message as RFC 5322.
func (m Message) Bytes() ([]byte, error) {
	for _, f := range []struct{ name, value string }{
		{"From address", m.From}, {"To address", m.To},
		{"subject", m.Subject}, {"Message-ID", m.ID},
		{"sender's name", m.FromName}, {"reply address", m.ReplyTo}, {"List-Id", m.ListID},
		{"unsubscribe address", m.Unsubscribe},
	} {
		if err := headerSafe(f.name, f.value); err != nil {
			return nil, err
		}
	}
	var b strings.Builder
	write := func(k, v string) { fmt.Fprintf(&b, "%s: %s\r\n", k, v) }
	from := m.From
	if m.FromName != "" {
		// Quoted and encoded as the name needs: a comma or a non-ASCII
		// letter in a business's name must not change what the header says.
		from = (&netmail.Address{Name: m.FromName, Address: m.From}).String()
	}
	write("From", from)
	write("To", m.To)
	if m.ReplyTo != "" {
		write("Reply-To", m.ReplyTo)
	}
	// Encoded, so a subject with a name or a currency symbol in it does not
	// arrive as mojibake.
	write("Subject", mime.QEncoding.Encode("utf-8", m.Subject))
	write("Date", m.Date.Format(time.RFC1123Z))
	write("Message-ID", "<"+m.ID+">")
	// RFC 3834: machine-generated, so a vacation responder does not reply.
	write("Auto-Submitted", "auto-generated")
	if m.ListID != "" {
		write("List-Id", listID(m.ListID))
	}
	if m.Unsubscribe != "" {
		if !strings.HasPrefix(m.Unsubscribe, "https://") {
			return nil, fmt.Errorf("the unsubscribe address must be https (RFC 8058), not %q", m.Unsubscribe)
		}
		write("List-Unsubscribe", "<"+m.Unsubscribe+">")
		// One click: a mail reader POSTs this to the address above, and
		// the subscription ends without a page to find or a form to fill.
		write("List-Unsubscribe-Post", "List-Unsubscribe=One-Click")
	}
	write("MIME-Version", "1.0")
	if m.HTML == "" {
		write("Content-Type", "text/plain; charset=utf-8")
		// Base64 rather than quoted-printable: the body is prose in any
		// language, and a transfer encoding that mangles one is not worth
		// the saved bytes.
		write("Content-Transfer-Encoding", "base64")
		b.WriteString("\r\n")
		writeBase64(&b, m.Body)
		return []byte(b.String()), nil
	}
	// Text first and the page last: a reader shows the last part it can.
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	boundary := "quilzo-" + hex.EncodeToString(raw)
	write("Content-Type", `multipart/alternative; boundary="`+boundary+`"`)
	b.WriteString("\r\n")
	for _, part := range []struct{ kind, body string }{
		{"text/plain", m.Body}, {"text/html", m.HTML},
	} {
		b.WriteString("--" + boundary + "\r\n")
		write("Content-Type", part.kind+"; charset=utf-8")
		write("Content-Transfer-Encoding", "base64")
		b.WriteString("\r\n")
		writeBase64(&b, part.body)
	}
	b.WriteString("--" + boundary + "--\r\n")
	return []byte(b.String()), nil
}

// listID is a list's name and id with the name encoded: a header is ASCII,
// and a relay may refuse one that is not.
func listID(s string) string {
	i := strings.LastIndex(s, " <")
	if i < 0 {
		return s
	}
	return mime.QEncoding.Encode("utf-8", s[:i]) + s[i:]
}

// writeBase64 writes a body encoded, in lines of 76.
func writeBase64(b *strings.Builder, body string) {
	enc := base64.StdEncoding.EncodeToString([]byte(body))
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc + "\r\n")
}

// Mailer sends over SMTP.
type Mailer struct {
	// Host is host:port. Port 465 is treated as implicit TLS; anything else
	// requires STARTTLS.
	Host string
	// From is the envelope and header sender.
	From string
	// Username and Password are optional, and are only ever sent over an
	// encrypted connection.
	Username string
	Password string
	// At is the clock, injectable for tests.
	At func() time.Time
	// Dial is injectable for tests. Nil means net.Dial.
	Dial func(network, address string) (net.Conn, error)
	// TLS is the configuration for the encrypted connection. Nil means a
	// verified connection to Host's name, which is what it should be.
	TLS *tls.Config
	// Patience is how long one letter may take, the usual ten minutes unless
	// somebody is waiting to hear.
	Patience time.Duration
}

func (m Mailer) now() time.Time {
	if m.At != nil {
		return m.At()
	}
	return time.Now().UTC()
}

// Send delivers one message to one address: TLS required, credentials only
// after it, exactly one recipient, headers checked for injection before
// anything is dialled.
func (m Mailer) Send(to, subject, body string) error {
	return m.Deliver(Message{To: to, Subject: subject, Body: body})
}

// Deliver sends a message composed by the caller, from this relay's
// address, dated and identified here: the same rules as Send, for a
// message with a sender's name, an HTML part or a list's headers.
func (m Mailer) Deliver(msg Message) error {
	if strings.TrimSpace(m.From) == "" || strings.TrimSpace(msg.To) == "" {
		return fmt.Errorf("mail needs a From and a To address")
	}
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	domain := "localhost"
	if _, d, ok := strings.Cut(m.From, "@"); ok && d != "" {
		domain = d
	}
	msg.From, msg.Date, msg.ID = m.From, m.now(), hex.EncodeToString(raw)+"@"+domain
	b, err := msg.Bytes()
	if err != nil {
		return err
	}
	return m.deliver(msg.To, b)
}

// patience is how long one message may take. A relay may be ten minutes over
// its last answer (RFC 5321, 4.5.3.2); one that went silent held the message,
// and all behind it, for ever.
var patience = 10 * time.Minute

// sealer is a connection that whoever opened it encrypts, checking the name of
// the server at the other end. A program that runs where there is no list of
// who may vouch for a server can do neither itself (internal/egress/out_js.go).
// One to port 465 is encrypted from its first byte, and Seal is not called.
type sealer interface{ Seal() error }

// encrypted is a conversation with the relay on a connection that is
// encrypted, or an error: there is none that is not. The connection is the
// caller's to close when there is an error.
func (m Mailer) encrypted(conn net.Conn, host, port string) (*smtp.Client, smtp.Auth, error) {
	if s, ok := conn.(sealer); ok {
		c, err := sealed(conn, s, host, port)
		return c, plain{m.Username, m.Password}, err
	}
	auth := smtp.PlainAuth("", m.Username, m.Password, host)
	conf := m.TLS
	if conf == nil {
		conf = &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	}
	if port == "465" {
		// Implicit TLS, the submission port that never speaks plaintext.
		c, err := smtp.NewClient(tls.Client(conn, conf), host)
		return c, auth, err
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		return nil, nil, err
	}
	if ok, _ := c.Extension("STARTTLS"); !ok {
		return nil, nil, inTheClear(host, port)
	}
	return c, auth, c.StartTLS(conf)
}

// inTheClear is refused rather than carried on with. This is the line that
// most mail libraries make a warning.
func inTheClear(host, port string) error {
	return fmt.Errorf("%s does not offer STARTTLS, so this message would cross the "+
		"network in the clear. There is no flag to permit that", net.JoinHostPort(host, port))
}

// sealed is the same conversation where the connection encrypts itself.
func sealed(conn net.Conn, s sealer, host, port string) (*smtp.Client, error) {
	c, err := smtp.NewClient(conn, host)
	if err != nil || port == "465" {
		return c, err
	}
	if ok, _ := c.Extension("STARTTLS"); !ok {
		return nil, inTheClear(host, port)
	}
	id, err := c.Text.Cmd("STARTTLS")
	if err != nil {
		return nil, err
	}
	c.Text.StartResponse(id)
	_, _, err = c.Text.ReadResponse(220)
	c.Text.EndResponse(id)
	if err != nil {
		return nil, err
	}
	if c.Text.R.Buffered() > 0 {
		// Words slipped in before the encryption would be taken for the
		// relay's own after it (CVE-2011-0411).
		return nil, fmt.Errorf("%s said more than it was asked before the connection was encrypted", host)
	}
	if err := s.Seal(); err != nil {
		return nil, err
	}
	// The relay does not greet twice, and a conversation begins with one.
	return smtp.NewClient(&greeted{Conn: conn, first: []byte("220 encrypted\r\n")}, host)
}

// greeted is a connection with something to read before what comes on it.
type greeted struct {
	net.Conn
	first []byte
}

func (g *greeted) Read(p []byte) (int, error) {
	if len(g.first) > 0 {
		n := copy(p, g.first)
		g.first = g.first[n:]
		return n, nil
	}
	return g.Conn.Read(p)
}

// plain is PLAIN on a connection that encrypted itself. smtp's own refuses
// there, since it knows an encrypted one only by having made it.
type plain struct{ user, password string }

func (a plain) Start(*smtp.ServerInfo) (string, []byte, error) {
	return "PLAIN", []byte("\x00" + a.user + "\x00" + a.password), nil
}

func (plain) Next(_ []byte, more bool) ([]byte, error) {
	if more {
		return nil, errors.New("the mail server asked for more than a name and a password")
	}
	return nil, nil
}

// ErrNobody is said when the mail server will not take a letter to this one
// address, and may well take one to the next.
var ErrNobody = errors.New("the mail server does not take letters to that address")

func (m Mailer) deliver(to string, body []byte) error {
	host, port, err := net.SplitHostPort(m.Host)
	if err != nil {
		return fmt.Errorf("%q is not host:port: %w", m.Host, err)
	}
	dial := m.Dial
	if dial == nil {
		dial = (&net.Dialer{Timeout: 30 * time.Second}).Dial
	}
	conn, err := dial("tcp", m.Host)
	if err != nil {
		return err
	}
	wait := patience
	if m.Patience > 0 {
		wait = m.Patience
	}
	_ = conn.SetDeadline(time.Now().Add(wait))
	c, auth, err := m.encrypted(conn, host, port)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if m.Username != "" {
		// After TLS, never before.
		if err := c.Auth(auth); err != nil {
			return err
		}
	}
	if err := c.Mail(m.From); err != nil {
		return err
	}
	// Exactly one. There is no loop here and no list parameter to pass one.
	if err := c.Rcpt(to); err != nil {
		var said *textproto.Error
		if errors.As(err, &said) && said.Code/100 == 5 {
			return errors.Join(ErrNobody, err)
		}
		return err
	}
	wc, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := wc.Write(body); err != nil {
		wc.Close()
		return err
	}
	if err := wc.Close(); err != nil {
		return err
	}
	// The relay has the message. One that hangs up without a goodbye has it
	// all the same, and calling that a failure sent it again.
	_ = c.Quit()
	return nil
}
