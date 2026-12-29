package webapp

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"notes-bot/internal/galleryreview"
)

func (a *App) registerGalleryReview(mux *http.ServeMux) {
	const path = "/mobile/v1/review/gallery/"
	mux.HandleFunc("GET "+path+"albums", a.albumHandler("list", a.galleryAlbums))
	mux.HandleFunc("GET "+path+"albums/queue", a.albumHandler("queue", a.galleryAlbumQueue))
	mux.HandleFunc("POST "+path+"albums/decision", a.albumHandler("decision", a.galleryAlbumDecision))
	mux.HandleFunc("POST "+path+"albums/suggestion-decision", a.albumHandler("suggestionDecision", a.gallerySuggestionDecision))
	mux.HandleFunc("GET "+path+"albums/{album}", a.albumHandler("detail", a.galleryAlbums))
	mux.HandleFunc("GET "+path+"albums/{album}/suggestions", a.albumHandler("suggestions", a.galleryAlbumSuggestions))
	mux.HandleFunc("POST "+path+"albums/quick-assign", a.albumHandler("quick", a.galleryQuickAssign))
	mux.HandleFunc("POST "+path+"albums/preview", a.albumHandler("preview", a.galleryAlbumPreview))
	mux.HandleFunc("POST "+path+"albums/assign", a.albumHandler("assign", a.galleryAssign))
	mux.HandleFunc("POST "+path+"albums/marks", a.albumHandler("marks", a.galleryMarks))
	mux.HandleFunc("POST "+path+"albums/move", a.albumHandler("move", a.galleryMove))
	mux.HandleFunc("GET "+path+"tags", a.galleryHandler(a.galleryTags))
	mux.HandleFunc("POST "+path+"tags/update", a.galleryHandler(a.galleryUpdateTags))
	mux.HandleFunc("POST "+path+"search", a.galleryHandler(a.gallerySearch))
	mux.HandleFunc("GET "+path+"archive", a.galleryHandler(a.galleryArchive))
	mux.HandleFunc("GET "+path+"people/inbox", a.galleryHandler(a.galleryPeopleInbox))
	mux.HandleFunc("GET "+path+"people/photo-albums", a.galleryHandler(a.galleryPhotoAlbums))
	mux.HandleFunc("GET "+path+"people/photo-albums/{person}", a.galleryHandler(a.galleryPhotoAlbums))
	mux.HandleFunc("GET "+path+"people/coverage", a.galleryHandler(a.galleryPeopleCoverage))
	mux.HandleFunc("POST "+path+"people/create", a.galleryHandler(a.galleryCreatePerson))
	mux.HandleFunc("POST "+path+"people/clear", a.galleryHandler(a.galleryClearPhotos))
	mux.HandleFunc("POST "+path+"people/retag", a.galleryHandler(a.galleryRetagPhotos))
	mux.HandleFunc("POST "+path+"people/assign-no-faces", a.galleryHandler(a.galleryAssignNoFaces))
	mux.HandleFunc("POST "+path+"people/confirm-none", a.galleryHandler(a.galleryConfirmNone))
	mux.HandleFunc("GET "+path+"directory", a.galleryHandler(a.galleryDirectory))
	mux.HandleFunc("GET "+path+"cards", a.galleryHandler(a.galleryCards))
	mux.HandleFunc("GET "+path+"card", a.galleryHandler(a.galleryCard))
	mux.HandleFunc("GET "+path+"preview", a.galleryHandler(a.galleryPreview))
	mux.HandleFunc("POST "+path+"action", a.galleryHandler(a.galleryAction))
}

func (a *App) galleryHandler(handler func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.Gallery == nil {
			mobileError(w, http.StatusServiceUnavailable)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		if session, ok := ctx.Value(mobileSessionKey{}).(sessionToken); ok {
			ctx = galleryreview.WithReadSession(ctx, session.ID)
		}
		err := handler(w, r.WithContext(ctx))
		switch {
		case err == nil:
			return
		case errors.Is(err, galleryreview.ErrUnavailable) && errors.Is(r.Context().Err(), context.Canceled):
			// Client closed the request. Distinguish this in access logs
			// from Gallery failures and our own deadline expiring.
			w.WriteHeader(499)
		case errors.Is(err, galleryreview.ErrInvalid):
			mobileError(w, http.StatusBadRequest)
		case errors.Is(err, galleryreview.ErrConflict):
			mobileError(w, http.StatusConflict)
		case errors.Is(err, galleryreview.ErrMissing):
			mobileError(w, http.StatusNotFound)
		default:
			mobileError(w, http.StatusServiceUnavailable)
		}
	}
}

func (a *App) galleryCards(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	kind := q.Get("kind")
	if kind == "" {
		kind = "all"
	}
	limit := 31
	if q.Has("limit") {
		n, err := strconv.Atoi(q.Get("limit"))
		if err != nil {
			return galleryreview.ErrInvalid
		}
		limit = n
	}
	page, err := a.Gallery.Cards(r.Context(), kind, q.Get("cursor"), limit)
	if err != nil {
		return err
	}
	var names []string
	if kind != "places" && len(page.Cards) > 0 {
		// The mobile picker can use names without a UUID. Only RunPeople publishes a filtered snapshot.
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		names = a.reviewDirectory(ctx)
	}
	mobileJSON(w, 200, struct {
		galleryreview.Page
		Directory []string `json:"directory"`
	}{page, append([]string{}, names...)})
	return nil
}

func (a *App) galleryCard(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	card, err := a.Gallery.Card(r.Context(), q.Get("id"), q.Get("kind"))
	if err != nil {
		return err
	}
	mobileJSON(w, 200, card)
	return nil
}

func (a *App) galleryPreview(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	data, err := a.Gallery.Preview(r.Context(), q.Get("id"), q.Get("size"))
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
	return nil
}

func (a *App) galleryAction(w http.ResponseWriter, r *http.Request) error {
	var action galleryreview.Action
	if !mobileDecode(w, r, &action) {
		return nil
	}
	if err := a.Gallery.Apply(r.Context(), action); err != nil {
		return err
	}
	if err := a.afterGallery(r.Context(), action); err != nil {
		return err
	}
	mobileJSON(w, 200, map[string]bool{"stored": true})
	return nil
}

type gallerySearchRequest galleryreview.SearchRequest

func (req *gallerySearchRequest) UnmarshalJSON(data []byte) error {
	fields := map[string]any{"query": &req.Query, "similar_id": &req.SimilarID, "limit": &req.Limit, "category": &req.Category}
	if err := decodeMobileObject(data, fields); err != nil {
		return err
	}
	if fields["category"] == nil && req.Category == "" {
		return errMobileObject
	}
	return nil
}

func (a *App) gallerySearch(w http.ResponseWriter, r *http.Request) error {
	var request gallerySearchRequest
	if !mobileDecode(w, r, &request) {
		return nil
	}
	page, err := a.Gallery.Search(r.Context(), galleryreview.SearchRequest(request))
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, page)
	return nil
}
