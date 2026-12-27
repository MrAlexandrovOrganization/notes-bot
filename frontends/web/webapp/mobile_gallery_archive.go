package webapp

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
	"notes-bot/internal/galleryreview"
)

func (a *App) galleryArchive(w http.ResponseWriter, r *http.Request) error {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q["cursor"]) > 1 || len(q["limit"]) > 1 || len(q["period"]) > 1 || len(q["tag"]) > 1 {
		return galleryreview.ErrInvalid
	}
	if q.Has("id") {
		if len(q) != 1 || len(q["id"]) != 1 {
			return galleryreview.ErrInvalid
		}
		photo, err := a.Gallery.ArchivePhoto(r.Context(), q.Get("id"))
		if err != nil {
			return err
		}
		mobileJSON(w, http.StatusOK, photo)
		return nil
	}
	limit := 36
	if q.Has("people") && (len(q["people"]) != 1 || q.Get("people") == "") {
		return galleryreview.ErrInvalid
	}
	if q.Has("limit") {
		n, err := strconv.Atoi(q.Get("limit"))
		if err != nil {
			return galleryreview.ErrInvalid
		}
		limit = n
	}
	page, err := a.Gallery.Archive(r.Context(), q.Get("cursor"), q.Get("period"), q.Get("tag"), q.Get("people"), limit)
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, page)
	return nil
}

// Return identifiers and display names only. In particular no geofence
// geometry, visit history, diary text or person-card contents leave Notes.
type galleryEntry struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type galleryDirectory struct {
	People []galleryEntry `json:"people"`
	Places []galleryEntry `json:"places"`
}

func (a *App) galleryDirectory(w http.ResponseWriter, r *http.Request) error {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || q.Has("identities") && (len(q["identities"]) != 1 || q.Get("identities") != "true") {
		return galleryreview.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	d := galleryDirectory{People: []galleryEntry{}, Places: []galleryEntry{}}
	people := a.dayPeople(ctx)
	for _, person := range galleryreview.DirectoryChoices(people, q.Has("identities")) {
		if utf8.RuneCountInString(person.Name) <= 48 {
			d.People = append(d.People, galleryEntry{ID: person.ID, Name: person.Name})
		}
	}
	seen := map[string]bool{}
	add := func(id, name string) {
		name = norm.NFC.String(strings.TrimSpace(name))
		key := strings.ToLower(name)
		if name == "" || utf8.RuneCountInString(name) > 48 || id == "" && seen[key] {
			return
		}
		seen[key] = true
		d.Places = append(d.Places, galleryEntry{ID: id, Name: name})
	}
	geoCtx, done := context.WithTimeout(ctx, 2*time.Second)
	places, err := a.listPlaces(geoCtx)
	done()
	if err == nil {
		for _, p := range places {
			add(p.GetId(), p.GetName())
		}
	}
	if a.Review != nil {
		// PlaceHistory excludes the day being edited. Use a day beyond all
		// editable local dates so that today's answers are included as well.
		future := time.Now().UTC().AddDate(0, 0, 2).Format(reviewDate)
		if history, err := a.Review.PlaceHistory(ctx, future); err == nil {
			for _, p := range history {
				add("", p.Label)
			}
		}
	}
	mobileJSON(w, http.StatusOK, d)
	return nil
}
