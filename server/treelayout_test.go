package server_test

import (
	"encoding/json"
	"testing"
)

type treeLayout struct {
	NodeSpacing      int    `json:"nodeSpacing"`
	RankSpacing      int    `json:"rankSpacing"`
	EdgeStyle        string `json:"edgeStyle"`
	PartnerLineStyle string `json:"partnerLineStyle"`
	StrokeWidth      int    `json:"strokeWidth"`
	UpdatedBy        *struct {
		Username string `json:"username"`
	} `json:"updatedBy"`
	Defaults *treeLayout `json:"defaults"`
}

func TestTreeLayoutTemplate(t *testing.T) {
	e := newEnv(t)
	admin := setupAdmin(t, e)
	admin.must("POST", "/api/v1/users", map[string]string{"username": "eddie", "password": "editor-pass", "role": "editor"}, nil, 201)
	admin.must("POST", "/api/v1/users", map[string]string{"username": "vera", "password": "viewer-pass", "role": "viewer"}, nil, 201)
	editor, viewer := e.client(), e.client()
	editor.must("POST", "/api/v1/auth/signin", map[string]string{"username": "eddie", "password": "editor-pass"}, nil, 200)
	viewer.must("POST", "/api/v1/auth/signin", map[string]string{"username": "vera", "password": "viewer-pass"}, nil, 200)

	// Defaults for everyone.
	var l treeLayout
	viewer.must("GET", "/api/v1/tree-layout", nil, &l, 200)
	want := treeLayout{NodeSpacing: 80, RankSpacing: 120, EdgeStyle: "smoothstep", PartnerLineStyle: "solid", StrokeWidth: 2}
	if l.NodeSpacing != want.NodeSpacing || l.RankSpacing != want.RankSpacing || l.EdgeStyle != want.EdgeStyle ||
		l.PartnerLineStyle != want.PartnerLineStyle || l.StrokeWidth != want.StrokeWidth || l.UpdatedBy != nil || l.Defaults == nil || l.Defaults.NodeSpacing != 80 {
		t.Fatalf("defaults: %+v", l)
	}
	e.client().must("GET", "/api/v1/tree-layout", nil, nil, 401)

	// Only admins may change it.
	custom := map[string]any{"nodeSpacing": 120, "rankSpacing": 180, "edgeStyle": "step", "partnerLineStyle": "dashed", "strokeWidth": 3}
	viewer.must("PUT", "/api/v1/admin/tree-layout", custom, nil, 403)
	editor.must("PUT", "/api/v1/admin/tree-layout", custom, nil, 403)

	// Validation, field by field.
	for field, bad := range map[string]any{"nodeSpacing": 10, "rankSpacing": 1000, "edgeStyle": "bezier", "partnerLineStyle": "wavy", "strokeWidth": 0} {
		body := map[string]any{}
		for k, v := range custom {
			body[k] = v
		}
		body[field] = bad
		var raw json.RawMessage
		if code := admin.do("PUT", "/api/v1/admin/tree-layout", body, &raw); code != 422 {
			t.Fatalf("%s=%v: %d %s", field, bad, code, raw)
		}
		var env struct {
			Error struct {
				Fields map[string]string `json:"fields"`
			} `json:"error"`
		}
		json.Unmarshal(raw, &env)
		if env.Error.Fields[field] == "" {
			t.Fatalf("%s=%v: field not flagged: %s", field, bad, raw)
		}
	}

	admin.must("PUT", "/api/v1/admin/tree-layout", custom, &l, 200)
	if l.NodeSpacing != 120 || l.EdgeStyle != "step" || l.PartnerLineStyle != "dashed" || l.StrokeWidth != 3 || l.UpdatedBy == nil || l.UpdatedBy.Username != "root" {
		t.Fatalf("saved: %+v", l)
	}
	// Every user sees the same template.
	viewer.must("GET", "/api/v1/tree-layout", nil, &l, 200)
	if l.RankSpacing != 180 || l.EdgeStyle != "step" {
		t.Fatalf("viewer sees: %+v", l)
	}
	// Audited.
	var audit struct {
		Items []struct {
			EntityLabel string                    `json:"entityLabel"`
			Changes     map[string]map[string]any `json:"changes"`
		} `json:"items"`
	}
	admin.must("GET", "/api/v1/audit?entityType=setting", nil, &audit, 200)
	if len(audit.Items) == 0 || audit.Items[0].EntityLabel != "Tree layout" || audit.Items[0].Changes["edgeStyle"]["to"] != "step" {
		t.Fatalf("audit: %+v", audit.Items)
	}

	// Backups carry it; restore puts it back.
	code, archive, _ := admin.raw("/api/v1/backups/download")
	if code != 200 {
		t.Fatalf("backup: %d", code)
	}
	defaults := map[string]any{"nodeSpacing": 80, "rankSpacing": 120, "edgeStyle": "smoothstep", "partnerLineStyle": "solid", "strokeWidth": 2}
	admin.must("PUT", "/api/v1/admin/tree-layout", defaults, &l, 200)
	if l.EdgeStyle != "smoothstep" {
		t.Fatalf("restore defaults: %+v", l)
	}
	var info struct {
		Name string `json:"name"`
	}
	if code := admin.upload("/api/v1/backups/upload", "file", "t.tar.gz", archive, nil, &info); code != 201 {
		t.Fatalf("upload: %d", code)
	}
	admin.must("POST", "/api/v1/backups/"+info.Name+"/restore", map[string]string{"confirm": "RESTORE"}, nil, 200)
	admin.must("GET", "/api/v1/tree-layout", nil, &l, 200)
	if l.NodeSpacing != 120 || l.RankSpacing != 180 || l.EdgeStyle != "step" || l.PartnerLineStyle != "dashed" || l.StrokeWidth != 3 {
		t.Fatalf("after restore: %+v", l)
	}
}

func TestTreeLayoutLineColorsAndStyles(t *testing.T) {
	e := newEnv(t)
	admin := setupAdmin(t, e)
	type lines struct {
		NodeSpacing         int    `json:"nodeSpacing"`
		PartnerColor        string `json:"partnerColor"`
		PartnerLineStyle    string `json:"partnerLineStyle"`
		BiologicalColor     string `json:"biologicalColor"`
		BiologicalLineStyle string `json:"biologicalLineStyle"`
		StepColor           string `json:"stepColor"`
		StepLineStyle       string `json:"stepLineStyle"`
		Defaults            *lines `json:"defaults"`
	}
	var l lines
	admin.must("GET", "/api/v1/tree-layout", nil, &l, 200)
	if l.PartnerColor != "#f43f5e" || l.BiologicalColor != "#a8a29e" || l.BiologicalLineStyle != "solid" || l.StepColor != "#d97706" || l.StepLineStyle != "dashed" {
		t.Fatalf("line defaults: %+v", l)
	}
	if l.StepColor == l.BiologicalColor || l.StepLineStyle == l.BiologicalLineStyle {
		t.Fatal("step lines must stand out from biological ones by default")
	}
	// Partial update: only the given fields change; colours are normalised to lowercase.
	admin.must("PUT", "/api/v1/admin/tree-layout", map[string]any{"stepColor": "#7C3AED", "stepLineStyle": "dotted", "biologicalColor": " #334155 "}, &l, 200)
	if l.StepColor != "#7c3aed" || l.StepLineStyle != "dotted" || l.BiologicalColor != "#334155" || l.PartnerColor != "#f43f5e" || l.NodeSpacing != 80 {
		t.Fatalf("partial update: %+v", l)
	}
	for field, bad := range map[string]any{"partnerColor": "red", "biologicalColor": "#12345", "stepColor": "#gggggg", "biologicalLineStyle": "wavy", "stepLineStyle": ""} {
		var raw json.RawMessage
		if code := admin.do("PUT", "/api/v1/admin/tree-layout", map[string]any{field: bad}, &raw); code != 422 {
			t.Fatalf("%s=%v: %d %s", field, bad, code, raw)
		}
		var env struct {
			Error struct {
				Fields map[string]string `json:"fields"`
			} `json:"error"`
		}
		json.Unmarshal(raw, &env)
		if env.Error.Fields[field] == "" {
			t.Fatalf("%s not flagged: %s", field, raw)
		}
	}
	// Backups carry the colours.
	code, archive, _ := admin.raw("/api/v1/backups/download")
	if code != 200 {
		t.Fatalf("backup: %d", code)
	}
	admin.must("PUT", "/api/v1/admin/tree-layout", map[string]any{"stepColor": "#000000"}, nil, 200)
	var info struct {
		Name string `json:"name"`
	}
	if code := admin.upload("/api/v1/backups/upload", "file", "c.tar.gz", archive, nil, &info); code != 201 {
		t.Fatalf("upload: %d", code)
	}
	admin.must("POST", "/api/v1/backups/"+info.Name+"/restore", map[string]string{"confirm": "RESTORE"}, nil, 200)
	admin.must("GET", "/api/v1/tree-layout", nil, &l, 200)
	if l.StepColor != "#7c3aed" || l.StepLineStyle != "dotted" {
		t.Fatalf("after restore: %+v", l)
	}
}
