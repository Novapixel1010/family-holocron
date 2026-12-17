package whcc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/novapixel1010/family-holocron/plugins/whcc/whccapi"
	"github.com/novapixel1010/family-holocron/store"
)

type repo struct{ db store.PluginDB }

type scanner interface{ Scan(dest ...any) error }

func unixPtr(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.Unix(v.Int64, 0).UTC()
	return &t
}

func nullID(id int64) any {
	if id <= 0 {
		return nil
	}
	return id
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	}
	return err
}

// ---- albums -------------------------------------------------------------------

const albumCols = `id, title, size, cover_template, options, photo_media_ids, notes, configured_product_id,
	editor_state, editor_finished_at, created_at, updated_at, sent_photo_media_ids, whcc_snapshot, archived_at`

func scanAlbum(s scanner) (*Album, error) {
	a := &Album{}
	var opts, photos, sent, snap string
	var finished, archived sql.NullInt64
	var c, u int64
	if err := s.Scan(&a.ID, &a.Title, &a.Size, &a.CoverTemplate, &opts, &photos, &a.Notes, &a.ConfiguredProductID,
		&a.EditorState, &finished, &c, &u, &sent, &snap, &archived); err != nil {
		return nil, notFound(err)
	}
	_ = json.Unmarshal([]byte(opts), &a.Options)
	_ = json.Unmarshal([]byte(photos), &a.PhotoMediaIDs)
	_ = json.Unmarshal([]byte(sent), &a.SentPhotoMediaIDs)
	_ = json.Unmarshal([]byte(snap), &a.whccSnapshot)
	if a.SentPhotoMediaIDs == nil {
		a.SentPhotoMediaIDs = []int64{}
	}
	if a.Options == nil {
		a.Options = map[string]any{}
	}
	if a.PhotoMediaIDs == nil {
		a.PhotoMediaIDs = []int64{}
	}
	if sz, ok := SizeByKey(a.Size); ok {
		a.SizeLabel = sz.Label
	}
	a.EditorFinishedAt = unixPtr(finished)
	a.ArchivedAt = unixPtr(archived)
	a.CreatedAt, a.UpdatedAt = time.Unix(c, 0).UTC(), time.Unix(u, 0).UTC()
	return a, nil
}

func (r *repo) GetAlbum(ctx context.Context, id int64) (*Album, error) {
	return scanAlbum(r.db.QueryRow(ctx, `SELECT `+albumCols+` FROM plg_whcc_album WHERE id = ?`, id))
}

// ListAlbums lists active albums, or archived ones when archived is true.
func (r *repo) ListAlbums(ctx context.Context, archived bool) ([]*Album, error) {
	cond := "archived_at IS NULL"
	if archived {
		cond = "archived_at IS NOT NULL"
	}
	rows, err := r.db.Query(ctx, `SELECT `+albumCols+` FROM plg_whcc_album WHERE `+cond+` ORDER BY updated_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Album{}
	for rows.Next() {
		a, err := scanAlbum(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func albumAudit(action string, a *Album, changes map[string]store.FieldChange, summary string) store.AuditEntry {
	return store.AuditEntry{Action: action, EntityType: EntityAlbum, EntityID: a.ID, EntityLabel: a.Title, Changes: changes, Summary: summary}
}

func albumView(a *Album) map[string]any {
	if a == nil {
		return nil
	}
	return map[string]any{"title": a.Title, "size": a.SizeLabel, "coverTemplate": a.CoverTemplate, "options": a.Options,
		"photos": len(a.PhotoMediaIDs), "notes": a.Notes}
}

func (r *repo) CreateAlbum(ctx context.Context, actor store.Actor, in AlbumInput) (*Album, error) {
	if err := in.Normalize(); err != nil {
		return nil, err
	}
	var out *Album
	err := r.db.WriteTx(ctx, actor, func(tx *sql.Tx, audit func(store.AuditEntry) error) error {
		now := time.Now().Unix()
		opts, _ := json.Marshal(in.Options)
		photos, _ := json.Marshal(in.PhotoMediaIDs)
		res, err := tx.ExecContext(ctx, `INSERT INTO plg_whcc_album (title, size, cover_template, options, photo_media_ids, notes,
			created_by_user_id, updated_by_user_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			in.Title, in.Size, in.CoverTemplate, string(opts), string(photos), in.Notes, nullID(actor.UserID), nullID(actor.UserID), now, now)
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		if out, err = scanAlbum(tx.QueryRowContext(ctx, `SELECT `+albumCols+` FROM plg_whcc_album WHERE id = ?`, id)); err != nil {
			return err
		}
		return audit(albumAudit(store.ActionCreate, out, store.Diff(nil, albumView(out)), ""))
	})
	return out, err
}

// UpdateAlbum saves the album's fields. Its WHCC configured product is kept:
// recreating it would lose the design done in WHCC's editor.
func (r *repo) UpdateAlbum(ctx context.Context, actor store.Actor, id int64, in AlbumInput) (*Album, error) {
	if err := in.Normalize(); err != nil {
		return nil, err
	}
	var out *Album
	err := r.db.WriteTx(ctx, actor, func(tx *sql.Tx, audit func(store.AuditEntry) error) error {
		before, err := scanAlbum(tx.QueryRowContext(ctx, `SELECT `+albumCols+` FROM plg_whcc_album WHERE id = ?`, id))
		if err != nil {
			return err
		}
		if before.ArchivedAt != nil {
			return errArchived
		}
		if before.ConfiguredProductID != "" && before.Size != in.Size {
			return &store.ValidationError{Message: "This album has already been opened in WHCC's editor, so its size can no longer change. Change the size in WHCC's editor, or start the album over at WHCC.",
				Fields: map[string]string{"size": "can't change after the album was opened in WHCC's editor"}}
		}
		// WHCC's API can't add photos to an album that already exists there, so a
		// changed selection would silently never reach the editor.
		if before.ConfiguredProductID != "" && !sameIDs(before.PhotoMediaIDs, in.PhotoMediaIDs) {
			return &store.ValidationError{Message: "This album's photos were already sent to WHCC. Upload more photos inside WHCC's editor, or start the album over at WHCC.",
				Fields: map[string]string{"photoMediaIds": "can't change after the album was opened in WHCC's editor"}}
		}
		opts, _ := json.Marshal(in.Options)
		photos, _ := json.Marshal(in.PhotoMediaIDs)
		if _, err := tx.ExecContext(ctx, `UPDATE plg_whcc_album SET title = ?, size = ?, cover_template = ?, options = ?, photo_media_ids = ?,
			notes = ?, updated_by_user_id = ?, updated_at = ? WHERE id = ?`,
			in.Title, in.Size, in.CoverTemplate, string(opts), string(photos), in.Notes, nullID(actor.UserID), time.Now().Unix(), id); err != nil {
			return err
		}
		if out, err = scanAlbum(tx.QueryRowContext(ctx, `SELECT `+albumCols+` FROM plg_whcc_album WHERE id = ?`, id)); err != nil {
			return err
		}
		changes := store.Diff(albumView(before), albumView(out))
		if len(changes) == 0 {
			return nil
		}
		return audit(albumAudit(store.ActionUpdate, out, changes, ""))
	})
	return out, err
}

func (r *repo) DeleteAlbum(ctx context.Context, actor store.Actor, id int64) error {
	return r.db.WriteTx(ctx, actor, func(tx *sql.Tx, audit func(store.AuditEntry) error) error {
		before, err := scanAlbum(tx.QueryRowContext(ctx, `SELECT `+albumCols+` FROM plg_whcc_album WHERE id = ?`, id))
		if err != nil {
			return err
		}
		var submitted int
		// Any order that was sent to WHCC (whatever happened next) keeps its album.
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM plg_whcc_order_prep WHERE album_id = ?
			AND (state = 'submitted' OR idempotency_key <> '' OR submission_id <> '')`, id).Scan(&submitted); err != nil {
			return err
		}
		if submitted > 0 {
			return store.ConflictError("this album has an order that was sent to WHCC; keep it for the order's records")
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM plg_whcc_album WHERE id = ?`, id); err != nil {
			return err
		}
		return audit(albumAudit(store.ActionDelete, before, store.Diff(albumView(before), nil), ""))
	})
}

func sameIDs(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[int64]bool{}
	for _, x := range a {
		seen[x] = true
	}
	for _, x := range b {
		if !seen[x] {
			return false
		}
	}
	return true
}

// SetConfiguredProduct records the WHCC configured product created for the album
// and the photos that were sent with it.
func (r *repo) SetConfiguredProduct(ctx context.Context, actor store.Actor, id int64, cpID string, sent []int64, snap CreatedSnapshot) error {
	if sent == nil {
		sent = []int64{}
	}
	sentJSON, _ := json.Marshal(sent)
	snapJSON, _ := json.Marshal(snap)
	return r.db.WriteTx(ctx, actor, func(tx *sql.Tx, audit func(store.AuditEntry) error) error {
		res, err := tx.ExecContext(ctx, `UPDATE plg_whcc_album SET configured_product_id = ?, sent_photo_media_ids = ?, whcc_snapshot = ?, updated_at = ? WHERE id = ? AND configured_product_id = ''`,
			cpID, string(sentJSON), string(snapJSON), time.Now().Unix(), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return store.ConflictError("the album already has a WHCC item")
		}
		a, err := scanAlbum(tx.QueryRowContext(ctx, `SELECT `+albumCols+` FROM plg_whcc_album WHERE id = ?`, id))
		if err != nil {
			return err
		}
		return audit(albumAudit(store.ActionUpdate, a, nil, "Created the album at WHCC ("+cpID+")"))
	})
}

// errArchived refuses changes to an archived album.
var errArchived = store.ConflictError("this album is archived; unarchive it to change it")

// SetArchived archives or unarchives an album. Archiving keeps the album and its
// orders (including ones sent to WHCC) and makes it read-only.
func (r *repo) SetArchived(ctx context.Context, actor store.Actor, id int64, archived bool) (*Album, error) {
	var out *Album
	err := r.db.WriteTx(ctx, actor, func(tx *sql.Tx, audit func(store.AuditEntry) error) error {
		before, err := scanAlbum(tx.QueryRowContext(ctx, `SELECT `+albumCols+` FROM plg_whcc_album WHERE id = ?`, id))
		if err != nil {
			return err
		}
		if (before.ArchivedAt != nil) == archived {
			out = before
			return nil
		}
		var at any
		if archived {
			at = time.Now().Unix()
		}
		if _, err := tx.ExecContext(ctx, `UPDATE plg_whcc_album SET archived_at = ?, updated_by_user_id = ?, updated_at = ? WHERE id = ?`,
			at, nullID(actor.UserID), time.Now().Unix(), id); err != nil {
			return err
		}
		if out, err = scanAlbum(tx.QueryRowContext(ctx, `SELECT `+albumCols+` FROM plg_whcc_album WHERE id = ?`, id)); err != nil {
			return err
		}
		summary := "Archived the album"
		if !archived {
			summary = "Unarchived the album"
		}
		return audit(albumAudit(store.ActionUpdate, out, nil, summary))
	})
	return out, err
}

// StartOver forgets the album's WHCC item so the next "Design in WHCC editor"
// creates a new one with the current size and photos. The layout done in WHCC's
// editor stays on the old item and is not carried over. Refused once an order
// for the album was sent; staged orders go back to draft.
func (r *repo) StartOver(ctx context.Context, actor store.Actor, id int64) (*Album, error) {
	var out *Album
	err := r.db.WriteTx(ctx, actor, func(tx *sql.Tx, audit func(store.AuditEntry) error) error {
		before, err := scanAlbum(tx.QueryRowContext(ctx, `SELECT `+albumCols+` FROM plg_whcc_album WHERE id = ?`, id))
		if err != nil {
			return err
		}
		if before.ConfiguredProductID == "" {
			return store.ConflictError("this album hasn't been created at WHCC yet")
		}
		var sent int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM plg_whcc_order_prep WHERE album_id = ?
			AND (state = 'submitted' OR idempotency_key <> '' OR submission_id <> '')`, id).Scan(&sent); err != nil {
			return err
		}
		if sent > 0 {
			return store.ConflictError("an order for this album was already sent to WHCC, so its design can't be replaced; create a new album instead")
		}
		now := time.Now().Unix()
		if _, err := tx.ExecContext(ctx, `UPDATE plg_whcc_album SET configured_product_id = '', sent_photo_media_ids = '[]', whcc_snapshot = '{}', editor_state = 'not_started',
			editor_token_hash = '', editor_finished_at = NULL, updated_by_user_id = ?, updated_at = ? WHERE id = ?`, nullID(actor.UserID), now, id); err != nil {
			return err
		}
		v, _ := json.Marshal(Validation{Issues: []string{"The album was started over at WHCC. Design it in WHCC's editor, then check this order again."}})
		if _, err := tx.ExecContext(ctx, `UPDATE plg_whcc_order_prep SET state = 'draft', validation = ?, updated_at = ? WHERE album_id = ? AND state IN ('draft','prepared')`,
			string(v), now, id); err != nil {
			return err
		}
		if out, err = scanAlbum(tx.QueryRowContext(ctx, `SELECT `+albumCols+` FROM plg_whcc_album WHERE id = ?`, id)); err != nil {
			return err
		}
		return audit(albumAudit(store.ActionUpdate, out, nil, "Started the album over at WHCC (replaced "+before.ConfiguredProductID+"; its layout is not carried over)"))
	})
	return out, err
}

// StartEditor records a fresh one-time return token (only its hash) and clears
// any earlier "finished" mark: going back into the editor un-finishes the album.
func (r *repo) StartEditor(ctx context.Context, id int64, tokenHash string) error {
	return r.db.WriteTx(ctx, store.SystemActor, func(tx *sql.Tx, _ func(store.AuditEntry) error) error {
		_, err := tx.ExecContext(ctx, `UPDATE plg_whcc_album SET editor_state = 'in_editor', editor_token_hash = ?, editor_finished_at = NULL,
			updated_at = ? WHERE id = ?`, tokenHash, time.Now().Unix(), id)
		return err
	})
}

// FinishEditor accepts the editor's return once: the token must match the latest
// one issued for this album and configured product, and is cleared on use.
func (r *repo) FinishEditor(ctx context.Context, id int64, cpID, tokenHash string) (*Album, error) {
	var out *Album
	err := r.db.WriteTx(ctx, store.SystemActor, func(tx *sql.Tx, audit func(store.AuditEntry) error) error {
		res, err := tx.ExecContext(ctx, `UPDATE plg_whcc_album SET editor_state = 'finished', editor_token_hash = '', editor_finished_at = ?, updated_at = ?
			WHERE id = ? AND configured_product_id = ? AND editor_token_hash = ? AND editor_token_hash <> ''`,
			time.Now().Unix(), time.Now().Unix(), id, cpID, tokenHash)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return store.ErrNotFound
		}
		if out, err = scanAlbum(tx.QueryRowContext(ctx, `SELECT `+albumCols+` FROM plg_whcc_album WHERE id = ?`, id)); err != nil {
			return err
		}
		return audit(albumAudit(store.ActionUpdate, out, nil, "Finished the design in WHCC's editor"))
	})
	return out, err
}

// ---- order preps -----------------------------------------------------------------

const orderCols = `o.id, o.album_id, o.state, o.quantity, o.recipient, o.shipping_priority, o.instructions, o.reference,
	o.catalog_snapshot, o.pricing_snapshot, o.validation, o.assets, o.request, o.idempotency_key, o.submission_id,
	o.submission_status, o.orders, o.last_event, o.error, o.prepared_at, o.submitted_at, o.created_at, o.updated_at,
	pu.id, pu.username, pu.display_name, su.id, su.username, su.display_name`

const orderFrom = ` FROM plg_whcc_order_prep o
	LEFT JOIN user pu ON pu.id = o.prepared_by_user_id
	LEFT JOIN user su ON su.id = o.submitted_by_user_id`

func userRef(id sql.NullInt64, name, display sql.NullString) *store.UserRef {
	if !id.Valid {
		return nil
	}
	return &store.UserRef{ID: id.Int64, Username: name.String, DisplayName: display.String}
}

func scanOrder(s scanner) (*OrderPrep, error) {
	o := &OrderPrep{}
	var recipient, catalog, pricing, validation, assets, request, orders string
	var prepAt, subAt sql.NullInt64
	var c, u int64
	var pID, sID sql.NullInt64
	var pName, pDisp, sName, sDisp sql.NullString
	if err := s.Scan(&o.ID, &o.AlbumID, &o.State, &o.Quantity, &recipient, &o.ShippingPriority, &o.Instructions, &o.Reference,
		&catalog, &pricing, &validation, &assets, &request, &o.IdempotencyKey, &o.SubmissionID,
		&o.SubmissionStatus, &orders, &o.LastEvent, &o.Error, &prepAt, &subAt, &c, &u,
		&pID, &pName, &pDisp, &sID, &sName, &sDisp); err != nil {
		return nil, notFound(err)
	}
	_ = json.Unmarshal([]byte(recipient), &o.Recipient)
	_ = json.Unmarshal([]byte(validation), &o.Validation)
	_ = json.Unmarshal([]byte(request), &o.request)
	if o.Validation.Issues == nil {
		o.Validation.Issues = []string{}
	}
	o.CatalogSnapshot, o.PricingSnapshot = json.RawMessage(catalog), json.RawMessage(pricing)
	o.Assets, o.Orders = json.RawMessage(assets), json.RawMessage(orders)
	o.PreparedAt, o.SubmittedAt = unixPtr(prepAt), unixPtr(subAt)
	o.PreparedBy, o.SubmittedBy = userRef(pID, pName, pDisp), userRef(sID, sName, sDisp)
	o.CreatedAt, o.UpdatedAt = time.Unix(c, 0).UTC(), time.Unix(u, 0).UTC()
	return o, nil
}

func (r *repo) GetOrder(ctx context.Context, id int64) (*OrderPrep, error) {
	return scanOrder(r.db.QueryRow(ctx, `SELECT `+orderCols+orderFrom+` WHERE o.id = ?`, id))
}

func (r *repo) ListOrders(ctx context.Context, albumID int64) ([]*OrderPrep, error) {
	rows, err := r.db.Query(ctx, `SELECT `+orderCols+orderFrom+` WHERE o.album_id = ? ORDER BY o.created_at DESC, o.id DESC`, albumID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*OrderPrep{}
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func orderAudit(action string, o *OrderPrep, albumTitle string, changes map[string]store.FieldChange, summary string) store.AuditEntry {
	return store.AuditEntry{Action: action, EntityType: EntityOrder, EntityID: o.ID,
		EntityLabel: fmt.Sprintf("Order #%d for %s", o.ID, albumTitle), Changes: changes, Summary: summary}
}

func orderView(o *OrderPrep) map[string]any {
	if o == nil {
		return nil
	}
	return map[string]any{"state": o.State, "quantity": o.Quantity, "recipient": o.Recipient.Name, "shippingPriority": o.ShippingPriority,
		"reference": o.Reference}
}

func (r *repo) CreateOrder(ctx context.Context, actor store.Actor, album *Album, in OrderInput) (*OrderPrep, error) {
	if err := in.Normalize(); err != nil {
		return nil, err
	}
	var out *OrderPrep
	err := r.db.WriteTx(ctx, actor, func(tx *sql.Tx, audit func(store.AuditEntry) error) error {
		now := time.Now().Unix()
		rec, _ := json.Marshal(in.Recipient)
		res, err := tx.ExecContext(ctx, `INSERT INTO plg_whcc_order_prep (album_id, quantity, recipient, shipping_priority, instructions, reference,
			created_by_user_id, updated_by_user_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			album.ID, in.Quantity, string(rec), in.ShippingPriority, in.Instructions, in.Reference, nullID(actor.UserID), nullID(actor.UserID), now, now)
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		if out, err = scanOrder(tx.QueryRowContext(ctx, `SELECT `+orderCols+orderFrom+` WHERE o.id = ?`, id)); err != nil {
			return err
		}
		return audit(orderAudit(store.ActionCreate, out, album.Title, store.Diff(nil, orderView(out)), "Started an order draft"))
	})
	return out, err
}

// UpdateOrder edits a draft or prepared order; any edit sends it back to draft,
// since the WHCC price and validation no longer describe it.
func (r *repo) UpdateOrder(ctx context.Context, actor store.Actor, album *Album, id int64, in OrderInput) (*OrderPrep, error) {
	if err := in.Normalize(); err != nil {
		return nil, err
	}
	var out *OrderPrep
	err := r.db.WriteTx(ctx, actor, func(tx *sql.Tx, audit func(store.AuditEntry) error) error {
		before, err := scanOrder(tx.QueryRowContext(ctx, `SELECT `+orderCols+orderFrom+` WHERE o.id = ?`, id))
		if err != nil {
			return err
		}
		if before.State == StateSubmitted || before.State == StateFailed || before.IdempotencyKey != "" {
			return store.ConflictError("this order has been sent to WHCC and can no longer be edited")
		}
		rec, _ := json.Marshal(in.Recipient)
		if _, err := tx.ExecContext(ctx, `UPDATE plg_whcc_order_prep SET state = 'draft', quantity = ?, recipient = ?, shipping_priority = ?,
			instructions = ?, reference = ?, validation = '{}', request = '{}', updated_by_user_id = ?, updated_at = ? WHERE id = ?`,
			in.Quantity, string(rec), in.ShippingPriority, in.Instructions, in.Reference, nullID(actor.UserID), time.Now().Unix(), id); err != nil {
			return err
		}
		if out, err = scanOrder(tx.QueryRowContext(ctx, `SELECT `+orderCols+orderFrom+` WHERE o.id = ?`, id)); err != nil {
			return err
		}
		changes := store.Diff(orderView(before), orderView(out))
		if len(changes) == 0 {
			return nil
		}
		return audit(orderAudit(store.ActionUpdate, out, album.Title, changes, ""))
	})
	return out, err
}

func (r *repo) DeleteOrder(ctx context.Context, actor store.Actor, album *Album, id int64) error {
	return r.db.WriteTx(ctx, actor, func(tx *sql.Tx, audit func(store.AuditEntry) error) error {
		before, err := scanOrder(tx.QueryRowContext(ctx, `SELECT `+orderCols+orderFrom+` WHERE o.id = ?`, id))
		if err != nil {
			return err
		}
		if before.State == StateSubmitted || before.IdempotencyKey != "" {
			return store.ConflictError("an order sent to WHCC is kept for its records")
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM plg_whcc_order_prep WHERE id = ?`, id); err != nil {
			return err
		}
		return audit(orderAudit(store.ActionDelete, before, album.Title, store.Diff(orderView(before), nil), ""))
	})
}

// PreparedSnapshot is what SavePrepared stores.
type PreparedSnapshot struct {
	State      string
	Catalog    any
	Pricing    any
	Validation Validation
	Assets     any
	Request    whccapi.SubmissionRequest
}

// SavePrepared stores a prepare result (still before anything is submitted).
func (r *repo) SavePrepared(ctx context.Context, actor store.Actor, album *Album, id int64, p PreparedSnapshot) (*OrderPrep, error) {
	var out *OrderPrep
	err := r.db.WriteTx(ctx, actor, func(tx *sql.Tx, audit func(store.AuditEntry) error) error {
		before, err := scanOrder(tx.QueryRowContext(ctx, `SELECT `+orderCols+orderFrom+` WHERE o.id = ?`, id))
		if err != nil {
			return err
		}
		if before.IdempotencyKey != "" {
			return store.ConflictError("this order has already been sent to WHCC")
		}
		cat, _ := json.Marshal(p.Catalog)
		pr, _ := json.Marshal(p.Pricing)
		val, _ := json.Marshal(p.Validation)
		as, _ := json.Marshal(p.Assets)
		req, _ := json.Marshal(p.Request)
		now := time.Now().Unix()
		if _, err := tx.ExecContext(ctx, `UPDATE plg_whcc_order_prep SET state = ?, catalog_snapshot = ?, pricing_snapshot = ?, validation = ?,
			assets = ?, request = ?, error = '', prepared_by_user_id = ?, prepared_at = ?, updated_by_user_id = ?, updated_at = ? WHERE id = ?`,
			p.State, string(cat), string(pr), string(val), string(as), string(req), nullID(actor.UserID), now, nullID(actor.UserID), now, id); err != nil {
			return err
		}
		if out, err = scanOrder(tx.QueryRowContext(ctx, `SELECT `+orderCols+orderFrom+` WHERE o.id = ?`, id)); err != nil {
			return err
		}
		summary := "Priced and validated with WHCC: ready to place"
		if p.State != StatePrepared {
			summary = "Priced with WHCC: not ready to place yet"
		}
		return audit(orderAudit(store.ActionUpdate, out, album.Title, store.Diff(orderView(before), orderView(out)), summary))
	})
	return out, err
}

// ReserveSubmit saves the Idempotency-Key with the order before anything is sent,
// so a retry after a timeout reuses it. It returns the key in effect.
func (r *repo) ReserveSubmit(ctx context.Context, actor store.Actor, id int64, newKey string) (string, error) {
	var key string
	err := r.db.WriteTx(ctx, actor, func(tx *sql.Tx, _ func(store.AuditEntry) error) error {
		var state string
		if err := tx.QueryRowContext(ctx, `SELECT state, idempotency_key FROM plg_whcc_order_prep WHERE id = ?`, id).Scan(&state, &key); err != nil {
			return notFound(err)
		}
		if state != StatePrepared {
			return store.ConflictError("only a prepared order can be placed; prepare it again first")
		}
		if key == "" {
			key = newKey
			_, err := tx.ExecContext(ctx, `UPDATE plg_whcc_order_prep SET idempotency_key = ?, updated_at = ? WHERE id = ?`, key, time.Now().Unix(), id)
			return err
		}
		return nil
	})
	return key, err
}

// SaveSubmitted records WHCC's answer to the submit (or the error that ended it).
func (r *repo) SaveSubmitted(ctx context.Context, actor store.Actor, album *Album, id int64, state string, sub *whccapi.Submission, errMsg string) (*OrderPrep, error) {
	var out *OrderPrep
	err := r.db.WriteTx(ctx, actor, func(tx *sql.Tx, audit func(store.AuditEntry) error) error {
		before, err := scanOrder(tx.QueryRowContext(ctx, `SELECT `+orderCols+orderFrom+` WHERE o.id = ?`, id))
		if err != nil {
			return err
		}
		subID, status, orders := before.SubmissionID, before.SubmissionStatus, string(before.Orders)
		if sub != nil {
			subID, status = sub.ID, sub.Status
			if sub.Orders != nil {
				b, _ := json.Marshal(sub.Orders)
				orders = string(b)
			}
		}
		now := time.Now().Unix()
		if _, err := tx.ExecContext(ctx, `UPDATE plg_whcc_order_prep SET state = ?, submission_id = ?, submission_status = ?, orders = ?, error = ?,
			submitted_by_user_id = COALESCE(submitted_by_user_id, ?), submitted_at = COALESCE(submitted_at, ?), updated_by_user_id = ?, updated_at = ? WHERE id = ?`,
			state, subID, status, orders, errMsg, nullID(actor.UserID), now, nullID(actor.UserID), now, id); err != nil {
			return err
		}
		if out, err = scanOrder(tx.QueryRowContext(ctx, `SELECT `+orderCols+orderFrom+` WHERE o.id = ?`, id)); err != nil {
			return err
		}
		summary := "Placed the order with WHCC (submission " + subID + ")"
		if state == StateFailed {
			summary = "WHCC did not place the order: " + errMsg
		}
		return audit(orderAudit(store.ActionUpdate, out, album.Title, store.Diff(orderView(before), orderView(out)), summary))
	})
	return out, err
}

// UpdateSubmission refreshes the submission status read from WHCC.
func (r *repo) UpdateSubmission(ctx context.Context, id int64, sub *whccapi.Submission) error {
	orders, _ := json.Marshal(sub.Orders)
	if sub.Orders == nil {
		orders = []byte("[]")
	}
	state := StateSubmitted
	if sub.Status == "failed" {
		state = StateFailed
	}
	return r.db.WriteTx(ctx, store.SystemActor, func(tx *sql.Tx, _ func(store.AuditEntry) error) error {
		_, err := tx.ExecContext(ctx, `UPDATE plg_whcc_order_prep SET state = ?, submission_status = ?, orders = ?, updated_at = ?
			WHERE id = ? AND submission_id = ?`, state, sub.Status, string(orders), time.Now().Unix(), id, sub.ID)
		return err
	})
}

// ---- order-placement restrictions ------------------------------------------------------

func (r *repo) Blocked(ctx context.Context, userID int64) (bool, error) {
	var n int
	err := r.db.QueryRow(ctx, `SELECT COUNT(*) FROM plg_whcc_order_block WHERE user_id = ?`, userID).Scan(&n)
	return n > 0, err
}

func (r *repo) BlockedSet(ctx context.Context) (map[int64]bool, error) {
	rows, err := r.db.Query(ctx, `SELECT user_id FROM plg_whcc_order_block`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// SetCanPlaceOrder turns order placement on or off for a user (audited).
func (r *repo) SetCanPlaceOrder(ctx context.Context, actor store.Actor, u *store.User, allowed bool) error {
	return r.db.WriteTx(ctx, actor, func(tx *sql.Tx, audit func(store.AuditEntry) error) error {
		var res sql.Result
		var err error
		if allowed {
			res, err = tx.ExecContext(ctx, `DELETE FROM plg_whcc_order_block WHERE user_id = ?`, u.ID)
		} else {
			res, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO plg_whcc_order_block (user_id, blocked_by_user_id, created_at) VALUES (?, ?, ?)`,
				u.ID, nullID(actor.UserID), time.Now().Unix())
		}
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		summary := "Allowed to place WHCC orders"
		if !allowed {
			summary = "Restricted from placing WHCC orders (can still view and edit albums)"
		}
		return audit(store.AuditEntry{Action: store.ActionUpdate, EntityType: EntityPermission, EntityID: u.ID, EntityLabel: u.Username,
			Changes: map[string]store.FieldChange{"canPlaceOrder": {From: !allowed, To: allowed}}, Summary: summary})
	})
}

// ---- events -----------------------------------------------------------------------------

// RecordEvent stores a delivery once (deduplicated on ConfirmationId,
// SequenceNumber and EventType) and links it to the order prep whose submission
// produced that confirmation id. It reports whether the event was new.
func (r *repo) RecordEvent(ctx context.Context, e *whccapi.Event, raw []byte) (bool, int64, error) {
	var prepID int64
	_ = r.db.QueryRow(ctx, `SELECT o.id FROM plg_whcc_order_prep o, json_each(o.orders) j
		WHERE json_extract(j.value, '$.confirmationId') = ? LIMIT 1`, e.ConfirmationID).Scan(&prepID)
	var isNew bool
	err := r.db.WriteTx(ctx, store.SystemActor, func(tx *sql.Tx, _ func(store.AuditEntry) error) error {
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO plg_whcc_event (confirmation_id, sequence_number, event_type, order_prep_id, payload, received_at)
			VALUES (?, ?, ?, ?, ?, ?)`, e.ConfirmationID, e.SequenceNumber, e.EventType, nullID(prepID), string(raw), time.Now().Unix())
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		isNew = n > 0
		if isNew && prepID > 0 {
			_, err = tx.ExecContext(ctx, `UPDATE plg_whcc_order_prep SET last_event = ?, updated_at = ? WHERE id = ?`, e.EventType, time.Now().Unix(), prepID)
		}
		return err
	})
	return isNew, prepID, err
}

// ---- subscriptions this app created ---------------------------------------------------

func (r *repo) RememberSubscription(ctx context.Context, id, callback, secretHash string) error {
	return r.db.WriteTx(ctx, store.SystemActor, func(tx *sql.Tx, _ func(store.AuditEntry) error) error {
		_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO plg_whcc_subscription (id, callback_uri, secret_sha256, created_at) VALUES (?, ?, ?, ?)`,
			id, callback, secretHash, time.Now().Unix())
		return err
	})
}

func (r *repo) SubscriptionSecretHash(ctx context.Context, id string) string {
	var h string
	_ = r.db.QueryRow(ctx, `SELECT secret_sha256 FROM plg_whcc_subscription WHERE id = ?`, id).Scan(&h)
	return h
}

// MarkRejected records that WHCC rejected an order (from an order.rejected event).
func (r *repo) MarkRejected(ctx context.Context, id int64) error {
	return r.db.WriteTx(ctx, store.SystemActor, func(tx *sql.Tx, _ func(store.AuditEntry) error) error {
		_, err := tx.ExecContext(ctx, `UPDATE plg_whcc_order_prep SET state = 'failed', error = 'WHCC rejected the order (see its events)', updated_at = ?
			WHERE id = ?`, time.Now().Unix(), id)
		return err
	})
}
