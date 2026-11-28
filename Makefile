# Family Holocron developer tasks. Requires Go 1.26+ and Node 22+.
#
#   make docs        regenerate the OpenAPI spec (server/apidocs) from swag annotations
#   make docs-check  fail if the committed spec is out of date
#   make build       docs + web UI + ./holocron binary
#   make test        Go and web tests

.PHONY: docs docs-check web build test

# swag (github.com/swaggo/swag) is pinned as a Go tool in go.mod; the flags live in
# the //go:generate directive in server/apidoc.go.
docs:
	go generate ./server

docs-check: docs
	git diff --exit-code -- server/apidocs

web:
	cd web && npm ci --no-audit --no-fund && npm run build

build: docs web
	go build -o holocron ./bin/holocron

test:
	go test -race ./...
	cd web && npm run typecheck && npm test
