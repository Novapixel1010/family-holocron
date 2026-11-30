-- Line colour and pattern per relationship kind for the family tree layout template.
-- Colours are #RRGGBB. partner_line_style (0008) is the partner pattern.
ALTER TABLE tree_layout_settings ADD COLUMN partner_color TEXT NOT NULL DEFAULT '#f43f5e'
  CHECK (partner_color GLOB '#[0-9a-fA-F][0-9a-fA-F][0-9a-fA-F][0-9a-fA-F][0-9a-fA-F][0-9a-fA-F]');
ALTER TABLE tree_layout_settings ADD COLUMN biological_color TEXT NOT NULL DEFAULT '#a8a29e'
  CHECK (biological_color GLOB '#[0-9a-fA-F][0-9a-fA-F][0-9a-fA-F][0-9a-fA-F][0-9a-fA-F][0-9a-fA-F]');
ALTER TABLE tree_layout_settings ADD COLUMN biological_line_style TEXT NOT NULL DEFAULT 'solid'
  CHECK (biological_line_style IN ('solid', 'dashed', 'dotted'));
ALTER TABLE tree_layout_settings ADD COLUMN step_color TEXT NOT NULL DEFAULT '#d97706'
  CHECK (step_color GLOB '#[0-9a-fA-F][0-9a-fA-F][0-9a-fA-F][0-9a-fA-F][0-9a-fA-F][0-9a-fA-F]');
ALTER TABLE tree_layout_settings ADD COLUMN step_line_style TEXT NOT NULL DEFAULT 'dashed'
  CHECK (step_line_style IN ('solid', 'dashed', 'dotted'));
