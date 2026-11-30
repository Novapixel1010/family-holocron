package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"github.com/novapixel1010/family-holocron/store"
)

// EnsureTreeLayout implements store.Driver.
func (d *DB) EnsureTreeLayout(ctx context.Context) error {
	_, err := d.db.ExecContext(ctx, `INSERT OR IGNORE INTO tree_layout_settings (id) VALUES (1)`)
	return err
}

func getTreeLayout(ctx context.Context, q querier) (*store.TreeLayout, error) {
	l := store.DefaultTreeLayout()
	var updated int64
	var uid sql.NullInt64
	var uname, udisplay sql.NullString
	err := q.QueryRowContext(ctx, `SELECT t.node_spacing, t.rank_spacing, t.edge_style, t.stroke_width,
		t.partner_color, t.partner_line_style, t.biological_color, t.biological_line_style, t.step_color, t.step_line_style,
		t.updated_at, u.id, u.username, u.display_name
		FROM tree_layout_settings t LEFT JOIN user u ON u.id = t.updated_by_user_id WHERE t.id = 1`).
		Scan(&l.NodeSpacing, &l.RankSpacing, &l.EdgeStyle, &l.StrokeWidth,
			&l.PartnerColor, &l.PartnerLineStyle, &l.BiologicalColor, &l.BiologicalLineStyle, &l.StepColor, &l.StepLineStyle,
			&updated, &uid, &uname, &udisplay)
	if errors.Is(err, sql.ErrNoRows) {
		return &l, nil // never stored: the defaults apply
	}
	if err != nil {
		return nil, err
	}
	if updated > 0 {
		t := unix(updated)
		l.UpdatedAt = &t
	}
	if uid.Valid {
		l.UpdatedBy = &store.UserRef{ID: uid.Int64, Username: uname.String, DisplayName: udisplay.String}
	}
	return &l, nil
}

// GetTreeLayout implements store.Driver.
func (d *DB) GetTreeLayout(ctx context.Context) (*store.TreeLayout, error) {
	return getTreeLayout(ctx, d.db)
}

// SetTreeLayout implements store.Driver.
func (d *DB) SetTreeLayout(ctx context.Context, actor store.Actor, l store.TreeLayout) (*store.TreeLayout, error) {
	if err := l.Validate(); err != nil {
		return nil, err
	}
	var out *store.TreeLayout
	err := d.withTx(ctx, func(t *tx) error {
		before, err := getTreeLayout(ctx, t)
		if err != nil {
			return err
		}
		if _, err := t.ExecContext(ctx, `INSERT INTO tree_layout_settings
			(id, node_spacing, rank_spacing, edge_style, stroke_width, partner_color, partner_line_style,
			 biological_color, biological_line_style, step_color, step_line_style, updated_by_user_id, updated_at)
			VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET node_spacing = excluded.node_spacing, rank_spacing = excluded.rank_spacing,
				edge_style = excluded.edge_style, stroke_width = excluded.stroke_width,
				partner_color = excluded.partner_color, partner_line_style = excluded.partner_line_style,
				biological_color = excluded.biological_color, biological_line_style = excluded.biological_line_style,
				step_color = excluded.step_color, step_line_style = excluded.step_line_style,
				updated_by_user_id = excluded.updated_by_user_id, updated_at = excluded.updated_at`,
			l.NodeSpacing, l.RankSpacing, l.EdgeStyle, l.StrokeWidth, l.PartnerColor, l.PartnerLineStyle,
			l.BiologicalColor, l.BiologicalLineStyle, l.StepColor, l.StepLineStyle, nullID(actor.UserID), now()); err != nil {
			return err
		}
		if out, err = getTreeLayout(ctx, t); err != nil {
			return err
		}
		changes := store.Diff(before, out, "updatedAt", "updatedBy")
		if len(changes) == 0 {
			return nil
		}
		return t.audit(ctx, actor, store.AuditEntry{Action: store.ActionUpdate, EntityType: store.EntitySetting,
			EntityLabel: "Tree layout", Changes: changes, Summary: "Updated the family tree layout"})
	})
	return out, err
}
