package webapp

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"notes-bot/internal/diaryreview"
	"notes-bot/internal/galleryreview"
)

func (a *App) galleryAlbums(w http.ResponseWriter, r *http.Request) error {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return galleryreview.ErrInvalid
	}
	id := r.PathValue("album")
	for name, values := range q {
		if len(values) != 1 {
			return galleryreview.ErrInvalid
		}
		switch name {
		case "offset":
		case "pending":
			if id == "" || values[0] != "true" && values[0] != "false" {
				return galleryreview.ErrInvalid
			}
		default:
			return galleryreview.ErrInvalid
		}
	}
	pending := q.Get("pending") == "true"
	offset := 0
	if q.Has("offset") {
		offset, err = strconv.Atoi(q.Get("offset"))
		if err != nil {
			return galleryreview.ErrInvalid
		}
	}
	if id != "" {
		page, err := a.Gallery.Album(r.Context(), id, offset, pending)
		if err != nil {
			return err
		}
		// Gallery may have just restarted. Only refill a known missing
		// directory on the first page. A failed refresh must not hide photos.
		if offset == 0 && page.DirectoryAvailable != nil && !*page.DirectoryAvailable {
			refresh, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			defer cancel()
			if a.publishGalleryDirectory(refresh, diaryreview.People{}, false) {
				if fresh, err := a.Gallery.Album(refresh, id, offset, pending); err == nil {
					page = fresh
				}
			}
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
	r.Body = http.MaxBytesReader(w, r.Body, galleryreview.MaxFaceMarksBytes)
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

func (a *App) galleryAlbumPreview(w http.ResponseWriter, r *http.Request) error {
	var req galleryreview.AlbumAssignment
	if r.URL.RawQuery != "" {
		return galleryreview.ErrInvalid
	}
	if !mobileDecode(w, r, &req) {
		return nil
	}
	result, err := a.Gallery.PreviewAlbums(r.Context(), req)
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, result)
	return nil
}

func (a *App) galleryAssign(w http.ResponseWriter, r *http.Request) error {
	var req galleryreview.AlbumAssignment
	if r.URL.RawQuery != "" {
		return galleryreview.ErrInvalid
	}
	if !mobileDecode(w, r, &req) {
		return nil
	}
	var result galleryreview.AlbumResult
	var err error
	if req.CreatePersonName != "" {
		result, err = a.createGalleryPerson(r.Context(), req)
	} else {
		result, err = a.Gallery.AssignAlbums(r.Context(), req)
	}
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, result)
	return nil
}
