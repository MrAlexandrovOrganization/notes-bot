package webapp

import (
	"net/http"
	"net/url"

	"notes-bot/internal/galleryreview"
)

func (a *App) galleryTags(w http.ResponseWriter, r *http.Request) error {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q) > 1 || (len(q) == 1 && len(q["q"]) != 1) {
		return galleryreview.ErrInvalid
	}
	result, err := a.Gallery.TopicSuggestions(r.Context(), q.Get("q"))
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, result)
	return nil
}

type galleryTagRequest galleryreview.UpdateTags

func (req *galleryTagRequest) UnmarshalJSON(data []byte) error {
	return decodeGalleryPhotoBatch(data, &req.Photos, map[string]any{
		"request_id": &req.RequestID, "add": &req.Add, "remove": &req.Remove,
	})
}

func (a *App) galleryUpdateTags(w http.ResponseWriter, r *http.Request) error {
	if r.URL.RawQuery != "" {
		return galleryreview.ErrInvalid
	}
	// 128 revision pairs plus two sets of 50 fully escaped 48-rune labels.
	r.Body = http.MaxBytesReader(w, r.Body, 96<<10)
	var req galleryTagRequest
	if !mobileDecode(w, r, &req) {
		return nil
	}
	result, err := a.Gallery.UpdateTags(r.Context(), galleryreview.UpdateTags(req))
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, result)
	return nil
}
