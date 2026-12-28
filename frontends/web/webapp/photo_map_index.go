package webapp

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"
	"notes-bot/internal/galleryreview"
	"notes-bot/internal/timeutil"
)

type photoMapCache struct {
	current atomic.Pointer[photoMapSnapshot]
}
type photoMapSnapshot struct {
	data    []byte
	ids     map[string]bool
	updated string
	until   time.Time
}
type mapZone struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Lat    float64 `json:"lat"`
	Lon    float64 `json:"lon"`
	Radius float64 `json:"radius"`
}
type mapLabel struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name"`
}
type mapPhoto struct {
	ID         string                   `json:"id"`
	Date       string                   `json:"date,omitempty"`
	Day        string                   `json:"day,omitempty"`
	DateSource string                   `json:"date_source,omitempty"`
	State      string                   `json:"state"`
	Places     []mapLabel               `json:"places,omitempty"`
	People     []mapLabel               `json:"people,omitempty"`
	EXIF       *galleryreview.EXIFPoint `json:"exif,omitempty"`
}
type mapData struct {
	Updated time.Time  `json:"updated"`
	Zones   []mapZone  `json:"zones"`
	Photos  []mapPhoto `json:"photos"`
	Checked *int       `json:"checked"`
}

func mapLabels(field galleryreview.Assignment) []mapLabel {
	if field.State != "selected" {
		return nil
	}
	result := make([]mapLabel, len(field.IDs))
	for i, id := range field.IDs {
		result[i] = mapLabel{id, field.Values[i]}
	}
	return result
}

// A label only narrows the search. Send back Gallery's own labels in the
// request body, never a private Locations name or geometry. Gallery handles
// literal #tags without semantic search. Never follow archive cursors.
func mapTags(names map[string]bool, suggestions []string) []string {
	var tags []string
	seen := map[string]bool{}
	for _, label := range suggestions {
		key := mapTagKey(label)
		if !names[key] || seen[key] || key == "" || strings.HasPrefix(key, "#") ||
			utf8.RuneCountInString(label) > 48 || strings.ContainsFunc(label, unicode.IsControl) {
			continue
		}
		seen[key] = true
		tags = append(tags, label)
		if len(tags) == 8 {
			break
		}
	}
	return tags
}

func mapTagKey(label string) string {
	return norm.NFC.String(strings.ToLower(strings.Join(strings.Fields(label), " ")))
}

func (a *App) buildPhotoMap(ctx context.Context, pause time.Duration) (*photoMapSnapshot, error) {
	data := mapData{Photos: []mapPhoto{}, Zones: []mapZone{}}
	snapshot := &photoMapSnapshot{ids: make(map[string]bool)}
	names := map[string]bool{}
	zonesCtx, cancel := context.WithTimeout(ctx, placesTimeout)

	zones, err := a.listPlaces(zonesCtx)
	cancel()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, z := range zones {
		id, e := uuid.Parse(z.GetId())
		if e != nil || id == uuid.Nil || id.String() != z.Id || seen[z.Id] || math.Abs(z.Latitude) > 90 || math.Abs(z.Longitude) > 180 || z.RadiusM <= 0 {
			return nil, galleryreview.ErrUnavailable
		}
		seen[z.Id] = true
		names[mapTagKey(z.Name)] = true
	}
	latest, err := a.Gallery.Archive(ctx, "", "", "", "", 100)
	if err != nil {
		return nil, err
	}
	var tags []string
	if len(zones) > 0 && latest.NextCursor != "" {
		page, err := a.Gallery.Cards(ctx, "places", "", 1)
		if err != nil {
			return nil, err
		}
		tags = mapTags(names, page.Suggestions)
	}
	used := map[string]bool{}
	labelBudget := 4 << 20
	loc := timeutil.FixedZone(a.Cfg.TimezoneOffsetHours)
	for i := 0; i <= len(tags); i++ {
		photos := latest.Photos
		if i > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(pause):
			}
			result, err := a.Gallery.Search(ctx, galleryreview.SearchRequest{Query: "#" + tags[i-1], Limit: 60})
			if err != nil {
				return nil, err
			}
			photos = result.Photos
		}
		for _, p := range photos {
			if snapshot.ids[p.ID] {
				continue
			}
			linked := false
			if p.Places.State == "selected" {
				for _, id := range p.Places.IDs {
					if seen[id] {
						used[id] = true
						linked = true
					}
				}
			}
			// Ignore historical tags and unrelated matches outside the recent page.
			if i > 0 && !linked {
				continue
			}
			for _, field := range []galleryreview.Assignment{p.People, p.Places} {
				for _, label := range field.Values {
					labelBudget -= len(label) + 96
				}
			}
			if labelBudget < 0 {
				return nil, galleryreview.ErrUnavailable
			}
			snapshot.ids[p.ID] = true
			item := mapPhoto{ID: p.ID, State: string(p.Places.State), Places: mapLabels(p.Places), People: mapLabels(p.People), DateSource: p.DateSource}
			if p.TakenAt != nil {
				item.Date = p.TakenAt.In(loc).Format(time.DateOnly)
				item.Day = timeutil.TodayDateAt(*p.TakenAt, a.Cfg.TimezoneOffsetHours, a.Cfg.DayStartHour)
			}
			data.Photos = append(data.Photos, item)
		}
	}
	for _, z := range zones {
		if used[z.Id] {
			data.Zones = append(data.Zones, mapZone{z.Id, z.Name, z.Latitude, z.Longitude, z.RadiusM})
		}
	}
	window, err := a.Gallery.MapEXIF(ctx)
	if err != nil {
		return nil, err
	}
	if window != nil {
		data.Checked = &window.Checked
		byID := map[string]*galleryreview.EXIFPoint{}
		for i, p := range window.Points {
			byID[p.ID] = &window.Points[i]
		}
		for i, p := range data.Photos {
			data.Photos[i].EXIF = byID[p.ID]
		}
	}
	data.Updated = time.Now().UTC()
	snapshot.updated = data.Updated.Format(time.RFC3339Nano)
	snapshot.until = data.Updated.Add(25 * time.Minute)
	snapshot.data, err = json.Marshal(data)
	if err != nil || len(snapshot.data) > 8<<20 {
		return nil, galleryreview.ErrUnavailable
	}
	return snapshot, nil
}

func (a *App) RunPhotoMap(ctx context.Context) {
	if !a.photoMapEnabled() {
		return
	}
	for ctx.Err() == nil {
		pass, cancel := context.WithTimeout(ctx, 4*time.Minute)
		snapshot, err := a.buildPhotoMap(pass, 400*time.Millisecond)
		cancel()
		delay := 15 * time.Minute
		if err != nil {
			// Invalidate after loss of access. Never serve a previous owner's snapshot.
			a.photoMap.current.Store(nil)
			delay = 5 * time.Minute
		} else {
			a.photoMap.current.Store(snapshot)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}
