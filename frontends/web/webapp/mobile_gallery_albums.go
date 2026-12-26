package webapp

import (
	"net/http"
	"net/url"
	"strconv"

	"notes-bot/internal/galleryreview"
)

func (a *App) galleryAlbums(w http.ResponseWriter, r *http.Request) error {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q) > 0 && (len(q) != 1 || len(q["offset"]) != 1) {
		return galleryreview.ErrInvalid
	}
	offset := 0
	if q.Has("offset") {
		offset, err = strconv.Atoi(q.Get("offset"))
		if err != nil {
			return galleryreview.ErrInvalid
		}
	}
	if id := r.PathValue("album"); id != "" {
		page, err := a.Gallery.Album(r.Context(), id, offset)
		if err != nil {
			return err
		}
		mobileJSON(w, http.StatusOK, page)
		return nil
	}
	list, err := a.Gallery.Albums(r.Context(), offset)
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, list)
	return nil
}

func (a *App) galleryMarks(w http.ResponseWriter, r *http.Request) error {
	var req galleryreview.FaceMarks
	if r.URL.RawQuery != "" {
		return galleryreview.ErrInvalid
	}
	if !mobileDecode(w, r, &req) {
		return nil
	}
	result, err := a.Gallery.MarkFaces(r.Context(), req)
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, result)
	return nil
}

func (a *App) galleryMove(w http.ResponseWriter, r *http.Request) error {
	var req galleryreview.FaceMove
	if r.URL.RawQuery != "" {
		return galleryreview.ErrInvalid
	}
	if !mobileDecode(w, r, &req) {
		return nil
	}
	result, err := a.Gallery.MoveFaces(r.Context(), req)
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, result)
	return nil
}
