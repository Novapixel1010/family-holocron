package server_test

import (
	"encoding/json"
	"fmt"
	"regexp"
	"testing"
)

type mediaItem struct {
	ID        int64   `json:"id"`
	UID       string  `json:"uid"`
	PersonIDs []int64 `json:"personIds"`
	People    []struct {
		ID   int64  `json:"id"`
		UID  string `json:"uid"`
		Name string `json:"name"`
	} `json:"people"`
}

type portraitPerson struct {
	ID              int64  `json:"id"`
	UID             string `json:"uid"`
	PortraitMediaID *int64 `json:"portraitMediaId"`
}

var uidFormat = regexp.MustCompile(`^[0-9a-f]{24}$`)

func TestUniqueIDsPortraitsAndMediaLinks(t *testing.T) {
	e := newEnv(t)
	admin := setupAdmin(t, e)
	var mary, tom portraitPerson
	admin.must("POST", "/api/v1/persons", map[string]any{"givenName": "Mary", "middleName": "Beth", "surname": "Holloway"}, &mary, 201)
	admin.must("POST", "/api/v1/persons", map[string]any{"givenName": "Tom", "surname": "Holloway"}, &tom, 201)
	if !uidFormat.MatchString(mary.UID) || !uidFormat.MatchString(tom.UID) || mary.UID == tom.UID {
		t.Fatalf("person uids: %q %q", mary.UID, tom.UID)
	}
	// Client-supplied uids are validated and must be unique.
	var raw json.RawMessage
	if code := admin.do("POST", "/api/v1/persons", map[string]any{"givenName": "Bad", "uid": "has spaces!"}, &raw); code != 422 {
		t.Fatalf("bad uid: %d %s", code, raw)
	}
	if code := admin.do("POST", "/api/v1/persons", map[string]any{"givenName": "Dup", "uid": mary.UID}, &raw); code != 422 {
		t.Fatalf("duplicate uid: %d %s", code, raw)
	}
	// A uid can't be changed by an update.
	var after portraitPerson
	admin.must("PUT", fmt.Sprintf("/api/v1/persons/%d", mary.ID), map[string]any{"givenName": "Mary", "middleName": "Beth", "surname": "Holloway", "uid": "something-else"}, &after, 200)
	if after.UID != mary.UID {
		t.Fatalf("uid changed on update: %q → %q", mary.UID, after.UID)
	}

	// Media: unique uids, linked people with names.
	var photo, doc, other mediaItem
	if code := admin.upload("/api/v1/media", "file", "photo.png", pngBytes, map[string]string{"personIds": fmt.Sprintf("%d,%d", tom.ID, mary.ID)}, &photo); code != 201 {
		t.Fatalf("upload: %d", code)
	}
	if code := admin.upload("/api/v1/media", "file", "letter.txt", []byte("Dear Mary"), nil, &doc); code != 201 {
		t.Fatalf("upload: %d", code)
	}
	if code := admin.upload("/api/v1/media", "file", "other.png", pngBytes, nil, &other); code != 201 {
		t.Fatalf("upload: %d", code)
	}
	if !uidFormat.MatchString(photo.UID) || photo.UID == other.UID {
		t.Fatalf("media uids: %q %q", photo.UID, other.UID)
	}
	if len(photo.People) != 2 || photo.People[0].Name != "Mary Beth Holloway" || photo.People[0].UID != mary.UID || photo.People[1].Name != "Tom Holloway" {
		t.Fatalf("linked people: %+v", photo.People)
	}
	if len(doc.People) != 0 || doc.People == nil {
		t.Fatalf("unlinked media must have an empty people list: %+v", doc)
	}
	// Lookups by uid; image filter; search by linked person name.
	var page struct {
		Items []mediaItem `json:"items"`
		Total int         `json:"total"`
	}
	admin.must("GET", "/api/v1/media?uid="+photo.UID, nil, &page, 200)
	if page.Total != 1 || page.Items[0].ID != photo.ID {
		t.Fatalf("media by uid: %+v", page)
	}
	admin.must("GET", "/api/v1/media?type=image", nil, &page, 200)
	if page.Total != 2 {
		t.Fatalf("images only: %+v", page)
	}
	admin.must("GET", "/api/v1/media?q=Beth%20Holloway", nil, &page, 200)
	if page.Total != 1 || page.Items[0].ID != photo.ID {
		t.Fatalf("search by linked person: %+v", page)
	}
	var people struct {
		Items []portraitPerson `json:"items"`
	}
	admin.must("GET", "/api/v1/persons?uid="+tom.UID, nil, &people, 200)
	if len(people.Items) != 1 || people.Items[0].ID != tom.ID {
		t.Fatalf("person by uid: %+v", people)
	}

	// Profile photo: only images; picking one links it; removing keeps the file.
	path := fmt.Sprintf("/api/v1/persons/%d/portrait", mary.ID)
	if code := admin.do("PUT", path, map[string]any{"mediaId": doc.ID}, &raw); code != 422 {
		t.Fatalf("non-image portrait: %d %s", code, raw)
	}
	if code := admin.do("PUT", path, map[string]any{"mediaId": 99999}, &raw); code != 422 {
		t.Fatalf("unknown media portrait: %d %s", code, raw)
	}
	admin.must("PUT", "/api/v1/persons/99999/portrait", map[string]any{"mediaId": nil}, nil, 404)
	var p portraitPerson
	admin.must("PUT", path, map[string]any{"mediaId": other.ID}, &p, 200)
	if p.PortraitMediaID == nil || *p.PortraitMediaID != other.ID {
		t.Fatalf("set portrait: %+v", p)
	}
	var o mediaItem
	admin.must("GET", fmt.Sprintf("/api/v1/media/%d", other.ID), nil, &o, 200)
	if len(o.PersonIDs) != 1 || o.PersonIDs[0] != mary.ID {
		t.Fatalf("picking a portrait links the person: %+v", o)
	}
	admin.must("PUT", path, map[string]any{"mediaId": nil}, &p, 200)
	if p.PortraitMediaID != nil {
		t.Fatalf("remove portrait: %+v", p)
	}
	admin.must("GET", fmt.Sprintf("/api/v1/media/%d", other.ID), nil, nil, 200) // file kept
	var audit struct {
		Items []struct {
			Summary string                    `json:"summary"`
			Changes map[string]map[string]any `json:"changes"`
		} `json:"items"`
	}
	admin.must("GET", fmt.Sprintf("/api/v1/audit?entityType=person&entityId=%d", mary.ID), nil, &audit, 200)
	if _, ok := audit.Items[0].Changes["portraitMediaId"]; !ok {
		t.Fatalf("portrait change audited: %+v", audit.Items[0])
	}

	// Deleting the media in use as a portrait clears it, with an audit entry, and nothing else breaks.
	admin.must("PUT", path, map[string]any{"mediaId": photo.ID}, &p, 200)
	admin.must("PUT", fmt.Sprintf("/api/v1/persons/%d/portrait", tom.ID), map[string]any{"mediaId": photo.ID}, nil, 200)
	admin.must("DELETE", fmt.Sprintf("/api/v1/media/%d", photo.ID), nil, nil, 204)
	for _, id := range []int64{mary.ID, tom.ID} {
		admin.must("GET", fmt.Sprintf("/api/v1/persons/%d", id), nil, &p, 200)
		if p.PortraitMediaID != nil {
			t.Fatalf("portrait not cleared after media delete: %+v", p)
		}
		admin.must("GET", fmt.Sprintf("/api/v1/audit?entityType=person&entityId=%d", id), nil, &audit, 200)
		if audit.Items[0].Summary != "Profile photo removed (the file was deleted)" {
			t.Fatalf("clear audited for %d: %+v", id, audit.Items[0])
		}
	}
	admin.must("GET", fmt.Sprintf("/api/v1/media/%d", other.ID), nil, nil, 200)

	// Deleting a person unlinks them from media without touching the media.
	admin.must("DELETE", fmt.Sprintf("/api/v1/persons/%d", mary.ID), nil, nil, 204)
	admin.must("GET", fmt.Sprintf("/api/v1/media/%d", other.ID), nil, &o, 200)
	if len(o.PersonIDs) != 0 || len(o.People) != 0 {
		t.Fatalf("deleted person still linked: %+v", o)
	}

	// Backups keep uids, links and portraits exactly.
	admin.must("PUT", fmt.Sprintf("/api/v1/persons/%d/portrait", tom.ID), map[string]any{"mediaId": other.ID}, nil, 200)
	code, archive, _ := admin.raw("/api/v1/backups/download")
	if code != 200 {
		t.Fatalf("backup: %d", code)
	}
	admin.must("PUT", fmt.Sprintf("/api/v1/persons/%d/portrait", tom.ID), map[string]any{"mediaId": nil}, nil, 200)
	admin.must("DELETE", fmt.Sprintf("/api/v1/media/%d", other.ID), nil, nil, 204)
	var info struct {
		Name string `json:"name"`
	}
	if code := admin.upload("/api/v1/backups/upload", "file", "u.tar.gz", archive, nil, &info); code != 201 {
		t.Fatalf("upload backup: %d", code)
	}
	admin.must("POST", "/api/v1/backups/"+info.Name+"/restore", map[string]string{"confirm": "RESTORE"}, nil, 200)
	admin.must("GET", fmt.Sprintf("/api/v1/persons/%d", tom.ID), nil, &p, 200)
	admin.must("GET", fmt.Sprintf("/api/v1/media/%d", other.ID), nil, &o, 200)
	if p.UID != tom.UID || o.UID != other.UID || p.PortraitMediaID == nil || *p.PortraitMediaID != other.ID || len(o.People) != 1 || o.People[0].UID != tom.UID {
		t.Fatalf("after restore: person %+v media %+v", p, o)
	}
}
