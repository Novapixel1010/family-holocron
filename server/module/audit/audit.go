// Package audit exposes the change log.
package audit

import (
	"net/http"

	"github.com/novapixel1010/family-holocron/server/apiutil"
	"github.com/novapixel1010/family-holocron/store"
)

// Module is the audit module.
type Module struct{ Store *store.Store }

// Register mounts routes.
func (m *Module) Register(rt *apiutil.Router) {
	rt.Handle("GET /api/v1/audit", apiutil.Viewer, m.list)
}

// Response is a page of audit entries with a cursor for the next page.
type Response struct {
	Items      []*store.AuditEntry `json:"items"`
	NextBefore int64               `json:"nextBefore"` // 0 when there are no more entries
}

// @Summary		Activity log
// @Description	Who changed what, newest first. Page with before=nextBefore. Requires any signed-in user (viewer or above).
// @Tags			Activity
// @Produce		json
// @Param			entityType	query	string	false	"Entity type"	Enums(person, relationship, event, note, media, user, system, setting)
// @Param			entityId	query	int	false	"Entity ID"
// @Param			personId	query	int	false	"Changes concerning this person"
// @Param			userId	query	int	false	"Changes made by this user"
// @Param			before	query	int	false	"Cursor: entries older than this ID"
// @Param			limit	query	int	false	"Page size (1–200)"	default(50)
// @Success		200	{object}	audit.Response
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Security		BearerAuth
// @Router			/v1/audit [get]
func (m *Module) list(w http.ResponseWriter, r *http.Request) error {
	f := store.FindAudit{EntityType: r.URL.Query().Get("entityType"), Limit: apiutil.QueryInt(r, "limit", 50, 1, 200)}
	var err error
	if f.EntityID, err = apiutil.QueryID(r, "entityId"); err != nil {
		return err
	}
	if f.PersonID, err = apiutil.QueryID(r, "personId"); err != nil {
		return err
	}
	if f.UserID, err = apiutil.QueryID(r, "userId"); err != nil {
		return err
	}
	if b, err := apiutil.QueryID(r, "before"); err != nil {
		return err
	} else if b != nil {
		f.BeforeID = *b
	}
	// Fetch one extra to know whether another page exists.
	limit := f.Limit
	f.Limit = limit + 1
	items, err := m.Store.ListAudit(r.Context(), f)
	if err != nil {
		return err
	}
	resp := Response{Items: items}
	if len(items) > limit {
		resp.Items = items[:limit]
		resp.NextBefore = resp.Items[limit-1].ID
	}
	return apiutil.OK(w, resp)
}
