package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/novapixel1010/family-holocron/plugins"
)

func TestAPIDocsServed(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	code, body, hdr := c.raw("/api/docs/index.html")
	if code != 200 || !strings.Contains(string(body), "swagger-ui") || !strings.Contains(hdr.Get("Content-Security-Policy"), "'unsafe-inline'") {
		t.Fatalf("swagger ui: %d %s %q", code, body[:min(len(body), 200)], hdr.Get("Content-Security-Policy"))
	}
	for _, p := range []string{"/api/docs/doc.json", "/api/openapi.json"} {
		code, body, hdr := c.raw(p)
		var spec struct {
			Swagger  string                    `json:"swagger"`
			BasePath string                    `json:"basePath"`
			Paths    map[string]map[string]any `json:"paths"`
			Security map[string]any            `json:"securityDefinitions"`
		}
		if code != 200 || json.Unmarshal(body, &spec) != nil || spec.Swagger != "2.0" || spec.BasePath != "/api" || spec.Security["BearerAuth"] == nil {
			t.Fatalf("%s: %d %s %s", p, code, hdr.Get("Content-Type"), body[:min(len(body), 300)])
		}
	}
	// The app's own CSP is unchanged elsewhere.
	if _, _, hdr := c.raw("/"); strings.Contains(hdr.Get("Content-Security-Policy"), "unsafe-inline' 'self'") || strings.Contains(hdr.Get("Content-Security-Policy"), "script-src") {
		t.Fatalf("app CSP loosened: %q", hdr.Get("Content-Security-Policy"))
	}
	resp, err := http.Get(e.ts.URL + "/api/docs/")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("/api/docs/: %v %v", err, resp.StatusCode)
	}
	resp.Body.Close()
}

// TestAPIDocsCoverEveryRoute fails when a route is added, removed or renamed
// without updating its swag annotations and running `make docs`.
func TestAPIDocsCoverEveryRoute(t *testing.T) {
	e := newEnvWith(t, plugins.All()...)
	_, body, _ := e.client().raw("/api/openapi.json")
	var spec struct {
		BasePath string `json:"basePath"`
		Paths    map[string]map[string]struct {
			Security []map[string]any `json:"security"`
			Tags     []string         `json:"tags"`
			Summary  string           `json:"summary"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(body, &spec); err != nil {
		t.Fatal(err)
	}
	documented := map[string]bool{}
	for path, ops := range spec.Paths {
		for method, op := range ops {
			documented[strings.ToUpper(method)+" "+spec.BasePath+path] = true
			if op.Summary == "" || len(op.Tags) == 0 {
				t.Errorf("%s %s: missing summary or tags", method, path)
			}
		}
	}
	registered := map[string]bool{}
	for _, r := range e.routes {
		if r == "GET /healthz" { // outside the /api base path; documented in docs/ARCHITECTURE.md
			continue
		}
		registered[r] = true
		if !documented[r] {
			t.Errorf("route %q has no OpenAPI annotation (add swag comments and run `make docs`)", r)
		}
	}
	for d := range documented {
		if !registered[d] {
			t.Errorf("documented operation %q is not a registered route (run `make docs`)", d)
		}
	}
	if len(registered) < 70 {
		t.Fatalf("only %d routes recorded", len(registered))
	}
	// Signed-in routes advertise the bearer token; public ones don't.
	public := map[string]bool{"POST /api/v1/auth/setup": true, "POST /api/v1/auth/signin": true, "POST /api/v1/auth/signout": true,
		"GET /api/v1/status": true, "GET /api/v1/identity-providers": true, "GET /api/v1/auth/oauth/callback": true,
		// WHCC Albums plugin: authorized by a signature or one-time token instead of a session.
		"POST /api/v1/plugins/whcc/events": true, "GET /api/v1/plugins/whcc/editor-return": true, "GET /api/v1/plugins/whcc/photo/{token}": true}
	for path, ops := range spec.Paths {
		for method, op := range ops {
			key := strings.ToUpper(method) + " " + spec.BasePath + path
			if (len(op.Security) > 0) == public[key] {
				t.Errorf("%s: security %v doesn't match its access level", key, op.Security)
			}
		}
	}
}
