package webapp

import (
	"net/http"
	"net/url"
	"strconv"

	"notes-bot/internal/galleryreview"
)

func (a *App) galleryPhotoAlbums(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("person")
	q := galleryreview.PhotoAlbumQuery{Limit: 60}
	if id != "" {
		q.Limit = 12
	}
	params, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return galleryreview.ErrInvalid
	}
	for k, values := range params {
		if len(values) != 1 || values[0] == "" {
			return galleryreview.ErrInvalid
		}
		switch k {
		case "revision":
			q.Revision = values[0]
		case "offset", "limit":
			n, parseErr := strconv.ParseUint(values[0], 10, 31)
			if parseErr != nil {
				return galleryreview.ErrInvalid
			}
			if k == "limit" {
				q.Limit = int(n)
			} else {
				q.Offset = int(n)
			}
		default:
			return galleryreview.ErrInvalid
		}
	}
	var page any
	if id == "" {
		page, err = a.Gallery.PhotoAlbums(r.Context(), q)
	} else {
		page, err = a.Gallery.PhotoAlbum(r.Context(), id, q)
	}
	if err != nil {
		return err
	}
	galleryAlbumJSON(w, r, page)
	return nil
}
