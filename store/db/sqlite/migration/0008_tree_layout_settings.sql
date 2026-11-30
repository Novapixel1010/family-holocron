-- The family tree layout template shared by every user (one row, id = 1).
-- Spacing is in canvas pixels: node_spacing between cards side by side,
-- rank_spacing between generations (card edge to card edge).
CREATE TABLE tree_layout_settings (
  id                 INTEGER PRIMARY KEY CHECK (id = 1),
  node_spacing       INTEGER NOT NULL DEFAULT 80  CHECK (node_spacing BETWEEN 20 AND 300),
  rank_spacing       INTEGER NOT NULL DEFAULT 120 CHECK (rank_spacing BETWEEN 60 AND 400),
  edge_style         TEXT    NOT NULL DEFAULT 'smoothstep' CHECK (edge_style IN ('step', 'smoothstep', 'straight')),
  partner_line_style TEXT    NOT NULL DEFAULT 'solid' CHECK (partner_line_style IN ('solid', 'dashed', 'dotted')),
  stroke_width       INTEGER NOT NULL DEFAULT 2   CHECK (stroke_width BETWEEN 1 AND 6),
  updated_by_user_id INTEGER REFERENCES user(id) ON DELETE SET NULL,
  updated_at         INTEGER NOT NULL DEFAULT 0
);
INSERT INTO tree_layout_settings (id) VALUES (1);
