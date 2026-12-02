package views

import "context"

type embeddedAutomationsKey struct{}

func EmbedAutomations(ctx context.Context) context.Context {
	return context.WithValue(ctx, embeddedAutomationsKey{}, true)
}

func embeddedAutomations(ctx context.Context) bool {
	embedded, _ := ctx.Value(embeddedAutomationsKey{}).(bool)
	return embedded
}
