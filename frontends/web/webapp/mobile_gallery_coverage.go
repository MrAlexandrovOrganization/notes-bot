package webapp

import (
	"encoding/json"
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

// Reject duplicate fields, including a second action or confirmation bit,
// before normalizing the payload for Gallery.
type galleryClearRequest galleryreview.ClearPhotos

func (req *galleryClearRequest) UnmarshalJSON(data []byte) error {
	return decodeGalleryPhotoBatch(data, &req.Photos, map[string]any{
		"request_id": &req.RequestID, "action": &req.Action,
		"source_id": &req.SourceID, "confirmed": &req.Confirmed,
		"add_ids": &req.AddIDs, "remove_ids": &req.RemoveIDs,
	})
}

func decodeGalleryPhotoBatch(data []byte, target *[]galleryreview.PhotoRevision, fields map[string]any) error {
	var photos []json.RawMessage
	fields["photos"] = &photos
	if err := decodeMobileObject(data, fields); err != nil {
		return err
	}
	*target = make([]galleryreview.PhotoRevision, len(photos))
	for i, raw := range photos {
		p := &(*target)[i]
		if err := decodeMobileObject(raw, map[string]any{"id": &p.ID, "revision": &p.Revision}); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) galleryClearPhotos(w http.ResponseWriter, r *http.Request) error {
	if r.URL.RawQuery != "" {
		return galleryreview.ErrInvalid
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	var req galleryClearRequest
	if !mobileDecode(w, r, &req) {
		return nil
	}
	result, err := a.Gallery.ClearPhotos(r.Context(), galleryreview.ClearPhotos(req))
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, result)
	return nil
}
