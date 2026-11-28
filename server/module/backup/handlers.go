package backup

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/novapixel1010/family-holocron/server/apiutil"
	"github.com/novapixel1010/family-holocron/store"
)

// ConfirmPhrase must be sent to confirm a restore.
const ConfirmPhrase = "RESTORE"

// Module exposes the backup service over HTTP (admin only).
type Module struct {
	Service        *Service
	MaxUploadBytes int64
}

// Register mounts routes.
func (m *Module) Register(rt *apiutil.Router) {
	rt.Handle("GET /api/v1/backups", apiutil.Admin, m.list)
	rt.Handle("POST /api/v1/backups", apiutil.Admin, m.create)
	rt.Handle("GET /api/v1/backups/download", apiutil.Admin, m.downloadFresh)
	rt.Handle("POST /api/v1/backups/upload", apiutil.Admin, m.upload)
	rt.Handle("GET /api/v1/backups/{name}/download", apiutil.Admin, m.download)
	rt.Handle("DELETE /api/v1/backups/{name}", apiutil.Admin, m.delete)
	rt.Handle("POST /api/v1/backups/{name}/restore", apiutil.Admin, m.restore)
}

func mapErr(err error) error {
	var ve *ValidationError
	if errors.As(err, &ve) {
		return &apiutil.Error{Status: http.StatusUnprocessableEntity, Code: "invalid_backup", Message: ve.Error()}
	}
	if errors.Is(err, store.ErrNotFound) {
		return apiutil.NotFound("Backup")
	}
	return err
}

// @Summary		List stored backups
// @Description	Requires the admin role.
// @Tags			Backups
// @Produce		json
// @Success		200	{array}	backup.Info
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Security		BearerAuth
// @Router			/v1/backups [get]
func (m *Module) list(w http.ResponseWriter, r *http.Request) error {
	items, err := m.Service.List()
	if err != nil {
		return err
	}
	return apiutil.OK(w, items)
}

// @Summary		Create a backup
// @Description	Writes a backup archive (database snapshot, JSON export and media) to the backup directory. Requires the admin role.
// @Tags			Backups
// @Produce		json
// @Success		201	{object}	backup.Info
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Security		BearerAuth
// @Router			/v1/backups [post]
func (m *Module) create(w http.ResponseWriter, r *http.Request) error {
	info, err := m.Service.CreateStored(r.Context(), apiutil.ActorFrom(r.Context()), KindManual, "holocron-backup-")
	if err != nil {
		return err
	}
	return apiutil.Created(w, info)
}

// downloadFresh creates a stored backup and streams it.
//
// @Summary		Create and download a backup
// @Description	Creates a stored backup and streams it as .tar.gz. Requires the admin role.
// @Tags			Backups
// @Produce		application/gzip
// @Success		200	{file}	file
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Security		BearerAuth
// @Router			/v1/backups/download [get]
func (m *Module) downloadFresh(w http.ResponseWriter, r *http.Request) error {
	info, err := m.Service.CreateStored(r.Context(), apiutil.ActorFrom(r.Context()), KindManual, "holocron-backup-")
	if err != nil {
		return err
	}
	return m.serve(w, r, info.Name)
}

func (m *Module) serve(w http.ResponseWriter, r *http.Request, name string) error {
	p, err := m.Service.Path(name)
	if err != nil {
		return mapErr(err)
	}
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
	w.Header().Set("X-Backup-Name", name)
	http.ServeContent(w, r, name, st.ModTime(), f)
	return nil
}

// @Summary		Download a stored backup
// @Description	Requires the admin role.
// @Tags			Backups
// @Produce		application/gzip
// @Param			name	path	string	true	"Backup file name"
// @Success		200	{file}	file
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Backup not found"
// @Security		BearerAuth
// @Router			/v1/backups/{name}/download [get]
func (m *Module) download(w http.ResponseWriter, r *http.Request) error {
	return m.serve(w, r, r.PathValue("name"))
}

// @Summary		Delete a stored backup
// @Description	Requires the admin role.
// @Tags			Backups
// @Produce		json
// @Param			name	path	string	true	"Backup file name"
// @Success		204	"No Content"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Backup not found"
// @Security		BearerAuth
// @Router			/v1/backups/{name} [delete]
func (m *Module) delete(w http.ResponseWriter, r *http.Request) error {
	if err := m.Service.Delete(r.Context(), apiutil.ActorFrom(r.Context()), r.PathValue("name")); err != nil {
		return mapErr(err)
	}
	return apiutil.NoContent(w)
}

// @Summary		Upload a backup
// @Description	Stores and validates an uploaded backup archive (multipart field file, or the raw .tar.gz as the body). Nothing is restored yet. Requires the admin role.
// @Tags			Backups
// @Accept		multipart/form-data
// @Produce		json
// @Param			file	formData	file	true	"A holocron-backup-….tar.gz archive"
// @Success		201	{object}	backup.Info
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		413	{object}	apiutil.ErrorResponse	"Archive too large"
// @Failure		422	{object}	apiutil.ErrorResponse	"Not a valid backup"
// @Security		BearerAuth
// @Router			/v1/backups/upload [post]
func (m *Module) upload(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, m.MaxUploadBytes)
	var body = r.Body
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		mr, err := r.MultipartReader()
		if err != nil {
			return apiutil.BadRequest("Invalid upload.")
		}
		for {
			part, err := mr.NextPart()
			if err != nil {
				return store.Invalid("file", "choose a backup archive to upload")
			}
			if part.FormName() == "file" {
				body = part
				break
			}
		}
	}
	info, err := m.Service.Upload(r.Context(), apiutil.ActorFrom(r.Context()), body)
	if err != nil {
		return mapErr(err)
	}
	return apiutil.Created(w, info)
}

// @Summary		Restore a backup
// @Description	Replaces ALL data with the backup's after taking a safety snapshot. Requires confirm = RESTORE. Requires the admin role.
// @Tags			Backups
// @Accept		json
// @Produce		json
// @Param			name	path	string	true	"Backup file name"
// @Param			body	body	backup.RestoreRequest	true	"Confirmation"
// @Success		200	{object}	backup.RestoreResponse
// @Failure		400	{object}	apiutil.ErrorResponse	"Malformed request"
// @Failure		401	{object}	apiutil.ErrorResponse	"Not signed in, or the access token is invalid, revoked or expired"
// @Failure		403	{object}	apiutil.ErrorResponse	"Not allowed for your role, or a temporary password must be changed first"
// @Failure		404	{object}	apiutil.ErrorResponse	"Backup not found"
// @Failure		422	{object}	apiutil.ErrorResponse	"Not confirmed, or the backup is invalid"
// @Security		BearerAuth
// @Router			/v1/backups/{name}/restore [post]
func (m *Module) restore(w http.ResponseWriter, r *http.Request) error {
	var in RestoreRequest
	if err := apiutil.Decode(r, &in); err != nil {
		return err
	}
	if in.Confirm != ConfirmPhrase {
		return &store.ValidationError{Message: `Type RESTORE to confirm. This replaces all current data.`, Fields: map[string]string{"confirm": "type RESTORE to confirm"}}
	}
	u := apiutil.UserFrom(r.Context())
	keep := store.KeepSession{TokenHash: apiutil.SessionFrom(r.Context()), UserID: u.ID, Username: u.Username}
	start := time.Now()
	res, err := m.Service.Restore(r.Context(), u.Actor(), r.PathValue("name"), keep)
	if err != nil {
		return mapErr(err)
	}
	return apiutil.OK(w, RestoreResponse{Result: res, DurationMs: time.Since(start).Milliseconds()})
}

// RestoreRequest is the body of POST /backups/{name}/restore.
type RestoreRequest struct {
	// Confirm must be exactly "RESTORE".
	Confirm string `json:"confirm" example:"RESTORE"`
}

// RestoreResponse reports a completed restore.
type RestoreResponse struct {
	Result     *RestoreResult `json:"result"`
	DurationMs int64          `json:"durationMs"`
}
