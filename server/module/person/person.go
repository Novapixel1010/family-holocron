// Package person implements the people, relationships and notes API.
package person

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/novapixel1010/family-holocron/server/apiutil"
	"github.com/novapixel1010/family-holocron/store"
)

// Module is the person domain module.
type Module struct{ Store *store.Store }

// Register mounts routes.
func (m *Module) Register(rt *apiutil.Router) {
	rt.Handle("GET /api/v1/persons", apiutil.Viewer, m.list)
	rt.Handle("POST /api/v1/persons", apiutil.Editor, m.create)
	rt.Handle("GET /api/v1/persons/{id}", apiutil.Viewer, m.get)
	rt.Handle("PUT /api/v1/persons/{id}", apiutil.Editor, m.update)
	rt.Handle("DELETE /api/v1/persons/{id}", apiutil.Editor, m.delete)
	rt.Handle("GET /api/v1/persons/{id}/family", apiutil.Viewer, m.family)
	rt.Handle("PUT /api/v1/persons/{id}/portrait", apiutil.Editor, m.setPortrait)

	rt.Handle("GET /api/v1/relationships", apiutil.Viewer, m.listRels)
	rt.Handle("POST /api/v1/relationships", apiutil.Editor, m.createRel)
	rt.Handle("GET /api/v1/relationships/{id}", apiutil.Viewer, m.getRel)
	rt.Handle("PUT /api/v1/relationships/{id}", apiutil.Editor, m.updateRel)
	rt.Handle("DELETE /api/v1/relationships/{id}", apiutil.Editor, m.deleteRel)

	rt.Handle("GET /api/v1/persons/{id}/notes", apiutil.Viewer, m.listNotes)
	rt.Handle("POST /api/v1/persons/{id}/notes", apiutil.Editor, m.createNote)
	rt.Handle("PUT /api/v1/notes/{id}", apiutil.Editor, m.updateNote)
	rt.Handle("DELETE /api/v1/notes/{id}", apiutil.Editor, m.deleteNote)
}

// @Summary		List people
// @Description	Searches and pages through people. Requires any signed-in user (viewer or above).
// @Tags			People
// @Produce		json
// @Param			q	query	string	false	"Name search"
// @Param			sort	query	string	false	"Sort order"	Enums(name, birth, updated)
// @Param			ids	query	string	false	"Comma-separated person IDs"
// @Param			uid	query	string	false	"Exact unique ID (uid)"
// @Param			limit	query	int	false	"Page size (1–1000)"	default(50)
// @Param			offset	query	int	false	"Offset"	default(0)
// @Success		200	{object}	person.PersonPage
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Security		BearerAuth
// @Router			/v1/persons [get]
func (m *Module) list(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	find := store.FindPerson{
		Query:  q.Get("q"),
		UID:    strings.TrimSpace(q.Get("uid")),
		Sort:   store.PersonSort(q.Get("sort")),
		Limit:  apiutil.QueryInt(r, "limit", 50, 1, 1000),
		Offset: apiutil.QueryInt(r, "offset", 0, 0, 1<<30),
	}
	if ids := q.Get("ids"); ids != "" {
		find.IDs = []int64{}
		for _, part := range strings.Split(ids, ",") {
			id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
			if err != nil || id <= 0 {
				return apiutil.BadRequest("invalid ids")
			}
			find.IDs = append(find.IDs, id)
		}
	}
	items, total, err := m.Store.ListPersons(r.Context(), find)
	if err != nil {
		return err
	}
	return apiutil.OK(w, PersonPage{Items: items, Total: total})
}

// @Summary		Create a person
// @Description	Dates are YYYY-MM-DD (or YYYY-MM / YYYY). Requires the editor or admin role.
// @Tags			People
// @Accept		json
// @Produce		json
// @Param			body	body	store.PersonInput	true	"The person"
// @Success		201	{object}	store.Person
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		422	{object}	apiutil.ErrorResponse	"Validation failed; see error.fields"
// @Security		BearerAuth
// @Router			/v1/persons [post]
func (m *Module) create(w http.ResponseWriter, r *http.Request) error {
	var in store.PersonInput
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	if err := checkSex(&in); err != nil {
		return err
	}
	if err := checkVitalDates(&in, nil, time.Now()); err != nil {
		return err
	}
	p, err := m.Store.CreatePerson(r.Context(), apiutil.ActorFrom(r.Context()), in)
	if err != nil {
		return err
	}
	return apiutil.Created(w, p)
}

// @Summary		Get a person
// @Description	Requires any signed-in user (viewer or above).
// @Tags			People
// @Produce		json
// @Param			id	path	int	true	"Person ID"
// @Success		200	{object}	store.Person
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Person not found"
// @Security		BearerAuth
// @Router			/v1/persons/{id} [get]
func (m *Module) get(w http.ResponseWriter, r *http.Request) error {
	id, err := apiutil.PathID(r, "id")
	if err != nil {
		return err
	}
	p, err := m.Store.GetPerson(r.Context(), id)
	if err != nil {
		return notFound(err, "Person")
	}
	return apiutil.OK(w, p)
}

// checkSex accepts only M, F or U (case-insensitive; empty means U) and answers
// anything else, including the former X ("other"), with 400 Bad Request.
func checkSex(in *store.PersonInput) error {
	s := strings.ToUpper(strings.TrimSpace(in.Sex))
	if s == "" {
		s = store.SexUnknown
	}
	if !store.ValidSex(s) {
		return &apiutil.Error{Status: http.StatusBadRequest, Code: "invalid_sex",
			Message: "Sex must be Male (M), Female (F) or Unknown (U).", Fields: map[string]string{"sex": store.SexError}}
	}
	in.Sex = s
	return nil
}

func notFound(err error, what string) error {
	if err == store.ErrNotFound {
		return apiutil.NotFound(what)
	}
	return err
}

// @Summary		Update a person
// @Description	Replaces the person's editable fields. Requires the editor or admin role.
// @Tags			People
// @Accept		json
// @Produce		json
// @Param			id	path	int	true	"Person ID"
// @Param			body	body	store.PersonInput	true	"The person"
// @Success		200	{object}	store.Person
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Person not found"
// @Failure		422	{object}	apiutil.ErrorResponse	"Validation failed; see error.fields"
// @Security		BearerAuth
// @Router			/v1/persons/{id} [put]
func (m *Module) update(w http.ResponseWriter, r *http.Request) error {
	id, err := apiutil.PathID(r, "id")
	if err != nil {
		return err
	}
	var in store.PersonInput
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	if err := checkSex(&in); err != nil {
		return err
	}
	before, err := m.Store.GetPerson(r.Context(), id)
	if err != nil {
		return notFound(err, "Person")
	}
	if err := checkVitalDates(&in, before, time.Now()); err != nil {
		return err
	}
	p, err := m.Store.UpdatePerson(r.Context(), apiutil.ActorFrom(r.Context()), id, in)
	if err != nil {
		return notFound(err, "Person")
	}
	return apiutil.OK(w, p)
}

// @Summary		Delete a person
// @Description	Also removes their relationships and notes. Requires the editor or admin role.
// @Tags			People
// @Produce		json
// @Param			id	path	int	true	"Person ID"
// @Success		204	"No Content"
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Person not found"
// @Security		BearerAuth
// @Router			/v1/persons/{id} [delete]
func (m *Module) delete(w http.ResponseWriter, r *http.Request) error {
	id, err := apiutil.PathID(r, "id")
	if err != nil {
		return err
	}
	if err := m.Store.DeletePerson(r.Context(), apiutil.ActorFrom(r.Context()), id); err != nil {
		return notFound(err, "Person")
	}
	return apiutil.NoContent(w)
}

// PersonPage is one page of people and the total number matching.
type PersonPage struct {
	Items []*store.Person `json:"items"`
	Total int             `json:"total"`
}

// Relative is a person together with the relationship that links them.
type Relative struct {
	Person       *store.Person       `json:"person"`
	Relationship *store.Relationship `json:"relationship,omitempty"`
}

// Family is the immediate family of a person.
type Family struct {
	Parents  []Relative `json:"parents"`
	Spouses  []Relative `json:"spouses"`
	Children []Relative `json:"children"`
	Siblings []Relative `json:"siblings"`
}

// @Summary		Immediate family
// @Description	Parents, spouses, children and siblings of a person. Requires any signed-in user (viewer or above).
// @Tags			People
// @Produce		json
// @Param			id	path	int	true	"Person ID"
// @Success		200	{object}	person.Family
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Person not found"
// @Security		BearerAuth
// @Router			/v1/persons/{id}/family [get]
func (m *Module) family(w http.ResponseWriter, r *http.Request) error {
	id, err := apiutil.PathID(r, "id")
	if err != nil {
		return err
	}
	ctx := r.Context()
	if _, err := m.Store.GetPerson(ctx, id); err != nil {
		return notFound(err, "Person")
	}
	rels, err := m.Store.ListRelationships(ctx, store.FindRelationship{PersonID: &id})
	if err != nil {
		return err
	}
	fam := Family{Parents: []Relative{}, Spouses: []Relative{}, Children: []Relative{}, Siblings: []Relative{}}
	type link struct {
		bucket *[]Relative
		other  int64
		rel    *store.Relationship
	}
	var links []link
	var parentIDs []int64
	for _, rel := range rels {
		switch {
		case rel.Type == store.RelParent && rel.Person2ID == id:
			links = append(links, link{&fam.Parents, rel.Person1ID, rel})
			parentIDs = append(parentIDs, rel.Person1ID)
		case rel.Type == store.RelParent && rel.Person1ID == id:
			links = append(links, link{&fam.Children, rel.Person2ID, rel})
		case rel.Type == store.RelSpouse:
			other := rel.Person1ID
			if other == id {
				other = rel.Person2ID
			}
			links = append(links, link{&fam.Spouses, other, rel})
		}
	}
	// Siblings: other children of any parent.
	sibIDs := []int64{}
	if len(parentIDs) > 0 {
		sib, err := m.Store.ListRelationships(ctx, store.FindRelationship{ParentIDs: parentIDs})
		if err != nil {
			return err
		}
		for _, s := range sib {
			if s.Person2ID != id && !slices.Contains(sibIDs, s.Person2ID) {
				sibIDs = append(sibIDs, s.Person2ID)
			}
		}
	}
	ids := append([]int64{}, sibIDs...)
	for _, l := range links {
		ids = append(ids, l.other)
	}
	people, _, err := m.Store.ListPersons(ctx, store.FindPerson{IDs: ids, Sort: store.SortByBirth})
	if err != nil {
		return err
	}
	byID := map[int64]*store.Person{}
	for _, p := range people {
		byID[p.ID] = p
	}
	for _, l := range links {
		if p := byID[l.other]; p != nil {
			*l.bucket = append(*l.bucket, Relative{Person: p, Relationship: l.rel})
		}
	}
	for _, p := range people {
		if slices.Contains(sibIDs, p.ID) {
			fam.Siblings = append(fam.Siblings, Relative{Person: p})
		}
	}
	return apiutil.OK(w, fam)
}

// @Summary		List relationships
// @Description	Requires any signed-in user (viewer or above).
// @Tags			Relationships
// @Produce		json
// @Param			personId	query	int	false	"Only relationships involving this person"
// @Param			type	query	string	false	"Relationship type"	Enums(parent, spouse)
// @Success		200	{array}	store.Relationship
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Security		BearerAuth
// @Router			/v1/relationships [get]
func (m *Module) listRels(w http.ResponseWriter, r *http.Request) error {
	pid, err := apiutil.QueryID(r, "personId")
	if err != nil {
		return err
	}
	rels, err := m.Store.ListRelationships(r.Context(), store.FindRelationship{PersonID: pid, Type: r.URL.Query().Get("type")})
	if err != nil {
		return err
	}
	return apiutil.OK(w, rels)
}

// @Summary		Create a relationship
// @Description	parent links person1 (parent) to person2 (child); spouse links two partners. Parent cycles are refused. Requires the editor or admin role.
// @Tags			Relationships
// @Accept		json
// @Produce		json
// @Param			body	body	store.RelationshipInput	true	"The relationship"
// @Success		201	{object}	store.Relationship
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		409	{object}	apiutil.ErrorResponse	"Duplicate or cyclic relationship"
// @Failure		422	{object}	apiutil.ErrorResponse	"Validation failed; see error.fields"
// @Security		BearerAuth
// @Router			/v1/relationships [post]
func (m *Module) createRel(w http.ResponseWriter, r *http.Request) error {
	var in store.RelationshipInput
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	if err := checkRelationshipDates(&in, nil, time.Now()); err != nil {
		return err
	}
	rel, err := m.Store.CreateRelationship(r.Context(), apiutil.ActorFrom(r.Context()), in)
	if err != nil {
		return err
	}
	return apiutil.Created(w, rel)
}

// @Summary		Get a relationship
// @Description	Requires any signed-in user (viewer or above).
// @Tags			Relationships
// @Produce		json
// @Param			id	path	int	true	"Relationship ID"
// @Success		200	{object}	store.Relationship
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Relationship not found"
// @Security		BearerAuth
// @Router			/v1/relationships/{id} [get]
func (m *Module) getRel(w http.ResponseWriter, r *http.Request) error {
	id, err := apiutil.PathID(r, "id")
	if err != nil {
		return err
	}
	rel, err := m.Store.GetRelationship(r.Context(), id)
	if err != nil {
		return notFound(err, "Relationship")
	}
	return apiutil.OK(w, rel)
}

// @Summary		Update a relationship
// @Description	Requires the editor or admin role.
// @Tags			Relationships
// @Accept		json
// @Produce		json
// @Param			id	path	int	true	"Relationship ID"
// @Param			body	body	store.RelationshipInput	true	"The relationship"
// @Success		200	{object}	store.Relationship
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Relationship not found"
// @Failure		409	{object}	apiutil.ErrorResponse	"Duplicate or cyclic relationship"
// @Failure		422	{object}	apiutil.ErrorResponse	"Validation failed; see error.fields"
// @Security		BearerAuth
// @Router			/v1/relationships/{id} [put]
func (m *Module) updateRel(w http.ResponseWriter, r *http.Request) error {
	id, err := apiutil.PathID(r, "id")
	if err != nil {
		return err
	}
	var in store.RelationshipInput
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	before, err := m.Store.GetRelationship(r.Context(), id)
	if err != nil {
		return notFound(err, "Relationship")
	}
	if err := checkRelationshipDates(&in, before, time.Now()); err != nil {
		return err
	}
	rel, err := m.Store.UpdateRelationship(r.Context(), apiutil.ActorFrom(r.Context()), id, in)
	if err != nil {
		return notFound(err, "Relationship")
	}
	return apiutil.OK(w, rel)
}

// @Summary		Delete a relationship
// @Description	Requires the editor or admin role.
// @Tags			Relationships
// @Produce		json
// @Param			id	path	int	true	"Relationship ID"
// @Success		204	"No Content"
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Relationship not found"
// @Security		BearerAuth
// @Router			/v1/relationships/{id} [delete]
func (m *Module) deleteRel(w http.ResponseWriter, r *http.Request) error {
	id, err := apiutil.PathID(r, "id")
	if err != nil {
		return err
	}
	if err := m.Store.DeleteRelationship(r.Context(), apiutil.ActorFrom(r.Context()), id); err != nil {
		return notFound(err, "Relationship")
	}
	return apiutil.NoContent(w)
}

// @Summary		List a person's notes
// @Description	Requires any signed-in user (viewer or above).
// @Tags			Notes
// @Produce		json
// @Param			id	path	int	true	"Person ID"
// @Success		200	{array}	store.Note
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Person not found"
// @Security		BearerAuth
// @Router			/v1/persons/{id}/notes [get]
func (m *Module) listNotes(w http.ResponseWriter, r *http.Request) error {
	id, err := apiutil.PathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := m.Store.GetPerson(r.Context(), id); err != nil {
		return notFound(err, "Person")
	}
	notes, err := m.Store.ListNotes(r.Context(), id)
	if err != nil {
		return err
	}
	return apiutil.OK(w, notes)
}

// @Summary		Add a note to a person
// @Description	Requires the editor or admin role.
// @Tags			Notes
// @Accept		json
// @Produce		json
// @Param			id	path	int	true	"Person ID"
// @Param			body	body	store.NoteInput	true	"The note (Markdown)"
// @Success		201	{object}	store.Note
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Person not found"
// @Failure		422	{object}	apiutil.ErrorResponse	"Validation failed; see error.fields"
// @Security		BearerAuth
// @Router			/v1/persons/{id}/notes [post]
func (m *Module) createNote(w http.ResponseWriter, r *http.Request) error {
	id, err := apiutil.PathID(r, "id")
	if err != nil {
		return err
	}
	var in store.NoteInput
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	n, err := m.Store.CreateNote(r.Context(), apiutil.ActorFrom(r.Context()), id, in)
	if err != nil {
		return notFound(err, "Person")
	}
	return apiutil.Created(w, n)
}

// @Summary		Update a note
// @Description	Requires the editor or admin role.
// @Tags			Notes
// @Accept		json
// @Produce		json
// @Param			id	path	int	true	"Note ID"
// @Param			body	body	store.NoteInput	true	"The note (Markdown)"
// @Success		200	{object}	store.Note
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Note not found"
// @Failure		422	{object}	apiutil.ErrorResponse	"Validation failed; see error.fields"
// @Security		BearerAuth
// @Router			/v1/notes/{id} [put]
func (m *Module) updateNote(w http.ResponseWriter, r *http.Request) error {
	id, err := apiutil.PathID(r, "id")
	if err != nil {
		return err
	}
	var in store.NoteInput
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	n, err := m.Store.UpdateNote(r.Context(), apiutil.ActorFrom(r.Context()), id, in)
	if err != nil {
		return notFound(err, "Note")
	}
	return apiutil.OK(w, n)
}

// @Summary		Delete a note
// @Description	Requires the editor or admin role.
// @Tags			Notes
// @Produce		json
// @Param			id	path	int	true	"Note ID"
// @Success		204	"No Content"
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Note not found"
// @Security		BearerAuth
// @Router			/v1/notes/{id} [delete]
func (m *Module) deleteNote(w http.ResponseWriter, r *http.Request) error {
	id, err := apiutil.PathID(r, "id")
	if err != nil {
		return err
	}
	if err := m.Store.DeleteNote(r.Context(), apiutil.ActorFrom(r.Context()), id); err != nil {
		return notFound(err, "Note")
	}
	return apiutil.NoContent(w)
}

// PortraitRequest is the body of PUT /persons/{id}/portrait.
type PortraitRequest struct {
	// MediaID is an image to use as the profile photo, or null to remove the photo.
	MediaID *int64 `json:"mediaId" extensions:"x-nullable"`
}

// @Summary		Set or remove a profile photo
// @Description	Sets the person's profile photo to an uploaded image (which is also linked to the person), or removes it with mediaId null. Only the photo reference changes; the media item itself is kept. Requires the editor or admin role.
// @Tags			People
// @Accept			json
// @Produce		json
// @Param			id	path	int	true	"Person ID"
// @Param			body	body	person.PortraitRequest	true	"Image to use, or null"
// @Success		200	{object}	store.Person
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Person not found"
// @Failure		422	{object}	apiutil.ErrorResponse	"Unknown media item, or not an image"
// @Security		BearerAuth
// @Router			/v1/persons/{id}/portrait [put]
func (m *Module) setPortrait(w http.ResponseWriter, r *http.Request) error {
	id, err := apiutil.PathID(r, "id")
	if err != nil {
		return err
	}
	var in PortraitRequest
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	if in.MediaID != nil && *in.MediaID <= 0 {
		return store.Invalid("mediaId", "invalid media id")
	}
	p, err := m.Store.SetPortrait(r.Context(), apiutil.ActorFrom(r.Context()), id, in.MediaID)
	if err != nil {
		return notFound(err, "Person")
	}
	return apiutil.OK(w, p)
}
