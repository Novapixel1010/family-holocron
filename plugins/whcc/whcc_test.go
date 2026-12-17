package whcc_test

// End-to-end tests of the plugin through Holocron's HTTP server. WHCC itself is a
// local httptest server (whccapi.NewLocalForTesting refuses any real host), so the
// order-placement guard, idempotent retries, events and editor handoff can be
// exercised deterministically. The real WHCC test host is exercised by
// bin/whcc-quickstart.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/novapixel1010/family-holocron/internal/profile"
	"github.com/novapixel1010/family-holocron/plugin"
	"github.com/novapixel1010/family-holocron/plugins/whcc"
	"github.com/novapixel1010/family-holocron/plugins/whcc/whccapi"
	"github.com/novapixel1010/family-holocron/server"
	"github.com/novapixel1010/family-holocron/store"
	"github.com/novapixel1010/family-holocron/store/db/sqlite"
)

const (
	webhookSecret = "test-signing-secret-0123456789-abcdefghij"
	publicURL     = "https://holocron.example"
)

// ---- a local stand-in for WHCC ----

type fakeWHCC struct {
	*httptest.Server
	mu          sync.Mutex
	calls       []string // "METHOD /path"
	submitKeys  []string
	submitFails int    // answer the next N submits with 502
	editRedir   string // last complete redirect URL sent to edit-link
	key         string
}

func (f *fakeWHCC) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func newFakeWHCC(t *testing.T) *fakeWHCC {
	f := &fakeWHCC{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.calls = append(f.calls, r.Method+" "+strings.TrimPrefix(r.URL.Path, "/api"))
		f.key = r.Header.Get("Authorization")
		f.mu.Unlock()
		base := f.URL + "/api"
		w.Header().Set("Content-Type", "application/json")
		p := strings.TrimPrefix(r.URL.Path, "/api")
		switch {
		case r.Method == "GET" && p == "/v1/catalog/products":
			fmt.Fprintf(w, `{"products":[{"ref":"album","name":"Album","completion":"editor","actions":{"detail":{"url":"%s/v1/catalog/products/album","method":"GET"}}}],"totalCount":1}`, base)
		case r.Method == "GET" && p == "/v1/catalog/products/album":
			fmt.Fprintf(w, `{"ref":"album","name":"Album","completion":"editor","configuration":{"fields":[
				{"field":"size","required":true,"kind":"enum","values":[
					{"id":"10x10","enabled":true,"width":10,"height":10},{"id":"14x11","enabled":true,"width":14,"height":11},
					{"id":"11x14","enabled":true,"width":11,"height":14},{"id":"12x12","enabled":true,"width":12,"height":12},
					{"id":"12x9","enabled":true,"width":12,"height":9},{"id":"9x12","enabled":true,"width":9,"height":12}]},
				{"field":"cover_material","required":false,"kind":"enum","values":[{"id":"linen_navy","name":"navy linen","enabled":true}],"default":"linen_navy"}]},
				"actions":{"resolveConfiguration":{"url":"%[1]s/v1/catalog/products/album/explorer","method":"POST"},
				"create":{"url":"%[1]s/v1/commerce/configured-products","method":"POST"}}}`, base)
		case r.Method == "POST" && p == "/v1/catalog/products/album/explorer":
			var in whccapi.ExplorerRequest
			json.Unmarshal(body, &in)
			sel, _ := json.Marshal(in.Selections)
			fmt.Fprintf(w, `{"status":{"state":"action_needed","message":"finish in editor"},"canCreate":true,"invalid":{},
				"price":{"unit":{"value":"98.00"},"total":{"value":"98.00"},"excludes":["shipping","tax"]},
				"createItem":{"productId":"album","selections":%s,"images":[]}}`, sel)
		case r.Method == "POST" && p == "/v1/commerce/configured-products":
			w.WriteHeader(202)
			fmt.Fprintf(w, `{"items":[{"configuredProductId":"CF_album1","status":"processing",
				"selectionsSummary":[{"name":"size","description":"10×10"},{"name":"Paper","description":"photo lustre paper"}],
				"unitPrice":{"value":"98.00","code":"USD"},"links":{"proof":"https://share-stage.example/e/CF_album1/x"}}],"actions":{"poll":{"url":"%s/v1/commerce/configured-products?ids=CF_album1","method":"GET"}}}`, base)
		case r.Method == "GET" && p == "/v1/commerce/configured-products":
			w.Write([]byte(`{"items":[{"configuredProductId":"CF_album1","status":"failed","validationSummary":[{"id":1050,"level":"error","message":"5 spreads are empty"}]}]}`))
		case r.Method == "POST" && p == "/v1/commerce/configured-products/CF_album1/edit-link":
			var in whccapi.EditLinkRequest
			json.Unmarshal(body, &in)
			f.mu.Lock()
			f.editRedir = in.Redirects.Complete.URL
			f.mu.Unlock()
			w.Write([]byte(`{"actions":{"edit":{"url":"https://editor-stage.example/editor/CF_album1?token=EDITOR-SESSION","method":"GET"}}}`))
		case r.Method == "POST" && p == "/v1/commerce/submissions/calculate":
			if !strings.Contains(string(body), `"shipping"`) { // as the test host answers
				w.WriteHeader(400)
				w.Write([]byte(`{"title":"Your request parameters didn't validate.","invalidParams":[{"name":"shipping","reason":"'shipping' is required"}]}`))
				return
			}
			if r.Header.Get("Idempotency-Key") != "" {
				w.WriteHeader(400)
				w.Write([]byte(`{"title":"Bad Request","code":"submission.idempotency_key_not_applicable"}`))
				return
			}
			w.Write([]byte(`{"items":[{"configuredProductId":"CF_album1","quantity":1,"isValidForOrder":true,"primaryDisplayName":"10×10 Album","unitPrice":{"value":"112.50","code":"USD"}}],
				"totalPrice":{"value":"120.00","code":"USD"},"validation":{"isValidForSubmit":true},
				"shippingType":"dropship","shippingPriority":"dropship_lowest_cost",
				"options":{"shipping":[{"id":"dropship_lowest_cost","priority":"dropship_lowest_cost","label":"Economy","price":{"value":"9.95","code":"USD"}}]}}`))
		case r.Method == "POST" && p == "/v1/commerce/submissions":
			f.mu.Lock()
			f.submitKeys = append(f.submitKeys, r.Header.Get("Idempotency-Key"))
			fail := f.submitFails > 0
			if fail {
				f.submitFails--
			}
			f.mu.Unlock()
			if fail {
				w.WriteHeader(502)
				return
			}
			w.WriteHeader(202)
			fmt.Fprintf(w, `{"id":"SUBM_1","status":"submitting","actions":{"detail":{"url":"%s/v1/commerce/submissions/SUBM_1","method":"GET"}}}`, base)
		case r.Method == "GET" && p == "/v1/commerce/submissions/SUBM_1":
			w.Write([]byte(`{"id":"SUBM_1","status":"placed","orders":[{"confirmationId":"CONF-1","status":"order_placed"}]}`))
		case r.Method == "GET" && p == "/v1/fulfillment/event-subscriptions":
			w.Write([]byte(`{"items":[]}`))
		default:
			w.WriteHeader(404)
			fmt.Fprintf(w, `{"title":"no fake for %s %s"}`, r.Method, p)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

// ---- Holocron ----

type env struct {
	t    *testing.T
	ts   *httptest.Server
	db   *sqlite.DB
	fake *fakeWHCC
}

func start(t *testing.T, withKey bool) *env {
	t.Helper()
	return startWith(t, withKey, publicURL)
}

// startWith starts Holocron with WHCC_PUBLIC_BASE_URL set to envURL ("" = unset).
func startWith(t *testing.T, withKey bool, envURL string) *env {
	t.Helper()
	t.Setenv(whcc.EnvPublicURL, envURL)
	t.Setenv(whcc.EnvWebhookSecret, webhookSecret)
	dir := t.TempDir()
	p, err := profile.Load([]string{"--data", filepath.Join(dir, "data"), "--media", filepath.Join(dir, "media")})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Prepare(); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(context.Background(), p.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	fake := newFakeWHCC(t)
	key := func() (string, error) { return "sk_test_local_fake", nil }
	if !withKey {
		key = func() (string, error) { return "", whccapi.ErrMissingKey }
	}
	reg := plugin.NewRegistry()
	reg.Register(whcc.NewWithClient(func(c whcc.Config) *whccapi.Client {
		cl, err := whccapi.NewLocalForTesting(fake.URL+"/api", key, whccapi.NewNotes(c.NotesFile))
		if err != nil {
			t.Fatal(err)
		}
		return cl
	}))
	srv, err := server.New(context.Background(), server.Options{Profile: p, Store: store.New(db), Plugins: reg,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), SchemaVersion: sqlite.LatestSchemaVersion, Prepare: sqlite.PrepareRestoreSource})
	if err != nil {
		t.Fatal(err)
	}
	srv.Auth.BcryptCost = bcrypt.MinCost
	e := &env{t: t, ts: httptest.NewServer(srv.Handler), db: db, fake: fake}
	t.Cleanup(func() { e.ts.Close(); db.Close() })
	return e
}

type client struct {
	e *env
	c *http.Client
}

func (e *env) anon() *client {
	jar, _ := cookiejar.New(nil)
	return &client{e: e, c: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (e *env) login(user, pass string) *client {
	c := e.anon()
	c.must("POST", "/api/v1/auth/signin", map[string]string{"username": user, "password": pass}, nil, 200)
	return c
}

func (c *client) do(method, path string, body, out any) (int, []byte) {
	c.e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.e.ts.URL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.c.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if out != nil && len(b) > 0 {
		json.Unmarshal(b, out)
	}
	return resp.StatusCode, b
}

func (c *client) must(method, path string, body, out any, want int) {
	c.e.t.Helper()
	if code, b := c.do(method, path, body, out); code != want {
		c.e.t.Fatalf("%s %s: %d, want %d: %s", method, path, code, want, b)
	}
}

func errCode(b []byte) string {
	var e struct {
		Error struct{ Code string } `json:"error"`
	}
	json.Unmarshal(b, &e)
	return e.Error.Code
}

type album struct {
	ID                  int64  `json:"id"`
	Size                string `json:"size"`
	SizeLabel           string `json:"sizeLabel"`
	ConfiguredProductID string `json:"configuredProductId"`
	EditorState         string `json:"editorState"`
}

type order struct {
	ID               int64  `json:"id"`
	State            string `json:"state"`
	IdempotencyKey   string `json:"idempotencyKey"`
	SubmissionID     string `json:"submissionId"`
	SubmissionStatus string `json:"submissionStatus"`
	LastEvent        string `json:"lastEvent"`
	Error            string `json:"error"`
	Validation       struct {
		IsValidForSubmit bool     `json:"isValidForSubmit"`
		Issues           []string `json:"issues"`
	} `json:"validation"`
	CatalogSnapshot struct {
		WhccSizeID string `json:"whccSizeId"`
		SizeLabel  string `json:"sizeLabel"`
	} `json:"catalogSnapshot"`
}

func setup(t *testing.T, e *env) (admin *client, ids map[string]int64) {
	admin = e.anon()
	admin.must("POST", "/api/v1/auth/setup", map[string]string{"username": "root", "password": "correct-horse"}, nil, 201)
	admin.must("PUT", "/api/v1/plugins/whcc", map[string]bool{"enabled": true}, nil, 200)
	ids = map[string]int64{}
	for _, u := range []struct{ name, role string }{{"eddie", "editor"}, {"olive", "editor"}, {"vera", "viewer"}} {
		var out struct{ ID int64 }
		admin.must("POST", "/api/v1/users", map[string]string{"username": u.name, "password": u.name + "-pass-1", "role": u.role}, &out, 201)
		ids[u.name] = out.ID
	}
	return admin, ids
}

var addr = map[string]any{"name": "Agnes Hale", "addr1": "3005 Eagandale Place", "city": "Eagan", "state": "MN", "zip": "55121", "country": "US"}

// finishInEditor follows the editor handoff: get a link, then return the way the
// WHCC editor would (a browser GET to the complete URL, %EDITOR_ID% filled in).
func finishInEditor(t *testing.T, e *env, c *client, albumID int64) {
	var link struct{ URL, ConfiguredProductID string }
	c.must("POST", fmt.Sprintf("/api/v1/plugins/whcc/albums/%d/editor-link", albumID), nil, &link, 200)
	if !strings.HasPrefix(link.URL, "https://editor-stage.example/") || link.ConfiguredProductID != "CF_album1" {
		t.Fatalf("edit link: %+v", link)
	}
	e.fake.mu.Lock()
	complete := strings.ReplaceAll(e.fake.editRedir, "%EDITOR_ID%", "CF_album1")
	e.fake.mu.Unlock()
	if !strings.HasPrefix(complete, publicURL+"/api/v1/plugins/whcc/editor-return?") {
		t.Fatalf("complete redirect: %s", complete)
	}
	code, _ := e.anon().do("GET", strings.TrimPrefix(complete, publicURL), nil, nil)
	if code != http.StatusSeeOther {
		t.Fatalf("editor return: %d", code)
	}
}

func TestRestrictedUsersEditButCannotPlaceOrders(t *testing.T) {
	e := start(t, true)
	admin, ids := setup(t, e)
	eddie, olive, vera := e.login("eddie", "eddie-pass-1"), e.login("olive", "olive-pass-1"), e.login("vera", "vera-pass-1")

	// Only admins manage the restriction.
	eddie.must("PUT", fmt.Sprintf("/api/v1/plugins/whcc/restrictions/%d", ids["eddie"]), map[string]bool{"canPlaceOrder": true}, nil, 403)
	admin.must("PUT", fmt.Sprintf("/api/v1/plugins/whcc/restrictions/%d", ids["eddie"]), map[string]bool{"canPlaceOrder": false}, nil, 200)
	var rows []struct {
		User          struct{ Username string }
		CanPlaceOrder bool
		Restricted    bool
		CanEdit       bool
	}
	admin.must("GET", "/api/v1/plugins/whcc/restrictions", nil, &rows, 200)
	got := map[string][3]bool{}
	for _, r := range rows {
		got[r.User.Username] = [3]bool{r.CanPlaceOrder, r.Restricted, r.CanEdit}
	}
	if got["eddie"] != [3]bool{false, true, true} || got["olive"] != [3]bool{true, false, true} || got["vera"] != [3]bool{false, false, false} {
		t.Fatalf("restrictions: %+v", got)
	}

	// The restricted editor still views and edits albums, designs, and prepares orders.
	var st struct{ Permission whcc.Permission }
	eddie.must("GET", "/api/v1/plugins/whcc/status", nil, &st, 200)
	if st.Permission.CanPlaceOrder || !st.Permission.CanEdit || !strings.Contains(st.Permission.Reason, "view and edit albums") {
		t.Fatalf("eddie's permission: %+v", st.Permission)
	}
	var a album
	eddie.must("POST", "/api/v1/plugins/whcc/albums", map[string]any{"title": "Hale family 1950s", "size": "11x14_h",
		"coverTemplate": "11x14 H - Cover A.psd", "options": map[string]string{"cover_material": "linen_navy"}}, &a, 201)
	if a.SizeLabel != "11x14 H" {
		t.Fatalf("album: %+v", a)
	}
	eddie.must("PUT", fmt.Sprintf("/api/v1/plugins/whcc/albums/%d", a.ID), map[string]any{"title": "Hale family, 1950s", "size": "11x14_h",
		"coverTemplate": "11x14 H - Cover AA.psd"}, &a, 200)
	finishInEditor(t, e, eddie, a.ID)
	eddie.must("GET", fmt.Sprintf("/api/v1/plugins/whcc/albums/%d", a.ID), nil, &a, 200)
	if a.EditorState != "finished" || a.ConfiguredProductID != "CF_album1" {
		t.Fatalf("after the editor: %+v", a)
	}
	var o order
	eddie.must("POST", fmt.Sprintf("/api/v1/plugins/whcc/albums/%d/orders", a.ID), map[string]any{"quantity": 1, "recipient": addr,
		"shippingPriority": "dropship_lowest_cost"}, &o, 201)
	eddie.must("POST", fmt.Sprintf("/api/v1/plugins/whcc/orders/%d/prepare", o.ID), nil, &o, 200)
	if o.State != "prepared" || !o.Validation.IsValidForSubmit || o.CatalogSnapshot.WhccSizeID != "14x11" {
		t.Fatalf("prepared: %+v", o)
	}

	// ...but can't place it, by any route, and WHCC is never asked.
	submit := fmt.Sprintf("/api/v1/plugins/whcc/orders/%d/submit", o.ID)
	for _, c := range []*client{eddie, vera} {
		code, b := c.do("POST", submit, map[string]bool{"confirm": true}, nil)
		if code != 403 {
			t.Fatalf("restricted submit: %d %s", code, b)
		}
	}
	if code, b := eddie.do("POST", submit, map[string]bool{"confirm": true}, nil); errCode(b) != "order_placement_restricted" || code != 403 {
		t.Fatalf("eddie: %d %s", code, b)
	}
	if code, _ := e.anon().do("POST", submit, map[string]bool{"confirm": true}, nil); code != 401 {
		t.Fatalf("anonymous submit: %d", code)
	}
	if n := e.fake.count("POST /v1/commerce/submissions"); n != e.fake.count("POST /v1/commerce/submissions/calculate") {
		t.Fatal("a refused submit reached WHCC")
	}

	// Viewers can look but not edit.
	vera.must("GET", "/api/v1/plugins/whcc/albums", nil, nil, 200)
	vera.must("POST", "/api/v1/plugins/whcc/albums", map[string]any{"title": "x", "size": "10x10"}, nil, 403)

	// An allowed editor places it: confirmation required, the key is saved first and
	// reused on retry after a lost answer, and the submission is read once it settles.
	code, b := olive.do("POST", submit, map[string]bool{"confirm": false}, nil)
	if code != 400 || errCode(b) != "confirmation_required" {
		t.Fatalf("unconfirmed: %d %s", code, b)
	}
	e.fake.mu.Lock()
	e.fake.submitFails = 1
	e.fake.mu.Unlock()
	code, b = olive.do("POST", submit, map[string]bool{"confirm": true}, nil)
	if code != 502 || !strings.Contains(string(b), "Idempotency-Key is reused") {
		t.Fatalf("lost answer: %d %s", code, b)
	}
	var mid []order
	olive.must("GET", fmt.Sprintf("/api/v1/plugins/whcc/albums/%d/orders", a.ID), nil, &mid, 200)
	if mid[0].State != "prepared" || mid[0].IdempotencyKey == "" {
		t.Fatalf("after a lost answer the order stays prepared with its key: %+v", mid[0])
	}
	olive.must("POST", submit, map[string]bool{"confirm": true}, &o, 200)
	if o.State != "submitted" || o.SubmissionID != "SUBM_1" {
		t.Fatalf("submitted: %+v", o)
	}
	e.fake.mu.Lock()
	keys := append([]string{}, e.fake.submitKeys...)
	e.fake.mu.Unlock()
	if len(keys) != 2 || keys[0] != keys[1] || keys[0] != mid[0].IdempotencyKey {
		t.Fatalf("idempotency keys: %v", keys)
	}
	code, b = olive.do("POST", submit, map[string]bool{"confirm": true}, nil)
	if code != 409 {
		t.Fatalf("second place: %d %s", code, b)
	}
	deadline := time.Now().Add(10 * time.Second)
	for o.SubmissionStatus != "placed" && time.Now().Before(deadline) {
		time.Sleep(300 * time.Millisecond)
		var list []order
		olive.must("GET", fmt.Sprintf("/api/v1/plugins/whcc/albums/%d/orders", a.ID), nil, &list, 200)
		o = list[0]
	}
	if o.SubmissionStatus != "placed" {
		t.Fatalf("not reconciled: %+v", o)
	}

	// Events: verified, deduplicated, matched to the order.
	ev := []byte(`{"Status":"Accepted","Errors":[],"Event":"Processed","ConfirmationId":"CONF-1","EntryId":"E1","SequenceNumber":"1","EventType":"order.accepted"}`)
	post := func(body []byte, sig string) (int, []byte) {
		req, _ := http.NewRequest("POST", e.ts.URL+"/api/v1/plugins/whcc/events", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("WHCC-Signature", sig)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		rb, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, rb
	}
	if code, b := post(ev, whccapi.Sign("not-the-secret-xxxxxxxxxxxxxxxxxxxxxxxxx", time.Now(), ev)); code != 401 {
		t.Fatalf("bad signature: %d %s", code, b)
	}
	if code, b := post(ev, whccapi.Sign(webhookSecret, time.Now(), ev)); code != 200 || !strings.Contains(string(b), `"matched":true`) || !strings.Contains(string(b), `"duplicate":false`) {
		t.Fatalf("event: %d %s", code, b)
	}
	if code, b := post(ev, whccapi.Sign(webhookSecret, time.Now(), ev)); code != 200 || !strings.Contains(string(b), `"duplicate":true`) {
		t.Fatalf("duplicate: %d %s", code, b)
	}
	var list []order
	olive.must("GET", fmt.Sprintf("/api/v1/plugins/whcc/albums/%d/orders", a.ID), nil, &list, 200)
	if list[0].LastEvent != "order.accepted" {
		t.Fatalf("last event: %+v", list[0])
	}
	rej := []byte(`{"Status":"Rejected","Errors":[{"ErrorCode":"400.01","Error":"bad image"}],"Event":"Processed","ConfirmationId":"CONF-1","EntryId":"E1","SequenceNumber":"1","EventType":"order.rejected"}`)
	post(rej, whccapi.Sign(webhookSecret, time.Now(), rej))
	olive.must("GET", fmt.Sprintf("/api/v1/plugins/whcc/albums/%d/orders", a.ID), nil, &list, 200)
	if list[0].State != "failed" || list[0].LastEvent != "order.rejected" {
		t.Fatalf("rejected: %+v", list[0])
	}

	// Albums with a submitted order are kept... and the API key never reached Holocron's own responses.
	olive.must("DELETE", fmt.Sprintf("/api/v1/plugins/whcc/albums/%d", a.ID), nil, nil, 409)
	// ...and can't be started over at WHCC either.
	if code, b := olive.do("POST", fmt.Sprintf("/api/v1/plugins/whcc/albums/%d/start-over", a.ID), map[string]bool{"confirm": true}, nil); code != 409 {
		t.Fatalf("start over after an order was sent: %d %s", code, b)
	}
	// It can be archived instead: hidden from the list, read-only, kept with its orders.
	albumPath := fmt.Sprintf("/api/v1/plugins/whcc/albums/%d", a.ID)
	e.login("vera", "vera-pass-1").must("POST", albumPath+"/archive", nil, nil, 403)
	var arch struct{ ArchivedAt *string }
	olive.must("POST", albumPath+"/archive", nil, &arch, 200)
	if arch.ArchivedAt == nil {
		t.Fatal("not archived")
	}
	var active, archived []album
	olive.must("GET", "/api/v1/plugins/whcc/albums", nil, &active, 200)
	olive.must("GET", "/api/v1/plugins/whcc/albums?archived=true", nil, &archived, 200)
	if len(active) != 0 || len(archived) != 1 || archived[0].ID != a.ID {
		t.Fatalf("lists: active %d archived %d", len(active), len(archived))
	}
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"PUT", albumPath, map[string]any{"title": "Wedding", "size": "10x10"}}, {"POST", albumPath + "/editor-link", nil},
		{"POST", albumPath + "/start-over", map[string]bool{"confirm": true}}, {"POST", albumPath + "/orders", map[string]any{"recipient": addr}},
		{"POST", fmt.Sprintf("/api/v1/plugins/whcc/orders/%d/prepare", list[0].ID), nil},
	} {
		if code, b := olive.do(c.method, c.path, c.body, nil); code != 409 {
			t.Fatalf("%s %s on an archived album: %d %s", c.method, c.path, code, b)
		}
	}
	olive.must("GET", albumPath+"/orders", nil, &list, 200) // still readable
	olive.must("POST", albumPath+"/unarchive", nil, &arch, 200)
	if arch.ArchivedAt != nil {
		t.Fatal("still archived")
	}
	olive.must("GET", "/api/v1/plugins/whcc/albums", nil, &active, 200)
	if len(active) != 1 {
		t.Fatal("unarchived album missing from the list")
	}
	_, statusBody := admin.do("GET", "/api/v1/plugins/whcc/status", nil, nil)
	if strings.Contains(string(statusBody), "sk_test_local_fake") || strings.Contains(string(statusBody), webhookSecret) {
		t.Fatal("status leaks a secret")
	}
	var audit struct {
		Items []struct{ EntityType, Summary string }
	}
	admin.must("GET", "/api/v1/audit?entityType=whcc_permission", nil, &audit, 200)
	if len(audit.Items) != 1 || !strings.Contains(audit.Items[0].Summary, "Restricted from placing WHCC orders") {
		t.Fatalf("audit: %+v", audit.Items)
	}
}

func TestEditorReturnAndPrepareStates(t *testing.T) {
	e := start(t, true)
	admin, _ := setup(t, e)
	var a album
	admin.must("POST", "/api/v1/plugins/whcc/albums", map[string]any{"title": "Wedding", "size": "10x10"}, &a, 201)
	// Validation.
	for _, bad := range []map[string]any{
		{"title": "", "size": "10x10"}, {"title": "x", "size": "8x8"}, {"title": "x", "size": "10x10", "coverTemplate": "cover.png"},
		{"title": "x", "size": "10x10", "options": map[string]any{"size": "12x12"}},
	} {
		if code, b := admin.do("POST", "/api/v1/plugins/whcc/albums", bad, nil); code != 422 {
			t.Fatalf("%v: %d %s", bad, code, b)
		}
	}
	// A draft for an album that hasn't been designed stays a draft, with reasons.
	var o order
	admin.must("POST", fmt.Sprintf("/api/v1/plugins/whcc/albums/%d/orders", a.ID), map[string]any{"recipient": map[string]string{"name": "A"}}, &o, 201)
	admin.must("POST", fmt.Sprintf("/api/v1/plugins/whcc/orders/%d/prepare", o.ID), nil, &o, 200)
	if o.State != "draft" || o.Validation.IsValidForSubmit || !strings.Contains(strings.Join(o.Validation.Issues, " "), "Open the album in WHCC's editor") {
		t.Fatalf("undesigned: %+v", o)
	}
	code, b := admin.do("POST", fmt.Sprintf("/api/v1/plugins/whcc/orders/%d/submit", o.ID), map[string]bool{"confirm": true}, nil)
	if code != 409 {
		t.Fatalf("submitting a draft: %d %s", code, b)
	}
	// Opened but not finished: a bad or replayed return token is refused.
	var link struct{ URL string }
	admin.must("POST", fmt.Sprintf("/api/v1/plugins/whcc/albums/%d/editor-link", a.ID), nil, &link, 200)
	e.fake.mu.Lock()
	complete := strings.ReplaceAll(e.fake.editRedir, "%EDITOR_ID%", "CF_album1")
	e.fake.mu.Unlock()
	u, _ := url.Parse(complete)
	q := u.Query()
	q.Set("t", "forged")
	code, _ = e.anon().do("GET", u.Path+"?"+q.Encode(), nil, nil)
	if code != 303 {
		t.Fatalf("forged return: %d", code)
	}
	admin.must("GET", fmt.Sprintf("/api/v1/plugins/whcc/albums/%d", a.ID), nil, &a, 200)
	if a.EditorState != "in_editor" {
		t.Fatalf("forged token finished the album: %+v", a)
	}
	admin.must("POST", fmt.Sprintf("/api/v1/plugins/whcc/orders/%d/prepare", o.ID), nil, &o, 200)
	if o.State != "draft" || !strings.Contains(strings.Join(o.Validation.Issues, " "), "Finish the design") {
		t.Fatalf("unfinished: %+v", o)
	}
	path := strings.TrimPrefix(complete, publicURL)
	e.anon().do("GET", path, nil, nil)
	admin.must("GET", fmt.Sprintf("/api/v1/plugins/whcc/albums/%d", a.ID), nil, &a, 200)
	if a.EditorState != "finished" {
		t.Fatalf("return not accepted: %+v", a)
	}
	// The token is single-use: going back in issues a new one and un-finishes the album.
	admin.must("POST", fmt.Sprintf("/api/v1/plugins/whcc/albums/%d/editor-link", a.ID), nil, &link, 200)
	e.anon().do("GET", path, nil, nil) // the old return again
	admin.must("GET", fmt.Sprintf("/api/v1/plugins/whcc/albums/%d", a.ID), nil, &a, 200)
	if a.EditorState != "in_editor" {
		t.Fatalf("replayed return accepted: %+v", a)
	}
	// The album was created at WHCC once, however often it was opened.
	if n := e.fake.count("POST /v1/commerce/configured-products"); n != 3 { // 1 create + 2 edit-links share the prefix
		t.Fatalf("configured-products calls: %d", n)
	}
	if e.fake.count("POST /v1/commerce/configured-products/CF_album1/edit-link") != 2 {
		t.Fatal("edit links")
	}
	// The size can't change once WHCC has the album.
	code, b = admin.do("PUT", fmt.Sprintf("/api/v1/plugins/whcc/albums/%d", a.ID), map[string]any{"title": "Wedding", "size": "12x12"}, nil)
	if code != 422 {
		t.Fatalf("size change: %d %s", code, b)
	}
	// WHCC can't take more photos for an existing album, so changing them is refused
	// rather than silently never reaching the editor.
	code, b = admin.do("PUT", fmt.Sprintf("/api/v1/plugins/whcc/albums/%d", a.ID), map[string]any{"title": "Wedding", "size": "10x10", "photoMediaIds": []int64{999}}, nil)
	if code != 422 || !strings.Contains(string(b), "photoMediaIds") {
		t.Fatalf("photo change: %d %s", code, b)
	}
	admin.must("PUT", fmt.Sprintf("/api/v1/plugins/whcc/albums/%d", a.ID), map[string]any{"title": "Wedding day", "size": "10x10"}, nil, 200)

	// What WHCC reports about the album, for anyone signed in.
	var det struct {
		Status       string
		Selections   []struct{ Name, Value string }
		Issues       []struct{ Level, Message string }
		UnitPrice    struct{ Value json.Number }
		CreatedPrice struct{ Value json.Number }
		ProductName  string
		ProofURL     string
	}
	e.login("vera", "vera-pass-1").must("GET", fmt.Sprintf("/api/v1/plugins/whcc/albums/%d/whcc-details", a.ID), nil, &det, 200)
	if det.Status != "failed" || len(det.Selections) != 2 || det.Selections[0].Name != "Size" || det.Selections[1].Value != "photo lustre paper" ||
		len(det.Issues) != 1 || det.UnitPrice.Value.String() != "112.50" || det.CreatedPrice.Value.String() != "98.00" || det.ProductName != "10×10 Album" || det.ProofURL != "https://share-stage.example/e/CF_album1/x" {
		t.Fatalf("details: %+v", det)
	}

	// Starting over: confirmation needed, viewers refused; then the album is
	// unlinked from WHCC, orders go back to draft, and size and photos are editable.
	start := fmt.Sprintf("/api/v1/plugins/whcc/albums/%d/start-over", a.ID)
	if code, _ := admin.do("POST", start, map[string]bool{"confirm": false}, nil); code != 400 {
		t.Fatalf("unconfirmed start over: %d", code)
	}
	e.login("vera", "vera-pass-1").must("POST", start, map[string]bool{"confirm": true}, nil, 403)
	admin.must("POST", start, map[string]bool{"confirm": true}, &a, 200)
	if a.ConfiguredProductID != "" || a.EditorState != "not_started" {
		t.Fatalf("after start over: %+v", a)
	}
	var orders []order
	admin.must("GET", fmt.Sprintf("/api/v1/plugins/whcc/albums/%d/orders", a.ID), nil, &orders, 200)
	if orders[0].State != "draft" || !strings.Contains(strings.Join(orders[0].Validation.Issues, " "), "started over") {
		t.Fatalf("order after start over: %+v", orders[0])
	}
	admin.must("PUT", fmt.Sprintf("/api/v1/plugins/whcc/albums/%d", a.ID), map[string]any{"title": "Wedding day", "size": "12x12"}, &a, 200)
	if code, _ := admin.do("GET", fmt.Sprintf("/api/v1/plugins/whcc/albums/%d/whcc-details", a.ID), nil, nil); code != 409 {
		t.Fatalf("details for an album not at WHCC: %d", code)
	}
	if code, _ := admin.do("POST", start, map[string]bool{"confirm": true}, nil); code != 409 {
		t.Fatalf("start over twice: %d", code)
	}
}

func TestPublicAddressIsASettingUnlessTheEnvironmentSetsIt(t *testing.T) {
	e := startWith(t, true, "")
	admin, _ := setup(t, e)
	var a album
	admin.must("POST", "/api/v1/plugins/whcc/albums", map[string]any{"title": "Reunion", "size": "12x12"}, &a, 201)
	editor := fmt.Sprintf("/api/v1/plugins/whcc/albums/%d/editor-link", a.ID)
	if code, b := admin.do("POST", editor, nil, nil); code != 409 || errCode(b) != "public_url_required" {
		t.Fatalf("editor without an address: %d %s", code, b)
	}
	// Admins only, https only.
	e.login("eddie", "eddie-pass-1").must("PUT", "/api/v1/plugins/whcc/settings", map[string]string{"publicBaseUrl": "https://x.example"}, nil, 403)
	for _, bad := range []string{"http://family.example", "https://user:pw@family.example", "https://family.example/?a=1", "family.example"} {
		if code, _ := admin.do("PUT", "/api/v1/plugins/whcc/settings", map[string]string{"publicBaseUrl": bad}, nil); code != 422 {
			t.Fatalf("%q accepted: %d", bad, code)
		}
	}
	var s struct {
		PublicBaseURL    string
		PublicURLFromEnv bool
	}
	admin.must("PUT", "/api/v1/plugins/whcc/settings", map[string]string{"publicBaseUrl": " https://family.example/ "}, &s, 200)
	if s.PublicBaseURL != "https://family.example" || s.PublicURLFromEnv {
		t.Fatalf("settings: %+v", s)
	}
	admin.must("POST", editor, nil, nil, 200)
	e.fake.mu.Lock()
	redir := e.fake.editRedir
	e.fake.mu.Unlock()
	if !strings.HasPrefix(redir, "https://family.example/api/v1/plugins/whcc/editor-return?") {
		t.Fatalf("editor return uses the setting: %s", redir)
	}
	var st struct{ PublicBaseURL string }
	admin.must("GET", "/api/v1/plugins/whcc/status", nil, &st, 200)
	if st.PublicBaseURL != "https://family.example" {
		t.Fatalf("status: %+v", st)
	}
	admin.must("PUT", "/api/v1/plugins/whcc/settings", map[string]string{"publicBaseUrl": ""}, &s, 200)
	if code, _ := admin.do("POST", editor, nil, nil); code != 409 {
		t.Fatal("cleared address still used")
	}

	// The account name orders are placed on is a setting too, shown to everyone.
	var named struct {
		AccountName          string
		AccountNameIsDefault bool
		PublicBaseURL        string
	}
	admin.must("GET", "/api/v1/plugins/whcc/settings", nil, &named, 200)
	if named.AccountName != whcc.DefaultAccountName || !named.AccountNameIsDefault {
		t.Fatalf("default account name: %+v", named)
	}
	admin.must("PUT", "/api/v1/plugins/whcc/settings", map[string]string{"publicBaseUrl": "https://family.example"}, nil, 200)
	admin.must("PUT", "/api/v1/plugins/whcc/settings", map[string]string{"accountName": "  Mom's   account "}, &named, 200)
	if named.AccountName != "Mom's account" || named.AccountNameIsDefault || named.PublicBaseURL != "https://family.example" {
		t.Fatalf("named (and the address kept): %+v", named)
	}
	var vs struct{ AccountName string }
	e.login("vera", "vera-pass-1").must("GET", "/api/v1/plugins/whcc/status", nil, &vs, 200)
	if vs.AccountName != "Mom's account" {
		t.Fatalf("viewer status: %+v", vs)
	}
	if code, _ := admin.do("PUT", "/api/v1/plugins/whcc/settings", map[string]string{"accountName": strings.Repeat("x", 61)}, nil); code != 422 {
		t.Fatal("long name accepted")
	}
	admin.must("PUT", "/api/v1/plugins/whcc/settings", map[string]string{"accountName": ""}, &named, 200)
	if !named.AccountNameIsDefault {
		t.Fatal("empty name should restore the default")
	}

	// With WHCC_PUBLIC_BASE_URL set, the environment wins and the setting is locked.
	e2 := start(t, true)
	admin2, _ := setup(t, e2)
	admin2.must("GET", "/api/v1/plugins/whcc/settings", nil, &s, 200)
	if s.PublicBaseURL != publicURL || !s.PublicURLFromEnv {
		t.Fatalf("env settings: %+v", s)
	}
	if code, b := admin2.do("PUT", "/api/v1/plugins/whcc/settings", map[string]string{"publicBaseUrl": "https://other.example"}, nil); code != 409 || errCode(b) != "set_by_environment" {
		t.Fatalf("env override: %d %s", code, b)
	}
	// ...while the account name can still be changed.
	admin2.must("PUT", "/api/v1/plugins/whcc/settings", map[string]string{"accountName": "Business account"}, &s, 200)
}

func TestMissingKeyStopsWithoutCallingWHCC(t *testing.T) {
	e := start(t, false)
	admin, _ := setup(t, e)
	var st struct {
		KeyConfigured bool
		KeyEnv        string
	}
	admin.must("GET", "/api/v1/plugins/whcc/status", nil, &st, 200)
	if st.KeyConfigured || st.KeyEnv != "WHCC_SANDBOX_API_KEY" {
		t.Fatalf("status: %+v", st)
	}
	code, b := admin.do("GET", "/api/v1/plugins/whcc/catalog", nil, nil)
	if code != 503 || errCode(b) != "whcc_not_configured" {
		t.Fatalf("catalog: %d %s", code, b)
	}
	if len(e.fake.calls) != 0 {
		t.Fatalf("WHCC was called without a key: %v", e.fake.calls)
	}
	// Albums still work offline.
	admin.must("POST", "/api/v1/plugins/whcc/albums", map[string]any{"title": "Offline", "size": "9x12_v"}, nil, 201)
}
