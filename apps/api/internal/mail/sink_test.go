// ports: none, the SMTP server the sender is tested against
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
	"io"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// delivered is one message the sink accepted, and how it came in.
type delivered struct {
	from, to, data string
	secure         bool // over TLS
	user, pass     string
}

// sink is an SMTP server on 127.0.0.1, the sink the sender is checked against:
// nothing it is sent leaves the machine. reply overrides what it answers at a
// step ("mail", "rcpt", "data", "auth"), as the whole reply with its line ends;
// greeting replaces the 220.
type sink struct {
	reply    map[string]string
	greeting string
	noAuth   bool        // does not offer AUTH
	tls      *tls.Config // offers STARTTLS, or is the whole connection when implicit
	implicit bool
	hang     bool // accepts the connection and says nothing
	dropAt   int  // closes the connection after this many messages on it

	ln      net.Listener
	rootCAs *x509.CertPool

	mu       sync.Mutex
	conns    int
	live     int
	peak     int
	messages []delivered
	commands []string
}

func newSink(t *testing.T, configure func(*sink)) *sink {
	t.Helper()
	s := &sink{reply: map[string]string{}}
	if configure != nil {
		configure(s)
	}
	var err error
	if s.ln, err = (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.ln.Close() })
	go func() {
		for {
			c, err := s.ln.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
	return s
}

func (s *sink) addr() string { return s.ln.Addr().String() }

func (s *sink) answer(step, otherwise string) string {
	if r, ok := s.reply[step]; ok {
		return r
	}
	return otherwise
}

func (s *sink) got() []delivered {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]delivered(nil), s.messages...)
}

func (s *sink) connCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conns
}

func (s *sink) seen(command string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.commands {
		if strings.HasPrefix(c, command) {
			return true
		}
	}
	return false
}

func (s *sink) serve(c net.Conn) {
	s.mu.Lock()
	s.conns++
	s.live++
	s.peak = max(s.peak, s.live)
	s.mu.Unlock()
	defer func() {
		_ = c.Close()
		s.mu.Lock()
		s.live--
		s.mu.Unlock()
	}()

	secure := false
	if s.implicit {
		c, secure = tls.Server(c, s.tls), true
	}
	r := bufio.NewReader(c)
	say := func(reply string) { _, _ = io.WriteString(c, reply) }
	if s.hang {
		_, _ = r.ReadByte()
		return
	}
	greeting := or(s.greeting, "220 test ESMTP\r\n")
	say(greeting)
	if strings.HasPrefix(greeting, "4") {
		return
	}

	var from, to, user, pass string
	onConn := 0
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		s.mu.Lock()
		s.commands = append(s.commands, line)
		s.mu.Unlock()
		switch verb := strings.ToUpper(line); {
		case strings.HasPrefix(verb, "EHLO"):
			say("250-test\r\n")
			if s.tls != nil && !secure {
				say("250-STARTTLS\r\n")
			}
			if !s.noAuth {
				say("250-AUTH PLAIN\r\n")
			}
			say("250 8BITMIME\r\n")
		case verb == "STARTTLS":
			say("220 Go ahead\r\n")
			c, secure = tls.Server(c, s.tls), true
			r = bufio.NewReader(c)
		case strings.HasPrefix(verb, "AUTH PLAIN "):
			raw, _ := base64.StdEncoding.DecodeString(line[len("AUTH PLAIN "):])
			parts := strings.Split(string(raw), "\x00")
			if len(parts) == 3 {
				user, pass = parts[1], parts[2]
			}
			say(s.answer("auth", "235 2.7.0 Accepted\r\n"))
		case strings.HasPrefix(verb, "MAIL FROM:"):
			from, _, _ = strings.Cut(strings.TrimPrefix(line[len("MAIL FROM:"):], "<"), ">")
			say(s.answer("mail", "250 2.1.0 OK\r\n"))
		case strings.HasPrefix(verb, "RCPT TO:"):
			to, _, _ = strings.Cut(strings.TrimPrefix(line[len("RCPT TO:"):], "<"), ">")
			say(s.answer("rcpt", "250 2.1.5 OK\r\n"))
		case verb == "DATA":
			say("354 Go ahead\r\n")
			var data strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				data.WriteString(strings.TrimPrefix(l, "."))
			}
			// Recorded before the answer: the client's send returns on the answer, and
			// a test reads the messages as soon as it has.
			s.mu.Lock()
			s.messages = append(s.messages, delivered{from, to, data.String(), secure, user, pass})
			s.mu.Unlock()
			say(s.answer("data", "250 2.0.0 OK\r\n"))
			if onConn++; s.dropAt > 0 && onConn >= s.dropAt {
				return
			}
		case verb == "*": // net/smtp cancelling a login the server refused
			say("501 Cancelled\r\n")
		case verb == "NOOP" || verb == "RSET":
			say("250 OK\r\n")
		case verb == "QUIT":
			say("221 Bye\r\n")
			return
		}
	}
}

// selfSigned is a certificate for name that the returned pool trusts: a server
// a test reaches by address answers as a host with a name.
func selfSigned(t *testing.T, name string) (*tls.Config, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: name},
		DNSNames:              []string{name},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}, pool
}

// mailerTo is a Mailer from the environment in env that sends to s, whatever
// host and port env names.
func mailerTo(t *testing.T, s *sink, env map[string]string) *Mailer {
	t.Helper()
	m := FromEnv(func(k string) string { return env[k] })
	m.addr, m.rootCAs = s.addr(), s.rootCAs
	m.now = func() time.Time { return time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC) }
	t.Cleanup(m.Close)
	return m
}
