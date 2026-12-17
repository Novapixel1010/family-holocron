package whccapi

// These tests run against a local httptest server standing in for WHCC, only to
// exercise paths that can't be produced on demand against the real test host
// (a rejected key, a lost response, a stopped client). The client's host is
// swapped through the unexported base field; production code can't change it.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const fakeKey = "sk_test_fake_key_for_tests_0123456789"

type fakeWHCC struct {
	*httptest.Server
	mu     sync.Mutex
	calls  []*http.Request
	bodies [][]byte
}

func newFake(t *testing.T, h http.HandlerFunc) *fakeWHCC {
	f := &fakeWHCC{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.calls = append(f.calls, r.Clone(context.Background()))
		f.bodies = append(f.bodies, b)
		f.mu.Unlock()
		h(w, r)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeWHCC) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.calls) }

func clientFor(t *testing.T, f *fakeWHCC, key KeySource) (*Client, string) {
	notes := filepath.Join(t.TempDir(), "notes.log")
	c := New(key, NewNotes(notes))
	c.base = f.URL + "/api"
	return c, notes
}

func staticKey(k string) KeySource { return func() (string, error) { return k, nil } }

func TestOnlyTheTestHostIsCalled(t *testing.T) {
	c := New(staticKey(fakeKey), nil)
	if c.base != "https://apis-stage.whcc.com/api" {
		t.Fatalf("base: %s", c.base)
	}
	for _, target := range []string{
		"https://apis.whcc.com/api/v1/commerce/submissions", // live host
		"https://apis-stage.whcc.com.evil.example/api/v1/x",
		"http://apis-stage.whcc.com/api/v1/x",
		"https://example.com/api/v1/x",
	} {
		if _, err := c.Do(context.Background(), "GET", target, nil, "", nil); err == nil || !strings.Contains(err.Error(), "only the WHCC test host") {
			t.Fatalf("%s: %v", target, err)
		}
	}
}

func TestMissingKeyStopsBeforeAnyRequest(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) { t.Error("no request may be sent without a key") })
	os.Unsetenv(KeyEnv)
	c, notes := clientFor(t, f, LoadKey(filepath.Join(t.TempDir(), "missing.env")))
	if c.Configured() {
		t.Fatal("configured without a key")
	}
	for i := 0; i < 2; i++ {
		if _, err := c.Do(context.Background(), "GET", "/v1/catalog/products", nil, "", nil); !errors.Is(err, ErrMissingKey) {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if _, err := os.Stat(notes); !os.IsNotExist(err) {
		t.Fatal("a notes line was written without a call")
	}
}

func TestDotenvKeyIsRead(t *testing.T) {
	os.Unsetenv(KeyEnv)
	p := filepath.Join(t.TempDir(), ".env")
	os.WriteFile(p, []byte("OTHER=1\nexport "+KeyEnv+"=\""+fakeKey+"\"\n"), 0o600)
	k, err := LoadKey(p)()
	if err != nil || k != fakeKey {
		t.Fatalf("dotenv key: %v", err)
	}
}

func TestUnauthorizedAndForbiddenStopTheClient(t *testing.T) {
	for _, status := range []int{401, 403} {
		f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			w.Write([]byte(`{"message":"Unauthorized"}`))
		})
		c, notes := clientFor(t, f, staticKey(fakeKey))
		_, err := c.Do(context.Background(), "GET", "/v1/catalog/products", nil, "", nil)
		var auth *AuthError
		if !errors.As(err, &auth) || auth.Status != status {
			t.Fatalf("%d: %v", status, err)
		}
		if strings.Contains(err.Error(), fakeKey) {
			t.Fatal("error carries the key")
		}
		// Stopped: later calls don't reach WHCC (no retry, no other host).
		if _, err2 := c.Do(context.Background(), "GET", "/v1/catalog/products", nil, "", nil); !errors.As(err2, &auth) {
			t.Fatalf("second call: %v", err2)
		}
		if f.count() != 1 {
			t.Fatalf("%d: %d requests reached WHCC after the refusal", status, f.count())
		}
		if c.Stopped() == nil {
			t.Fatal("client not stopped")
		}
		b, _ := os.ReadFile(notes)
		if !strings.Contains(string(b), "GET /v1/catalog/products "+itoa(status)) {
			t.Fatalf("notes: %s", b)
		}
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestHeadersAndNotesCarryNoSecrets(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(201)
		w.Write([]byte(`{"id":"SUB_abc","signingSecret":"SsG9b0p0r-wzKrddbsaB17lZSBnKVkmA4TB5DgyCbzw","destination":{"callbackUri":"https://x/y"},
			"actions":{"edit":{"url":"https://editor/x?token=SESSION"}}}`))
	})
	c, notes := clientFor(t, f, staticKey(fakeKey))
	var out Subscription
	if _, err := c.Do(context.Background(), "POST", "/v1/fulfillment/event-subscriptions", map[string]any{"a": 1}, "idem-1", &out); err != nil {
		t.Fatal(err)
	}
	r := f.calls[0]
	if r.Header.Get("Authorization") != "Bearer "+fakeKey || r.Header.Get("WHCC-API-Version") != APIVersion ||
		r.Header.Get("Idempotency-Key") != "idem-1" || r.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("headers: %v", r.Header)
	}
	if strings.Contains(string(f.bodies[0]), fakeKey) {
		t.Fatal("key sent in a body")
	}
	b, _ := os.ReadFile(notes)
	line := string(b)
	for _, secret := range []string{fakeKey, "SsG9b0p0r", "SESSION", "Bearer"} {
		if strings.Contains(line, secret) {
			t.Fatalf("notes leak %q: %s", secret, line)
		}
	}
	if !strings.Contains(line, "POST /v1/fulfillment/event-subscriptions 201 ids=id:SUB_abc") {
		t.Fatalf("notes line: %s", line)
	}
}

func TestSubmitNeedsAndReusesTheIdempotencyKey(t *testing.T) {
	n := 0
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		n++
		if n == 1 { // the first answer is lost: a 502 from WHCC
			w.WriteHeader(502)
			return
		}
		w.WriteHeader(202)
		w.Write([]byte(`{"id":"sub1","status":"submitting"}`))
	})
	c, _ := clientFor(t, f, staticKey(fakeKey))
	req := SubmissionRequest{Items: []SubmissionItem{{ConfiguredProductID: "CF_1", Quantity: 1}}}
	if _, err := c.Step6Submit(context.Background(), nil, req, ""); err == nil {
		t.Fatal("submit without a key must fail locally")
	}
	if f.count() != 0 {
		t.Fatal("a keyless submit reached WHCC")
	}
	_, err := c.Step6Submit(context.Background(), nil, req, "order-42")
	var api *APIError
	if !errors.As(err, &api) || api.Status != 502 {
		t.Fatalf("first submit: %v", err)
	}
	s, err := c.Step6Submit(context.Background(), nil, req, "order-42")
	if err != nil || s.ID != "sub1" {
		t.Fatalf("retry: %v", err)
	}
	if f.calls[0].Header.Get("Idempotency-Key") != "order-42" || f.calls[1].Header.Get("Idempotency-Key") != "order-42" || string(f.bodies[0]) != string(f.bodies[1]) {
		t.Fatal("retry must send the same key and the same body")
	}
	// Calculate takes no key.
	f2 := newFake(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{}`)) })
	c2, _ := clientFor(t, f2, staticKey(fakeKey))
	if _, err := c2.Step5Calculate(context.Background(), req); err != nil || f2.calls[0].Header.Get("Idempotency-Key") != "" {
		t.Fatalf("calculate: %v %q", err, f2.calls[0].Header.Get("Idempotency-Key"))
	}
}

func TestVerifySignature(t *testing.T) {
	secret := "SsG9b0p0r-wzKrddbsaB17lZSBnKVkmA4TB5DgyCbzw"
	body := []byte(`{"Status":"Accepted","Errors":[],"Event":"Processed","ConfirmationId":"c1","EntryId":"e1","SequenceNumber":"1","EventType":"order.accepted"}`)
	now := time.Unix(1_800_000_000, 0)
	h := Sign(secret, now, body)
	if err := VerifySignature(h, body, []string{secret}, now, 5*time.Minute); err != nil {
		t.Fatalf("valid: %v", err)
	}
	if err := VerifySignature(strings.ToLower(h), body, []string{"other-secret-xxxxxxxxxxxxxxxxxxxxxxxx", secret}, now, 5*time.Minute); err != nil {
		t.Fatalf("lowercase hex / second secret: %v", err)
	}
	// During a rotation the header carries two v1 values; either verifies.
	other := Sign("another-secret-aaaaaaaaaaaaaaaaaaaaaaaaaaaaa", now, body)
	rot := other + "," + strings.Split(h, ",")[1]
	if err := VerifySignature(rot, body, []string{secret}, now, 5*time.Minute); err != nil {
		t.Fatalf("rotation: %v", err)
	}
	for name, c := range map[string]struct {
		h    string
		body []byte
		s    string
		at   time.Time
	}{
		"wrong secret": {h, body, "wrong-secret-cccccccccccccccccccccccccccc", now},
		"tampered":     {h, append([]byte(" "), body...), secret, now},
		"replayed":     {h, body, secret, now.Add(6 * time.Minute)},
		"no v1":        {strings.Split(h, ",")[0], body, secret, now},
		"empty":        {"", body, secret, now},
		"re-padded":    {h, body, secret + "=", now},
	} {
		if err := VerifySignature(c.h, c.body, []string{c.s}, c.at, 5*time.Minute); !errors.Is(err, ErrBadSignature) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	ev, err := ParseEvent(body)
	if err != nil || ev.ConfirmationID != "c1" || ev.EventType != "order.accepted" {
		t.Fatalf("parse: %v %+v", err, ev)
	}
}

func TestChooseSubscription(t *testing.T) {
	cb := "https://holocron.example/api/v1/plugins/whcc/events"
	have := func(id string) bool { return id == "S_ok" || id == "S_v1" || id == "S_events" || id == "S_star" }
	subs := []Subscription{
		{ID: "S_other", Destination: Destination{CallbackURI: "https://elsewhere/x", Version: 2}, EventTypes: EventTypes},
		{ID: "S_v1", Destination: Destination{CallbackURI: cb, Version: 1}, EventTypes: []string{"*"}},
		{ID: "S_events", Destination: Destination{CallbackURI: cb, Version: 2}, EventTypes: []string{"order.shipped"}},
		{ID: "S_nosecret", Destination: Destination{CallbackURI: cb, Version: 2}, EventTypes: EventTypes},
	}
	if s, why := ChooseSubscription(subs, cb, have); s != nil || len(why) != 3 {
		t.Fatalf("nothing fits: %v %v", s, why)
	}
	subs = append(subs, Subscription{ID: "S_star", Destination: Destination{CallbackURI: cb, Version: 2}, EventTypes: []string{"*"}})
	if s, _ := ChooseSubscription(subs, cb, have); s == nil || s.ID != "S_star" {
		t.Fatalf("reuse: %v", s)
	}
}

func TestEnsureSubscriptionListsFirstReusesOrCreatesAndNeverDeletes(t *testing.T) {
	cb := "https://holocron.example/api/v1/plugins/whcc/events"
	var created bool
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET":
			if created {
				w.Write([]byte(`{"items":[{"id":"SUB_new","destination":{"type":"webhook","callbackUri":"` + cb + `","version":2},"eventTypes":["order.accepted","order.rejected","order.shipped","order.cancelled"],"status":"active"}]}`))
				return
			}
			w.Write([]byte(`{"items":[{"id":"SUB_old","destination":{"type":"webhook","callbackUri":"` + cb + `","version":2},"eventTypes":["order.shipped"],"status":"active"}]}`))
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/event-subscriptions"):
			created = true
			w.WriteHeader(201)
			w.Write([]byte(`{"id":"SUB_new","destination":{"type":"webhook","callbackUri":"` + cb + `","version":2},"signingSecret":"provided","status":"disabled"}`))
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/enable"):
			w.Write([]byte(`{"id":"SUB_new","status":"active"}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	c, _ := clientFor(t, f, staticKey(fakeKey))
	secret := strings.Repeat("s", 40)
	res, err := c.EnsureSubscription(context.Background(), cb, "Holocron", secret, "k1", func(string) bool { return false })
	if err != nil || !res.Created || res.Subscription.ID != "SUB_new" || res.Subscription.SigningSecret != "" {
		t.Fatalf("create: %v %+v", err, res)
	}
	if f.calls[0].Method != "GET" {
		t.Fatal("must list before creating")
	}
	var body CreateSubscriptionRequest
	json.Unmarshal(f.bodies[1], &body)
	if body.SigningSecret != secret || body.Destination.Version != 2 || len(body.EventTypes) != 4 || f.calls[1].Header.Get("Idempotency-Key") != "k1" {
		t.Fatalf("create body: %+v", body)
	}
	// Second run: the new one fits and its secret is known → reused, nothing created.
	n := f.count()
	res, err = c.EnsureSubscription(context.Background(), cb, "Holocron", secret, "k2", func(id string) bool { return id == "SUB_new" })
	if err != nil || res.Created || res.Subscription.ID != "SUB_new" || f.count() != n+1 {
		t.Fatalf("reuse: %v %+v (%d calls)", err, res, f.count()-n)
	}
	for _, r := range f.calls {
		if r.Method == "DELETE" {
			t.Fatal("EnsureSubscription must never delete")
		}
	}
}
