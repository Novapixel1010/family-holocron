package whccapi

import "encoding/json"

// Action is an entry of a response's `actions`: an absolute URL to call next.
type Action struct {
	URL          string `json:"url"`
	Method       string `json:"method"`
	Instructions string `json:"instructions,omitempty"`
}

// Actions maps action names (detail, create, poll, submit, fix, …) to links.
type Actions map[string]Action

// Money is a WHCC price such as {"value":"76.45","code":"USD"}.
type Money struct {
	Value json.Number `json:"value" swaggertype:"string" example:"98.00"`
	Code  string      `json:"code,omitempty"`
}

// ProductSummary is one entry of GET /v1/catalog/products.
type ProductSummary struct {
	Ref        string  `json:"ref"`
	Name       string  `json:"name"`
	Completion string  `json:"completion"` // "api" or "editor"
	Kind       string  `json:"kind"`
	Actions    Actions `json:"actions"`
	Category   struct {
		Ref  string `json:"ref"`
		Name string `json:"name"`
	} `json:"category"`
}

// ProductList is the catalog page.
type ProductList struct {
	Products   []ProductSummary `json:"products"`
	TotalCount int              `json:"totalCount"`
	NextCursor string           `json:"nextCursor"`
}

// FieldValue is one choice for a configuration field.
type FieldValue struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Enabled *bool    `json:"enabled"`
	Width   *float64 `json:"width,omitempty"`
	Height  *float64 `json:"height,omitempty"`
}

// Field is one configuration field of a product.
type Field struct {
	Field    string       `json:"field"`
	Name     string       `json:"name"`
	Required bool         `json:"required"`
	Kind     string       `json:"kind"`
	Values   []FieldValue `json:"values"`
	Default  any          `json:"default"`
}

// Product is GET /v1/catalog/products/{ref}.
type Product struct {
	Ref           string `json:"ref"`
	Name          string `json:"name"`
	Completion    string `json:"completion"`
	Kind          string `json:"kind"`
	Configuration struct {
		Fields []Field `json:"fields"`
	} `json:"configuration"`
	Requirements struct {
		RequiresDesign bool   `json:"requiresDesign"`
		RequiresImage  bool   `json:"requiresImage"`
		Workflow       string `json:"workflow"`
	} `json:"requirements"`
	Actions Actions `json:"actions"`
}

// FieldByName returns the field named f.
func (p *Product) FieldByName(f string) *Field {
	for i := range p.Configuration.Fields {
		if p.Configuration.Fields[i].Field == f {
			return &p.Configuration.Fields[i]
		}
	}
	return nil
}

// Image is an entry of a configured product's images[].
type Image struct {
	URL      string `json:"url,omitempty"`
	PrintURL string `json:"printUrl,omitempty"`
}

// CreateItem is one entry of configuredProducts[] (also the explorer's createItem).
type CreateItem struct {
	ProductID  string         `json:"productId"`
	Selections map[string]any `json:"selections"`
	Images     []Image        `json:"images,omitempty"`
}

// ExplorerRequest is the body of POST /v1/catalog/products/{ref}/explorer.
type ExplorerRequest struct {
	Selections map[string]any `json:"selections"`
	Quantity   int            `json:"quantity,omitempty"`
}

// Explorer is the Catalog Explorer response (fields used here; Raw has it all).
type Explorer struct {
	Status struct {
		State   string `json:"state"` // ready_to_create, action_needed, blocked
		Message string `json:"message"`
	} `json:"status"`
	CanCreate bool            `json:"canCreate"`
	Invalid   json.RawMessage `json:"invalid"`
	Issues    json.RawMessage `json:"issues"`
	Price     *struct {
		Unit     json.RawMessage `json:"unit"`
		Total    json.RawMessage `json:"total"`
		Excludes []string        `json:"excludes"`
	} `json:"price"`
	Guidance   json.RawMessage `json:"guidance"`
	CreateItem *CreateItem     `json:"createItem"`
}

// SummaryLine is an entry of selectionsSummary[] or validationSummary[].
type SummaryLine struct {
	ID          any    `json:"id"`
	Level       string `json:"level,omitempty"`
	Message     string `json:"message,omitempty"`
	Label       string `json:"label,omitempty"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

// ConfiguredProduct is one item of the build / poll responses.
type ConfiguredProduct struct {
	ConfiguredProductID string        `json:"configuredProductId"`
	ProductID           string        `json:"productId"`
	Quantity            int           `json:"quantity"`
	Status              string        `json:"status"` // processing, ready, failed, not-found
	ValidationSummary   []SummaryLine `json:"validationSummary"`
	SelectionsSummary   []SummaryLine `json:"selectionsSummary"`
	UnitPrice           *Money        `json:"unitPrice"`
	TotalPrice          *Money        `json:"totalPrice"`
	// Links holds WHCC's proof pages (proof, designSpaceProof, placementProof).
	Links map[string]string `json:"links,omitempty"`
}

// ConfiguredProducts is the build / poll response.
type ConfiguredProducts struct {
	Items      []ConfiguredProduct `json:"items"`
	TotalPrice *Money              `json:"totalPrice"`
	Actions    Actions             `json:"actions"`
}

// Address is a ship-to address.
type Address struct {
	Name    string `json:"name"`
	Addr1   string `json:"addr1"`
	Addr2   string `json:"addr2,omitempty"`
	City    string `json:"city"`
	State   string `json:"state"`
	Zip     string `json:"zip"`
	Country string `json:"country"`
	Phone   string `json:"phone,omitempty"`
}

// Shipping is the submission's shipping block.
type Shipping struct {
	Type      string   `json:"type,omitempty"`
	Priority  string   `json:"priority,omitempty"`
	Packaging string   `json:"packaging,omitempty"`
	Address   *Address `json:"address,omitempty"`
}

// SubmissionItem names a configured product in a basket.
type SubmissionItem struct {
	ConfiguredProductID string `json:"configuredProductId"`
	Quantity            int    `json:"quantity,omitempty"`
}

// SubmissionRequest is the body of calculate and submit (the same body).
type SubmissionRequest struct {
	Items        []SubmissionItem  `json:"items"`
	Shipping     *Shipping         `json:"shipping,omitempty"`
	Instructions string            `json:"instructions,omitempty"`
	Reference    string            `json:"reference,omitempty"`
	Metadata     map[string]string `json:"metadata,omitempty"`
}

// ShippingOption is an entry of options.shipping[].
type ShippingOption struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Priority string `json:"priority"`
	Label    string `json:"label"`
	Price    *Money `json:"price"`
}

// SubmissionOrder is an entry of a submission's orders[].
type SubmissionOrder struct {
	ConfirmationID string          `json:"confirmationId"`
	Status         string          `json:"status"`
	Failure        json.RawMessage `json:"failure,omitempty"`
	Actions        Actions         `json:"actions,omitempty"`
}

// Submission is the calculate, submit and lookup response.
type Submission struct {
	ID     string `json:"id,omitempty"`
	Status string `json:"status,omitempty"` // staged, submitting, placed, shipped, failed, canceled, partially_failed
	Items  []struct {
		ConfiguredProductID string        `json:"configuredProductId"`
		PrimaryDisplayName  string        `json:"primaryDisplayName"`
		Quantity            int           `json:"quantity"`
		UnitPrice           *Money        `json:"unitPrice"`
		TotalPrice          *Money        `json:"totalPrice"`
		IsValidForOrder     bool          `json:"isValidForOrder"`
		ValidationSummary   []SummaryLine `json:"validationSummary"`
	} `json:"items"`
	TotalPrice json.RawMessage `json:"totalPrice"`
	Validation struct {
		IsValidForSubmit bool `json:"isValidForSubmit"`
	} `json:"validation"`
	ShippingType     string `json:"shippingType,omitempty"`
	ShippingPriority string `json:"shippingPriority,omitempty"`
	Options          struct {
		Shipping []ShippingOption `json:"shipping"`
	} `json:"options"`
	Orders   []SubmissionOrder `json:"orders,omitempty"`
	Guidance []struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"guidance,omitempty"`
	Actions Actions `json:"actions,omitempty"`
}

// Settled reports whether a submission has left staged/submitting.
func (s *Submission) Settled() bool {
	return s.Status != "" && s.Status != "staged" && s.Status != "submitting"
}

// Redirect is an editor redirect target.
type Redirect struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

// EditLinkRequest is the body of POST .../edit-link.
type EditLinkRequest struct {
	Redirects struct {
		Complete  Redirect  `json:"complete"`
		Cancel    Redirect  `json:"cancel"`
		Secondary *Redirect `json:"secondary,omitempty"`
	} `json:"redirects"`
	Settings map[string]any `json:"settings,omitempty"`
}

// Destination is a subscription's delivery target.
type Destination struct {
	Type        string `json:"type"`
	CallbackURI string `json:"callbackUri"`
	Version     int    `json:"version,omitempty"`
}

// Subscription is an account-level event subscription.
type Subscription struct {
	ID          string      `json:"id,omitempty"`
	Destination Destination `json:"destination"`
	EventTypes  []string    `json:"eventTypes,omitempty"`
	Description *string     `json:"description,omitempty"`
	Status      string      `json:"status,omitempty"` // disabled, active, suspended
	// SigningSecret is present only on the create response (and its idempotent
	// replay). Callers must keep it out of logs and notes.
	SigningSecret string `json:"signingSecret,omitempty"`
	CreatedAt     string `json:"createdAt,omitempty"`
}

// CreateSubscriptionRequest is the body of POST /v1/fulfillment/event-subscriptions.
type CreateSubscriptionRequest struct {
	Destination   Destination `json:"destination"`
	EventTypes    []string    `json:"eventTypes"`
	Description   string      `json:"description,omitempty"`
	SigningSecret string      `json:"signingSecret,omitempty"`
}
