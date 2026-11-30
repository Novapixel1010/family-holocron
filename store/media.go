package store

import "strings"

// Media is an uploaded file (photo, document, recording).
type Media struct {
	ID           int64   `json:"id"`
	UID          string  `json:"uid"`
	StoragePath  string  `json:"-"` // relative to the media directory
	OriginalName string  `json:"originalName"`
	MimeType     string  `json:"mimeType"`
	SizeBytes    int64   `json:"sizeBytes"`
	SHA256       string  `json:"sha256"`
	Title        string  `json:"title"`
	Description  string  `json:"description"`
	TakenDate    string  `json:"takenDate"`
	PersonIDs    []int64 `json:"personIds"`
	// People are the linked people (same order as PersonIDs is not guaranteed; sorted by name).
	People []MediaPerson `json:"people"`
	Attribution
}

// MediaPerson is a person linked to a media item.
type MediaPerson struct {
	ID   int64  `json:"id"`
	UID  string `json:"uid"`
	Name string `json:"name"`
}

// IsImage reports whether the item can be shown as a picture (e.g. a profile photo).
func (m *Media) IsImage() bool { return strings.HasPrefix(m.MimeType, "image/") }

// MediaInput holds editable media metadata.
type MediaInput struct {
	Title       string  `json:"title"`
	Description string  `json:"description"`
	TakenDate   string  `json:"takenDate"`
	PersonIDs   []int64 `json:"personIds"`
}

// FindMedia filters media.
type FindMedia struct {
	PersonID *int64
	UID      string // exact uid
	Images   bool   // only image/* items
	Query    string // title, file name, description or a linked person's name
	Limit    int
	Offset   int
}
