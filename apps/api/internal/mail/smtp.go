package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"net/textproto"
)

// ErrUnconfirmed marks a send whose message went out whole and whose verdict
// never came back: it may have been delivered.
var ErrUnconfirmed = errors.New("sent, with no reply from the server")

// session is one SMTP connection, kept for up to EMAIL_MAX_MESSAGES messages.
type session struct {
	c    *smtp.Client
	nc   net.Conn
	sent int
}

// stepError says which SMTP command a failure came at: a refusal at RCPT TO is
// about one recipient and a refusal at MAIL FROM is about us, which Limited
// tells apart. The words stay free of the ones Limited reads in a reply.
type stepError struct {
	command string
	err     error
}

func (e *stepError) Error() string { return "mail: " + e.command + ": " + e.err.Error() }
func (e *stepError) Unwrap() error { return e.err }

func step(command string, err error) error {
	if err == nil {
		return nil
	}
	return &stepError{command, err}
}

// connect is a connection ready to send on: an idle one that still answers, or
// a new one, upgraded with STARTTLS when the server offers it and logged in when
// there are credentials, as nodemailer does. Port 465 is TLS from the first
// byte, and nodemailer's default for it. Nothing is sent in clear to another
// machine, which nodemailer would do when STARTTLS is not offered.
func (m *Mailer) connect(ctx context.Context) (*session, error) {
	deadline, _ := ctx.Deadline()
	for {
		m.mu.Lock()
		n := len(m.idle)
		if n == 0 {
			m.mu.Unlock()
			break
		}
		s := m.idle[n-1]
		m.idle = m.idle[:n-1]
		m.mu.Unlock()
		// The server may have closed an idle connection on us.
		_ = s.nc.SetDeadline(deadline)
		if s.c.Noop() == nil {
			return s, nil
		}
		_ = s.c.Close()
	}

	cfg := &tls.Config{ServerName: m.host, MinVersion: tls.VersionTLS12, RootCAs: m.rootCAs}
	dialer := net.Dialer{}
	var nc net.Conn
	var err error
	if m.port == "465" {
		nc, err = (&tls.Dialer{NetDialer: &dialer, Config: cfg}).DialContext(ctx, "tcp", m.addr)
	} else {
		nc, err = dialer.DialContext(ctx, "tcp", m.addr)
	}
	if err != nil {
		return nil, step("connect", err)
	}
	_ = nc.SetDeadline(deadline)

	c, err := smtp.NewClient(nc, m.host)
	if err != nil {
		_ = nc.Close()
		return nil, step("greeting", err)
	}
	s := &session{c: c, nc: nc}
	if err := s.open(m, cfg); err != nil {
		_ = c.Close()
		return nil, err
	}
	return s, nil
}

func (s *session) open(m *Mailer, cfg *tls.Config) error {
	if err := s.c.Hello("localhost"); err != nil {
		return step("EHLO", err)
	}
	if ok, _ := s.c.Extension("STARTTLS"); ok {
		if err := s.c.StartTLS(cfg); err != nil {
			return step("STARTTLS", err)
		}
	}
	if _, secure := s.c.TLSConnectionState(); !secure && !local(m.host) {
		return step("STARTTLS", errors.New("the server offers no TLS"))
	}
	// nodemailer logs in only when the server offers AUTH, and not at all
	// without credentials.
	if ok, _ := s.c.Extension("AUTH"); ok && (m.user != "" || m.pass != "") {
		if err := s.c.Auth(smtp.PlainAuth("", m.user, m.pass, m.host)); err != nil {
			return step("AUTH", err)
		}
	}
	return nil
}

// deliver sends one message on the session. Any failure leaves the session
// unfit for the next message, which the caller closes.
func (s *session) deliver(from, to string, body []byte) error {
	if err := s.c.Mail(from); err != nil {
		return step("MAIL FROM", err)
	}
	if err := s.c.Rcpt(to); err != nil {
		return step("RCPT TO", err)
	}
	w, err := s.c.Data()
	if err != nil {
		return step("DATA", err)
	}
	if _, err := w.Write(body); err != nil {
		return step("DATA", err)
	}
	// The server's verdict on the whole message comes after the final dot.
	err = w.Close()
	var reply *textproto.Error
	// No verdict is not a refusal, once the dot has left: a failed flush, which
	// Close does not report, stays with the writer.
	if err != nil && !errors.As(err, &reply) && s.c.Text.W.Flush() == nil {
		err = fmt.Errorf("%w: %w", ErrUnconfirmed, err)
	}
	return step("DATA", err)
}

// local reports whether host is this machine, where a server without TLS is a dev sink.
func local(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}
