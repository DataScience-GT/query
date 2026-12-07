// Package upstash is the shared Redis that keeps the instances of the service in
// step: the cache invalidation stream and the limits that must hold across
// instances. Redis is optional. With no URL and token every caller keeps its own
// in-memory behavior, and nothing here touches the network.
package upstash

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

// commandTimeout is the most a slow Redis may cost a request. A call that
// outlives it fails, and the caller falls back to its in-memory behavior.
const commandTimeout = 250 * time.Millisecond

// failureLogEvery is how often a failure is logged, so an outage is not a log storm.
const failureLogEvery = time.Minute

// Redis is the slice of Redis the service calls. Client implements it over
// Upstash's REST API, and upstashtest.Fake stands in for it in tests.
type Redis interface {
	// Incr adds by to key, makes key expire after ttl, and returns the count.
	Incr(ctx context.Context, key string, by int, ttl time.Duration) (int64, error)
	// Add appends an entry of alternating field names and values to stream and
	// trims the stream to about maxLen entries.
	Add(ctx context.Context, stream string, maxLen int, fields ...string) error
	// Range returns up to count entries of stream from start, oldest first. A
	// start that begins with "(" excludes that id.
	Range(ctx context.Context, stream, start string, count int) ([]Entry, error)
}

// Entry is one entry of a stream.
type Entry struct {
	ID     string
	Fields map[string]string
}

// Client is Redis over Upstash's REST API.
type Client struct {
	url, token string
	http       *http.Client
}

// maxReply bounds what is read of a reply: a stream batch is at most 200 short entries.
const maxReply = 1 << 20

// post sends body, a JSON array, to url and decodes the reply into out.
func (c *Client) post(ctx context.Context, url string, body any, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	reply, err := io.ReadAll(io.LimitReader(res.Body, maxReply))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		var failed struct{ Error string }
		_ = json.Unmarshal(reply, &failed)
		return fmt.Errorf("upstash: %s %s", res.Status, failed.Error)
	}
	return json.Unmarshal(reply, out)
}

// result is one command's reply.
type result struct {
	Result json.RawMessage
	Error  string
}

func (r result) err() error {
	if r.Error != "" {
		return errors.New("upstash: " + r.Error)
	}
	return nil
}

func (c *Client) Incr(ctx context.Context, key string, by int, ttl time.Duration) (int64, error) {
	var replies []result
	cmds := [][]any{{"INCRBY", key, by}, {"PEXPIRE", key, ttl.Milliseconds()}}
	if err := c.post(ctx, c.url+"/pipeline", cmds, &replies); err != nil {
		return 0, err
	}
	if len(replies) != len(cmds) {
		return 0, errors.New("upstash: unexpected pipeline reply")
	}
	for _, r := range replies {
		if err := r.err(); err != nil {
			return 0, err
		}
	}
	var n int64
	if err := json.Unmarshal(replies[0].Result, &n); err != nil {
		return 0, errors.New("upstash: unexpected INCRBY reply")
	}
	return n, nil
}

func (c *Client) Add(ctx context.Context, stream string, maxLen int, fields ...string) error {
	cmd := []any{"XADD", stream, "MAXLEN", "~", maxLen, "*"}
	for _, f := range fields {
		cmd = append(cmd, f)
	}
	var r result
	if err := c.post(ctx, c.url, cmd, &r); err != nil {
		return err
	}
	return r.err()
}

func (c *Client) Range(ctx context.Context, stream, start string, count int) ([]Entry, error) {
	var r result
	if err := c.post(ctx, c.url, []any{"XRANGE", stream, start, "+", "COUNT", count}, &r); err != nil {
		return nil, err
	}
	if err := r.err(); err != nil {
		return nil, err
	}
	// Redis sends [[id, [field, value, ...]], ...].
	var rows [][]any
	if err := json.Unmarshal(r.Result, &rows); err != nil {
		return nil, errors.New("upstash: unexpected XRANGE reply")
	}
	entries := make([]Entry, 0, len(rows))
	for _, row := range rows {
		if len(row) != 2 {
			return nil, errors.New("upstash: unexpected XRANGE reply")
		}
		id, _ := row[0].(string)
		list, _ := row[1].([]any)
		fields := make(map[string]string, len(list)/2)
		for i := 0; i+1 < len(list); i += 2 {
			name, _ := list[i].(string)
			value, _ := list[i+1].(string)
			fields[name] = value
		}
		entries = append(entries, Entry{ID: id, Fields: fields})
	}
	return entries, nil
}

// Link is the shared Redis the process uses, with the rules for using it. A nil
// Link is Redis switched off.
type Link struct {
	Redis Redis
	// Prefix starts every key, so a preview and production backend that share a
	// Redis never read each other's data.
	Prefix string
	// From is when Redis starts being used. Before it the callers keep their
	// in-memory behavior and nothing is sent, so Redis can be provisioned ahead
	// of an event and switched on at a chosen time.
	From time.Time
	// Now is the clock. Nil is time.Now.
	Now func() time.Time
	// Log receives a failure. Nil is slog.Default.
	Log *slog.Logger

	mu       sync.Mutex
	loggedAt time.Time
}

// Time is the current time on the link's clock.
func (l *Link) Time() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

// Live reports whether callers should use Redis now.
func (l *Link) Live() bool {
	return l != nil && l.Redis != nil && !l.Time().Before(l.From)
}

// Do runs call with the command timeout, and logs its failure at most once a
// minute. A caller that gets an error falls back to its in-memory behavior.
func (l *Link) Do(ctx context.Context, what string, call func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	err := call(ctx)
	if err == nil {
		return nil
	}
	l.mu.Lock()
	quiet := !l.loggedAt.IsZero() && l.Time().Sub(l.loggedAt) < failureLogEvery
	if !quiet {
		l.loggedAt = l.Time()
	}
	l.mu.Unlock()
	if !quiet {
		log := cmp.Or(l.Log, slog.Default())
		log.Error("redis call failed, falling back to in-memory", "call", what, "err", err)
	}
	return err
}

// FromEnv is the Link that UPSTASH_REDIS_REST_URL and UPSTASH_REDIS_REST_TOKEN
// name, or nil when either is unset. UPSTASH_REDIS_FROM is an RFC 3339 time, and
// a value that does not parse keeps Redis off. The prefix is CACHE_PREFIX, else
// K_SERVICE (the Cloud Run service), else "dev".
func FromEnv(getenv func(string) string) *Link {
	url, token := getenv("UPSTASH_REDIS_REST_URL"), getenv("UPSTASH_REDIS_REST_TOKEN")
	if url == "" || token == "" {
		return nil
	}
	l := &Link{
		Redis:  &Client{url: strings.TrimRight(url, "/"), token: token, http: &http.Client{}},
		Prefix: "query:" + cmp.Or(getenv("CACHE_PREFIX"), getenv("K_SERVICE"), "dev") + ":",
	}
	if from := getenv("UPSTASH_REDIS_FROM"); from != "" {
		var err error
		if l.From, err = time.Parse(time.RFC3339, from); err != nil {
			l.From = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)
		}
	}
	return l
}
