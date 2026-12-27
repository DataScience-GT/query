package mail

import (
	"errors"
	"net/textproto"
	"regexp"
	"strings"
	"time"
)

// How many people one mass send may reach, in one place. The caps have to
// agree: a chunk larger than a call accepts and every send fails validation.
// Two ceilings sit behind MassEmailBatch. The mail account's daily quota:
// sending still goes through a consumer Gmail account (~500/day) shared with the
// sign-in codes, so a wave sized at the full quota takes out sign-in for the
// rest of the day. And Cloud Run's 300 s kill: sends are sequential, and the
// per-recipient stamp makes a mid-batch kill recoverable, but a batch that
// completes beats one that resumes. Raise it once the provider leaves Gmail.
const (
	MassEmailBatch = 200
	// MaxRecipientsPerCall is the recipients per request. Each is an SMTP round
	// trip, and more does not finish inside Cloud Run's timeout.
	MaxRecipientsPerCall = 500
	// ClaimTimeout is how long a claimed-but-unsent recipient stays claimed. Long
	// enough that a batch working through 500 round trips is never reclaimed
	// underneath itself, short enough that a request killed by a deploy does not
	// strand rows.
	ClaimTimeout = 15 * time.Minute
)

// outOfQuota is wording that says it is our account, whatever the code. Gmail
// answers the daily quota with `550 5.4.5 Daily user sending quota exceeded`; a
// bare 550 is also "no such user", so the enhanced status or the text has to say
// so. The status has to be a word of its own, or follow the reply code of a
// longer reply (550-5.4.5): an address in a banner or echoed back by the server,
// such as <5.4.5@a..com> or a@b-5.4.5, must not match.
var outOfQuota = regexp.MustCompile(`(?i)(?:^|\s)(?:\d{3}-)?5\.4\.5(?:\s|$)|sending (?:quota|limit|rate)|too many login attempts`)

var dailyQuota = regexp.MustCompile(`(?i)(?:^|\s)(?:\d{3}-)?5\.4\.5(?:\s|$)|daily (?:user )?sending (?:quota|limit)`)

// DailyQuota reports whether a failed send says the day's quota is spent, which
// lasts far longer than the other refusals Limited reports.
func DailyQuota(err error) bool {
	return err != nil && dailyQuota.MatchString(err.Error())
}

// Rejected reports whether the server said the recipient's address is no good: a
// refusal at RCPT TO with 550, 551 or 553 and an enhanced status of class 5.1,
// which is about the address. A policy refusal (5.7) and anything about our own
// account are not.
func Rejected(err error) bool {
	var at *stepError
	var reply *textproto.Error
	if Limited(err) || !errors.As(err, &at) || at.command != "RCPT TO" || !errors.As(err, &reply) {
		return false
	}
	switch reply.Code {
	case 550, 551, 553:
		return strings.HasPrefix(reply.Msg, "5.1.")
	}
	return false
}

// AccountWide reports whether a send failed before it got to anybody's address:
// reaching the server, logging in or naming the sender. The next send would fail
// the same way.
func AccountWide(err error) bool {
	var at *stepError
	if !errors.As(err, &at) {
		return false
	}
	switch at.command {
	case "connect", "greeting", "EHLO", "STARTTLS", "AUTH", "MAIL FROM":
		return true
	}
	return false
}

// Limited reports whether a failed send says the sending account is out of
// quota or throttled: every further send in the run fails the same way until the
// provider lifts it, so a mass send stops and a retry later picks up the people
// not yet mailed. False means this message failed on its own (a bad address, a
// full mailbox, a dropped connection) and the next one may well go through.
//
// A failure at RCPT TO is about one recipient, such as "452 4.2.2 over quota"
// for a full mailbox, so only the wording about our own quota counts there. The
// reply codes that mean the server is not taking mail from us right now are 421
// service closing, 450 and 451 deferred, 452 out of resources, and 454 temporary
// authentication failure, which is what Gmail answers a login with after "Too
// many login attempts".
func Limited(err error) bool {
	if err == nil {
		return false
	}
	if outOfQuota.MatchString(err.Error()) {
		return true
	}
	var reply *textproto.Error
	if !errors.As(err, &reply) {
		return false
	}
	// The server is closing the connection on us, whichever step it was at.
	if reply.Code == 421 {
		return true
	}
	var at *stepError
	if errors.As(err, &at) && at.command == "RCPT TO" {
		return false
	}
	switch reply.Code {
	case 450, 451, 452, 454:
		return true
	}
	return false
}
