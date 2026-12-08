package tghandlers

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"sort"

	"golang.org/x/image/vector"

	loc "notes-bot/proto/location/v1"
)

const (
	reviewMapWidth  = 640
	reviewMapHeight = 432
	reviewMapMargin = 36
)

type reviewMapPoint struct{ x, y float64 }

// reviewMapOffset is a local distance-and-bearing projection centred on
// home. It remains meaningful for fixes across the 180° meridian.
func reviewMapOffset(homeLatitude, homeLongitude, latitude, longitude float64) reviewMapPoint {
	const toRad = math.Pi / 180
	const earthRadius = 6371000.0
	home, point := homeLatitude*toRad, latitude*toRad
	dLon := math.Remainder((longitude-homeLongitude)*toRad, 2*math.Pi)
	dLat := point - home
	sinLat, sinLon := math.Sin(dLat/2), math.Sin(dLon/2)
	halfChord := sinLat*sinLat + math.Cos(home)*math.Cos(point)*sinLon*sinLon
	distance := 2 * earthRadius * math.Asin(math.Sqrt(math.Min(1, math.Max(0, halfChord))))
	bearing := math.Atan2(math.Sin(dLon)*math.Cos(point), math.Cos(home)*math.Sin(point)-math.Sin(home)*math.Cos(point)*math.Cos(dLon))
	return reviewMapPoint{x: distance * math.Sin(bearing), y: distance * math.Cos(bearing)}
}

func homeReviewRoutePNG(episode *loc.HomeReviewEpisode) ([]byte, error) {
	lat, lon, radius := episode.GetHomeLatitude(), episode.GetHomeLongitude(), episode.GetHomeRadiusM()
	if !validGeoPoint(lat, lon) || math.IsNaN(radius) || radius <= 0 || radius > 100000 {
		return nil, errors.New("invalid GPS review circle")
	}
	fixes := make([]*loc.HomeReviewPoint, 0, len(episode.GetPoints()))
	for _, sample := range episode.GetPoints() {
		if sample.GetRecordedAt().CheckValid() == nil && validGeoPoint(sample.GetLatitude(), sample.GetLongitude()) {
			fixes = append(fixes, sample)
		}
	}
	if len(fixes) == 0 {
		return nil, errors.New("GPS review preview missing fixes")
	}
	sort.SliceStable(fixes, func(i, j int) bool {
		return fixes[i].GetRecordedAt().AsTime().Before(fixes[j].GetRecordedAt().AsTime())
	})

	minX, maxX, minY, maxY := -radius, radius, -radius, radius
	points := make([]reviewMapPoint, len(fixes))
	for i, fix := range fixes {
		p := reviewMapOffset(lat, lon, fix.GetLatitude(), fix.GetLongitude())
		points[i] = p
		minX, maxX = math.Min(p.x, minX), math.Max(p.x, maxX)
		minY, maxY = math.Min(p.y, minY), math.Max(p.y, maxY)
	}
	scale := math.Min((reviewMapWidth-2*reviewMapMargin)/(maxX-minX), (reviewMapHeight-2*reviewMapMargin)/(maxY-minY))
	offsetX, offsetY := (maxX+minX)/2, (maxY+minY)/2
	project := func(p reviewMapPoint) reviewMapPoint {
		return reviewMapPoint{
			x: reviewMapWidth/2 + (p.x-offsetX)*scale,
			y: reviewMapHeight/2 - (p.y-offsetY)*scale,
		}
	}
	for i := range points {
		points[i] = project(points[i])
	}

	canvas := image.NewRGBA(image.Rect(0, 0, reviewMapWidth, reviewMapHeight))
	draw.Draw(canvas, canvas.Bounds(), image.NewUniform(color.NRGBA{R: 242, G: 247, B: 252, A: 255}), image.Point{}, draw.Src)
	mask := vector.NewRasterizer(reviewMapWidth, reviewMapHeight)
	paint := func(fill color.NRGBA) {
		mask.Draw(canvas, canvas.Bounds(), image.NewUniform(fill), image.Point{})
		mask.Reset(reviewMapWidth, reviewMapHeight)
	}
	for x := 32.0; x < reviewMapWidth; x += 32 {
		reviewLine(mask, reviewMapPoint{x, 0}, reviewMapPoint{x, reviewMapHeight}, 1)
	}
	for y := 32.0; y < reviewMapHeight; y += 32 {
		reviewLine(mask, reviewMapPoint{0, y}, reviewMapPoint{reviewMapWidth, y}, 1)
	}
	paint(color.NRGBA{R: 215, G: 226, B: 238, A: 255})

	home := project(reviewMapPoint{})
	reviewDisk(mask, home, radius*scale)
	paint(color.NRGBA{R: 13, G: 123, B: 99, A: 230})
	reviewDisk(mask, home, math.Max(0, radius*scale-2.5))
	paint(color.NRGBA{R: 187, G: 230, B: 216, A: 255})
	reviewDisk(mask, home, 3.5)
	paint(color.NRGBA{R: 12, G: 103, B: 82, A: 255})

	for i := 1; i < len(points); i++ {
		reviewLine(mask, points[i-1], points[i], 3.5)
	}
	for _, p := range points {
		reviewDisk(mask, p, 4)
	}
	paint(color.NRGBA{R: 28, G: 83, B: 155, A: 255})
	reviewDisk(mask, points[len(points)-1], 6)
	paint(color.NRGBA{R: 180, G: 81, B: 34, A: 255})

	var data bytes.Buffer
	if err := png.Encode(&data, canvas); err != nil {
		return nil, err
	}
	return data.Bytes(), nil
}

func reviewDisk(path *vector.Rasterizer, centre reviewMapPoint, radius float64) {
	if radius <= 0 {
		return
	}
	path.MoveTo(float32(centre.x+radius), float32(centre.y))
	const segments = 48
	for i := 1; i < segments; i++ {
		angle := 2 * math.Pi * float64(i) / segments
		path.LineTo(float32(centre.x+radius*math.Cos(angle)), float32(centre.y+radius*math.Sin(angle)))
	}
	path.ClosePath()
}

func reviewLine(path *vector.Rasterizer, a, b reviewMapPoint, width float64) {
	dx, dy := b.x-a.x, b.y-a.y
	length := math.Hypot(dx, dy)
	if length == 0 {
		return
	}
	nx, ny := dy*width/(2*length), -dx*width/(2*length)
	path.MoveTo(float32(a.x+nx), float32(a.y+ny))
	path.LineTo(float32(b.x+nx), float32(b.y+ny))
	path.LineTo(float32(b.x-nx), float32(b.y-ny))
	path.LineTo(float32(a.x-nx), float32(a.y-ny))
	path.ClosePath()
}
