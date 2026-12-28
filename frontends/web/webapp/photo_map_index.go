package webapp

import (
	"context"
	"encoding/json"
	"math"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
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

// Only the background loop traverses metadata. Bound memory, pace requests,
// and publish only complete snapshots. No original, thumbnail or diary reads.
func (a *App) buildPhotoMap(ctx context.Context, pause time.Duration) (*photoMapSnapshot, error) {
	data := mapData{Photos: []mapPhoto{}, Zones: []mapZone{}}
	snapshot := &photoMapSnapshot{ids: make(map[string]bool)}
	var cursor string
	// Bound retained labels before encoding. A pathological page must not
	// consume the entire mobile instance's memory budget.
	labelBudget := 4 << 20
	loc := timeutil.FixedZone(a.Cfg.TimezoneOffsetHours)
	for page := 0; ; page++ {
		if page >= 250 {
			return nil, galleryreview.ErrUnavailable
		}
		if page > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(pause):
			}
		}
		batch, err := a.Gallery.Archive(ctx, cursor, "", "", "", 100)
		if err != nil {
			return nil, err
		}
		for _, p := range batch.Photos {
			for _, field := range []galleryreview.Assignment{p.People, p.Places} {
				for _, label := range field.Values {
					labelBudget -= len(label) + 96
				}
			}
			if labelBudget < 0 || snapshot.ids[p.ID] {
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
		cursor = batch.NextCursor
		if cursor == "" {
			break
		}
	}
	zonesCtx, cancel := context.WithTimeout(ctx, placesTimeout)
	defer cancel()
	zones, err := a.listPlaces(zonesCtx)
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
		data.Zones = append(data.Zones, mapZone{z.Id, z.Name, z.Latitude, z.Longitude, z.RadiusM})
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
	if a.Gallery == nil || a.GeoReminders == nil || a.Cfg.RootID <= 0 {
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
