// ports: packages/auth/src/mail-limit.test.ts
package mail

import (
	"errors"
	"net"
	"net/textproto"
	"testing"
)

// sendThrough is a send the scripted sink answers, and the error it ends in.
// The errors classified below are the ones net/smtp builds from a server's
// reply, not a guess at their shape.
func sendThrough(t *testing.T, replies map[string]string, greeting string) error {
	t.Helper()
	s := newSink(t, func(s *sink) { s.reply, s.greeting = replies, greeting })
	m := mailerTo(t, s, map[string]string{"EMAIL_SERVER_USER": "club@example.com", "EMAIL_SERVER_PASSWORD": "not-a-real-password"})
	return send(t, m, plain)
}

// refusal is the command a failure came at and the reply code the server gave.
func refusal(t *testing.T, err error) (command string, code int) {
	t.Helper()
	var at *stepError
	var reply *textproto.Error
	if !errors.As(err, &at) || !errors.As(err, &reply) {
		t.Fatalf("err = %v, want a server's refusal at a step", err)
	}
	return at.command, reply.Code
}

// The first line of a reply decides the outcome, so a multi-line reply
// (`550-...` then `550 ...`) is written as Gmail writes it.
func TestLimitedOnTheErrorsASendRaises(t *testing.T) {
	t.Run("calls Gmail's daily sending quota limited", func(t *testing.T) {
		err := sendThrough(t, map[string]string{"mail": "550-5.4.5 Daily user sending quota exceeded. For more information on Gmail\r\n" +
			"550 5.4.5 sending limits go to https://support.google.com/a/answer/166852 - gsmtp\r\n"}, "")
		if command, code := refusal(t, err); command != "MAIL FROM" || code != 550 {
			t.Errorf("refused at %s with %d", command, code)
		}
		if !Limited(err) {
			t.Errorf("not limited: %v", err)
		}
	})

	t.Run("calls the same quota limited when it arrives after DATA", func(t *testing.T) {
		err := sendThrough(t, map[string]string{"data": "550 5.4.5 Daily user sending quota exceeded - gsmtp\r\n"}, "")
		if command, code := refusal(t, err); command != "DATA" || code != 550 {
			t.Errorf("refused at %s with %d", command, code)
		}
		if !Limited(err) {
			t.Errorf("not limited: %v", err)
		}
	})

	t.Run("calls the same quota limited when it is refused at the recipient", func(t *testing.T) {
		err := sendThrough(t, map[string]string{"rcpt": "550 5.4.5 Daily user sending quota exceeded - gsmtp\r\n"}, "")
		if command, _ := refusal(t, err); command != "RCPT TO" {
			t.Errorf("refused at %s", command)
		}
		if !Limited(err) {
			t.Errorf("not limited: %v", err)
		}
	})

	t.Run("calls Gmail's 'Too many login attempts' limited", func(t *testing.T) {
		err := sendThrough(t, map[string]string{"auth": "454 4.7.0 Too many login attempts, please try again later. - gsmtp\r\n"}, "")
		if command, code := refusal(t, err); command != "AUTH" || code != 454 {
			t.Errorf("refused at %s with %d", command, code)
		}
		if !Limited(err) {
			t.Errorf("not limited: %v", err)
		}
	})

	t.Run("calls a server that closes the connection with 421 limited", func(t *testing.T) {
		err := sendThrough(t, nil, "421 4.7.0 Try again later, closing connection.\r\n")
		if _, code := refusal(t, err); code != 421 {
			t.Errorf("code = %d", code)
		}
		if !Limited(err) {
			t.Errorf("not limited: %v", err)
		}
	})

	t.Run("calls a deferral at MAIL FROM or DATA limited", func(t *testing.T) {
		for _, replies := range []map[string]string{
			{"mail": "451 4.3.0 Temporary local problem\r\n"},
			{"mail": "452 4.5.3 Too many messages, try later\r\n"},
			{"data": "450 4.2.1 Slow down\r\n"},
		} {
			if err := sendThrough(t, replies, ""); !Limited(err) {
				t.Errorf("%v: not limited: %v", replies, err)
			}
		}
	})

	t.Run("does not stop a run for one address that does not exist", func(t *testing.T) {
		err := sendThrough(t, map[string]string{"rcpt": "550 5.1.1 The email account that you tried to reach does not exist\r\n"}, "")
		if command, code := refusal(t, err); command != "RCPT TO" || code != 550 {
			t.Errorf("refused at %s with %d", command, code)
		}
		if Limited(err) {
			t.Errorf("limited: %v", err)
		}
	})

	t.Run("is not fooled by 5.4.5 in an address the server echoes", func(t *testing.T) {
		err := sendThrough(t, map[string]string{"rcpt": "553-5.1.3 The recipient address <5.4.5@a..com> is not a valid\r\n" +
			"553 5.1.3 RFC 5321 address\r\n"}, "")
		if command, code := refusal(t, err); command != "RCPT TO" || code != 553 {
			t.Errorf("refused at %s with %d", command, code)
		}
		if Limited(err) || DailyQuota(err) {
			t.Errorf("limited: %v", err)
		}
	})

	t.Run("does not stop a run for one full mailbox or one slow recipient", func(t *testing.T) {
		for _, rcpt := range []string{
			"452 4.2.2 The email account that you tried to reach is over quota\r\n",
			"450 4.2.1 The user you are trying to contact is receiving mail too quickly\r\n",
		} {
			if err := sendThrough(t, map[string]string{"rcpt": rcpt}, ""); Limited(err) {
				t.Errorf("%q: limited: %v", rcpt, err)
			}
		}
	})

	t.Run("does not call a wrong password limited", func(t *testing.T) {
		err := sendThrough(t, map[string]string{"auth": "535 5.7.8 Username and Password not accepted\r\n"}, "")
		if command, code := refusal(t, err); command != "AUTH" || code != 535 {
			t.Errorf("refused at %s with %d", command, code)
		}
		if Limited(err) {
			t.Errorf("limited: %v", err)
		}
	})

	t.Run("does not call a refused connection limited", func(t *testing.T) {
		// A port that was open a moment ago and is not now.
		ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		m := mailerTo(t, newSink(t, nil), nil)
		m.addr = ln.Addr().String()
		_ = ln.Close()

		err = send(t, m, plain)
		if err == nil {
			t.Fatal("nothing listened and the send said nothing")
		}
		if Limited(err) {
			t.Errorf("limited: %v", err)
		}
	})
}

func TestLimitedOnAnythingElse(t *testing.T) {
	t.Run("reads the wording when no reply code survived", func(t *testing.T) {
		if !Limited(errors.New("Daily user sending quota exceeded")) {
			t.Error("not limited")
		}
	})

	t.Run("is false for a plain error and for nothing", func(t *testing.T) {
		if Limited(errors.New("450 mailbox unavailable")) || Limited(nil) {
			t.Error("limited")
		}
	})

	t.Run("is not fooled by an address echoed without brackets", func(t *testing.T) {
		for _, address := range []string{"a@b-5.4.5", "a@550-5.4.5", "550-5.4.5@b.test"} {
			err := &stepError{"RCPT TO", &textproto.Error{Code: 553, Msg: "5.1.3 " + address + " is not valid: " + address}}
			if Limited(err) || DailyQuota(err) {
				t.Errorf("%s reads as our quota", address)
			}
		}
	})
	t.Run("is not fooled by 5.4.5 inside an address in a banner", func(t *testing.T) {
		err := &stepError{"MAIL FROM", &textproto.Error{Code: 550, Msg: "5.7.1 Client host [10.5.4.5] blocked"}}
		if Limited(err) {
			t.Errorf("limited: %v", err)
		}
	})

	t.Run("answers the question the send loops ask", func(t *testing.T) {
		if !Limited(&textproto.Error{Code: 421}) || Limited(errors.New("nope")) {
			t.Error("wrong answer")
		}
	})
}

func TestRejectedIsOnlyAnAddressTheServerRefusesAtRcptTo(t *testing.T) {
	for _, c := range []struct {
		name, command string
		code          int
		msg           string
		want          bool
	}{
		{"no such user", "RCPT TO", 550, "5.1.1 The email account does not exist", true},
		{"moved", "RCPT TO", 551, "5.1.6 The mailbox has moved", true},
		{"bad address", "RCPT TO", 553, "5.1.3 Not a valid address", true},
		{"policy", "RCPT TO", 550, "5.7.1 Relaying denied", false},
		{"no enhanced status", "RCPT TO", 550, "Mailbox unavailable", false},
		{"another code", "RCPT TO", 554, "5.1.1 No such user", false},
		{"full mailbox", "RCPT TO", 452, "4.2.2 Over quota", false},
		{"our quota", "RCPT TO", 550, "5.1.1 Daily user sending quota exceeded", false},
		{"at the sender", "MAIL FROM", 550, "5.1.8 Bad sender", false},
		{"at the body", "DATA", 550, "5.1.1 No such user", false},
	} {
		if got := Rejected(&stepError{c.command, &textproto.Error{Code: c.code, Msg: c.msg}}); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	if Rejected(nil) || Rejected(errors.New("550 5.1.1 No such user")) {
		t.Error("an error with no step is rejected")
	}
	if err := sendThrough(t, map[string]string{"rcpt": "550 5.1.1 No such user\r\n"}, ""); !Rejected(err) || AccountWide(err) {
		t.Errorf("a send to nobody: %v", err)
	}
}

func TestAccountWideIsEveryStepBeforeTheAddress(t *testing.T) {
	for command, want := range map[string]bool{
		"connect": true, "greeting": true, "EHLO": true, "STARTTLS": true, "AUTH": true, "MAIL FROM": true,
		"RCPT TO": false, "DATA": false,
	} {
		if got := AccountWide(&stepError{command, errors.New("x")}); got != want {
			t.Errorf("%s: %v, want %v", command, got, want)
		}
	}
	if AccountWide(nil) || AccountWide(errors.New("x")) {
		t.Error("an error with no step is the account's")
	}
	if err := sendThrough(t, map[string]string{"auth": "535 5.7.8 Username and Password not accepted\r\n"}, ""); !AccountWide(err) || Rejected(err) {
		t.Errorf("a refused login: %v", err)
	}
}
