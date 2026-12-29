package webapp

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"notes-bot/internal/diaryreview"
	"notes-bot/internal/galleryreview"
	"notes-bot/internal/personcard"
)

type galleryDirectoryReader interface {
	ReadPersonDirectory(context.Context, diaryreview.PersonVault) (diaryreview.People, error)
}

// Only an exact match on the operation-derived UUID and the original name
// may resume an interrupted write. A matching name alone is a conflict.
func galleryPersonExists(cards []personcard.Card, id, name string) (bool, error) {
	found := false
	for _, card := range cards {
		current := norm.NFC.String(card.Name)
		if card.ID == id {
			if found || current != name {
				return false, galleryreview.ErrConflict
			}
			found = true
			continue
		}
		if strings.EqualFold(current, name) {
			return false, galleryreview.ErrConflict
		}
		for _, alias := range card.Aliases {
			if strings.EqualFold(norm.NFC.String(alias), name) {
				return false, galleryreview.ErrConflict
			}
		}
	}
	return found, nil
}

func (a *App) createGalleryPerson(ctx context.Context, req galleryreview.AlbumAssignment) (galleryreview.AlbumResult, error) {
	if req.Validate() != nil || req.CreatePersonName == "" {
		return galleryreview.AlbumResult{}, galleryreview.ErrInvalid
	}
	// Keep the same ID across process restarts and lost Core acknowledgements.
	// Core serializes file creation with its own name, alias and ID checks.
	id := uuid.NewSHA1(uuid.NameSpaceOID, []byte("notes-bot:gallery-person:"+req.RequestID)).String()
	name := string(req.CreatePersonName)
	var result galleryreview.AlbumResult
	err := a.withGalleryPerson(ctx, id, name, func() error {
		// Avoid creating a card for an already stale album selection.
		_, err := a.Gallery.PreviewAlbums(ctx, req)
		return err
	}, func(directory diaryreview.People) error {
		var err error
		result, err = a.Gallery.AssignCreatedPerson(ctx, req, directory, id)
		return err
	})
	return result, err
}

type galleryCreateRequest struct{ requestID, name string }

func (req *galleryCreateRequest) UnmarshalJSON(data []byte) error {
	return decodeMobileObject(data, map[string]any{"request_id": &req.requestID, "name": &req.name})
}

// Explicit card creation is independent of the later photo outbox operation.
func (a *App) galleryCreatePerson(w http.ResponseWriter, r *http.Request) error {
	if r.URL.RawQuery != "" {
		return galleryreview.ErrInvalid
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req galleryCreateRequest
	if !mobileDecode(w, r, &req) {
		return nil
	}
	if !galleryreview.ValidPersonCreation(req.requestID, req.name) {
		return galleryreview.ErrInvalid
	}

	ctx := r.Context()
	id := uuid.NewSHA1(uuid.NameSpaceOID, []byte("notes-bot:gallery-photo-person:"+req.requestID)).String()
	err := a.withGalleryPerson(ctx, id, req.name, nil, func(directory diaryreview.People) error {
		return a.Gallery.PublishCreatedPerson(ctx, directory, id, req.name)
	})
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, galleryEntry{ID: id, Name: req.name})
	return nil
}

// Serialize directory publication with album creation to avoid publishing an older snapshot.
func (a *App) withGalleryPerson(ctx context.Context, id, name string, beforeCreate func() error, publish func(diaryreview.People) error) error {
	vault, available := a.Core.(diaryreview.PersonVault)
	store, ok := a.Review.(galleryDirectoryReader)
	if !available || !ok || !a.galleryDirectoryMu.TryLock() {
		return galleryreview.ErrUnavailable
	}
	defer a.galleryDirectoryMu.Unlock()

	cards, err := vault.PersonCards(ctx)
	if err != nil {
		return galleryreview.ErrUnavailable
	}
	found, err := galleryPersonExists(cards, id, name)
	if err != nil {
		return err
	}
	if !found {
		if beforeCreate != nil {
			if err := beforeCreate(); err != nil {
				return err
			}
		}
		if err := vault.CreatePersonCard(ctx, name, "", id); err != nil {
			switch status.Code(err) {
			case codes.AlreadyExists:
				return galleryreview.ErrConflict
			case codes.InvalidArgument:
				return galleryreview.ErrInvalid
			default:
				return galleryreview.ErrUnavailable
			}
		}
	}
	directory, err := store.ReadPersonDirectory(ctx, vault)
	if err != nil {
		return galleryreview.ErrUnavailable
	}
	return publish(directory)
}
