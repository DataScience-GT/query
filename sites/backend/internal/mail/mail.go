// Package mail sends the transactional email of the portal. It ports
// packages/auth/src/email.ts (the Mailer and the templates), email-shell.ts,
// mail-limit.ts and packages/api/src/services/email-limits.ts: the same
// environment variables, the same words, the same HTML.
package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	nmail "net/mail"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
	"time"
)

// noreply is the sender when EMAIL_FROM is unset.
const noreply = "noreply@datasciencegt.org"

// sendTimeout bounds one send, connection included, once it has a connection
// slot. nodemailer waited up to two minutes to connect and ten for a quiet
// socket, and Cloud Run ends a request at 300 s, so a hung server must not hold
// a mass send for that long.
const sendTimeout = time.Minute

// Sender sends one message. *Mailer is the real one; a test passes
// mailtest.Outbox, and no test reaches the network.
type Sender interface {
	Send(ctx context.Context, e Email) error
}

// Mailer owns the pooled SMTP connections of the process, like Mailer in
// email.ts. Pooling only does anything if the Mailer outlives the message:
// built per call, every recipient paid a fresh TCP, TLS and AUTH handshake,
// which is the difference between a mass send finishing and timing out. Build
// one at startup with FromEnv and share it.
type Mailer struct {
	host, port, addr string // addr is host:port; a test points it at a sink
	user, pass, from string
	maxMessages      int
	now              func() time.Time
	rootCAs          *x509.CertPool // nil reads the system roots; a test trusts its sink

	slots chan struct{} // one token per connection in use
	mu    sync.Mutex
	idle  []*session
}

// FromEnv reads EMAIL_SERVER_HOST, EMAIL_SERVER_PORT, EMAIL_SERVER_USER,
// EMAIL_SERVER_PASSWORD, EMAIL_FROM, EMAIL_MAX_CONNECTIONS and
// EMAIL_MAX_MESSAGES. The two limits are deliberately tunable: a consumer Gmail
// account tolerates far less than a bulk provider, and the same code serves
// both. Point EMAIL_SERVER_* at Mailgun, SendGrid or SES and raise them, config
// only. Nothing connects until the first send, so an unset host fails there, as
// it does in TypeScript (nodemailer's default is localhost), and not at startup.
func FromEnv(getenv func(string) string) *Mailer {
	host := or(getenv("EMAIL_SERVER_HOST"), "localhost")
	port := strconv.Itoa(positive(getenv("EMAIL_SERVER_PORT"), 587))
	return &Mailer{
		host: host, port: port, addr: net.JoinHostPort(host, port),
		user: getenv("EMAIL_SERVER_USER"), pass: getenv("EMAIL_SERVER_PASSWORD"),
		from:        or(getenv("EMAIL_FROM"), noreply),
		maxMessages: positive(getenv("EMAIL_MAX_MESSAGES"), 100),
		now:         time.Now,
		slots:       make(chan struct{}, positive(getenv("EMAIL_MAX_CONNECTIONS"), 5)),
	}
}

// positive is a number above zero, or the fallback for an unset, unreadable or
// non-positive value, as nodemailer reads its options.
func positive(value string, fallback int) int {
	if n, err := strconv.Atoi(value); err == nil && n > 0 {
		return n
	}
	return fallback
}

// Send is the one send path. Templates describe a message; this puts it on the
// wire, so the shell, the from address and the text alternative cannot drift.
// It is safe for concurrent use and runs at most EMAIL_MAX_CONNECTIONS sends at
// once; the rest wait for a connection until ctx ends.
func (m *Mailer) Send(ctx context.Context, e Email) error {
	from, to, body, err := m.build(e)
	if err != nil {
		return err
	}
	select {
	case m.slots <- struct{}{}:
		defer func() { <-m.slots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()

	s, err := m.connect(ctx)
	if err != nil {
		return err
	}
	if err := s.deliver(from.Address, to.Address, body); err != nil {
		_ = s.c.Close()
		return err
	}
	s.sent++
	if s.sent >= m.maxMessages {
		_ = s.c.Quit()
		return nil
	}
	m.mu.Lock()
	m.idle = append(m.idle, s)
	m.mu.Unlock()
	return nil
}

// Close ends the pooled connections that are idle.
func (m *Mailer) Close() {
	m.mu.Lock()
	idle := m.idle
	m.idle = nil
	m.mu.Unlock()
	for _, s := range idle {
		_ = s.c.Quit()
	}
}

// build is the message as RFC 5322 text, and its sender and recipient. It
// makes the text alternative of the paragraphs: a Gmail clipping or a
// plain-text client otherwise shows a blank message, and the call to action is
// the whole point.
func (m *Mailer) build(e Email) (from, to *nmail.Address, body []byte, err error) {
	// The messages leave out what the address said: Limited reads an error's
	// words, and a recipient's must not be able to say "sending quota".
	if from, err = parseSender(m.from); err != nil {
		return nil, nil, nil, errors.New("mail: EMAIL_FROM is not an address")
	}
	if to, err = nmail.ParseAddress(e.To); err != nil {
		return nil, nil, nil, errors.New("mail: recipient is not an address")
	}
	text, html := render(e, m.now().UTC().Year())

	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return nil, nil, nil, err
	}
	boundary := hex.EncodeToString(id)
	// A line break in a header value would add headers; nodemailer folds each
	// into a space.
	subject := strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(e.Subject)

	var b bytes.Buffer
	header := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	header("Date", m.now().Format(time.RFC1123Z))
	header("From", from.String())
	header("To", to.String())
	header("Subject", foldWords(mime.QEncoding.Encode("utf-8", subject)))
	header("Message-ID", "<"+boundary+"@"+from.Address[strings.LastIndex(from.Address, "@")+1:]+">")
	header("MIME-Version", "1.0")
	header("Content-Type", "multipart/alternative; boundary="+boundary)
	b.WriteString("\r\n")
	w := multipart.NewWriter(&b)
	if err := w.SetBoundary(boundary); err != nil {
		return nil, nil, nil, err
	}
	for _, part := range []struct{ contentType, content string }{
		{"text/plain; charset=utf-8", text},
		{"text/html; charset=utf-8", html},
	} {
		p, err := w.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {part.contentType},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return nil, nil, nil, err
		}
		if err := writeQuotedPrintable(p, part.content); err != nil {
			return nil, nil, nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, nil, nil, err
	}
	return from, to, b.Bytes(), nil
}

// parseSender reads EMAIL_FROM as nodemailer does, which takes `DS@GT <a@b.org>`
// where net/mail wants the name quoted because of its "@".
func parseSender(s string) (*nmail.Address, error) {
	a, err := nmail.ParseAddress(s)
	if name, addr, ok := strings.Cut(strings.TrimSuffix(strings.TrimSpace(s), ">"), "<"); err != nil && ok {
		return nmail.ParseAddress(`"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(strings.Trim(strings.TrimSpace(name), `"`)) + `" <` + addr + `>`)
	}
	return a, err
}

func writeQuotedPrintable(w io.Writer, s string) error {
	qp := quotedprintable.NewWriter(w)
	if _, err := qp.Write([]byte(s)); err != nil {
		return err
	}
	return qp.Close()
}

// foldWords puts a line break before each encoded word after the first. Go
// writes the words of a long Subject one line, a space apart; a header line may
// not pass 998 octets (RFC 5322), and the words here are at most 75 each, so a
// folded line is at most 76 (RFC 2047). A reader joins the words again: the white
// space between two encoded words is not part of the text.
func foldWords(encoded string) string {
	return strings.ReplaceAll(encoded, "?= =?", "?=\r\n =?")
}
