package server_test

import (
	"fmt"
	"strings"
	"testing"
)

func TestMiddleName(t *testing.T) {
	e := newEnv(t)
	admin := setupAdmin(t, e)
	type pm struct {
		ID         int64  `json:"id"`
		GivenName  string `json:"givenName"`
		MiddleName string `json:"middleName"`
		Surname    string `json:"surname"`
	}
	var p pm
	admin.must("POST", "/api/v1/persons", map[string]any{"givenName": "Mary", "middleName": "  Elizabeth Anne ", "surname": "Holloway"}, &p, 201)
	if p.MiddleName != "Elizabeth Anne" {
		t.Fatalf("middle name trimmed: %+v", p)
	}
	var none pm
	admin.must("POST", "/api/v1/persons", map[string]any{"givenName": "Tom", "surname": "Holloway"}, &none, 201)
	if none.MiddleName != "" {
		t.Fatalf("middle name defaults to empty: %+v", none)
	}
	// Search matches middle names.
	var page struct {
		Items []pm `json:"items"`
	}
	admin.must("GET", "/api/v1/persons?q=elizabeth", nil, &page, 200)
	if len(page.Items) != 1 || page.Items[0].ID != p.ID {
		t.Fatalf("search by middle name: %+v", page.Items)
	}
	// Update + audit diff.
	admin.must("PUT", fmt.Sprintf("/api/v1/persons/%d", p.ID), map[string]any{"givenName": "Mary", "middleName": "Beth", "surname": "Holloway"}, &p, 200)
	var audit struct {
		Items []struct {
			EntityLabel string                    `json:"entityLabel"`
			Changes     map[string]map[string]any `json:"changes"`
		} `json:"items"`
	}
	admin.must("GET", fmt.Sprintf("/api/v1/audit?personId=%d", p.ID), nil, &audit, 200)
	if audit.Items[0].Changes["middleName"]["to"] != "Beth" || audit.Items[0].EntityLabel != "Mary Beth Holloway" {
		t.Fatalf("audit: %+v", audit.Items[0])
	}
	// Tree summary carries it; the display name includes it.
	var tree struct {
		People []struct {
			ID         int64  `json:"id"`
			Name       string `json:"name"`
			MiddleName string `json:"middleName"`
		} `json:"people"`
	}
	admin.must("GET", fmt.Sprintf("/api/v1/tree/%d", p.ID), nil, &tree, 200)
	if len(tree.People) != 1 || tree.People[0].MiddleName != "Beth" || tree.People[0].Name != "Mary Beth Holloway" {
		t.Fatalf("tree: %+v", tree.People)
	}
	// GEDCOM lists middle names with the given names.
	_, ged, _ := admin.raw("/api/v1/gedcom/export")
	if !strings.Contains(string(ged), "1 NAME Mary Beth /Holloway/") || !strings.Contains(string(ged), "2 GIVN Mary Beth") || !strings.Contains(string(ged), "1 NAME Tom /Holloway/") {
		t.Fatalf("gedcom:\n%s", ged)
	}
	// Backups keep it.
	code, archive, _ := admin.raw("/api/v1/backups/download")
	if code != 200 {
		t.Fatalf("backup: %d", code)
	}
	admin.must("PUT", fmt.Sprintf("/api/v1/persons/%d", p.ID), map[string]any{"givenName": "Mary", "middleName": "", "surname": "Holloway"}, &p, 200)
	var info struct {
		Name string `json:"name"`
	}
	if code := admin.upload("/api/v1/backups/upload", "file", "m.tar.gz", archive, nil, &info); code != 201 {
		t.Fatalf("upload: %d", code)
	}
	admin.must("POST", "/api/v1/backups/"+info.Name+"/restore", map[string]string{"confirm": "RESTORE"}, nil, 200)
	admin.must("GET", fmt.Sprintf("/api/v1/persons/%d", p.ID), nil, &p, 200)
	if p.MiddleName != "Beth" {
		t.Fatalf("after restore: %+v", p)
	}
}
