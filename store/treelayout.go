package store

import (
	"slices"
	"time"
)

// Tree layout edge routing styles (React Flow edge types).
var (
	TreeEdgeStyles    = []string{"step", "smoothstep", "straight"}
	TreePartnerStyles = []string{"solid", "dashed", "dotted"}
)

// Tree layout limits, in canvas pixels.
const (
	TreeNodeSpacingMin, TreeNodeSpacingMax = 20, 300
	TreeRankSpacingMin, TreeRankSpacingMax = 60, 400
	TreeStrokeWidthMin, TreeStrokeWidthMax = 1, 6
)

// TreeLayout is the family tree layout template every user's tree is drawn with.
type TreeLayout struct {
	// NodeSpacing is the horizontal gap between cards (Dagre nodesep).
	NodeSpacing int `json:"nodeSpacing" minimum:"20" maximum:"300" example:"80"`
	// RankSpacing is the vertical gap between generations, card edge to card edge.
	RankSpacing int `json:"rankSpacing" minimum:"60" maximum:"400" example:"120"`
	// EdgeStyle is how lines are routed: orthogonal steps, rounded steps, or straight.
	EdgeStyle string `json:"edgeStyle" enums:"step,smoothstep,straight"`
	// PartnerLineStyle sets the pattern of partner/marriage lines, which are also coloured
	// differently from parent-child lines.
	PartnerLineStyle string `json:"partnerLineStyle" enums:"solid,dashed,dotted"`
	// StrokeWidth is the line thickness in pixels.
	StrokeWidth int        `json:"strokeWidth" minimum:"1" maximum:"6" example:"2"`
	UpdatedAt   *time.Time `json:"updatedAt,omitempty"` // nil until an admin changes it
	UpdatedBy   *UserRef   `json:"updatedBy,omitempty"`
}

// DefaultTreeLayout is the layout a new database starts with (and Restore Defaults returns to).
func DefaultTreeLayout() TreeLayout {
	return TreeLayout{NodeSpacing: 80, RankSpacing: 120, EdgeStyle: "smoothstep", PartnerLineStyle: "solid", StrokeWidth: 2}
}

// Validate checks every field against its allowed range.
func (l *TreeLayout) Validate() error {
	v := &validator{}
	v.check(l.NodeSpacing >= TreeNodeSpacingMin && l.NodeSpacing <= TreeNodeSpacingMax, "nodeSpacing", "must be between 20 and 300")
	v.check(l.RankSpacing >= TreeRankSpacingMin && l.RankSpacing <= TreeRankSpacingMax, "rankSpacing", "must be between 60 and 400")
	v.check(slices.Contains(TreeEdgeStyles, l.EdgeStyle), "edgeStyle", "must be step, smoothstep or straight")
	v.check(slices.Contains(TreePartnerStyles, l.PartnerLineStyle), "partnerLineStyle", "must be solid, dashed or dotted")
	v.check(l.StrokeWidth >= TreeStrokeWidthMin && l.StrokeWidth <= TreeStrokeWidthMax, "strokeWidth", "must be between 1 and 6")
	return v.err()
}
