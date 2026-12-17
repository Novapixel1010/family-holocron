// Package whcc is the WHCC Albums plugin: design family albums in WHCC's album
// sizes, stage (prepare) print orders under the configured WHCC account without any
// payment processing in Holocron, and place them through the WHCC API — on the
// WHCC Test host only.
//
// Everything specific to the plugin lives in this folder: the API client
// (whccapi/), SQLite migrations (migrations/), handlers under
// /api/v1/plugins/whcc/, and the React UI (web/). Tables are prefixed plg_whcc_,
// so backups include them. The WHCC API key and webhook signing secret come from
// the environment only and are never stored, logged or shown. The public https
// address is a normal setting (Settings → WHCC printing) unless the environment sets it.
//
// Order placement is guarded on the server: a user an administrator has
// restricted (or a viewer, or a request with no user) can view and edit albums
// but every submit is refused before WHCC is contacted.
package whcc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/novapixel1010/family-holocron/plugin"
	"github.com/novapixel1010/family-holocron/plugins/whcc/whccapi"
	"github.com/novapixel1010/family-holocron/server/apiutil"
	"github.com/novapixel1010/family-holocron/store"
)

// ID is the plugin id (also its API prefix and table prefix).
const ID = "whcc"

// Environment variables the plugin reads (names only are ever shown).
const (
	EnvPublicURL     = "WHCC_PUBLIC_BASE_URL"        // optional: https://… where WHCC's editor returns (else set in Settings)
	EnvWebhookSecret = "WHCC_WEBHOOK_SIGNING_SECRET" // signing secret(s) for event deliveries, comma-separated
	EnvNotesFile     = "WHCC_NOTES_FILE"             // call-notes file (default <data>/whcc-api-notes.log)
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// Config is read from the environment at startup.
type Config struct {
	PublicBaseURL  string
	WebhookSecrets []string
	NotesFile      string
	Dotenv         string
}

// LoadConfig reads the plugin's environment. Invalid values are dropped (and
// reported by /status), never echoed.
func LoadConfig(dataDir string) Config {
	c := Config{Dotenv: ".env", NotesFile: os.Getenv(EnvNotesFile)}
	if c.NotesFile == "" {
		c.NotesFile = filepath.Join(dataDir, "whcc-api-notes.log")
	}
	if u, err := url.Parse(strings.TrimRight(strings.TrimSpace(os.Getenv(EnvPublicURL)), "/")); err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil {
		c.PublicBaseURL = u.String()
	}
	for _, s := range strings.Split(os.Getenv(EnvWebhookSecret), ",") {
		if s = strings.TrimSpace(s); validSecret(s) {
			c.WebhookSecrets = append(c.WebhookSecrets, s)
		}
	}
	return c
}

// validSecret applies WHCC's rule for a supplied signing secret.
func validSecret(s string) bool {
	if len(s) < 32 || len(s) > 255 {
		return false
	}
	for _, r := range s {
		if r <= ' ' || r > '~' {
			return false
		}
	}
	return true
}

// Plugin implements plugin.Plugin.
type Plugin struct {
	repo     *repo
	store    *store.Store
	log      *slog.Logger
	mediaDir string
	cfg      Config
	client   *whccapi.Client
	linkKey  []byte // signs public photo links for WHCC

	urlMu         sync.RWMutex
	publicBase    string // see publicURL
	publicFromEnv bool
	account       string // see accountName

	catalogMu sync.Mutex
	catalog   *catalogCache
	// newClient builds the WHCC client; tests may replace it.
	newClient func(Config) *whccapi.Client
}

// New returns the plugin.
func New() *Plugin { return &Plugin{} }

// NewWithClient returns the plugin with a custom WHCC client factory (tests use
// whccapi.NewLocalForTesting to stand in for WHCC).
func NewWithClient(f func(Config) *whccapi.Client) *Plugin { return &Plugin{newClient: f} }

// Manifest implements plugin.Plugin.
func (p *Plugin) Manifest() plugin.Manifest {
	return plugin.Manifest{
		ID: ID, Name: "WHCC Albums", Version: "1.0.0", DefaultEnabled: false,
		Description: "Design family albums in WHCC sizes, prepare print orders for your WHCC account, and place them through the WHCC API (test host).",
		Slots: []plugin.Slot{
			{Kind: plugin.SlotNav, ID: "albums", Label: "Print albums", Order: 50},
			{Kind: plugin.SlotSettingsSection, ID: "whcc", Label: "WHCC printing", Order: 50},
		},
	}
}

// Init implements plugin.Plugin.
func (p *Plugin) Init(ctx context.Context, h plugin.Host) error {
	p.repo = &repo{db: h.Store.PluginDB()}
	p.store = h.Store
	p.log = h.Logger
	p.mediaDir = h.MediaDir
	p.cfg = LoadConfig(h.DataDir)
	if p.newClient == nil {
		p.newClient = func(c Config) *whccapi.Client {
			return whccapi.New(whccapi.LoadKey(c.Dotenv), whccapi.NewNotes(c.NotesFile))
		}
	}
	p.client = p.newClient(p.cfg)
	if err := p.loadPublicURL(ctx); err != nil {
		return err
	}
	if err := p.loadAccountName(ctx); err != nil {
		return err
	}
	key, ok, err := h.Store.PluginGet(ctx, ID, "photo_link_key")
	if err != nil {
		return err
	}
	if !ok || key == "" {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return err
		}
		key = base64.RawURLEncoding.EncodeToString(b)
		if err := h.Store.PluginSet(ctx, ID, "photo_link_key", key); err != nil {
			return err
		}
	}
	p.linkKey = []byte(key)
	return nil
}

// Migrations implements plugin.Migrator.
func (p *Plugin) Migrations() []store.PluginMigration {
	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		panic(err)
	}
	var out []store.PluginMigration
	for _, e := range entries {
		v, err := strconv.Atoi(strings.SplitN(e.Name(), "_", 2)[0])
		if err != nil {
			panic("whcc plugin: bad migration name " + e.Name())
		}
		b, _ := migrationFS.ReadFile("migrations/" + e.Name())
		out = append(out, store.PluginMigration{Version: v, SQL: string(b)})
	}
	return out
}

// Routes implements plugin.RouteProvider (mounted under /api/v1/plugins/whcc).
func (p *Plugin) Routes() []plugin.Route {
	return []plugin.Route{
		{Method: "GET", Path: "/status", Access: apiutil.Viewer, Handler: p.status},
		{Method: "GET", Path: "/catalog", Access: apiutil.Viewer, Handler: p.getCatalog},
		{Method: "GET", Path: "/albums", Access: apiutil.Viewer, Handler: p.listAlbums},
		{Method: "POST", Path: "/albums", Access: apiutil.Editor, Handler: p.createAlbum},
		{Method: "GET", Path: "/albums/{id}", Access: apiutil.Viewer, Handler: p.getAlbum},
		{Method: "PUT", Path: "/albums/{id}", Access: apiutil.Editor, Handler: p.updateAlbum},
		{Method: "DELETE", Path: "/albums/{id}", Access: apiutil.Editor, Handler: p.deleteAlbum},
		{Method: "POST", Path: "/albums/{id}/editor-link", Access: apiutil.Editor, Handler: p.editorLink},
		{Method: "POST", Path: "/albums/{id}/start-over", Access: apiutil.Editor, Handler: p.startOver},
		{Method: "POST", Path: "/albums/{id}/archive", Access: apiutil.Editor, Handler: p.archiveAlbum},
		{Method: "POST", Path: "/albums/{id}/unarchive", Access: apiutil.Editor, Handler: p.unarchiveAlbum},
		{Method: "GET", Path: "/albums/{id}/whcc-details", Access: apiutil.Viewer, Handler: p.albumDetails},
		{Method: "GET", Path: "/editor-return", Access: apiutil.Public, Handler: p.editorReturn},
		{Method: "GET", Path: "/albums/{id}/orders", Access: apiutil.Viewer, Handler: p.listOrders},
		{Method: "POST", Path: "/albums/{id}/orders", Access: apiutil.Editor, Handler: p.createOrder},
		{Method: "PUT", Path: "/orders/{id}", Access: apiutil.Editor, Handler: p.updateOrder},
		{Method: "DELETE", Path: "/orders/{id}", Access: apiutil.Editor, Handler: p.deleteOrder},
		{Method: "POST", Path: "/orders/{id}/prepare", Access: apiutil.Editor, Handler: p.prepareOrder},
		{Method: "POST", Path: "/orders/{id}/submit", Access: apiutil.Editor, Handler: p.submitOrder},
		{Method: "POST", Path: "/orders/{id}/refresh", Access: apiutil.Editor, Handler: p.refreshOrder},
		{Method: "GET", Path: "/settings", Access: apiutil.Admin, Handler: p.getSettings},
		{Method: "PUT", Path: "/settings", Access: apiutil.Admin, Handler: p.putSettings},
		{Method: "GET", Path: "/restrictions", Access: apiutil.Admin, Handler: p.listRestrictions},
		{Method: "PUT", Path: "/restrictions/{userId}", Access: apiutil.Admin, Handler: p.setRestriction},
		{Method: "POST", Path: "/events", Access: apiutil.Public, Handler: p.receiveEvent},
		{Method: "GET", Path: "/subscription", Access: apiutil.Admin, Handler: p.getSubscription},
		{Method: "POST", Path: "/subscription", Access: apiutil.Admin, Handler: p.ensureSubscription},
		{Method: "POST", Path: "/subscription/test", Access: apiutil.Admin, Handler: p.testSubscription},
		{Method: "GET", Path: "/photo/{token}", Access: apiutil.Public, Handler: p.photo},
	}
}

// ---- order-placement permission ------------------------------------------------------

// Permission is the caller's order-placement permission.
type Permission struct {
	CanPlaceOrder bool   `json:"canPlaceOrder"`
	CanEdit       bool   `json:"canEdit"`
	Reason        string `json:"reason,omitempty"`
}

// ErrOrderRestricted is the 403 returned when a user may not place orders.
func errOrderRestricted(reason string) error {
	return &apiutil.Error{Status: 403, Code: "order_placement_restricted", Message: reason}
}

// permission decides whether u may place orders. With no user (or any lookup
// error) the answer is no.
func (p *Plugin) permission(ctx context.Context, u *store.User) Permission {
	if u == nil {
		return Permission{Reason: "Sign in to place orders."}
	}
	canEdit := u.Role.Rank() >= store.RoleEditor.Rank()
	if !canEdit {
		return Permission{Reason: "Viewers can look at albums, but only editors and administrators can edit them or place orders."}
	}
	blocked, err := p.repo.Blocked(ctx, u.ID)
	if err != nil {
		return Permission{CanEdit: true, Reason: "Order placement couldn't be checked, so it is not allowed right now."}
	}
	if blocked {
		return Permission{CanEdit: true, Reason: "Your account can view and edit albums, but placing orders is restricted. Ask an administrator if you need to place one."}
	}
	return Permission{CanPlaceOrder: true, CanEdit: true}
}

// ---- helpers ------------------------------------------------------------------------

func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// whccErr turns a WHCC client error into an API error for the browser. It never
// carries the key: client errors don't contain it.
func whccErr(err error) error {
	var auth *whccapi.AuthError
	var api *whccapi.APIError
	switch {
	case errors.Is(err, whccapi.ErrMissingKey):
		return &apiutil.Error{Status: 503, Code: "whcc_not_configured", Message: "WHCC isn't configured on this server: set " + whccapi.KeyEnv + ". Nothing was sent to WHCC."}
	case errors.As(err, &auth):
		return &apiutil.Error{Status: 502, Code: "whcc_key_rejected", Message: auth.Error()}
	case errors.As(err, &api):
		fields := map[string]string{}
		for _, ip := range api.InvalidParams {
			fields[ip.Name] = ip.Reason
		}
		return &apiutil.Error{Status: 502, Code: "whcc_error", Message: api.Error(), Fields: fields}
	case errors.Is(err, context.DeadlineExceeded):
		return &apiutil.Error{Status: 504, Code: "whcc_timeout", Message: "WHCC took too long to answer. Try again."}
	}
	return &apiutil.Error{Status: 502, Code: "whcc_unreachable", Message: "Couldn't complete the WHCC request: " + err.Error()}
}

// retryable reports whether a submit error leaves the order safe to retry with
// the same Idempotency-Key (a lost response, a timeout or a WHCC 5xx).
func retryable(err error) bool {
	var api *whccapi.APIError
	if errors.As(err, &api) {
		return api.Status >= 500
	}
	var auth *whccapi.AuthError
	return !errors.As(err, &auth) && !errors.Is(err, whccapi.ErrMissingKey)
}

func ctxTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), d)
}
