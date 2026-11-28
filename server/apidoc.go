package server

// General API information for the generated OpenAPI (Swagger 2.0) spec.
// Handler annotations live next to each handler; run `make docs` (or
// `go generate ./server`) after changing them to regenerate server/apidocs.
//
//go:generate go tool swag init --dir ../ --generalInfo server/apidoc.go --output apidocs --outputTypes go,json --exclude ../web,../docs,../bin --parseInternal

//	@title						Family Holocron API
//	@version					1.0
//	@description				REST API of a self-hosted Family Holocron instance: people, relationships, events, media, research tasks, backups and more.
//	@description				Every route is versioned under /api/v1. Requests are authorized by the browser session cookie or by a personal access token created in Settings → Your account → Access Tokens.
//	@description				A token acts as its owner: the same role (viewer, editor or admin) and the same attribution in the activity log.
//	@description				Errors use one envelope: {"error":{"code":"…","message":"…","fields":{…}}}.
//	@license.name				Apache-2.0
//	@license.url				https://www.apache.org/licenses/LICENSE-2.0
//	@BasePath					/api
//	@accept						json
//	@produce					json
//	@securityDefinitions.apikey	BearerAuth
//	@in							header
//	@name						Authorization
//	@description				Personal access token. Enter "Bearer fh_pat_…" (including the word Bearer). Requests from a signed-in browser are also authorized by the session cookie.

import (
	"net/http"

	httpSwagger "github.com/swaggo/http-swagger/v2"
	"github.com/swaggo/swag"

	_ "github.com/novapixel1010/family-holocron/server/apidocs" // registers the generated spec
)

const (
	// APIDocsPath serves Swagger UI; the spec is at APIDocsPath+"doc.json".
	APIDocsPath = "/api/docs/"
	// OpenAPIPath serves the same spec at a stable, tool-friendly URL.
	OpenAPIPath = "/api/openapi.json"
)

// mountAPIDocs registers Swagger UI and the JSON spec on mux. They sit behind the
// same middleware as every other route and need no sign-in: the spec only
// describes the API, and every call made from Swagger UI is still authorized.
func mountAPIDocs(mux *http.ServeMux) {
	mux.Handle("GET "+APIDocsPath, httpSwagger.Handler(
		httpSwagger.URL(APIDocsPath+"doc.json"),
		httpSwagger.PersistAuthorization(true),
		httpSwagger.DocExpansion("none"),
	))
	mux.HandleFunc("GET "+OpenAPIPath, func(w http.ResponseWriter, r *http.Request) {
		doc, err := swag.ReadDoc()
		if err != nil {
			http.Error(w, "API spec unavailable", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write([]byte(doc))
	})
}
