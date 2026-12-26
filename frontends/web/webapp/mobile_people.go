package webapp

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"notes-bot/internal/diaryreview"
	"notes-bot/internal/diarytext"
	"notes-bot/internal/galleryreview"
)

type peopleStore interface {
	SyncPeople(context.Context, diaryreview.PersonVault, []diaryreview.PersonLink, bool) (diaryreview.People, error)
	QueueGalleryPeople(context.Context, string, int) error
}

func (a *App) warnPeople() {
	if a.Logger != nil {
		a.Logger.Warn("person card synchronization incomplete, will retry")
	}
}

func (a *App) syncPeople(ctx context.Context, photos []diaryreview.PersonLink, create bool) (diaryreview.People, bool) {
	store, ok := a.Review.(peopleStore)
	vault, available := a.Core.(diaryreview.PersonVault)
	if !ok || !available {
		return diaryreview.People{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	directory, err := store.SyncPeople(ctx, vault, photos, create)
	if err != nil || directory.Pending {
		a.warnPeople()
	}
	return directory, err == nil
}

func (a *App) dayPeople(ctx context.Context) diaryreview.People {
	if p, ok := a.syncPeople(ctx, nil, false); ok {
		return p
	}
	return diaryreview.People{Names: a.reviewDirectory(ctx)}
}

func peopleIndex(p diaryreview.People) diarytext.PeopleIndex {
	idx := diarytext.IndexPeople(p.Names)
	for _, alias := range slices.Sorted(maps.Keys(p.Aliases)) {
		current := p.Aliases[alias]
		for form := range diarytext.IndexPeople([]string{alias}) {
			idx[form] = append(idx[form], current)
		}
	}
	return idx
}

// A successful action stays successful even when the vault is temporarily
// unavailable. The durable request remains attached to the active selection.
func (a *App) afterDiary(ctx context.Context, action diaryreview.Action, err error) error {
	if err == nil && action.Kind == diaryreview.KindPeople && action.Op == "answer" && action.Value != "none" && action.Value != "unknown" {
		a.syncPeople(ctx, nil, true)
	}
	if err == nil && action.Kind != "" {
		a.syncMetadata(ctx, action.Date)
	}
	return err
}

func (a *App) afterGallery(ctx context.Context, action galleryreview.Action) error {
	store, ok := a.Review.(peopleStore)
	if !ok || action.Kind != "people" || (action.Op != "answer" && action.Op != "edit") {
		return nil
	}
	var labels []string
	if json.Unmarshal([]byte(action.Value), &labels) != nil || len(labels) == 0 {
		return nil
	}
	if err := store.QueueGalleryPeople(ctx, action.Key, len(labels)); err != nil {
		return err
	}
	cycle, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	a.syncGalleryPeople(cycle)
	return nil
}

func (a *App) syncGalleryPeople(ctx context.Context) (diaryreview.People, bool) {
	var links []diaryreview.PersonLink
	if a.Gallery != nil {
		read, cancel := context.WithTimeout(ctx, 5*time.Second)
		var err error
		links, err = a.Gallery.People(read)
		cancel()
		if err != nil {
			a.warnPeople()
		}
	}
	directory, ok := a.syncPeople(ctx, links, true)
	if !ok || a.Gallery == nil {
		return diaryreview.People{}, false
	}
	for _, change := range directory.Changes {
		if err := a.Gallery.RenamePerson(ctx, change); err != nil {
			a.warnPeople()
			break
		}
	}
	return directory, true
}

// One owner, one mobile process. No new daemon or client update is required.
// Start with a snapshot so existing names can be resolved before a rename.
func (a *App) RunPeople(ctx context.Context) {
	a.syncPeople(ctx, nil, true)
	ticker := time.NewTicker(2 * time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		cycle, cancel := context.WithTimeout(ctx, 30*time.Second)
		directory, ok := a.syncGalleryPeople(cycle)
		a.syncMetadata(cycle, "")
		cancel()
		a.publishGalleryDirectory(ctx, directory, ok)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Keep the directory on an independent deadline even if processing renames
// or metadata used the entire cycle. Never replace the picker with an empty
// result from a failed read or with stale IDs from deleted cards.
func (a *App) publishGalleryDirectory(ctx context.Context, directory diaryreview.People, synced bool) bool {
	if a.Gallery == nil || ctx.Err() != nil || !a.galleryDirectoryMu.TryLock() {
		return false
	}
	defer a.galleryDirectoryMu.Unlock()
	if !synced {
		store, ok := a.Review.(interface {
			ReadPersonDirectory(context.Context, diaryreview.PersonVault) (diaryreview.People, error)
		})
		vault, available := a.Core.(diaryreview.PersonVault)
		if !ok || !available {
			return false
		}
		read, cancel := context.WithTimeout(ctx, 5*time.Second)
		var err error
		directory, err = store.ReadPersonDirectory(read, vault)
		cancel()
		if err != nil {
			a.warnPeople()
			return false
		}
	}
	publish, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := a.Gallery.PublishDirectory(publish, directory); err != nil {
		a.warnPeople()
		return false
	}
	return true
}

// A failed projection never invalidates a committed decision. The next
// worker pass retries it, including decisions made before a file existed.
func (a *App) syncMetadata(ctx context.Context, date string) {
	store, ok := a.Review.(interface {
		SyncMetadata(context.Context, diaryreview.DiaryVault, string) error
	})
	vault, available := a.Core.(diaryreview.DiaryVault)
	if !ok || !available {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if err := store.SyncMetadata(ctx, vault, date); err != nil && a.Logger != nil {
		a.Logger.Warn("diary metadata pending, check for conflicting properties")
	}
}
