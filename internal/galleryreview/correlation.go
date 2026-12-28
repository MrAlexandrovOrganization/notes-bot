package galleryreview

import "context"

type correlationKey struct{}

type correlation struct {
	id     string
	joined func(string)
}

// WithAlbumRequest carries a validated random identifier for this authenticated
// attempt. A shared read uses the first reader's ID on the wire.
func WithAlbumRequest(ctx context.Context, id string, joined func(string)) context.Context {
	return context.WithValue(ctx, correlationKey{}, correlation{id, joined})
}

func albumRequest(ctx context.Context) correlation {
	c, _ := ctx.Value(correlationKey{}).(correlation)
	return c
}
