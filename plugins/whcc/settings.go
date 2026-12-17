package whcc

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/novapixel1010/family-holocron/plugins/whcc/whccapi"
	"github.com/novapixel1010/family-holocron/server/apiutil"
)

// kvPublicURL holds the public address an admin set in Settings. It isn't a
// secret. The API key and signing secret stay in the environment only.
const kvPublicURL = "public_base_url"

// kvAccountName is how the WHCC account orders are placed on is named in the UI,
// e.g. "Mom's account" or "the studio's business account".
const kvAccountName = "account_name"

// DefaultAccountName is used until an admin names the account.
const DefaultAccountName = "the family's WHCC account"

// normalizeAccountName trims the name; "" means the default. At most 60
// characters, no control characters.
func normalizeAccountName(s string) (string, bool) {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > 60 {
		return "", false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	return s, true
}

// accountName is the configured account name, or the default.
func (p *Plugin) accountName() string {
	p.urlMu.RLock()
	defer p.urlMu.RUnlock()
	if p.account == "" {
		return DefaultAccountName
	}
	return p.account
}

// normalizePublicURL accepts an https:// origin (optionally with a path prefix),
// without credentials, query or fragment, and drops a trailing slash.
func normalizePublicURL(s string) (string, bool) {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	if s == "" {
		return "", true
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(u.Host, " \t") {
		return "", false
	}
	return u.String(), true
}

// publicURL is this server's public https address, or "" when unset. The
// environment variable wins over the Settings value.
func (p *Plugin) publicURL() string {
	p.urlMu.RLock()
	defer p.urlMu.RUnlock()
	return p.publicBase
}

func (p *Plugin) loadPublicURL(ctx context.Context) error {
	if p.cfg.PublicBaseURL != "" {
		p.publicBase, p.publicFromEnv = p.cfg.PublicBaseURL, true
		return nil
	}
	v, _, err := p.store.PluginGet(ctx, ID, kvPublicURL)
	if err != nil {
		return err
	}
	p.publicBase, _ = normalizePublicURL(v)
	return nil
}

func (p *Plugin) loadAccountName(ctx context.Context) error {
	v, _, err := p.store.PluginGet(ctx, ID, kvAccountName)
	if err != nil {
		return err
	}
	p.account, _ = normalizeAccountName(v)
	return nil
}

// SettingsResponse is the plugin's non-secret settings.
type SettingsResponse struct {
	// PublicBaseURL is where WHCC's editor returns, fetches photos and sends events.
	PublicBaseURL string `json:"publicBaseUrl"`
	// PublicURLFromEnv is true when WHCC_PUBLIC_BASE_URL sets it (it can't be changed here then).
	PublicURLFromEnv bool   `json:"publicUrlFromEnv"`
	PublicURLEnv     string `json:"publicUrlEnv"`
	// AccountName names the WHCC account orders are placed on, e.g. "Mom's account".
	AccountName string `json:"accountName"`
	// AccountNameIsDefault is true while no name has been set.
	AccountNameIsDefault bool `json:"accountNameIsDefault"`
}

// SettingsInput changes the plugin's non-secret settings. Omitted fields are kept.
type SettingsInput struct {
	// PublicBaseURL is an https:// address, or "" to clear it.
	PublicBaseURL *string `json:"publicBaseUrl,omitempty"`
	// AccountName is at most 60 characters; "" restores the default.
	AccountName *string `json:"accountName,omitempty"`
}

func (p *Plugin) settingsResponse() SettingsResponse {
	p.urlMu.RLock()
	defer p.urlMu.RUnlock()
	return p.settingsResponseLocked()
}

// settingsResponseLocked needs urlMu held.
func (p *Plugin) settingsResponseLocked() SettingsResponse {
	name := p.account
	if name == "" {
		name = DefaultAccountName
	}
	return SettingsResponse{PublicBaseURL: p.publicBase, PublicURLFromEnv: p.publicFromEnv, PublicURLEnv: EnvPublicURL,
		AccountName: name, AccountNameIsDefault: p.account == ""}
}

// @Summary		WHCC plugin settings
// @Description	The plugin's non-secret settings. The API key and the event signing secret are set on the server's environment only and are never returned. Admin only. Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Produce		json
// @Success		200	{object}	whcc.SettingsResponse
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/settings [get]
func (p *Plugin) getSettings(w http.ResponseWriter, r *http.Request) error {
	return apiutil.OK(w, p.settingsResponse())
}

// @Summary		Change WHCC plugin settings
// @Description	Sets this server's public https address (used for WHCC's editor return, photo links and order events; refused while WHCC_PUBLIC_BASE_URL sets it) and the name shown for the WHCC account orders are placed on. Omitted fields are kept. Admin only. Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Accept			json
// @Produce		json
// @Param			body	body		whcc.SettingsInput	true	"Settings"
// @Success		200		{object}	whcc.SettingsResponse
// @Failure		400		{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401		{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403		{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404		{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Failure		409		{object}	apiutil.ErrorResponse	"Set by the server's environment"
// @Failure		422		{object}	apiutil.ErrorResponse	"Not an https:// address, or the account name is too long"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/settings [put]
func (p *Plugin) putSettings(w http.ResponseWriter, r *http.Request) error {
	var in SettingsInput
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	fields := map[string]string{}
	var url, name string
	if in.PublicBaseURL != nil {
		var ok bool
		if url, ok = normalizePublicURL(*in.PublicBaseURL); !ok {
			fields["publicBaseUrl"] = "must be an https:// address with no query or password"
		}
	}
	if in.AccountName != nil {
		var ok bool
		if name, ok = normalizeAccountName(*in.AccountName); !ok {
			fields["accountName"] = "must be at most 60 characters"
		}
	}
	if len(fields) > 0 {
		return &apiutil.Error{Status: 422, Code: "validation_failed", Message: "Check the highlighted settings.", Fields: fields}
	}
	p.urlMu.Lock()
	defer p.urlMu.Unlock()
	if in.PublicBaseURL != nil && url != p.publicBase {
		if p.publicFromEnv {
			return &apiutil.Error{Status: 409, Code: "set_by_environment", Message: "The public address is set by " + EnvPublicURL + " on the server. Change or remove it there."}
		}
		if err := p.store.PluginSet(r.Context(), ID, kvPublicURL, url); err != nil {
			return err
		}
		p.publicBase = url
		p.log.Info("whcc public address changed", "user", apiutil.ActorFrom(r.Context()).UserID, "set", url != "")
	}
	if in.AccountName != nil && name != p.account {
		if err := p.store.PluginSet(r.Context(), ID, kvAccountName, name); err != nil {
			return err
		}
		p.account = name
	}
	return apiutil.OK(w, p.settingsResponseLocked())
}

// ---- starting an album over at WHCC ----------------------------------------------------

// StartOverRequest confirms replacing the album's WHCC item.
type StartOverRequest struct {
	// Confirm must be true: the layout done in WHCC's editor is not carried over.
	Confirm bool `json:"confirm"`
}

// @Summary		Start an album over at WHCC
// @Description	WHCC's API can't add photos to an album that already exists at WHCC. This forgets the album's WHCC item, so the next "Design in WHCC editor" creates a new one with the album's current size and photos. The layout done in WHCC's editor is not carried over. Refused once an order for the album was sent to WHCC; staged orders go back to draft. Requires the editor or admin role. Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Accept			json
// @Produce		json
// @Param			id		path		int						true	"Album ID"
// @Param			body	body		whcc.StartOverRequest	true	"Confirmation"
// @Success		200		{object}	whcc.Album
// @Failure		400		{object}	apiutil.ErrorResponse	"Malformed request or not confirmed"
// @Failure		401		{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403		{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404		{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Failure		409		{object}	apiutil.ErrorResponse	"Not at WHCC yet, or an order was already sent"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/albums/{id}/start-over [post]
func (p *Plugin) startOver(w http.ResponseWriter, r *http.Request) error {
	var in StartOverRequest
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	if !in.Confirm {
		return &apiutil.Error{Status: 400, Code: "confirmation_required", Message: "Confirm that the layout done in WHCC's editor can be left behind (confirm: true)."}
	}
	a, err := p.albumFromPath(r)
	if err != nil {
		return err
	}
	if a.ArchivedAt != nil {
		return errArchived
	}
	out, err := p.repo.StartOver(r.Context(), apiutil.ActorFrom(r.Context()), a.ID)
	if err != nil {
		return err
	}
	return apiutil.OK(w, out)
}

// ---- what WHCC reports about the album ------------------------------------------------

// DetailLine is one choice WHCC reports for the album, e.g. Paper: photo lustre paper.
type DetailLine struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// DetailIssue is one check WHCC still reports for the album.
type DetailIssue struct {
	Level   string `json:"level"`
	Message string `json:"message"`
}

// AlbumDetails combines what WHCC reported when the album was created there
// (its choices, price and proof link) with a fresh read of its status and price.
type AlbumDetails struct {
	ConfiguredProductID string `json:"configuredProductId"`
	// Status is WHCC's item status: processing, awaiting-editor, failed (not finished yet), ready or not-found.
	Status string `json:"status"`
	// ProductName is WHCC's display name, e.g. "10×10 Album".
	ProductName string `json:"productName,omitempty"`
	// ValidForOrder is WHCC's verdict on whether the design can be ordered.
	ValidForOrder bool `json:"validForOrder"`
	// UnitPrice is the current price of one album (before shipping and tax), including changes made in the editor.
	UnitPrice *whccapi.Money `json:"unitPrice,omitempty"`
	// Selections are the choices reported when the album was created at WHCC; the editor can change them since.
	Selections []DetailLine `json:"selections"`
	// CreatedPrice is the price WHCC reported when the album was created.
	CreatedPrice *whccapi.Money `json:"createdPrice,omitempty"`
	CreatedAt    *time.Time     `json:"createdAt,omitempty"`
	Issues       []DetailIssue  `json:"issues"`
	// ProofURL is WHCC's proof page for the design, when WHCC offered one.
	ProofURL  string    `json:"proofUrl,omitempty"`
	CheckedAt time.Time `json:"checkedAt"`
}

func capFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// @Summary		Album details from WHCC
// @Description	The album's item at WHCC: the choices and price it was created with, and a fresh read of its status, outstanding checks and current price (calculate without an address, so product only, before shipping and tax; nothing is created or ordered). Requires any signed-in user (viewer or above). Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Produce		json
// @Param			id	path		int	true	"Album ID"
// @Success		200	{object}	whcc.AlbumDetails
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Failure		409	{object}	apiutil.ErrorResponse	"The album isn't at WHCC yet"
// @Failure		502	{object}	apiutil.ErrorResponse	"WHCC refused the key or the request"
// @Failure		503	{object}	apiutil.ErrorResponse	"WHCC isn't configured on this server"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/albums/{id}/whcc-details [get]
func (p *Plugin) albumDetails(w http.ResponseWriter, r *http.Request) error {
	a, err := p.albumFromPath(r)
	if err != nil {
		return err
	}
	if a.ConfiguredProductID == "" {
		return &apiutil.Error{Status: 409, Code: "not_at_whcc", Message: "This album hasn't been opened in WHCC's editor yet."}
	}
	ctx, cancel := ctxTimeout(r.Context(), 45*time.Second)
	defer cancel()
	res, err := p.client.PollIDs(ctx, []string{a.ConfiguredProductID})
	if err != nil {
		return whccErr(err)
	}
	snap := a.whccSnapshot
	out := AlbumDetails{ConfiguredProductID: a.ConfiguredProductID, Status: "not-found", Selections: snap.Selections, CreatedPrice: snap.UnitPrice,
		CreatedAt: snap.CreatedAt, ProofURL: snap.ProofURL, Issues: []DetailIssue{}, CheckedAt: time.Now().UTC()}
	if out.Selections == nil {
		out.Selections = []DetailLine{}
	}
	for _, it := range res.Items {
		if it.ConfiguredProductID != a.ConfiguredProductID {
			continue
		}
		out.Status = it.Status
		if l := detailLines(it.SelectionsSummary); len(l) > 0 { // fresher, when WHCC includes them
			out.Selections = l
		}
		if u := proofURL(it.Links); u != "" {
			out.ProofURL = u
		}
		out.UnitPrice = it.UnitPrice
		for _, v := range it.ValidationSummary {
			if v.Message != "" {
				out.Issues = append(out.Issues, DetailIssue{Level: v.Level, Message: v.Message})
			}
		}
	}
	if out.Status != "not-found" && out.Status != "processing" {
		// Product-only calculate: the current name, price and verdict. A failure here
		// leaves those out rather than failing the read.
		// WHCC requires a shipping block; without an address it prices the product only.
		calc, err := p.client.Step5Calculate(ctx, whccapi.SubmissionRequest{Items: []whccapi.SubmissionItem{{ConfiguredProductID: a.ConfiguredProductID, Quantity: 1}},
			Shipping: &whccapi.Shipping{Type: "dropship", Priority: "dropship_lowest_cost"}})
		if err == nil {
			for _, it := range calc.Items {
				if it.ConfiguredProductID == a.ConfiguredProductID {
					out.ProductName, out.ValidForOrder = it.PrimaryDisplayName, it.IsValidForOrder
					if it.UnitPrice != nil {
						out.UnitPrice = it.UnitPrice
					}
				}
			}
		} else if auth := (*whccapi.AuthError)(nil); errors.Is(err, whccapi.ErrMissingKey) || errors.As(err, &auth) {
			return whccErr(err)
		}
	}
	return apiutil.OK(w, out)
}

// ---- archiving ---------------------------------------------------------------------

// @Summary		Archive an album
// @Description	Hides the album from the main list and makes it read-only (no editing, designing or ordering). The album and its orders, including ones sent to WHCC, are kept. Order status keeps updating. Requires the editor or admin role. Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Produce		json
// @Param			id	path		int	true	"Album ID"
// @Success		200	{object}	whcc.Album
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/albums/{id}/archive [post]
func (p *Plugin) archiveAlbum(w http.ResponseWriter, r *http.Request) error {
	return p.setArchived(w, r, true)
}

// @Summary		Unarchive an album
// @Description	Returns an archived album to the main list and makes it editable again. Requires the editor or admin role. Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Produce		json
// @Param			id	path		int	true	"Album ID"
// @Success		200	{object}	whcc.Album
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/albums/{id}/unarchive [post]
func (p *Plugin) unarchiveAlbum(w http.ResponseWriter, r *http.Request) error {
	return p.setArchived(w, r, false)
}

func (p *Plugin) setArchived(w http.ResponseWriter, r *http.Request, archived bool) error {
	a, err := p.albumFromPath(r)
	if err != nil {
		return err
	}
	out, err := p.repo.SetArchived(r.Context(), apiutil.ActorFrom(r.Context()), a.ID, archived)
	if err != nil {
		return err
	}
	return apiutil.OK(w, out)
}
