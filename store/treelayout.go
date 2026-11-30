package store

import (
	"regexp"
	"slices"
	"strings"
	"time"
)

// Tree layout edge routing styles (React Flow edge types).
var (
	TreeEdgeStyles = []string{"step", "smoothstep", "straight"}
	TreeLineStyles = []string{"solid", "dashed", "dotted"}
)

var hexColorRe = regexp.MustCompile(`^#[0-9a-f]{6}$`)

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
	// Partner / spouse lines (a partner into their couple junction). Ended partnerships
	// (divorced, separated) use the partner colour, faded and dotted.
	PartnerColor     string `json:"partnerColor" example:"#f43f5e"`
	PartnerLineStyle string `json:"partnerLineStyle" enums:"solid,dashed,dotted"`
	// Biological parent–child lines (subtype biological or unknown).
	BiologicalColor     string `json:"biologicalColor" example:"#a8a29e"`
	BiologicalLineStyle string `json:"biologicalLineStyle" enums:"solid,dashed,dotted"`
	// Step and other non-biological parent–child lines (step, adopted, foster, guardian).
	StepColor     string `json:"stepColor" example:"#d97706"`
	StepLineStyle string `json:"stepLineStyle" enums:"solid,dashed,dotted"`
	// StrokeWidth is the line thickness in pixels.
	StrokeWidth int        `json:"strokeWidth" minimum:"1" maximum:"6" example:"2"`
	UpdatedAt   *time.Time `json:"updatedAt,omitempty"` // nil until an admin changes it
	UpdatedBy   *UserRef   `json:"updatedBy,omitempty"`
}

// DefaultTreeLayout is the layout a new database starts with (and Restore Defaults returns to).
func DefaultTreeLayout() TreeLayout {
	return TreeLayout{NodeSpacing: 80, RankSpacing: 120, EdgeStyle: "smoothstep", StrokeWidth: 2,
		PartnerColor: "#f43f5e", PartnerLineStyle: "solid",
		BiologicalColor: "#a8a29e", BiologicalLineStyle: "solid",
		StepColor: "#d97706", StepLineStyle: "dashed"}
}

// Validate checks every field against its allowed range.
func (l *TreeLayout) Validate() error {
	v := &validator{}
	v.check(l.NodeSpacing >= TreeNodeSpacingMin && l.NodeSpacing <= TreeNodeSpacingMax, "nodeSpacing", "must be between 20 and 300")
	v.check(l.RankSpacing >= TreeRankSpacingMin && l.RankSpacing <= TreeRankSpacingMax, "rankSpacing", "must be between 60 and 400")
	v.check(slices.Contains(TreeEdgeStyles, l.EdgeStyle), "edgeStyle", "must be step, smoothstep or straight")
	for field, style := range map[string]string{"partnerLineStyle": l.PartnerLineStyle, "biologicalLineStyle": l.BiologicalLineStyle, "stepLineStyle": l.StepLineStyle} {
		v.check(slices.Contains(TreeLineStyles, style), field, "must be solid, dashed or dotted")
	}
	for field, c := range map[string]*string{"partnerColor": &l.PartnerColor, "biologicalColor": &l.BiologicalColor, "stepColor": &l.StepColor} {
		*c = strings.ToLower(strings.TrimSpace(*c))
		v.check(hexColorRe.MatchString(*c), field, "must be a colour like #a1b2c3")
	}
	v.check(l.StrokeWidth >= TreeStrokeWidthMin && l.StrokeWidth <= TreeStrokeWidthMax, "strokeWidth", "must be between 1 and 6")
	return v.err()
}
