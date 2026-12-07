package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/ratelimit"
	"github.com/DataScience-GT/query/sites/backend/internal/upstash"
)

// The "I might judge" form on the Hacklytics site. Public on purpose: the visitor
// has no account, so the protection is the origin allow-list, a honeypot, a body
// cap and a per-address limit. Nothing about the submission is logged: it is an
// email address and a name. The Next route at /api/judge-interest forwards here.
const (
	// judgeInterestEdition is the edition the form is for. The hackathon row may not exist yet.
	judgeInterestEdition = "hacklytics-2027"
	// judgeInterestMaxBody is the most the form can be: a few short fields.
	judgeInterestMaxBody = 8 * 1024
)

// judgeInterestOrigins are the origins allowed to post: the production site and
// Firebase's default hosts for it.
var judgeInterestOrigins = []string{
	"https://hacklytics.io",
	"https://www.hacklytics.io",
	"https://hacklytics2027.web.app",
	"https://hacklytics2027.firebaseapp.com",
}

// judgeInterestLocalOrigins are the local dev servers (Astro dev 3000, preview
// 4321). A local backend accepts them and a deployed one does not, so a local page
// cannot write to the real list.
var judgeInterestLocalOrigins = []string{
	"http://localhost:3000", "http://localhost:4321", "http://127.0.0.1:3000", "http://127.0.0.1:4321",
}

// emailPattern is zod's email pattern, which is stricter than the HTML one.
var emailPattern = regexp.MustCompile(`^(?:[A-Za-z0-9_'+\-]+\.)*[A-Za-z0-9_'+\-]*[A-Za-z0-9_+-]@(?:[A-Za-z0-9][A-Za-z0-9\-]*\.)+[A-Za-z]{2,}$`)

// forms are the public form routes.
type forms struct {
	pool  *pgxpool.Pool
	limit *ratelimit.Shared
	// local says the backend runs on a developer's machine, as AUTH_URL being http:// does.
	local bool
}

// mountForms serves the form routes under /forms.
func mountForms(engine *gin.Engine, pool *pgxpool.Pool, getenv func(string) string) {
	f := &forms{
		pool:  pool,
		limit: ratelimit.NewShared(upstash.FromEnv(getenv), ratelimit.NewBucket(nil)),
		local: strings.HasPrefix(getenv("AUTH_URL"), "http://"),
	}
	engine.POST("/forms/judge-interest", f.judgeInterest)
	engine.OPTIONS("/forms/judge-interest", f.judgeInterestPreflight)
}

func (f *forms) allowed(origin string) bool {
	return origin != "" && (slices.Contains(judgeInterestOrigins, origin) || (f.local && slices.Contains(judgeInterestLocalOrigins, origin)))
}

// cors sets the headers of an answer to origin: Vary always, and the allow
// headers for an origin that may post.
func (f *forms) cors(c *gin.Context, origin string) {
	c.Header("Vary", "Origin")
	if f.allowed(origin) {
		c.Header("Access-Control-Allow-Origin", origin)
		c.Header("Access-Control-Allow-Methods", "POST, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Content-Type")
		c.Header("Access-Control-Max-Age", "86400")
	}
}

func (f *forms) reply(c *gin.Context, origin string, status int, body gin.H) {
	f.cors(c, origin)
	c.JSON(status, body)
}

func (f *forms) judgeInterestPreflight(c *gin.Context) {
	origin := c.GetHeader("Origin")
	if !f.allowed(origin) {
		c.Status(http.StatusForbidden)
		return
	}
	f.cors(c, origin)
	c.Status(http.StatusNoContent)
}

func (f *forms) judgeInterest(c *gin.Context) {
	origin := c.GetHeader("Origin")
	// Browsers always send Origin on a cross-origin POST, so a missing or foreign
	// one is a script or another site, not the form.
	if !f.allowed(origin) {
		f.reply(c, origin, http.StatusForbidden, gin.H{"error": "This site cannot send this form."})
		return
	}

	ip := cmp.Or(c.GetHeader(auth.ClientIPHeader), "unknown")
	limit := f.limit.Consume(c.Request.Context(), "judge-interest:"+ip, ratelimit.TenPerHour, 1)
	// Per-address limits fall to a botnet or rotating proxies, so all callers also
	// share one hourly budget that bounds how many rows the form can write.
	global := limit
	if limit.Allowed {
		global = f.limit.Consume(c.Request.Context(), "judge-interest:global", ratelimit.Limit{Max: 200, Refill: 200.0 / 3600}, 1)
	}
	if !limit.Allowed || !global.Allowed {
		c.Header("Retry-After", strconv.Itoa(max(1, cmp.Or(global.RetryAfter, 60))))
		f.reply(c, origin, http.StatusTooManyRequests, gin.H{"error": "Too many submissions. Please try again later."})
		return
	}

	// Checked before the body is read, so a cap on what was read has not already
	// accepted it. A browser posting this form always declares a length; an absent
	// one is refused too.
	if n := c.Request.ContentLength; n < 0 || n > judgeInterestMaxBody {
		f.reply(c, origin, http.StatusRequestEntityTooLarge, gin.H{"error": "That submission is too large."})
		return
	}
	text, err := io.ReadAll(io.LimitReader(c.Request.Body, judgeInterestMaxBody+1))
	if err == nil && len(text) > judgeInterestMaxBody {
		f.reply(c, origin, http.StatusRequestEntityTooLarge, gin.H{"error": "That submission is too large."})
		return
	}
	var body any
	if err != nil || json.Unmarshal(text, &body) != nil {
		f.reply(c, origin, http.StatusBadRequest, gin.H{"error": "Send the form as JSON."})
		return
	}

	in, issues := parseJudgeInterest(body)
	if len(issues) > 0 {
		fields := map[string]string{}
		for _, issue := range issues {
			if _, seen := fields[issue.field]; !seen {
				fields[issue.field] = issue.message
			}
		}
		f.reply(c, origin, http.StatusBadRequest, gin.H{"error": issues[0].message, "fields": fields})
		return
	}
	// A bot filled the field people cannot see. Say it worked so it learns
	// nothing, and store nothing.
	if in.website != "" {
		f.reply(c, origin, http.StatusOK, gin.H{"ok": true})
		return
	}
	if err := f.record(c.Request.Context(), in); err != nil {
		f.reply(c, origin, http.StatusInternalServerError, gin.H{"error": "Something went wrong. Please try again or email hello@hacklytics.io."})
		return
	}
	f.reply(c, origin, http.StatusOK, gin.H{"ok": true})
}

// record stores a submission. The first one for an email on this edition wins.
func (f *forms) record(ctx context.Context, in judgeInterestInput) error {
	if f.pool == nil {
		return errors.New("no database")
	}
	return dbq.New(f.pool).JudgeInterestRecord(ctx, dbq.JudgeInterestRecordParams{
		Edition: judgeInterestEdition, Name: in.name, Email: in.email, Company: in.company,
		Title: in.title, Expertise: in.expertise, LinkedinUrl: in.linkedinURL, Message: in.message,
	})
}

// judgeInterestInput is a submission that passed its checks.
type judgeInterestInput struct {
	name, email, company                   string
	title, expertise, linkedinURL, message *string
	// website is the honeypot.
	website string
}

// issue is one thing wrong with the form, as zod reported it.
type issue struct{ field, message string }

// formChecker collects issues in the order zod did: the schema's key order.
type formChecker struct {
	body   map[string]any
	issues []issue
}

// text is the string under key, or false when it is absent or not a string. A
// wrong type is an issue with zod's message, and an absent key is one too unless
// optional.
func (c *formChecker) text(key string, optional bool) (string, bool) {
	v, present := c.body[key]
	if s, ok := v.(string); ok {
		return s, true
	}
	if present || !optional {
		kind := "undefined"
		switch v.(type) {
		case nil:
			if present {
				kind = "null"
			}
		case bool:
			kind = "boolean"
		case float64:
			kind = "number"
		case []any:
			kind = "array"
		case map[string]any:
			kind = "object"
		}
		c.fail(key, "Invalid input: expected string, received "+kind)
	}
	return "", false
}

func (c *formChecker) fail(key, message string) { c.issues = append(c.issues, issue{key, message}) }

func tooBig(max int) string {
	return "Too big: expected string to have <=" + strconv.Itoa(max) + " characters"
}

// codePoints is how zod measures a string: in code points, so an emoji is one.
func codePoints(s string) int { return utf8.RuneCountInString(s) }

// required is a trimmed text of at least one character.
func (c *formChecker) required(key, missing string, max int) string {
	s, ok := c.text(key, false)
	if !ok {
		return ""
	}
	s = jstext.Trim(s)
	switch n := codePoints(s); {
	case n < 1:
		c.fail(key, missing)
	case n > max:
		c.fail(key, tooBig(max))
	}
	return s
}

// optional is a trimmed text that may be left out or blank, and is then nil.
func (c *formChecker) optional(key, tooLong string, max int) *string {
	s, ok := c.text(key, true)
	if !ok {
		return nil
	}
	s = jstext.Trim(s)
	if codePoints(s) > max {
		c.fail(key, tooLong)
		return nil
	}
	return nonEmpty(s)
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// parseJudgeInterest is the form's schema: what a submission may hold, trimmed, with
// the email lower-cased and every blank optional field left out. It reports
// every problem, in the order of the schema's keys, with the words the form shows.
func parseJudgeInterest(body any) (judgeInterestInput, []issue) {
	obj, ok := body.(map[string]any)
	if !ok {
		kind := "null"
		switch body.(type) {
		case string:
			kind = "string"
		case bool:
			kind = "boolean"
		case float64:
			kind = "number"
		case []any:
			kind = "array"
		}
		return judgeInterestInput{}, []issue{{"form", "Invalid input: expected object, received " + kind}}
	}
	c := &formChecker{body: obj}
	var in judgeInterestInput
	in.name = c.required("name", "Enter your name.", 120)

	if email, ok := c.text("email", false); ok {
		email = jstext.Trim(email)
		switch {
		case codePoints(email) > 254:
			c.fail("email", tooBig(254))
		case !emailPattern.MatchString(email):
			c.fail("email", "Enter a valid email address.")
		}
		in.email = strings.ToLower(email)
	}

	in.company = c.required("company", "Enter your company.", 160)
	in.title = c.optional("title", "Keep this under 160 characters.", 160)
	in.expertise = c.optional("expertise", "Keep this under 300 characters.", 300)

	in.linkedinURL = c.optional("linkedinUrl", "Keep the LinkedIn link under 300 characters.", 300)
	if in.linkedinURL != nil && !jstext.IsWebURL(*in.linkedinURL) {
		c.fail("linkedinUrl", "Enter a full link, like https://www.linkedin.com/in/your-name.")
	}

	in.message = c.optional("message", "Keep this under 1000 characters.", 1000)

	if site, ok := c.text("website", true); ok {
		if codePoints(site) > 500 {
			c.fail("website", tooBig(500))
		}
		in.website = site
	}
	return in, c.issues
}
