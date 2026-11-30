// Package treelayout serves the family tree layout template shared by every user.
package treelayout

import (
	"net/http"

	"github.com/novapixel1010/family-holocron/server/apiutil"
	"github.com/novapixel1010/family-holocron/store"
)

// Module is the tree layout module.
type Module struct{ Store *store.Store }

// Register mounts routes.
func (m *Module) Register(rt *apiutil.Router) {
	rt.Handle("GET /api/v1/tree-layout", apiutil.Viewer, m.get)
	rt.Handle("PUT /api/v1/admin/tree-layout", apiutil.Admin, m.put)
}

// Response is the active layout plus the built-in defaults (for Restore Defaults).
type Response struct {
	store.TreeLayout
	Defaults store.TreeLayout `json:"defaults"`
}

// Input is the body of PUT /admin/tree-layout. Omitted fields keep their current value.
type Input struct {
	NodeSpacing         *int    `json:"nodeSpacing" minimum:"20" maximum:"300" example:"80"`
	RankSpacing         *int    `json:"rankSpacing" minimum:"60" maximum:"400" example:"120"`
	EdgeStyle           *string `json:"edgeStyle" enums:"step,smoothstep,straight"`
	StrokeWidth         *int    `json:"strokeWidth" minimum:"1" maximum:"6" example:"2"`
	PartnerColor        *string `json:"partnerColor" example:"#f43f5e"`
	PartnerLineStyle    *string `json:"partnerLineStyle" enums:"solid,dashed,dotted"`
	BiologicalColor     *string `json:"biologicalColor" example:"#a8a29e"`
	BiologicalLineStyle *string `json:"biologicalLineStyle" enums:"solid,dashed,dotted"`
	StepColor           *string `json:"stepColor" example:"#d97706"`
	StepLineStyle       *string `json:"stepLineStyle" enums:"solid,dashed,dotted"`
}

func set[T any](dst *T, v *T) {
	if v != nil {
		*dst = *v
	}
}

func respond(w http.ResponseWriter, l *store.TreeLayout) error {
	return apiutil.OK(w, Response{TreeLayout: *l, Defaults: store.DefaultTreeLayout()})
}

// @Summary		Get the family tree layout
// @Description	The layout template every user's family tree is drawn with: spacing, line routing and thickness, and the colour and pattern of partner, biological and step/non-biological lines, plus the built-in defaults. Requires any signed-in user (viewer or above).
// @Tags			Tree
// @Produce		json
// @Success		200	{object}	treelayout.Response
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Security		BearerAuth
// @Router			/v1/tree-layout [get]
func (m *Module) get(w http.ResponseWriter, r *http.Request) error {
	l, err := m.Store.GetTreeLayout(r.Context())
	if err != nil {
		return err
	}
	return respond(w, l)
}

// @Summary		Update the family tree layout
// @Description	Saves the layout template for every user. Omitted fields keep their current value; send the defaults to restore them. Requires the admin role.
// @Tags			Tree
// @Accept			json
// @Produce		json
// @Param			body	body	treelayout.Input	true	"Fields to change"
// @Success		200	{object}	treelayout.Response
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		422	{object}	apiutil.ErrorResponse	"A value is out of range; see error.fields"
// @Security		BearerAuth
// @Router			/v1/admin/tree-layout [put]
func (m *Module) put(w http.ResponseWriter, r *http.Request) error {
	var in Input
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	cur, err := m.Store.GetTreeLayout(r.Context())
	if err != nil {
		return err
	}
	next := *cur
	set(&next.NodeSpacing, in.NodeSpacing)
	set(&next.RankSpacing, in.RankSpacing)
	set(&next.EdgeStyle, in.EdgeStyle)
	set(&next.StrokeWidth, in.StrokeWidth)
	set(&next.PartnerColor, in.PartnerColor)
	set(&next.PartnerLineStyle, in.PartnerLineStyle)
	set(&next.BiologicalColor, in.BiologicalColor)
	set(&next.BiologicalLineStyle, in.BiologicalLineStyle)
	set(&next.StepColor, in.StepColor)
	set(&next.StepLineStyle, in.StepLineStyle)
	l, err := m.Store.SetTreeLayout(r.Context(), apiutil.ActorFrom(r.Context()), next)
	if err != nil {
		return err
	}
	return respond(w, l)
}
