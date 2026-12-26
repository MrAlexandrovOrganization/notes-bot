package webapp

import (
	"context"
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
	var zero galleryreview.AlbumResult
	if req.Validate() != nil || req.CreatePersonName == "" {
		return zero, galleryreview.ErrInvalid
	}
	vault, available := a.Core.(diaryreview.PersonVault)
	store, ok := a.Review.(galleryDirectoryReader)
	if !available || !ok || !a.galleryDirectoryMu.TryLock() {
		return zero, galleryreview.ErrUnavailable
	}
	defer a.galleryDirectoryMu.Unlock()

	// Keep the same ID across process restarts and lost Core acknowledgements.
	// Core serializes file creation with its own name, alias and ID checks.
	id := uuid.NewSHA1(uuid.NameSpaceOID, []byte("notes-bot:gallery-person:"+req.RequestID)).String()
	name := string(req.CreatePersonName)
	cards, err := vault.PersonCards(ctx)
	if err != nil {
		return zero, galleryreview.ErrUnavailable
	}
	found, err := galleryPersonExists(cards, id, name)
	if err != nil {
		return zero, err
	}
	if !found {
		// Avoid creating a card for an already stale selection. After an
		// earlier successful assign the old revisions may no longer exist,
		// so retries with an existing card go straight to Gallery's replay.
		if _, err := a.Gallery.PreviewAlbums(ctx, req); err != nil {
			return zero, err
		}
		if err := vault.CreatePersonCard(ctx, name, "", id); err != nil {
			switch status.Code(err) {
			case codes.AlreadyExists:
				return zero, galleryreview.ErrConflict
			case codes.InvalidArgument:
				return zero, galleryreview.ErrInvalid
			default:
				return zero, galleryreview.ErrUnavailable
			}
		}
	}
	directory, err := store.ReadPersonDirectory(ctx, vault)
	if err != nil {
		return zero, galleryreview.ErrUnavailable
	}
	return a.Gallery.AssignCreatedPerson(ctx, req, directory, id)
}
