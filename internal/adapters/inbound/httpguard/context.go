package httpguard

import "context"

func withKeyID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ctxKey{}, id)
}

// KeyID returns the id RequireKey stored, or "".
func KeyID(ctx context.Context) string {
	id, _ := ctx.Value(ctxKey{}).(string)
	return id
}
