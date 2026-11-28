// Package system exposes health, instance status, settings, stats and plugin state.
package system

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/novapixel1010/family-holocron/internal/version"
	"github.com/novapixel1010/family-holocron/plugin"
	"github.com/novapixel1010/family-holocron/server/apiutil"
	"github.com/novapixel1010/family-holocron/store"
)

// Module is the system module.
type Module struct {
	Store         *store.Store
	Plugins       *plugin.Registry
	SchemaVersion func() int
	Started       time.Time
}

// Register mounts routes.
func (m *Module) Register(rt *apiutil.Router) {
	rt.Handle("GET /healthz", apiutil.Public, m.health)
	rt.Handle("GET /api/v1/status", apiutil.Public, m.status)
	rt.Handle("GET /api/v1/stats", apiutil.Viewer, m.stats)
	rt.Handle("GET /api/v1/settings", apiutil.Viewer, m.getSettings)
	rt.Handle("PUT /api/v1/settings", apiutil.Admin, m.putSettings)
	rt.Handle("GET /api/v1/plugins", apiutil.Viewer, m.plugins)
	rt.Handle("PUT /api/v1/plugins/{id}", apiutil.Admin, m.setPlugin)
}

func (m *Module) health(w http.ResponseWriter, r *http.Request) error {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := m.Store.Ping(ctx); err != nil {
		return apiutil.WriteJSON(w, http.StatusServiceUnavailable, HealthResponse{Status: "unhealthy", Error: "database unavailable"})
	}
	return apiutil.OK(w, HealthResponse{Status: "ok"})
}

func (m *Module) instanceName(ctx context.Context) string {
	if v, ok, _ := m.Store.GetSetting(ctx, store.SettingInstanceName); ok && v != "" {
		return v
	}
	return "Family Holocron"
}

// @Summary		Instance status
// @Description	Version, schema version and whether first-admin setup is still required. No sign-in required.
// @Tags			System
// @Produce		json
// @Success		200	{object}	system.StatusResponse
// @Router			/v1/status [get]
func (m *Module) status(w http.ResponseWriter, r *http.Request) error {
	n, err := m.Store.CountUsers(r.Context())
	if err != nil {
		return err
	}
	return apiutil.OK(w, StatusResponse{
		Version: version.Version, SchemaVersion: m.SchemaVersion(), SetupRequired: n == 0,
		InstanceName: m.instanceName(r.Context()), SignedIn: apiutil.UserFrom(r.Context()) != nil,
	})
}

// @Summary		Record counts
// @Description	Requires any signed-in user (viewer or above).
// @Tags			System
// @Produce		json
// @Success		200	{object}	store.Stats
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Security		BearerAuth
// @Router			/v1/stats [get]
func (m *Module) stats(w http.ResponseWriter, r *http.Request) error {
	s, err := m.Store.Stats(r.Context())
	if err != nil {
		return err
	}
	return apiutil.OK(w, s)
}

// StatusResponse is the public instance status used by the sign-in screen.
type StatusResponse struct {
	Version       string `json:"version"`
	SchemaVersion int    `json:"schemaVersion"`
	SetupRequired bool   `json:"setupRequired"`
	InstanceName  string `json:"instanceName"`
	SignedIn      bool   `json:"signedIn"`
}

// HealthResponse is the liveness probe result.
type HealthResponse struct {
	Status string `json:"status" enums:"ok,unhealthy"`
	Error  string `json:"error,omitempty"`
}

// PluginToggle is the body of PUT /plugins/{id}.
type PluginToggle struct {
	Enabled bool `json:"enabled"`
}

// Settings are instance-wide settings editable by admins.
type Settings struct {
	InstanceName string `json:"instanceName"`
}

// @Summary		Get settings
// @Description	Requires any signed-in user (viewer or above).
// @Tags			System
// @Produce		json
// @Success		200	{object}	system.Settings
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Security		BearerAuth
// @Router			/v1/settings [get]
func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) error {
	return apiutil.OK(w, Settings{InstanceName: m.instanceName(r.Context())})
}

// @Summary		Update settings
// @Description	Requires the admin role.
// @Tags			System
// @Accept		json
// @Produce		json
// @Param			body	body	system.Settings	true	"Settings"
// @Success		200	{object}	system.Settings
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		422	{object}	apiutil.ErrorResponse	"Validation failed; see error.fields"
// @Security		BearerAuth
// @Router			/v1/settings [put]
func (m *Module) putSettings(w http.ResponseWriter, r *http.Request) error {
	var in Settings
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	in.InstanceName = strings.TrimSpace(in.InstanceName)
	if in.InstanceName == "" || len(in.InstanceName) > 80 {
		return store.Invalid("instanceName", "must be 1–80 characters")
	}
	if err := m.Store.SetSetting(r.Context(), apiutil.ActorFrom(r.Context()), store.SettingInstanceName, in.InstanceName); err != nil {
		return err
	}
	return apiutil.OK(w, in)
}

// @Summary		List plugins
// @Description	Every compiled-in plugin with its on/off state. Requires any signed-in user (viewer or above).
// @Tags			Plugins
// @Produce		json
// @Success		200	{array}	plugin.Info
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Security		BearerAuth
// @Router			/v1/plugins [get]
func (m *Module) plugins(w http.ResponseWriter, r *http.Request) error {
	return apiutil.OK(w, m.Plugins.List())
}

// @Summary		Turn a plugin on or off
// @Description	A disabled plugin's routes answer 404; its data is kept. Requires the admin role.
// @Tags			Plugins
// @Accept		json
// @Produce		json
// @Param			id	path	string	true	"Plugin ID, e.g. task"
// @Param			body	body	system.PluginToggle	true	"enabled"
// @Success		200	{array}	plugin.Info
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Plugin not found"
// @Failure		409	{object}	apiutil.ErrorResponse	"Locked by server configuration"
// @Security		BearerAuth
// @Router			/v1/plugins/{id} [put]
func (m *Module) setPlugin(w http.ResponseWriter, r *http.Request) error {
	var in PluginToggle
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	err := m.Plugins.SetEnabled(r.Context(), apiutil.ActorFrom(r.Context()), r.PathValue("id"), in.Enabled)
	if err == store.ErrNotFound {
		return apiutil.NotFound("Plugin")
	}
	if err != nil {
		return err
	}
	return apiutil.OK(w, m.Plugins.List())
}
