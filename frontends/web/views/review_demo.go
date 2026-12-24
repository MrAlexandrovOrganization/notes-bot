package views

import "context"

type reviewDemoKey struct{}

// WithReviewDemo is only used by cmd/reviewdemo, never the Notes router.
func WithReviewDemo(ctx context.Context) context.Context {
	return context.WithValue(ctx, reviewDemoKey{}, true)
}

func reviewDemo(ctx context.Context) bool {
	return ctx.Value(reviewDemoKey{}) == true
}
