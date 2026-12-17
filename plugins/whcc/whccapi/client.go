// Package whccapi is a small client for the WHCC print API, following WHCC's
// developer documentation (Quick Start, API Reference, Albums & Books, Editor
// Handoff, Event Subscriptions).
//
// Safety rules this package enforces:
//
//   - It only ever talks to the Test host (TestHost). Action links returned by
//     WHCC are followed exactly as returned, but only when they are on TestHost;
//     anything else, the live host included, is refused before a request is made.
//   - The API key is read at call time from WHCC_SANDBOX_API_KEY (the environment,
//     or a gitignored .env file). It is sent only in the Authorization header and
//     is never logged, stored, or included in errors.
//   - A missing key, or any 401/403, stops the client: every later call returns the
//     same error without contacting WHCC, so nothing is retried against another
//     host or with another key.
//   - Every call is recorded as one line in the call-notes file: method, path,
//     status and the IDs returned. Never headers, bodies or secrets.
package whccapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	// TestHost is the only WHCC host this package calls. The live host
	// (https://apis.whcc.com) is never used: submitting there places real orders.
	TestHost = "https://apis-stage.whcc.com/api"
	// APIVersion is sent as WHCC-API-Version on every request.
	APIVersion = "2026-10"
	// KeyEnv names the environment variable holding the test API key.
	KeyEnv = "WHCC_SANDBOX_API_KEY"
)

// ErrMissingKey is returned when WHCC_SANDBOX_API_KEY is not configured.
var ErrMissingKey = errors.New("WHCC is not configured: set " + KeyEnv + " (environment or a gitignored .env). No request was sent")

// AuthError is returned for 401/403. The client stops after one: WHCC rejected
// the key (or it lacks a scope), and the user has to fix it.
type AuthError struct {
	Status int
	Method string
	Path   string
	Detail string // WHCC's message or problem title, never the key
}

func (e *AuthError) Error() string {
	return fmt.Sprintf("WHCC refused the API key (%d on %s %s): %s. Stopped: check that %s is a valid test key for the test host", e.Status, e.Method, e.Path, e.Detail, KeyEnv)
}

// InvalidParam is one entry of a 400's invalidParams[].
type InvalidParam struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
	Value  any    `json:"value,omitempty"`
}

// APIError is any other non-2xx response.
type APIError struct {
	Status        int            `json:"-"`
	Title         string         `json:"title"`
	Detail        string         `json:"detail"`
	Code          string         `json:"code"`
	Message       string         `json:"message"`
	InvalidParams []InvalidParam `json:"invalidParams"`
}

func (e *APIError) Error() string {
	msg := strings.TrimSpace(strings.Join(nonEmpty(e.Title, e.Detail, e.Message), ": "))
	if e.Code != "" {
		msg += " (" + e.Code + ")"
	}
	for _, p := range e.InvalidParams {
		msg += fmt.Sprintf("; %s: %s", p.Name, p.Reason)
	}
	return fmt.Sprintf("WHCC returned %d: %s", e.Status, msg)
}

func nonEmpty(ss ...string) []string {
	var out []string
	for _, s := range ss {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// KeySource returns the API key. LoadKey is the standard source.
type KeySource func() (string, error)

// LoadKey reads WHCC_SANDBOX_API_KEY from the environment, then from the .env
// file at dotenv (if it exists). The value is returned to the caller only.
func LoadKey(dotenv string) KeySource {
	return func() (string, error) {
		if v := strings.TrimSpace(os.Getenv(KeyEnv)); v != "" {
			return v, nil
		}
		if dotenv != "" {
			if v := readDotenv(dotenv, KeyEnv); v != "" {
				return v, nil
			}
		}
		return "", ErrMissingKey
	}
}

func readDotenv(path, name string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(k) != name {
			continue
		}
		return strings.Trim(strings.TrimSpace(v), `"'`)
	}
	return ""
}

// Client calls the WHCC test host.
type Client struct {
	base  string
	key   KeySource
	http  *http.Client
	notes *Notes

	mu      sync.Mutex
	stopped error // first missing-key or auth error; returned by every later call
}

// New returns a client for the WHCC test host.
func New(key KeySource, notes *Notes) *Client {
	return &Client{base: TestHost, key: key, http: &http.Client{Timeout: 60 * time.Second}, notes: notes}
}

// Configured reports whether a key is available (without returning it).
func (c *Client) Configured() bool {
	_, err := c.key()
	return err == nil
}

// Stopped returns the error that stopped the client, if any.
func (c *Client) Stopped() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stopped
}

func (c *Client) stop(err error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped == nil {
		c.stopped = err
	}
	return c.stopped
}

// resolve turns a documented path ("/v1/...") or an action URL into an absolute
// URL on the test host. Anything off the test host is refused.
func (c *Client) resolve(target string) (string, error) {
	if strings.HasPrefix(target, "/") {
		return c.base + target, nil
	}
	if !strings.HasPrefix(target, c.base+"/") {
		u, _ := url.Parse(target)
		host := ""
		if u != nil {
			host = u.Host
		}
		return "", fmt.Errorf("refusing to call %q: only the WHCC test host (%s) is allowed", host, c.base)
	}
	return target, nil
}

// pathOf is the part of a URL that goes in the call notes: the path below /api
// plus the query (which only ever carries IDs and filters).
func (c *Client) pathOf(abs string) string {
	p := strings.TrimPrefix(abs, c.base)
	if p == "" {
		return "/"
	}
	return p
}

// Do sends one request. body is marshalled as JSON when non-nil; out (when
// non-nil) receives the decoded 2xx body. idempotencyKey is sent only when set.
// It returns the HTTP status.
func (c *Client) Do(ctx context.Context, method, target string, body any, idempotencyKey string, out any) (int, error) {
	if err := c.Stopped(); err != nil {
		return 0, err
	}
	abs, err := c.resolve(target)
	if err != nil {
		return 0, err
	}
	key, err := c.key()
	if err != nil {
		return 0, c.stop(err)
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, abs, rd)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("WHCC-API-Version", APIVersion)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	path := c.pathOf(abs)
	resp, err := c.http.Do(req)
	if err != nil {
		c.notes.Record(method, path, 0, nil)
		return 0, fmt.Errorf("WHCC %s %s: %w", method, path, redact(err, key))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	c.notes.Record(method, path, resp.StatusCode, collectIDs(raw))

	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		var p APIError
		_ = json.Unmarshal(raw, &p)
		detail := strings.Join(nonEmpty(p.Message, p.Title, p.Detail), ": ")
		if detail == "" {
			detail = http.StatusText(resp.StatusCode)
		}
		return resp.StatusCode, c.stop(&AuthError{Status: resp.StatusCode, Method: method, Path: path, Detail: detail})
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		e := &APIError{Status: resp.StatusCode}
		if json.Unmarshal(raw, e) != nil || (e.Title == "" && e.Detail == "" && e.Message == "") {
			e.Message = strings.TrimSpace(string(raw[:min(len(raw), 300)]))
		}
		return resp.StatusCode, e
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.StatusCode, fmt.Errorf("WHCC %s %s: decoding response: %w", method, path, err)
		}
	}
	return resp.StatusCode, nil
}

// redact makes sure a transport error can't carry the key.
func redact(err error, key string) error {
	if key == "" || !strings.Contains(err.Error(), key) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), key, "[REDACTED]"))
}

// NewLocalForTesting returns a client for a local test server standing in for
// WHCC (an httptest server). It only accepts http://127.0.0.1 or localhost base
// URLs, so it can never point at a real host: production code uses New, which is
// fixed to the WHCC test host.
func NewLocalForTesting(base string, key KeySource, notes *Notes) (*Client, error) {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "http" || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost") {
		return nil, fmt.Errorf("NewLocalForTesting only accepts a loopback http base URL")
	}
	c := New(key, notes)
	c.base = strings.TrimRight(base, "/")
	return c, nil
}
