package webapp

import (
	"net/http"

	"notes-bot/internal/galleryreview"
)

func (a *App) galleryPeopleInbox(w http.ResponseWriter, r *http.Request) error {
	if r.URL.RawQuery != "" {
		return galleryreview.ErrInvalid
	}
	result, err := a.Gallery.PeopleInbox(r.Context())
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, result)
	return nil
}

func (a *App) galleryPeopleCoverage(w http.ResponseWriter, r *http.Request) error {
	if r.URL.RawQuery != "" {
		return galleryreview.ErrInvalid
	}
	result, err := a.Gallery.PeopleCoverage(r.Context())
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, result)
	return nil
}

func (a *App) galleryConfirmNone(w http.ResponseWriter, r *http.Request) error {
	if r.URL.RawQuery != "" {
		return galleryreview.ErrInvalid
	}
	// Enough for 128 pairs of SHA-256 identifiers and revisions.
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	var req galleryreview.ConfirmNone
	if !mobileDecode(w, r, &req) {
		return nil
	}
	result, err := a.Gallery.ConfirmNone(r.Context(), req)
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, result)
	return nil
}

func (a *App) galleryAssignNoFaces(w http.ResponseWriter, r *http.Request) error {
	if r.URL.RawQuery != "" {
		return galleryreview.ErrInvalid
	}
	// 128 photo revisions and up to 50 Notes UUIDs.
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	var req galleryreview.AssignNoFaces
	if !mobileDecode(w, r, &req) {
		return nil
	}
	result, err := a.Gallery.AssignNoFaces(r.Context(), req)
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, result)
	return nil
}

func (a *App) galleryRetagPhotos(w http.ResponseWriter, r *http.Request) error {
	if r.URL.RawQuery != "" {
		return galleryreview.ErrInvalid
	}
	// 128 photo revisions and up to 50 Notes UUIDs.
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	var req galleryreview.RetagPhotos
	if !mobileDecode(w, r, &req) {
		return nil
	}
	result, err := a.Gallery.RetagPhotos(r.Context(), req)
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, result)
	return nil
}
