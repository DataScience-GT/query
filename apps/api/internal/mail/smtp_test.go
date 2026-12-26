// ports: packages/auth/src/email.ts Mailer (new in Go: the TypeScript Mailer is nodemailer's pool and was never tested on its own)
package mail

import (
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	nmail "net/mail"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"
)

var plain = Email{To: "ada@example.com", Subject: "Hello", Heading: "Hello", Paragraphs: []string{"Hello"}}

func send(t *testing.T, m *Mailer, e Email) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	return m.Send(ctx, e)
}

// readBack parses what the sink accepted: the headers, and the text and HTML
// alternatives decoded.
func readBack(t *testing.T, d delivered) (header nmail.Header, text, html string) {
	t.Helper()
	msg, err := nmail.ReadMessage(strings.NewReader(d.data))
	if err != nil {
		t.Fatal(err)
	}
	kind, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || kind != "multipart/alternative" {
		t.Fatalf("Content-Type = %q, %v", msg.Header.Get("Content-Type"), err)
	}
	parts := multipart.NewReader(msg.Body, params["boundary"])
	for _, want := range []string{"text/plain", "text/html"} {
		p, err := parts.NextPart()
		if err != nil {
			t.Fatalf("no %s part: %v", want, err)
		}
		if got, _, _ := mime.ParseMediaType(p.Header.Get("Content-Type")); got != want {
			t.Fatalf("part is %s, want %s", got, want)
		}
		// multipart undoes the quoted-printable encoding itself.
		body, err := io.ReadAll(p)
		if err != nil {
			t.Fatal(err)
		}
		// On the wire a line ends in CRLF; the render ends it in LF.
		if want == "text/plain" {
			text = strings.ReplaceAll(string(body), "\r\n", "\n")
		} else {
			html = strings.ReplaceAll(string(body), "\r\n", "\n")
		}
	}
	return msg.Header, text, html
}

// The live check: an acceptance email through a local SMTP server, read back.
func TestSendDeliversBothPartsToTheSink(t *testing.T) {
	s := newSink(t, nil)
	m := mailerTo(t, s, nil)

	e := Acceptance(HackathonParams{To: "ada@example.com", HackathonName: "Hacklytics: Digital Bloom", Host: "https://datasciencegt.org"})
	if err := send(t, m, e); err != nil {
		t.Fatal(err)
	}

	got := s.got()
	if len(got) != 1 {
		t.Fatalf("delivered %d messages, want 1", len(got))
	}
	if got[0].from != "noreply@datasciencegt.org" || got[0].to != "ada@example.com" {
		t.Errorf("envelope = %q to %q", got[0].from, got[0].to)
	}
	header, text, html := readBack(t, got[0])
	t.Logf("sink on %s took: envelope %s -> %s; Subject %q; To %s; text/plain %d bytes, text/html %d bytes",
		s.addr(), got[0].from, got[0].to, header.Get("Subject"), header.Get("To"), len(text), len(html))
	if header.Get("Subject") != "You're accepted to Hacklytics: Digital Bloom!" {
		t.Errorf("Subject = %q", header.Get("Subject"))
	}
	if to, _ := nmail.ParseAddress(header.Get("To")); to == nil || to.Address != "ada@example.com" {
		t.Errorf("To = %q", header.Get("To"))
	}
	wantText, wantHTML := render(e, 2026)
	if text != wantText || html != wantHTML {
		t.Errorf("body differs from the render:\ntext %q\nhtml %q", text, html)
	}
	if !strings.Contains(text, "Go to Hackathon Hub: https://datasciencegt.org/hackathons") ||
		!strings.Contains(html, `href="https://datasciencegt.org/hackathons"`) {
		t.Errorf("link missing:\n%s\n%s", text, html)
	}
}

func TestFromEnv(t *testing.T) {
	read := func(env map[string]string) *Mailer {
		return FromEnv(func(k string) string { return env[k] })
	}

	m := read(nil)
	if m.addr != "localhost:587" || m.from != noreply || cap(m.slots) != 5 || m.maxMessages != 100 {
		t.Errorf("defaults = %+v", m)
	}
	m = read(map[string]string{
		"EMAIL_SERVER_HOST": "smtp.example.com", "EMAIL_SERVER_PORT": "2525", "EMAIL_FROM": "DS@GT <club@example.com>",
		"EMAIL_MAX_CONNECTIONS": "8", "EMAIL_MAX_MESSAGES": "20",
	})
	if m.addr != "smtp.example.com:2525" || m.from != "DS@GT <club@example.com>" || cap(m.slots) != 8 || m.maxMessages != 20 {
		t.Errorf("configured = %+v", m)
	}
	// nodemailer reads a zero or a non-number as unset.
	m = read(map[string]string{"EMAIL_SERVER_PORT": "x", "EMAIL_MAX_CONNECTIONS": "0", "EMAIL_MAX_MESSAGES": "-1"})
	if m.port != "587" || cap(m.slots) != 5 || m.maxMessages != 100 {
		t.Errorf("unreadable = %+v", m)
	}
}

func TestBuildMessage(t *testing.T) {
	m := mailerTo(t, newSink(t, nil), map[string]string{"EMAIL_FROM": "DS@GT <club@example.com>"})
	m.now = func() time.Time { return time.Date(2026, 11, 28, 15, 4, 5, 0, time.UTC) }

	t.Run("is one RFC 5322 message from the configured sender", func(t *testing.T) {
		from, to, body, err := m.build(Email{To: "Ada <ada@example.com>", Subject: "Hello", Heading: "Hello", Paragraphs: []string{"You are in. =)"}})
		if err != nil {
			t.Fatal(err)
		}
		if from.Address != "club@example.com" || to.Address != "ada@example.com" {
			t.Errorf("envelope = %v to %v", from, to)
		}
		msg, err := nmail.ReadMessage(strings.NewReader(string(body)))
		if err != nil {
			t.Fatal(err)
		}
		for k, want := range map[string]string{
			"Date": "Sat, 28 Nov 2026 15:04:05 +0000", "From": `"DS@GT" <club@example.com>`, "To": `"Ada" <ada@example.com>`,
			"Subject": "Hello", "Mime-Version": "1.0",
		} {
			if got := msg.Header.Get(k); got != want {
				t.Errorf("%s = %q, want %q", k, got, want)
			}
		}
		if !strings.HasSuffix(msg.Header.Get("Message-Id"), "@example.com>") {
			t.Errorf("Message-Id = %q", msg.Header.Get("Message-Id"))
		}
	})

	t.Run("keeps every line short enough to send", func(t *testing.T) {
		_, _, body, err := m.build(Email{To: "ada@example.com", Subject: "Hello", Heading: "Hello", Paragraphs: []string{strings.Repeat("word ", 400)}, CTALabel: "Go", CTAURL: "https://example.com/" + strings.Repeat("a", 200)})
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.SplitSeq(string(body), "\r\n") {
			if len(line) > 78 {
				t.Fatalf("line of %d: %q", len(line), line)
			}
		}
	})

	t.Run("encodes a subject that is not ASCII", func(t *testing.T) {
		_, _, body, err := m.build(Email{To: "ada@example.com", Subject: "Résumé book", Heading: "x"})
		if err != nil || !strings.Contains(string(body), "Subject: =?utf-8?q?R=C3=A9sum=C3=A9_book?=\r\n") {
			t.Errorf("err = %v, message:\n%s", err, body)
		}
	})

	t.Run("folds a line break in the subject into a space, so it adds no header", func(t *testing.T) {
		_, _, body, err := m.build(Email{To: "ada@example.com", Subject: "Hi\r\nBcc: boss@example.com", Heading: "x"})
		if err != nil {
			t.Fatal(err)
		}
		msg, err := nmail.ReadMessage(strings.NewReader(string(body)))
		if err != nil {
			t.Fatal(err)
		}
		if msg.Header.Get("Bcc") != "" || msg.Header.Get("Subject") != "Hi Bcc: boss@example.com" {
			t.Errorf("Bcc = %q, Subject = %q", msg.Header.Get("Bcc"), msg.Header.Get("Subject"))
		}
	})

	t.Run("refuses a recipient or a sender that is not an address", func(t *testing.T) {
		if _, _, _, err := m.build(Email{To: "ada@example.com\r\nBcc: x@example.com", Subject: "x"}); err == nil {
			t.Error("a recipient with a line break was accepted")
		}
		if _, _, _, err := m.build(Email{To: "not an address", Subject: "x"}); err == nil {
			t.Error("a recipient that is not an address was accepted")
		}
		bad := mailerTo(t, newSink(t, nil), map[string]string{"EMAIL_FROM": "nobody"})
		if err := send(t, bad, plain); err == nil || !strings.Contains(err.Error(), "EMAIL_FROM") {
			t.Errorf("err = %v, want a refusal of the sender", err)
		}
	})
}

func TestPoolReusesConnections(t *testing.T) {
	t.Run("keeps one connection for a run of sends", func(t *testing.T) {
		s := newSink(t, nil)
		m := mailerTo(t, s, nil)
		for range 10 {
			if err := send(t, m, plain); err != nil {
				t.Fatal(err)
			}
		}
		if len(s.got()) != 10 || s.connCount() != 1 {
			t.Errorf("%d messages over %d connections, want 10 over 1", len(s.got()), s.connCount())
		}
	})

	t.Run("opens a new connection after EMAIL_MAX_MESSAGES on one", func(t *testing.T) {
		s := newSink(t, nil)
		m := mailerTo(t, s, map[string]string{"EMAIL_MAX_MESSAGES": "3"})
		for range 10 {
			if err := send(t, m, plain); err != nil {
				t.Fatal(err)
			}
		}
		if len(s.got()) != 10 || s.connCount() != 4 {
			t.Errorf("%d messages over %d connections, want 10 over 4", len(s.got()), s.connCount())
		}
	})

	t.Run("never has more than EMAIL_MAX_CONNECTIONS open, and sends them all", func(t *testing.T) {
		s := newSink(t, nil)
		m := mailerTo(t, s, map[string]string{"EMAIL_MAX_CONNECTIONS": "2"})
		var wg sync.WaitGroup
		errs := make(chan error, 20)
		for range 20 {
			wg.Go(func() { errs <- send(t, m, plain) })
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if len(s.messages) != 20 || s.peak > 2 {
			t.Errorf("%d messages, %d connections at once, want 20 and at most 2", len(s.messages), s.peak)
		}
	})

	t.Run("dials again when the server closed an idle connection", func(t *testing.T) {
		s := newSink(t, func(s *sink) { s.dropAt = 1 })
		m := mailerTo(t, s, nil)
		for range 3 {
			if err := send(t, m, plain); err != nil {
				t.Fatal(err)
			}
		}
		if len(s.got()) != 3 || s.connCount() != 3 {
			t.Errorf("%d messages over %d connections, want 3 over 3", len(s.got()), s.connCount())
		}
	})

	t.Run("drops a connection that failed instead of reusing it", func(t *testing.T) {
		s := newSink(t, func(s *sink) { s.reply["rcpt"] = "550 5.1.1 no such user\r\n" })
		m := mailerTo(t, s, nil)
		for range 2 {
			if err := send(t, m, plain); err == nil {
				t.Fatal("the recipient was refused and the send said nothing")
			}
		}
		if s.connCount() != 2 {
			t.Errorf("%d connections, want 2", s.connCount())
		}
	})
}

func TestSendWaitsForAConnectionOnlyAsLongAsTheContext(t *testing.T) {
	m := mailerTo(t, newSink(t, nil), map[string]string{"EMAIL_MAX_CONNECTIONS": "1"})
	m.slots <- struct{}{} // the one connection is in use

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := m.Send(ctx, plain); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the context's", err)
	}
}

func TestOnlyAMissingReplyToTheWholeMessageIsUnconfirmed(t *testing.T) {
	for name, c := range map[string]struct {
		step, reply string
		unconfirmed bool
	}{
		"the connection closes after the message": {"data", "", true},
		"the server refuses the message":          {"data", "554 5.7.1 Refused\r\n", false},
		"the server refuses the recipient":        {"rcpt", "550 5.1.1 No such user\r\n", false},
	} {
		s := newSink(t, func(s *sink) { s.reply[c.step], s.dropAt = c.reply, 1 })
		err := send(t, mailerTo(t, s, nil), plain)
		if err == nil || errors.Is(err, ErrUnconfirmed) != c.unconfirmed || Limited(err) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestSendGivesUpOnAServerThatSaysNothing(t *testing.T) {
	s := newSink(t, func(s *sink) { s.hang = true })
	m := mailerTo(t, s, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()
	err := m.Send(ctx, plain)
	if err == nil || time.Since(start) > 5*time.Second {
		t.Errorf("err = %v after %v, want a failure at the deadline", err, time.Since(start))
	}
	if Limited(err) {
		t.Errorf("a silent server is not an out-of-quota account: %v", err)
	}
}

func TestSendOverTLS(t *testing.T) {
	creds := map[string]string{"EMAIL_SERVER_HOST": "mail.example.com", "EMAIL_SERVER_USER": "club@example.com", "EMAIL_SERVER_PASSWORD": "not-a-real-password"}
	withCert := func(s *sink) { s.tls, s.rootCAs = selfSigned(t, "mail.example.com") }

	t.Run("upgrades with STARTTLS before it logs in", func(t *testing.T) {
		s := newSink(t, withCert)
		m := mailerTo(t, s, creds)
		if err := send(t, m, plain); err != nil {
			t.Fatal(err)
		}
		got := s.got()
		if len(got) != 1 || !got[0].secure || got[0].user != "club@example.com" || got[0].pass != "not-a-real-password" {
			t.Errorf("delivered %+v, want one message over TLS from the logged-in account", got)
		}
	})

	t.Run("is TLS from the first byte on port 465", func(t *testing.T) {
		s := newSink(t, func(s *sink) { withCert(s); s.implicit = true })
		m := mailerTo(t, s, map[string]string{"EMAIL_SERVER_HOST": "mail.example.com", "EMAIL_SERVER_PORT": "465", "EMAIL_SERVER_USER": "club@example.com", "EMAIL_SERVER_PASSWORD": "not-a-real-password"})
		if err := send(t, m, plain); err != nil {
			t.Fatal(err)
		}
		if got := s.got(); len(got) != 1 || !got[0].secure || got[0].user != "club@example.com" {
			t.Errorf("delivered %+v", got)
		}
	})

	t.Run("does not trust a certificate for another name", func(t *testing.T) {
		s := newSink(t, withCert)
		m := mailerTo(t, s, map[string]string{"EMAIL_SERVER_HOST": "other.example.com"})
		err := send(t, m, plain)
		if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
			t.Errorf("err = %v, want the STARTTLS upgrade refused", err)
		}
		if len(s.got()) != 0 {
			t.Error("a message went out over a connection that failed verification")
		}
	})

	t.Run("sends nothing to a remote host that offers no TLS", func(t *testing.T) {
		for name, env := range map[string]map[string]string{"with a login": creds, "without one": {"EMAIL_SERVER_HOST": "mail.example.com"}} {
			s := newSink(t, nil) // offers AUTH and no STARTTLS
			err := send(t, mailerTo(t, s, env), plain)
			if err == nil || !strings.Contains(err.Error(), "offers no TLS") {
				t.Errorf("%s: err = %v, want the send refused", name, err)
			}
			if s.seen("AUTH") || s.seen("MAIL") || len(s.got()) != 0 {
				t.Errorf("%s: credentials or a message reached a server that offered no TLS", name)
			}
		}
	})

	t.Run("sends in clear to this machine", func(t *testing.T) {
		for _, host := range []string{"localhost", "127.0.0.1", "::1"} {
			s := newSink(t, nil)
			if err := send(t, mailerTo(t, s, map[string]string{"EMAIL_SERVER_HOST": host}), plain); err != nil || len(s.got()) != 1 {
				t.Errorf("%s: err = %v, delivered %d", host, err, len(s.got()))
			}
		}
	})
}

func TestLoginIsOptional(t *testing.T) {
	t.Run("skips AUTH without credentials, as a local dev server wants", func(t *testing.T) {
		s := newSink(t, nil)
		if err := send(t, mailerTo(t, s, nil), plain); err != nil {
			t.Fatal(err)
		}
		if s.seen("AUTH") {
			t.Error("logged in without credentials")
		}
	})

	t.Run("skips AUTH on a server that does not offer it", func(t *testing.T) {
		s := newSink(t, func(s *sink) { s.noAuth = true })
		if err := send(t, mailerTo(t, s, map[string]string{"EMAIL_SERVER_USER": "club@example.com", "EMAIL_SERVER_PASSWORD": "x"}), plain); err != nil {
			t.Fatal(err)
		}
		if s.seen("AUTH") || len(s.got()) != 1 {
			t.Error("tried to log in where AUTH is not offered")
		}
	})

	t.Run("fails a login the server refuses", func(t *testing.T) {
		s := newSink(t, func(s *sink) { s.reply["auth"] = "535 5.7.8 Username and Password not accepted\r\n" })
		err := send(t, mailerTo(t, s, map[string]string{"EMAIL_SERVER_USER": "club@example.com", "EMAIL_SERVER_PASSWORD": "x"}), plain)
		var refused *textproto.Error
		if err == nil || !errors.As(err, &refused) || refused.Code != 535 {
			t.Errorf("err = %v, want a 535", err)
		}
	})
}
