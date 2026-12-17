package whcc

import (
	"encoding/json"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/novapixel1010/family-holocron/plugins/whcc/whccapi"
	"github.com/novapixel1010/family-holocron/store"
)

// Audit entity types.
const (
	EntityAlbum      = "whcc_album"
	EntityOrder      = "whcc_order"
	EntityPermission = "whcc_permission"
)

// AlbumSize is one of the album sizes this plugin offers. Width and height are
// in inches as WHCC's catalog lists them (width first), which is how the WHCC
// size value is found at runtime: the plugin never hard-codes WHCC's value ids.
type AlbumSize struct {
	Key    string  `json:"key"`
	Label  string  `json:"label"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Sizes are the supported album sizes. "H" is horizontal (landscape), "V" vertical.
var Sizes = []AlbumSize{
	{Key: "10x10", Label: "10x10", Width: 10, Height: 10},
	{Key: "11x14_h", Label: "11x14 H", Width: 14, Height: 11},
	{Key: "11x14_v", Label: "11x14 V", Width: 11, Height: 14},
	{Key: "12x12", Label: "12x12", Width: 12, Height: 12},
	{Key: "9x12_h", Label: "9x12 H", Width: 12, Height: 9},
	{Key: "9x12_v", Label: "9x12 V", Width: 9, Height: 12},
}

// SizeByKey returns the size with key k.
func SizeByKey(k string) (AlbumSize, bool) {
	for _, s := range Sizes {
		if s.Key == k {
			return s, true
		}
	}
	return AlbumSize{}, false
}

// AlbumProductRef is the WHCC catalog ref of the Album (from the Albums & Books guide).
const AlbumProductRef = "album"

// Album is an album being designed.
type Album struct {
	ID                  int64          `json:"id"`
	Title               string         `json:"title"`
	Size                string         `json:"size"`
	SizeLabel           string         `json:"sizeLabel"`
	CoverTemplate       string         `json:"coverTemplate"`
	Options             map[string]any `json:"options"`
	PhotoMediaIDs       []int64        `json:"photoMediaIds"`
	Notes               string         `json:"notes"`
	ConfiguredProductID string         `json:"configuredProductId"`
	// SentPhotoMediaIDs are the photos sent to WHCC with the album's create; WHCC's
	// API can't add more later (upload them in WHCC's editor instead).
	SentPhotoMediaIDs []int64 `json:"sentPhotoMediaIds"`
	whccSnapshot      CreatedSnapshot
	EditorState       string     `json:"editorState"` // not_started, in_editor, finished
	EditorFinishedAt  *time.Time `json:"editorFinishedAt"`
	// ArchivedAt is set while the album is archived (hidden from the main list, read-only).
	ArchivedAt *time.Time `json:"archivedAt"`
	CreatedAt  time.Time  `json:"createdAt"`
	UpdatedAt  time.Time  `json:"updatedAt"`
}

// AlbumInput holds an album's editable fields.
type AlbumInput struct {
	Title         string         `json:"title"`
	Size          string         `json:"size"`
	CoverTemplate string         `json:"coverTemplate"`
	Options       map[string]any `json:"options"`
	PhotoMediaIDs []int64        `json:"photoMediaIds"`
	Notes         string         `json:"notes"`
}

// Normalize trims and validates the input.
func (in *AlbumInput) Normalize() error {
	in.Title = strings.TrimSpace(in.Title)
	in.CoverTemplate = strings.TrimSpace(in.CoverTemplate)
	in.Notes = strings.TrimSpace(in.Notes)
	fields := map[string]string{}
	if in.Title == "" {
		fields["title"] = "is required"
	} else if utf8.RuneCountInString(in.Title) > 200 {
		fields["title"] = "must be at most 200 characters"
	}
	if _, ok := SizeByKey(in.Size); !ok {
		fields["size"] = "must be 10x10, 11x14 H, 11x14 V, 12x12, 9x12 H or 9x12 V"
	}
	if in.CoverTemplate != "" && (!strings.HasSuffix(strings.ToLower(in.CoverTemplate), ".psd") || utf8.RuneCountInString(in.CoverTemplate) > 200 || strings.ContainsAny(in.CoverTemplate, `/\`)) {
		fields["coverTemplate"] = "must be a .psd template file name, such as “10x10 - Cover A.psd”"
	}
	if in.Options == nil {
		in.Options = map[string]any{}
	}
	for k, v := range in.Options {
		_, isStr := v.(string)
		if k == "size" || k == "quantity" || k == "" || !isStr || len(k) > 64 {
			fields["options"] = "must map WHCC option names (other than size and quantity) to value ids"
		}
	}
	if len(in.PhotoMediaIDs) > 500 {
		fields["photoMediaIds"] = "at most 500 photos"
	}
	seen := map[int64]bool{}
	ids := in.PhotoMediaIDs[:0]
	for _, id := range in.PhotoMediaIDs {
		if id > 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	in.PhotoMediaIDs = ids
	if utf8.RuneCountInString(in.Notes) > 5000 {
		fields["notes"] = "is too long"
	}
	if len(fields) > 0 {
		return &store.ValidationError{Message: "Please correct the highlighted fields.", Fields: fields}
	}
	return nil
}

// Order-prep lifecycle states.
const (
	StateDraft     = "draft"     // being prepared; not validated, or not valid yet
	StatePrepared  = "prepared"  // priced and validated by WHCC; ready for Place Order
	StateSubmitted = "submitted" // submitted to WHCC (see SubmissionStatus)
	StateFailed    = "failed"    // WHCC refused or failed it
)

// Validation is the result of the last prepare.
type Validation struct {
	IsValidForSubmit bool     `json:"isValidForSubmit"`
	Issues           []string `json:"issues"`
}

// OrderPrep (WhccOrderPrep) is a staged album order: the album, the WHCC catalog
// product/options/price snapshot, the recipient, the assets, validation, who did
// what, and the lifecycle state. Nothing is submitted until Place Order.
type OrderPrep struct {
	ID               int64           `json:"id"`
	AlbumID          int64           `json:"albumId"`
	State            string          `json:"state"`
	Quantity         int             `json:"quantity"`
	Recipient        whccapi.Address `json:"recipient"`
	ShippingPriority string          `json:"shippingPriority"`
	Instructions     string          `json:"instructions"`
	Reference        string          `json:"reference"`
	CatalogSnapshot  json.RawMessage `json:"catalogSnapshot" swaggertype:"object"`
	PricingSnapshot  json.RawMessage `json:"pricingSnapshot" swaggertype:"object"`
	Validation       Validation      `json:"validation"`
	Assets           json.RawMessage `json:"assets" swaggertype:"object"`
	IdempotencyKey   string          `json:"idempotencyKey"`
	SubmissionID     string          `json:"submissionId"`
	SubmissionStatus string          `json:"submissionStatus"`
	Orders           json.RawMessage `json:"orders" swaggertype:"array,object"`
	LastEvent        string          `json:"lastEvent"`
	Error            string          `json:"error"`
	PreparedBy       *store.UserRef  `json:"preparedBy"`
	PreparedAt       *time.Time      `json:"preparedAt"`
	SubmittedBy      *store.UserRef  `json:"submittedBy"`
	SubmittedAt      *time.Time      `json:"submittedAt"`
	CreatedAt        time.Time       `json:"createdAt"`
	UpdatedAt        time.Time       `json:"updatedAt"`
	request          whccapi.SubmissionRequest
}

// OrderInput holds an order prep's editable fields.
type OrderInput struct {
	Quantity         int             `json:"quantity"`
	Recipient        whccapi.Address `json:"recipient"`
	ShippingPriority string          `json:"shippingPriority"`
	Instructions     string          `json:"instructions"`
	Reference        string          `json:"reference"`
}

// Normalize trims and validates. An incomplete address is allowed on a draft;
// prepare reports what's missing.
func (in *OrderInput) Normalize() error {
	a := &in.Recipient
	for _, p := range []*string{&a.Name, &a.Addr1, &a.Addr2, &a.City, &a.State, &a.Zip, &a.Country, &a.Phone} {
		*p = strings.TrimSpace(*p)
	}
	a.Country = strings.ToUpper(a.Country)
	if a.Country == "" {
		a.Country = "US"
	}
	in.ShippingPriority = strings.TrimSpace(in.ShippingPriority)
	in.Instructions = strings.TrimSpace(in.Instructions)
	in.Reference = strings.TrimSpace(in.Reference)
	if in.Quantity == 0 {
		in.Quantity = 1
	}
	fields := map[string]string{}
	if in.Quantity < 1 || in.Quantity > 100 {
		fields["quantity"] = "must be between 1 and 100"
	}
	if utf8.RuneCountInString(in.Reference) > 32 {
		fields["reference"] = "must be at most 32 characters (it's printed on the paperwork)"
	}
	if utf8.RuneCountInString(in.Instructions) > 1000 {
		fields["instructions"] = "is too long"
	}
	for k, v := range map[string]string{"recipient.name": a.Name, "recipient.addr1": a.Addr1, "recipient.city": a.City} {
		if utf8.RuneCountInString(v) > 200 {
			fields[k] = "is too long"
		}
	}
	if len(a.Country) != 2 {
		fields["recipient.country"] = "use a two-letter country code, such as US"
	}
	if len(fields) > 0 {
		return &store.ValidationError{Message: "Please correct the highlighted fields.", Fields: fields}
	}
	return nil
}

// missingAddress lists the address fields WHCC needs that are empty.
func missingAddress(a whccapi.Address) []string {
	var out []string
	for k, v := range map[string]string{"name": a.Name, "street": a.Addr1, "city": a.City, "state": a.State, "ZIP": a.Zip, "country": a.Country} {
		if v == "" {
			out = append(out, k)
		}
	}
	return out
}

// CreatedSnapshot is what WHCC reported when the album was created there. WHCC's
// status read doesn't repeat the choices, price or proof link, so they are kept.
type CreatedSnapshot struct {
	Selections []DetailLine   `json:"selections,omitempty"`
	UnitPrice  *whccapi.Money `json:"unitPrice,omitempty"`
	ProofURL   string         `json:"proofUrl,omitempty"`
	CreatedAt  *time.Time     `json:"createdAt,omitempty"`
}

func detailLines(in []whccapi.SummaryLine) []DetailLine {
	out := []DetailLine{}
	for _, s := range in {
		name := s.Name
		if name == "" {
			name = s.Label
		}
		if name == "" && s.Description == "" {
			continue
		}
		out = append(out, DetailLine{Name: capFirst(name), Value: s.Description})
	}
	return out
}

func proofURL(links map[string]string) string {
	if u, err := url.Parse(links["proof"]); err == nil && u.Scheme == "https" && u.Host != "" {
		return u.String()
	}
	return ""
}
