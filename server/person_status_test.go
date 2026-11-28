package server_test

import (
	"encoding/json"
	"fmt"
	"testing"
)

type personVitals struct {
	ID        int64  `json:"id"`
	Sex       string `json:"sex"`
	BirthDate string `json:"birthDate"`
	DeathDate string `json:"deathDate"`
	Deceased  bool   `json:"deceased"`
}

func TestPersonSexIsStrictlyMaleFemaleUnknown(t *testing.T) {
	e := newEnv(t)
	admin := setupAdmin(t, e)
	for in, want := range map[string]string{"M": "M", "F": "F", "U": "U", "f": "F", " m ": "M", "": "U"} {
		var p personVitals
		admin.must("POST", "/api/v1/persons", map[string]any{"givenName": "Sex " + in, "sex": in}, &p, 201)
		if p.Sex != want {
			t.Fatalf("sex %q stored as %q, want %q", in, p.Sex, want)
		}
	}
	var ok personVitals
	admin.must("POST", "/api/v1/persons", map[string]any{"givenName": "Keep", "sex": "F"}, &ok, 201)
	for _, bad := range []string{"X", "x", "Other", "O", "male", "female", "unknown", "Q", "MF"} {
		for _, req := range []struct{ method, path string }{{"POST", "/api/v1/persons"}, {"PUT", fmt.Sprintf("/api/v1/persons/%d", ok.ID)}} {
			var raw json.RawMessage
			code := admin.do(req.method, req.path, map[string]any{"givenName": "Keep", "sex": bad}, &raw)
			var env struct {
				Error struct {
					Code   string            `json:"code"`
					Fields map[string]string `json:"fields"`
				} `json:"error"`
			}
			json.Unmarshal(raw, &env)
			if code != 400 || env.Error.Code != "invalid_sex" || env.Error.Fields["sex"] == "" {
				t.Fatalf("%s sex %q: %d %s", req.method, bad, code, raw)
			}
		}
	}
	var after personVitals
	admin.must("GET", fmt.Sprintf("/api/v1/persons/%d", ok.ID), nil, &after, 200)
	if after.Sex != "F" {
		t.Fatalf("rejected update changed the record: %+v", after)
	}
}

func TestPersonLivingOrDeceased(t *testing.T) {
	e := newEnv(t)
	admin := setupAdmin(t, e)
	// Deceased with no known date.
	var p personVitals
	admin.must("POST", "/api/v1/persons", map[string]any{"givenName": "Unknown Date", "birthDate": "1900-01-02", "deceased": true}, &p, 201)
	if !p.Deceased || p.DeathDate != "" {
		t.Fatalf("deceased without a date: %+v", p)
	}
	// Back to living: the form sends deceased=false with the death fields cleared.
	admin.must("PUT", fmt.Sprintf("/api/v1/persons/%d", p.ID), map[string]any{"givenName": "Unknown Date", "birthDate": "1900-01-02", "deceased": false, "deathDate": "", "deathPlace": ""}, &p, 200)
	if p.Deceased || p.DeathDate != "" {
		t.Fatalf("living again: %+v", p)
	}
	// Deceased with a date.
	admin.must("PUT", fmt.Sprintf("/api/v1/persons/%d", p.ID), map[string]any{"givenName": "Unknown Date", "birthDate": "1900-01-02", "deceased": true, "deathDate": "1970-05-06"}, &p, 200)
	if !p.Deceased || p.DeathDate != "1970-05-06" {
		t.Fatalf("deceased with date: %+v", p)
	}
	// A death date before the birth date is refused on its field.
	var raw json.RawMessage
	if code := admin.do("PUT", fmt.Sprintf("/api/v1/persons/%d", p.ID), map[string]any{"givenName": "Unknown Date", "birthDate": "1900-01-02", "deceased": true, "deathDate": "1899-12-31"}, &raw); code != 422 {
		t.Fatalf("death before birth: %d %s", code, raw)
	}
	var env struct {
		Error struct {
			Fields map[string]string `json:"fields"`
		} `json:"error"`
	}
	json.Unmarshal(raw, &env)
	if env.Error.Fields["deathDate"] == "" {
		t.Fatalf("death before birth should flag deathDate: %s", raw)
	}
}
