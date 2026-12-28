package galleryreview

import (
	"context"
	"errors"
	"time"
)

// EXIFPoint is a measurement embedded in the original, never a zone center.
type EXIFPoint struct {
	ID        string     `json:"id"`
	Latitude  *float64   `json:"latitude"`
	Longitude *float64   `json:"longitude"`
	Accuracy  float64    `json:"accuracy_m,omitempty"`
	GPSAt     *time.Time `json:"gps_at,omitempty"`
}

type EXIFWindow struct {
	Points  []EXIFPoint `json:"points"`
	Checked int         `json:"checked"`
}

func (c *Client) MapEXIF(ctx context.Context) (*EXIFWindow, error) {
	var window EXIFWindow
	err := c.json(ctx, "photo-map/exif", nil, &window)
	if errors.Is(err, ErrMissing) {
		return nil, nil
	} // No EXIF reader on this Gallery version.
	if err != nil {
		return nil, err
	}
	if window.Points == nil || len(window.Points) > 1024 || window.Checked < len(window.Points) {
		return nil, ErrUnavailable
	}
	seen := map[string]bool{}
	for _, p := range window.Points {
		if !digest.MatchString(p.ID) || seen[p.ID] || p.Latitude == nil || p.Longitude == nil || *p.Latitude < -90 || *p.Latitude > 90 || *p.Longitude < -180 || *p.Longitude > 180 || p.Accuracy < 0 {
			return nil, ErrUnavailable
		}
		seen[p.ID] = true
	}
	return &window, nil
}
