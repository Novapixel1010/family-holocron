package whcc

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/novapixel1010/family-holocron/plugins/whcc/whccapi"
	"github.com/novapixel1010/family-holocron/server/apiutil"
	"github.com/novapixel1010/family-holocron/store"
)

// ---- status --------------------------------------------------------------------------

// StatusResponse describes the plugin's configuration without revealing secrets.
type StatusResponse struct {
	KeyConfigured      bool        `json:"keyConfigured"`
	KeyEnv             string      `json:"keyEnv"`
	Stopped            string      `json:"stopped,omitempty"`
	TestHost           string      `json:"testHost"`
	PublicBaseURL      string      `json:"publicBaseUrl"`
	PublicURLEnv       string      `json:"publicUrlEnv"`
	PublicURLFromEnv   bool        `json:"publicUrlFromEnv"`
	AccountName        string      `json:"accountName"`
	WebhookSecretSet   bool        `json:"webhookSecretSet"`
	WebhookSecretEnv   string      `json:"webhookSecretEnv"`
	WebhookCallbackURL string      `json:"webhookCallbackUrl,omitempty"`
	NotesFile          string      `json:"notesFile"`
	Sizes              []AlbumSize `json:"sizes"`
	Permission         Permission  `json:"permission"`
}

// @Summary		WHCC plugin status
// @Description	Whether the WHCC test key, public URL and webhook secret are configured (names and presence only, never values), and whether the caller may place orders. Requires any signed-in user (viewer or above). Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Produce		json
// @Success		200	{object}	whcc.StatusResponse
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/status [get]
func (p *Plugin) status(w http.ResponseWriter, r *http.Request) error {
	s := StatusResponse{
		KeyConfigured: p.client.Configured(), KeyEnv: whccapi.KeyEnv, TestHost: whccapi.TestHost,
		PublicBaseURL: p.publicURL(), PublicURLEnv: EnvPublicURL, PublicURLFromEnv: p.settingsResponse().PublicURLFromEnv, AccountName: p.accountName(),
		WebhookSecretSet: len(p.cfg.WebhookSecrets) > 0, WebhookSecretEnv: EnvWebhookSecret,
		NotesFile: p.cfg.NotesFile, Sizes: Sizes, Permission: p.permission(r.Context(), apiutil.UserFrom(r.Context())),
	}
	if err := p.client.Stopped(); err != nil {
		s.Stopped = err.Error()
	}
	if p.publicURL() != "" {
		s.WebhookCallbackURL = p.callbackURL()
	}
	return apiutil.OK(w, s)
}

// ---- catalog --------------------------------------------------------------------------

// SizeInfo is a supported size resolved against WHCC's catalog.
type SizeInfo struct {
	AlbumSize
	WhccSizeID string          `json:"whccSizeId"`
	Available  bool            `json:"available"`
	Price      json.RawMessage `json:"price,omitempty" swaggertype:"object"`
	Excludes   []string        `json:"excludes,omitempty"`
	State      string          `json:"state,omitempty"`
}

// OptionField is a WHCC album option offered in the UI.
type OptionField struct {
	Field    string               `json:"field"`
	Name     string               `json:"name"`
	Required bool                 `json:"required"`
	Default  any                  `json:"default"`
	Values   []whccapi.FieldValue `json:"values"`
}

// CatalogResponse is the album catalog: sizes with WHCC prices, and options.
type CatalogResponse struct {
	ProductRef string        `json:"productRef"`
	Name       string        `json:"name"`
	Completion string        `json:"completion"`
	Sizes      []SizeInfo    `json:"sizes"`
	Options    []OptionField `json:"options"`
	FetchedAt  time.Time     `json:"fetchedAt"`
}

type catalogCache struct {
	at      time.Time
	product *whccapi.Product
	resp    CatalogResponse
}

// optionFields are the album options offered in Holocron; everything else
// (dies, debossing, cameos) is chosen in WHCC's editor.
var optionFields = []string{"cover_type", "cover_material", "cover_padding", "endleaf_style", "insert_boards", "ba_paper_type", "page_corner_style"}

// resolveSize finds WHCC's value id for an album size by its width and height.
func resolveSize(prod *whccapi.Product, s AlbumSize) (string, bool) {
	f := prod.FieldByName("size")
	if f == nil {
		return "", false
	}
	for _, v := range f.Values {
		if v.Width != nil && v.Height != nil && *v.Width == s.Width && *v.Height == s.Height && (v.Enabled == nil || *v.Enabled) {
			return v.ID, true
		}
	}
	return "", false
}

// loadCatalog reads the Album from WHCC's catalog and prices each size with the
// Catalog Explorer. Results are cached for 15 minutes.
func (p *Plugin) loadCatalog(ctx context.Context, force bool) (*catalogCache, error) {
	p.catalogMu.Lock()
	defer p.catalogMu.Unlock()
	if !force && p.catalog != nil && time.Since(p.catalog.at) < 15*time.Minute {
		return p.catalog, nil
	}
	list, err := p.client.Step1ListProducts(ctx, "", "")
	if err != nil {
		return nil, err
	}
	sum, err := whccapi.FindProduct(list, AlbumProductRef)
	if err != nil {
		return nil, err
	}
	prod, err := p.client.Step2GetProduct(ctx, sum)
	if err != nil {
		return nil, err
	}
	resp := CatalogResponse{ProductRef: prod.Ref, Name: prod.Name, Completion: prod.Completion, FetchedAt: time.Now().UTC()}
	for _, s := range Sizes {
		info := SizeInfo{AlbumSize: s}
		if id, ok := resolveSize(prod, s); ok {
			info.WhccSizeID, info.Available = id, true
			ex, err := p.client.Step3ChooseOptions(ctx, prod, map[string]any{"size": id}, 1)
			if err != nil {
				return nil, err
			}
			info.State = ex.Status.State
			if ex.Price != nil {
				info.Price, info.Excludes = ex.Price.Unit, ex.Price.Excludes
			}
		}
		resp.Sizes = append(resp.Sizes, info)
	}
	for _, name := range optionFields {
		if f := prod.FieldByName(name); f != nil {
			resp.Options = append(resp.Options, OptionField{Field: f.Field, Name: f.Name, Required: f.Required, Default: f.Default, Values: f.Values})
		}
	}
	p.catalog = &catalogCache{at: time.Now(), product: prod, resp: resp}
	return p.catalog, nil
}

// @Summary		Album catalog and prices
// @Description	The WHCC Album product with Holocron's six sizes resolved against WHCC's catalog and priced by the Catalog Explorer (product price only), plus the cover and paper options. Cached for 15 minutes; refresh=1 reloads. Requires any signed-in user (viewer or above). Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Produce		json
// @Param			refresh	query	string	false	"Any value reloads from WHCC"
// @Success		200	{object}	whcc.CatalogResponse
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Failure		502	{object}	apiutil.ErrorResponse	"WHCC refused the key or the request"
// @Failure		503	{object}	apiutil.ErrorResponse	"WHCC isn't configured on this server"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/catalog [get]
func (p *Plugin) getCatalog(w http.ResponseWriter, r *http.Request) error {
	ctx, cancel := ctxTimeout(r.Context(), 90*time.Second)
	defer cancel()
	c, err := p.loadCatalog(ctx, r.URL.Query().Get("refresh") != "")
	if err != nil {
		return whccErr(err)
	}
	return apiutil.OK(w, c.resp)
}

// ---- albums -------------------------------------------------------------------------------

func notFoundAs(err error, what string) error {
	if errors.Is(err, store.ErrNotFound) {
		return apiutil.NotFound(what)
	}
	return err
}

// @Summary		List albums
// @Description	Active albums, or archived ones with archived=true. Requires any signed-in user (viewer or above). Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Produce		json
// @Param			archived	query	bool	false	"List archived albums instead"
// @Success		200	{array}	whcc.Album
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/albums [get]
func (p *Plugin) listAlbums(w http.ResponseWriter, r *http.Request) error {
	list, err := p.repo.ListAlbums(r.Context(), r.URL.Query().Get("archived") == "true")
	if err != nil {
		return err
	}
	return apiutil.OK(w, list)
}

// @Summary		Create an album
// @Description	Size is one of 10x10, 11x14_h, 11x14_v, 12x12, 9x12_h, 9x12_v. Users restricted from placing orders can still create and edit albums. Requires the editor or admin role. Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Accept			json
// @Produce		json
// @Param			body	body	whcc.AlbumInput	true	"The album"
// @Success		201	{object}	whcc.Album
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Failure		422	{object}	apiutil.ErrorResponse	"Validation failed; see error.fields"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/albums [post]
func (p *Plugin) createAlbum(w http.ResponseWriter, r *http.Request) error {
	var in AlbumInput
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	a, err := p.repo.CreateAlbum(r.Context(), apiutil.ActorFrom(r.Context()), in)
	if err != nil {
		return err
	}
	return apiutil.Created(w, a)
}

func (p *Plugin) albumFromPath(r *http.Request) (*Album, error) {
	id, err := apiutil.PathID(r, "id")
	if err != nil {
		return nil, err
	}
	a, err := p.repo.GetAlbum(r.Context(), id)
	return a, notFoundAs(err, "Album")
}

// @Summary		Get an album
// @Description	Requires any signed-in user (viewer or above). Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Produce		json
// @Param			id	path	int	true	"Album ID"
// @Success		200	{object}	whcc.Album
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/albums/{id} [get]
func (p *Plugin) getAlbum(w http.ResponseWriter, r *http.Request) error {
	a, err := p.albumFromPath(r)
	if err != nil {
		return err
	}
	return apiutil.OK(w, a)
}

// @Summary		Update an album
// @Description	The size can't change once the album has been opened in WHCC's editor. Requires the editor or admin role. Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Accept			json
// @Produce		json
// @Param			id		path	int				true	"Album ID"
// @Param			body	body	whcc.AlbumInput	true	"The album"
// @Success		200	{object}	whcc.Album
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Failure		422	{object}	apiutil.ErrorResponse	"Validation failed; see error.fields"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/albums/{id} [put]
func (p *Plugin) updateAlbum(w http.ResponseWriter, r *http.Request) error {
	id, err := apiutil.PathID(r, "id")
	if err != nil {
		return err
	}
	var in AlbumInput
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	a, err := p.repo.UpdateAlbum(r.Context(), apiutil.ActorFrom(r.Context()), id, in)
	if err != nil {
		return notFoundAs(err, "Album")
	}
	return apiutil.OK(w, a)
}

// @Summary		Delete an album
// @Description	Albums with a submitted order are kept. Requires the editor or admin role. Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Produce		json
// @Param			id	path	int	true	"Album ID"
// @Success		204	"No Content"
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Failure		409	{object}	apiutil.ErrorResponse	"The album has a submitted order"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/albums/{id} [delete]
func (p *Plugin) deleteAlbum(w http.ResponseWriter, r *http.Request) error {
	id, err := apiutil.PathID(r, "id")
	if err != nil {
		return err
	}
	if err := p.repo.DeleteAlbum(r.Context(), apiutil.ActorFrom(r.Context()), id); err != nil {
		return notFoundAs(err, "Album")
	}
	return apiutil.NoContent(w)
}

// ---- WHCC editor handoff -------------------------------------------------------------------

// EditorLinkResponse carries the editor URL. It is a credential: shown once to
// the browser that asked, never logged or stored.
type EditorLinkResponse struct {
	URL                 string `json:"url"`
	ConfiguredProductID string `json:"configuredProductId"`
}

func (p *Plugin) requirePublicURL() error {
	if p.publicURL() == "" {
		return &apiutil.Error{Status: 409, Code: "public_url_required",
			Message: "WHCC's editor needs an https:// address to send you back to, and to fetch photos from. An administrator can set this server's public https address in Settings → WHCC printing."}
	}
	return nil
}

// photoToken signs a short-lived public link that lets WHCC fetch one photo.
func (p *Plugin) photoToken(mediaID int64, exp time.Time) string {
	payload := strconv.FormatInt(mediaID, 10) + "." + strconv.FormatInt(exp.Unix(), 10)
	mac := hmac.New(sha256.New, p.linkKey)
	mac.Write([]byte(payload))
	return payload + "." + hex.EncodeToString(mac.Sum(nil))
}

func (p *Plugin) checkPhotoToken(tok string, now time.Time) (int64, bool) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return 0, false
	}
	mac := hmac.New(sha256.New, p.linkKey)
	mac.Write([]byte(parts[0] + "." + parts[1]))
	if !hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(parts[2])) {
		return 0, false
	}
	id, err1 := strconv.ParseInt(parts[0], 10, 64)
	exp, err2 := strconv.ParseInt(parts[1], 10, 64)
	if err1 != nil || err2 != nil || now.Unix() > exp {
		return 0, false
	}
	return id, true
}

// photoImages builds the images[] WHCC fetches into the editor's photo pool.
// It also returns the media ids it included.
func (p *Plugin) photoImages(ctx context.Context, a *Album) ([]whccapi.Image, []int64) {
	exp := time.Now().Add(30 * 24 * time.Hour) // WHCC asks for ≥7 days after submit
	var out []whccapi.Image
	var ids []int64
	for _, id := range a.PhotoMediaIDs {
		m, err := p.store.GetMedia(ctx, id)
		if err != nil || !m.IsImage() {
			continue
		}
		out = append(out, whccapi.Image{URL: p.publicURL() + "/api/v1/plugins/" + ID + "/photo/" + p.photoToken(id, exp)})
		ids = append(ids, id)
		if len(out) == 200 {
			break
		}
	}
	return out, ids
}

// ensureConfiguredProduct creates the album at WHCC once (never again: a new
// create would be a new, blank album and the design work would be lost).
func (p *Plugin) ensureConfiguredProduct(ctx context.Context, actor store.Actor, a *Album) (string, error) {
	if a.ConfiguredProductID != "" {
		return a.ConfiguredProductID, nil
	}
	cat, err := p.loadCatalog(ctx, false)
	if err != nil {
		return "", whccErr(err)
	}
	size, _ := SizeByKey(a.Size)
	sizeID, ok := resolveSize(cat.product, size)
	if !ok {
		return "", &apiutil.Error{Status: 422, Code: "size_unavailable", Message: "WHCC's catalog doesn't offer the " + size.Label + " album right now."}
	}
	sel := map[string]any{}
	for k, v := range a.Options {
		sel[k] = v
	}
	sel["size"] = sizeID
	ex, err := p.client.Step3ChooseOptions(ctx, cat.product, sel, 1)
	if err != nil {
		return "", whccErr(err)
	}
	if !ex.CanCreate || ex.CreateItem == nil {
		return "", &apiutil.Error{Status: 422, Code: "whcc_options_invalid",
			Message: "WHCC can't build these options: " + strings.TrimSpace(ex.Status.Message+" "+string(ex.Invalid))}
	}
	item := *ex.CreateItem
	var sent []int64
	item.Images, sent = p.photoImages(ctx, a)
	built, err := p.client.Step4BuildProduct(ctx, cat.product, []whccapi.CreateItem{item})
	if err != nil {
		return "", whccErr(err)
	}
	if len(built.Items) == 0 || built.Items[0].ConfiguredProductID == "" {
		return "", &apiutil.Error{Status: 502, Code: "whcc_error", Message: "WHCC didn't return the new album's id."}
	}
	cp := built.Items[0].ConfiguredProductID
	now := time.Now().UTC()
	snap := CreatedSnapshot{Selections: detailLines(built.Items[0].SelectionsSummary), UnitPrice: built.Items[0].UnitPrice,
		ProofURL: proofURL(built.Items[0].Links), CreatedAt: &now}
	if err := p.repo.SetConfiguredProduct(ctx, actor, a.ID, cp, sent, snap); err != nil {
		return "", err
	}
	// Photos are fetched after the create; wait for them before asking for the link.
	if _, err := p.client.Step4Poll(ctx, built, whccapi.PollOptions{First: 3 * time.Second, Max: 10 * time.Second, Budget: 60 * time.Second}); err != nil {
		p.log.Warn("album photos still processing", "album", a.ID, "err", err)
	}
	return cp, nil
}

func (p *Plugin) callbackURL() string {
	return p.publicURL() + "/api/v1/plugins/" + ID + "/events"
}

// @Summary		Open an album in WHCC's editor
// @Description	Creates the album at WHCC the first time (with the album's photos), then returns a one-time editor link. The link is a credential: it isn't logged or stored, and each call issues a fresh one and un-finishes the album until the editor sends you back. Users restricted from placing orders may design albums. Requires the editor or admin role. Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Produce		json
// @Param			id	path	int	true	"Album ID"
// @Success		200	{object}	whcc.EditorLinkResponse
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Failure		409	{object}	apiutil.ErrorResponse	"The public https address isn't set"
// @Failure		422	{object}	apiutil.ErrorResponse	"WHCC can't build the album's options"
// @Failure		502	{object}	apiutil.ErrorResponse	"WHCC refused the key or the request"
// @Failure		503	{object}	apiutil.ErrorResponse	"WHCC isn't configured on this server"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/albums/{id}/editor-link [post]
func (p *Plugin) editorLink(w http.ResponseWriter, r *http.Request) error {
	a, err := p.albumFromPath(r)
	if err != nil {
		return err
	}
	if a.ArchivedAt != nil {
		return errArchived
	}
	if err := p.requirePublicURL(); err != nil {
		return err
	}
	ctx, cancel := ctxTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	cp, err := p.ensureConfiguredProduct(ctx, apiutil.ActorFrom(r.Context()), a)
	if err != nil {
		return err
	}
	token := randomToken()
	if err := p.repo.StartEditor(ctx, a.ID, sha(token)); err != nil {
		return err
	}
	var req whccapi.EditLinkRequest
	ret := url.Values{"album": {strconv.FormatInt(a.ID, 10)}, "t": {token}}
	// %EDITOR_ID% is replaced by WHCC with the configured product id.
	req.Redirects.Complete = whccapi.Redirect{Text: "Back to Holocron",
		URL: p.publicURL() + "/api/v1/plugins/" + ID + "/editor-return?" + ret.Encode() + "&item=%EDITOR_ID%"}
	req.Redirects.Cancel = whccapi.Redirect{Text: "Cancel", URL: p.publicURL() + "/x/" + ID + "/albums/" + strconv.FormatInt(a.ID, 10) + "?editor=cancelled"}
	link, err := p.client.EditLink(ctx, cp, req)
	if err != nil {
		return whccErr(err)
	}
	return apiutil.OK(w, EditorLinkResponse{URL: link, ConfiguredProductID: cp})
}

// @Summary		Return from WHCC's editor
// @Description	WHCC's editor redirects the browser here when the design is finished. The one-time token must be the latest one issued for this album; it is accepted once. Redirects to the album page. No sign-in required (the token authorizes it).
// @Tags			WHCC albums
// @Param			album	query	int		true	"Album ID"
// @Param			item	query	string	true	"WHCC configured product id"
// @Param			t		query	string	true	"One-time return token"
// @Success		303	"Redirect to the album"
// @Failure		404	{object}	apiutil.ErrorResponse	"The plugin is turned off"
// @Router			/v1/plugins/whcc/editor-return [get]
func (p *Plugin) editorReturn(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	id, _ := strconv.ParseInt(q.Get("album"), 10, 64)
	result := "invalid"
	if id > 0 && q.Get("item") != "" && q.Get("t") != "" {
		if _, err := p.repo.FinishEditor(r.Context(), id, q.Get("item"), sha(q.Get("t"))); err == nil {
			result = "finished"
		}
	}
	http.Redirect(w, r, "/x/"+ID+"/albums/"+strconv.FormatInt(id, 10)+"?editor="+result, http.StatusSeeOther)
	return nil
}

// @Summary		Photo for WHCC
// @Description	Serves one album photo to WHCC through a signed, expiring link (30 days). No sign-in required (the signature authorizes it).
// @Tags			WHCC albums
// @Produce		octet-stream
// @Param			token	path	string	true	"Signed photo token"
// @Success		200	{file}	file
// @Failure		404	{object}	apiutil.ErrorResponse	"Unknown or expired link, or the plugin is turned off"
// @Router			/v1/plugins/whcc/photo/{token} [get]
func (p *Plugin) photo(w http.ResponseWriter, r *http.Request) error {
	id, ok := p.checkPhotoToken(r.PathValue("token"), time.Now())
	if !ok {
		return apiutil.NotFound("Photo")
	}
	m, err := p.store.GetMedia(r.Context(), id)
	if err != nil || !m.IsImage() {
		return apiutil.NotFound("Photo")
	}
	clean := filepath.Clean(filepath.FromSlash(m.StoragePath))
	if filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
		return apiutil.NotFound("Photo")
	}
	f, err := os.Open(filepath.Join(p.mediaDir, clean))
	if err != nil {
		return apiutil.NotFound("Photo")
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", m.MimeType)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, "", st.ModTime(), f)
	return nil
}

// ---- order preps -------------------------------------------------------------------------------

// @Summary		List an album's orders
// @Description	Prepared and placed orders for the album, newest first. Requires any signed-in user (viewer or above). Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Produce		json
// @Param			id	path	int	true	"Album ID"
// @Success		200	{array}	whcc.OrderPrep
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/albums/{id}/orders [get]
func (p *Plugin) listOrders(w http.ResponseWriter, r *http.Request) error {
	a, err := p.albumFromPath(r)
	if err != nil {
		return err
	}
	list, err := p.repo.ListOrders(r.Context(), a.ID)
	if err != nil {
		return err
	}
	return apiutil.OK(w, list)
}

// @Summary		Start an order draft
// @Description	Stages an order for the album (recipient, quantity, shipping). Nothing is sent to WHCC. Users restricted from placing orders may prepare drafts. Requires the editor or admin role. Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Accept			json
// @Produce		json
// @Param			id		path	int				true	"Album ID"
// @Param			body	body	whcc.OrderInput	true	"The order"
// @Success		201	{object}	whcc.OrderPrep
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Failure		422	{object}	apiutil.ErrorResponse	"Validation failed; see error.fields"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/albums/{id}/orders [post]
func (p *Plugin) createOrder(w http.ResponseWriter, r *http.Request) error {
	a, err := p.albumFromPath(r)
	if err != nil {
		return err
	}
	if a.ArchivedAt != nil {
		return errArchived
	}
	var in OrderInput
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	o, err := p.repo.CreateOrder(r.Context(), apiutil.ActorFrom(r.Context()), a, in)
	if err != nil {
		return err
	}
	return apiutil.Created(w, o)
}

func (p *Plugin) orderFromPath(r *http.Request) (*OrderPrep, *Album, error) {
	id, err := apiutil.PathID(r, "id")
	if err != nil {
		return nil, nil, err
	}
	o, err := p.repo.GetOrder(r.Context(), id)
	if err != nil {
		return nil, nil, notFoundAs(err, "Order")
	}
	a, err := p.repo.GetAlbum(r.Context(), o.AlbumID)
	if err != nil {
		return nil, nil, notFoundAs(err, "Album")
	}
	return o, a, nil
}

// @Summary		Edit an order draft
// @Description	Any edit returns the order to draft until it is prepared again. Orders sent to WHCC can't be edited. Requires the editor or admin role. Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Accept			json
// @Produce		json
// @Param			id		path	int				true	"Order ID"
// @Param			body	body	whcc.OrderInput	true	"The order"
// @Success		200	{object}	whcc.OrderPrep
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Failure		409	{object}	apiutil.ErrorResponse	"Already sent to WHCC"
// @Failure		422	{object}	apiutil.ErrorResponse	"Validation failed; see error.fields"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/orders/{id} [put]
func (p *Plugin) updateOrder(w http.ResponseWriter, r *http.Request) error {
	o, a, err := p.orderFromPath(r)
	if err != nil {
		return err
	}
	if a.ArchivedAt != nil {
		return errArchived
	}
	var in OrderInput
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	out, err := p.repo.UpdateOrder(r.Context(), apiutil.ActorFrom(r.Context()), a, o.ID, in)
	if err != nil {
		return err
	}
	return apiutil.OK(w, out)
}

// @Summary		Delete an order draft
// @Description	Orders sent to WHCC are kept. Requires the editor or admin role. Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Produce		json
// @Param			id	path	int	true	"Order ID"
// @Success		204	"No Content"
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Failure		409	{object}	apiutil.ErrorResponse	"Already sent to WHCC"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/orders/{id} [delete]
func (p *Plugin) deleteOrder(w http.ResponseWriter, r *http.Request) error {
	o, a, err := p.orderFromPath(r)
	if err != nil {
		return err
	}
	if a.ArchivedAt != nil {
		return errArchived
	}
	if err := p.repo.DeleteOrder(r.Context(), apiutil.ActorFrom(r.Context()), a, o.ID); err != nil {
		return err
	}
	return apiutil.NoContent(w)
}

// catalogSnapshot is stored with a prepared order.
type catalogSnapshot struct {
	ProductRef     string          `json:"productRef"`
	ProductName    string          `json:"productName"`
	Size           string          `json:"size"`
	SizeLabel      string          `json:"sizeLabel"`
	WhccSizeID     string          `json:"whccSizeId"`
	CoverTemplate  string          `json:"coverTemplate"`
	Selections     map[string]any  `json:"selections"`
	CatalogPrice   json.RawMessage `json:"catalogPrice,omitempty"`
	PriceExcludes  []string        `json:"priceExcludes,omitempty"`
	ItemStatus     string          `json:"itemStatus,omitempty"`
	ItemSummary    []string        `json:"itemSummary,omitempty"`
	ItemValidation []string        `json:"itemValidation,omitempty"`
}

// pricingSnapshot is the WHCC calculate result stored with a prepared order.
type pricingSnapshot struct {
	TotalPrice       json.RawMessage          `json:"totalPrice,omitempty"`
	ShippingType     string                   `json:"shippingType,omitempty"`
	ShippingPriority string                   `json:"shippingPriority,omitempty"`
	ShippingOptions  []whccapi.ShippingOption `json:"shippingOptions"`
	Items            json.RawMessage          `json:"items,omitempty"`
	IsValidForSubmit bool                     `json:"isValidForSubmit"`
	CalculatedAt     time.Time                `json:"calculatedAt"`
}

// @Summary		Prepare an order
// @Description	Checks the order with WHCC without submitting it: the album's WHCC item and design status, the catalog price for its size and options, and WHCC's price and validation for the whole basket (calculate). The result is saved with the order; it becomes prepared only when WHCC says it can be submitted. Users restricted from placing orders may prepare orders. Requires the editor or admin role. Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Produce		json
// @Param			id	path	int	true	"Order ID"
// @Success		200	{object}	whcc.OrderPrep
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Failure		409	{object}	apiutil.ErrorResponse	"Already sent to WHCC"
// @Failure		502	{object}	apiutil.ErrorResponse	"WHCC refused the key or the request"
// @Failure		503	{object}	apiutil.ErrorResponse	"WHCC isn't configured on this server"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/orders/{id}/prepare [post]
func (p *Plugin) prepareOrder(w http.ResponseWriter, r *http.Request) error {
	o, a, err := p.orderFromPath(r)
	if err != nil {
		return err
	}
	if a.ArchivedAt != nil {
		return errArchived
	}
	if o.IdempotencyKey != "" || o.State == StateSubmitted {
		return store.ConflictError("this order has already been sent to WHCC")
	}
	ctx, cancel := ctxTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	actor := apiutil.ActorFrom(r.Context())
	issues := []string{}
	size, _ := SizeByKey(a.Size)
	snap := catalogSnapshot{ProductRef: AlbumProductRef, Size: a.Size, SizeLabel: size.Label, CoverTemplate: a.CoverTemplate, Selections: map[string]any{}}
	for k, v := range a.Options {
		snap.Selections[k] = v
	}
	cat, err := p.loadCatalog(ctx, false)
	if err != nil {
		return whccErr(err)
	}
	snap.ProductName = cat.product.Name
	if id, ok := resolveSize(cat.product, size); ok {
		snap.WhccSizeID = id
		snap.Selections["size"] = id
		ex, err := p.client.Step3ChooseOptions(ctx, cat.product, snap.Selections, o.Quantity)
		if err != nil {
			return whccErr(err)
		}
		if ex.Price != nil {
			snap.CatalogPrice, snap.PriceExcludes = ex.Price.Total, ex.Price.Excludes
		}
		if len(ex.Invalid) > 2 { // anything but {}
			issues = append(issues, "WHCC can't build some of the album's options: "+string(ex.Invalid))
		}
	} else {
		issues = append(issues, "WHCC's catalog doesn't offer the "+size.Label+" album right now.")
	}

	pricing := pricingSnapshot{ShippingOptions: []whccapi.ShippingOption{}, CalculatedAt: time.Now().UTC()}
	req := whccapi.SubmissionRequest{Instructions: o.Instructions, Reference: o.Reference}
	if a.ConfiguredProductID == "" {
		issues = append(issues, "Open the album in WHCC's editor and design it before ordering.")
	} else {
		if got, err := p.client.PollIDs(ctx, []string{a.ConfiguredProductID}); err != nil {
			return whccErr(err)
		} else if len(got.Items) > 0 {
			it := got.Items[0]
			snap.ItemStatus = it.Status
			for _, s := range it.SelectionsSummary {
				snap.ItemSummary = append(snap.ItemSummary, strings.TrimSpace(s.Name+": "+s.Description))
			}
			for _, v := range it.ValidationSummary {
				snap.ItemValidation = append(snap.ItemValidation, v.Message)
			}
		}
		if a.EditorState != "finished" {
			issues = append(issues, "Finish the design in WHCC's editor (use its finish button to come back here).")
		}
		req.Items = []whccapi.SubmissionItem{{ConfiguredProductID: a.ConfiguredProductID, Quantity: o.Quantity}}
		req.Shipping = &whccapi.Shipping{Priority: o.ShippingPriority}
		if miss := missingAddress(o.Recipient); len(miss) == 0 {
			addr := o.Recipient
			req.Shipping.Address = &addr
		} else {
			issues = append(issues, "Add the recipient's "+strings.Join(miss, ", ")+".")
		}
		calc, err := p.client.Step5Calculate(ctx, req)
		if err != nil {
			var api *whccapi.APIError
			if !errors.As(err, &api) || api.Status != 400 {
				return whccErr(err)
			}
			issues = append(issues, "WHCC: "+api.Error())
		} else {
			pricing.TotalPrice, pricing.ShippingType, pricing.ShippingPriority = calc.TotalPrice, calc.ShippingType, calc.ShippingPriority
			pricing.ShippingOptions = append(pricing.ShippingOptions, calc.Options.Shipping...)
			pricing.IsValidForSubmit = calc.Validation.IsValidForSubmit
			items, _ := json.Marshal(calc.Items)
			pricing.Items = items
			for _, it := range calc.Items {
				if !it.IsValidForOrder {
					for _, v := range it.ValidationSummary {
						issues = append(issues, "WHCC: "+v.Message)
					}
				}
			}
			if o.ShippingPriority == "" {
				issues = append(issues, "Choose a shipping method.")
			}
			if !calc.Validation.IsValidForSubmit && len(issues) == 0 {
				issues = append(issues, "WHCC says this order can't be submitted yet.")
			}
		}
	}
	valid := len(issues) == 0 && pricing.IsValidForSubmit
	state := StateDraft
	if valid {
		state = StatePrepared
	}
	assets := map[string]any{"configuredProductId": a.ConfiguredProductID, "photoMediaIds": a.PhotoMediaIDs,
		"editorState": a.EditorState, "editorFinishedAt": a.EditorFinishedAt}
	out, err := p.repo.SavePrepared(ctx, actor, a, o.ID, PreparedSnapshot{State: state, Catalog: snap, Pricing: pricing,
		Validation: Validation{IsValidForSubmit: valid, Issues: issues}, Assets: assets, Request: req})
	if err != nil {
		return err
	}
	return apiutil.OK(w, out)
}

// SubmitRequest is the body of POST /orders/{id}/submit.
type SubmitRequest struct {
	// Confirm must be true: placing an order is an explicit step.
	Confirm bool `json:"confirm"`
}

// @Summary		Place an order with WHCC
// @Description	Submits a prepared order to WHCC (test host) under the account's WHCC account. Refused with 403 order_placement_restricted, before WHCC is contacted, for users an administrator restricted, viewers, and requests without a user. Requires confirm: true. The Idempotency-Key is saved with the order before sending and reused on retry, so a lost response can't place the order twice. Requires the editor or admin role. Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Accept			json
// @Produce		json
// @Param			id		path	int					true	"Order ID"
// @Param			body	body	whcc.SubmitRequest	true	"Confirmation"
// @Success		200	{object}	whcc.OrderPrep
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request, or not confirmed"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Order placement is restricted for this user (order_placement_restricted)"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Failure		409	{object}	apiutil.ErrorResponse	"The order isn't prepared, or was already placed"
// @Failure		502	{object}	apiutil.ErrorResponse	"WHCC refused the key or the request, or couldn't be reached (safe to retry)"
// @Failure		503	{object}	apiutil.ErrorResponse	"WHCC isn't configured on this server"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/orders/{id}/submit [post]
func (p *Plugin) submitOrder(w http.ResponseWriter, r *http.Request) error {
	// Permission first: a restricted user never reaches WHCC, whatever the body says.
	perm := p.permission(r.Context(), apiutil.UserFrom(r.Context()))
	if !perm.CanPlaceOrder {
		return errOrderRestricted(perm.Reason)
	}
	var in SubmitRequest
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	if !in.Confirm {
		return &apiutil.Error{Status: 400, Code: "confirmation_required", Message: "Confirm that you want to place this order (confirm: true)."}
	}
	o, a, err := p.orderFromPath(r)
	if err != nil {
		return err
	}
	if a.ArchivedAt != nil {
		return errArchived
	}
	if o.State != StatePrepared || len(o.request.Items) == 0 {
		return store.ConflictError("only a prepared order can be placed; prepare it again first")
	}
	actor := apiutil.ActorFrom(r.Context())
	ctx, cancel := ctxTimeout(r.Context(), 90*time.Second)
	defer cancel()
	key, err := p.repo.ReserveSubmit(ctx, actor, o.ID, "holocron-order-"+strconv.FormatInt(o.ID, 10)+"-"+randomToken()[:16])
	if err != nil {
		return err
	}
	sub, err := p.client.Step6Submit(ctx, nil, o.request, key)
	if err != nil {
		if retryable(err) {
			// The order stays prepared with its saved key: retrying sends the same key.
			e := whccErr(err).(*apiutil.Error)
			e.Message += " The order wasn't confirmed; Place order again is safe (the same Idempotency-Key is reused)."
			return e
		}
		var auth *whccapi.AuthError
		if errors.As(err, &auth) || errors.Is(err, whccapi.ErrMissingKey) {
			return whccErr(err)
		}
		out, saveErr := p.repo.SaveSubmitted(ctx, actor, a, o.ID, StateFailed, nil, err.Error())
		if saveErr != nil {
			return saveErr
		}
		return apiutil.OK(w, out)
	}
	out, err := p.repo.SaveSubmitted(ctx, actor, a, o.ID, StateSubmitted, sub, "")
	if err != nil {
		return err
	}
	// A submission that fails before any order exists sends no event, so read it
	// once it has settled (a few spaced reads, not a loop).
	go p.reconcile(o.ID, sub)
	return apiutil.OK(w, out)
}

func (p *Plugin) reconcile(orderID int64, sub *whccapi.Submission) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	detail := sub.Actions["detail"]
	got, err := p.client.Step7ReadWhenSettled(ctx, &detail, sub.ID, []time.Duration{3 * time.Second, 15 * time.Second, 60 * time.Second})
	if err != nil || got == nil {
		p.log.Warn("reading WHCC submission", "order", orderID, "err", err)
		return
	}
	if err := p.repo.UpdateSubmission(ctx, orderID, got); err != nil {
		p.log.Warn("saving WHCC submission status", "order", orderID, "err", err)
	}
}

// @Summary		Refresh an order's WHCC status
// @Description	Reads the order's WHCC submission once (status and orders). Requires the editor or admin role. Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Produce		json
// @Param			id	path	int	true	"Order ID"
// @Success		200	{object}	whcc.OrderPrep
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Failure		409	{object}	apiutil.ErrorResponse	"Not submitted yet"
// @Failure		502	{object}	apiutil.ErrorResponse	"WHCC refused the key or the request"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/orders/{id}/refresh [post]
func (p *Plugin) refreshOrder(w http.ResponseWriter, r *http.Request) error {
	o, _, err := p.orderFromPath(r)
	if err != nil {
		return err
	}
	if o.SubmissionID == "" {
		return store.ConflictError("this order hasn't been submitted")
	}
	ctx, cancel := ctxTimeout(r.Context(), 30*time.Second)
	defer cancel()
	got, err := p.client.Step7GetSubmission(ctx, nil, o.SubmissionID)
	if err != nil {
		return whccErr(err)
	}
	if err := p.repo.UpdateSubmission(ctx, o.ID, got); err != nil {
		return err
	}
	out, err := p.repo.GetOrder(ctx, o.ID)
	if err != nil {
		return err
	}
	return apiutil.OK(w, out)
}

// ---- order-placement restrictions --------------------------------------------------------

// RestrictionRow is one user's order-placement permission.
type RestrictionRow struct {
	User          store.UserRef `json:"user"`
	Role          store.Role    `json:"role"`
	Status        string        `json:"status"`
	CanEdit       bool          `json:"canEdit"`
	CanPlaceOrder bool          `json:"canPlaceOrder"`
	Restricted    bool          `json:"restricted"`
}

// @Summary		Order-placement permissions
// @Description	Every user with whether they may place WHCC orders. Restricted users keep view and edit access to albums. Requires the admin role. Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Produce		json
// @Success		200	{array}	whcc.RestrictionRow
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/restrictions [get]
func (p *Plugin) listRestrictions(w http.ResponseWriter, r *http.Request) error {
	users, err := p.store.ListUsers(r.Context())
	if err != nil {
		return err
	}
	blocked, err := p.repo.BlockedSet(r.Context())
	if err != nil {
		return err
	}
	out := []RestrictionRow{}
	for _, u := range users {
		edit := u.Role.Rank() >= store.RoleEditor.Rank()
		out = append(out, RestrictionRow{User: *u.Ref(), Role: u.Role, Status: string(u.Status), CanEdit: edit,
			Restricted: blocked[u.ID], CanPlaceOrder: edit && !blocked[u.ID]})
	}
	return apiutil.OK(w, out)
}

// RestrictionInput is the body of PUT /restrictions/{userId}.
type RestrictionInput struct {
	CanPlaceOrder bool `json:"canPlaceOrder"`
}

// @Summary		Allow or restrict placing orders
// @Description	Sets whether a user may place WHCC orders. A restricted user can still view and edit albums and prepare orders. Audited. Requires the admin role. Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Accept			json
// @Produce		json
// @Param			userId	path	int						true	"User ID"
// @Param			body	body	whcc.RestrictionInput	true	"Permission"
// @Success		200	{object}	whcc.RestrictionRow
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/restrictions/{userId} [put]
func (p *Plugin) setRestriction(w http.ResponseWriter, r *http.Request) error {
	id, err := apiutil.PathID(r, "userId")
	if err != nil {
		return err
	}
	var in RestrictionInput
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	u, err := p.store.GetUser(r.Context(), id)
	if err != nil {
		return notFoundAs(err, "User")
	}
	if err := p.repo.SetCanPlaceOrder(r.Context(), apiutil.ActorFrom(r.Context()), u, in.CanPlaceOrder); err != nil {
		return err
	}
	blocked, err := p.repo.Blocked(r.Context(), u.ID)
	if err != nil {
		return err
	}
	edit := u.Role.Rank() >= store.RoleEditor.Rank()
	return apiutil.OK(w, RestrictionRow{User: *u.Ref(), Role: u.Role, Status: string(u.Status), CanEdit: edit, Restricted: blocked, CanPlaceOrder: edit && !blocked})
}

// ---- events -----------------------------------------------------------------------------------

// @Summary		WHCC order events (webhook)
// @Description	Receives WHCC event deliveries. Each is verified with WHCC-Signature (HMAC-SHA256 over "t.<raw body>" with the signing secret in WHCC_WEBHOOK_SIGNING_SECRET, any v1 value, constant-time, 5-minute tolerance), deduplicated on ConfirmationId + SequenceNumber + EventType, and matched to the order whose submission produced it. No sign-in required (the signature authorizes it).
// @Tags			WHCC albums
// @Accept			json
// @Produce		json
// @Param			WHCC-Signature	header	string	true	"t=<unix>,v1=<hex>"
// @Success		200	{object}	map[string]bool
// @Failure		400	{object}	apiutil.ErrorResponse	"Not a WHCC event body"
// @Failure		401	{object}	apiutil.ErrorResponse	"The signature doesn't verify"
// @Failure		404	{object}	apiutil.ErrorResponse	"The plugin is turned off"
// @Failure		503	{object}	apiutil.ErrorResponse	"No signing secret configured (WHCC retries)"
// @Router			/v1/plugins/whcc/events [post]
func (p *Plugin) receiveEvent(w http.ResponseWriter, r *http.Request) error {
	if len(p.cfg.WebhookSecrets) == 0 {
		return &apiutil.Error{Status: 503, Code: "webhook_not_configured", Message: EnvWebhookSecret + " isn't set on this server."}
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return apiutil.BadRequest("unreadable body")
	}
	if err := whccapi.VerifySignature(r.Header.Get("WHCC-Signature"), body, p.cfg.WebhookSecrets, time.Now(), 5*time.Minute); err != nil {
		return &apiutil.Error{Status: 401, Code: "bad_signature", Message: "WHCC-Signature doesn't verify."}
	}
	ev, err := whccapi.ParseEvent(body)
	if err != nil {
		return apiutil.BadRequest("not a WHCC event: %v", err)
	}
	isNew, prepID, err := p.repo.RecordEvent(r.Context(), ev, body)
	if err != nil {
		return err
	}
	if isNew && prepID > 0 && ev.EventType == "order.rejected" {
		_ = p.repo.MarkRejected(r.Context(), prepID)
	}
	return apiutil.OK(w, map[string]bool{"received": true, "duplicate": !isNew, "matched": prepID > 0})
}

// ---- account event subscription ---------------------------------------------------------------

// SubscriptionRow describes one of the account's WHCC event subscriptions.
type SubscriptionRow struct {
	ID          string   `json:"id"`
	CallbackURI string   `json:"callbackUri"`
	EventTypes  []string `json:"eventTypes"`
	Version     int      `json:"version"`
	Status      string   `json:"status"`
	Description string   `json:"description"`
	ForThisApp  bool     `json:"forThisApp"`
	Reusable    bool     `json:"reusable"`
}

// SubscriptionResponse is the account's subscriptions and this app's handler.
type SubscriptionResponse struct {
	CallbackURI   string            `json:"callbackUri"`
	SecretSet     bool              `json:"secretSet"`
	Subscriptions []SubscriptionRow `json:"subscriptions"`
	Notes         []string          `json:"notes,omitempty"`
	Created       bool              `json:"created,omitempty"`
}

func (p *Plugin) secretAvailable(ctx context.Context) func(id string) bool {
	return func(id string) bool {
		h := p.repo.SubscriptionSecretHash(ctx, id)
		if h == "" {
			return false
		}
		for _, s := range p.cfg.WebhookSecrets {
			if hmac.Equal([]byte(sha(s)), []byte(h)) {
				return true
			}
		}
		return false
	}
}

func (p *Plugin) subscriptionResponse(ctx context.Context) (*SubscriptionResponse, error) {
	resp := &SubscriptionResponse{SecretSet: len(p.cfg.WebhookSecrets) > 0, Subscriptions: []SubscriptionRow{}}
	if p.publicURL() != "" {
		resp.CallbackURI = p.callbackURL()
	}
	subs, err := p.client.ListSubscriptions(ctx)
	if err != nil {
		return nil, err
	}
	reuse, why := whccapi.ChooseSubscription(subs, resp.CallbackURI, p.secretAvailable(ctx))
	resp.Notes = why
	for _, s := range subs {
		desc := ""
		if s.Description != nil {
			desc = *s.Description
		}
		resp.Subscriptions = append(resp.Subscriptions, SubscriptionRow{ID: s.ID, CallbackURI: s.Destination.CallbackURI, EventTypes: s.EventTypes,
			Version: s.Destination.Version, Status: s.Status, Description: desc, ForThisApp: resp.CallbackURI != "" && s.Destination.CallbackURI == resp.CallbackURI,
			Reusable: reuse != nil && reuse.ID == s.ID})
	}
	return resp, nil
}

// @Summary		Account event subscriptions
// @Description	Lists the WHCC account's event subscriptions (never their secrets) and which one, if any, this server can reuse. Requires the admin role. Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Produce		json
// @Success		200	{object}	whcc.SubscriptionResponse
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Failure		502	{object}	apiutil.ErrorResponse	"WHCC refused the key or the request"
// @Failure		503	{object}	apiutil.ErrorResponse	"WHCC isn't configured on this server"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/subscription [get]
func (p *Plugin) getSubscription(w http.ResponseWriter, r *http.Request) error {
	ctx, cancel := ctxTimeout(r.Context(), 30*time.Second)
	defer cancel()
	resp, err := p.subscriptionResponse(ctx)
	if err != nil {
		return whccErr(err)
	}
	return apiutil.OK(w, resp)
}

// @Summary		Set up the account event subscription
// @Description	Lists the account's subscriptions first and reuses one that points at this server's handler, selects order.accepted, order.rejected, order.shipped and order.cancelled, uses payload version 2, and whose signing secret is the one in WHCC_WEBHOOK_SIGNING_SECRET. Otherwise creates one with that secret and enables it. Run once per integration, never per order; nothing is ever deleted here. Requires the admin role. Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Produce		json
// @Success		200	{object}	whcc.SubscriptionResponse
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Failure		409	{object}	apiutil.ErrorResponse	"WHCC_PUBLIC_BASE_URL or WHCC_WEBHOOK_SIGNING_SECRET isn't set"
// @Failure		502	{object}	apiutil.ErrorResponse	"WHCC refused the key or the request"
// @Failure		503	{object}	apiutil.ErrorResponse	"WHCC isn't configured on this server"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/subscription [post]
func (p *Plugin) ensureSubscription(w http.ResponseWriter, r *http.Request) error {
	if err := p.requirePublicURL(); err != nil {
		return err
	}
	if len(p.cfg.WebhookSecrets) == 0 {
		return &apiutil.Error{Status: 409, Code: "webhook_secret_required",
			Message: "Set " + EnvWebhookSecret + " (32–255 printable characters, no spaces) so deliveries can be verified."}
	}
	ctx, cancel := ctxTimeout(r.Context(), 60*time.Second)
	defer cancel()
	secret := p.cfg.WebhookSecrets[0]
	res, err := p.client.EnsureSubscription(ctx, p.callbackURL(), "Family Holocron WHCC Albums", secret,
		"holocron-"+sha(p.callbackURL() + "|" + sha(secret))[:32], p.secretAvailable(ctx))
	if res != nil && res.Created && res.Subscription != nil && res.Subscription.ID != "" {
		if e := p.repo.RememberSubscription(ctx, res.Subscription.ID, p.callbackURL(), sha(secret)); e != nil {
			return e
		}
	}
	if err != nil {
		return whccErr(err)
	}
	resp, err := p.subscriptionResponse(ctx)
	if err != nil {
		return whccErr(err)
	}
	resp.Created = res.Created
	return apiutil.OK(w, resp)
}

// TestEventRequest is the body of POST /subscription/test.
type TestEventRequest struct {
	EventType      string `json:"eventType"`
	ConfirmationID string `json:"confirmationId,omitempty"`
}

// @Summary		Send a test event
// @Description	Asks WHCC (test host) to send a signed test event through this server's subscription. Requires the admin role. Requires the WHCC Albums plugin to be on (404 otherwise).
// @Tags			WHCC albums
// @Accept			json
// @Produce		json
// @Param			body	body	whcc.TestEventRequest	true	"Event type (default order.accepted)"
// @Success		202	{object}	map[string]string
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Not found, or the plugin is turned off"
// @Failure		409	{object}	apiutil.ErrorResponse	"No reusable subscription for this server yet"
// @Failure		502	{object}	apiutil.ErrorResponse	"WHCC refused the key or the request"
// @Security		BearerAuth
// @Router			/v1/plugins/whcc/subscription/test [post]
func (p *Plugin) testSubscription(w http.ResponseWriter, r *http.Request) error {
	var in TestEventRequest
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	if in.EventType == "" {
		in.EventType = "order.accepted"
	}
	ctx, cancel := ctxTimeout(r.Context(), 30*time.Second)
	defer cancel()
	resp, err := p.subscriptionResponse(ctx)
	if err != nil {
		return whccErr(err)
	}
	for _, s := range resp.Subscriptions {
		if s.Reusable {
			if err := p.client.SendTestEvent(ctx, s.ID, in.EventType, in.ConfirmationID); err != nil {
				return whccErr(err)
			}
			return apiutil.WriteJSON(w, http.StatusAccepted, map[string]string{"queued": in.EventType, "subscriptionId": s.ID})
		}
	}
	return store.ConflictError("set up this server's event subscription first")
}
