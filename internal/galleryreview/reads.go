package galleryreview

import (
	"context"
	"sync"
	"time"
)

type sessionKey struct{}

// WithReadSession scopes concurrent reads to a session already authenticated by
// the mobile router. Callers without a session always read independently.
func WithReadSession(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, sessionKey{}, id)
}

type readKey struct{ session, path string }

type readFlight struct {
	requestID string
	done      chan struct{}
	cancel    context.CancelFunc
	readers   int
	stale     bool
	data      []byte
	err       error
}

// readGroup shares only in-flight work. Each session has independent readers,
// and no completed response is retained for a future request.
type readGroup struct {
	mu     sync.Mutex
	active map[readKey]*readFlight
}

func (g *readGroup) invalidate() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, f := range g.active {
		f.stale = true
		f.cancel()
	}
	clear(g.active)
}

func (g *readGroup) read(ctx context.Context, path string, load func(context.Context) ([]byte, error)) ([]byte, error) {
	session, _ := ctx.Value(sessionKey{}).(string)
	if session == "" {
		return load(ctx)
	}
	key := readKey{session, path}
	// A concurrent write supersedes an album snapshot. Retry once within
	// the original reader's deadline, never return the superseded data.
	for range 2 {
		if ctx.Err() != nil {
			return nil, ErrUnavailable
		}
		f := g.join(ctx, key, load)
		if current := albumRequest(ctx); current.joined != nil && current.id != f.requestID {
			current.joined(f.requestID)
		}
		select {
		case <-ctx.Done():
			g.leave(key, f)
			return nil, ErrUnavailable
		case <-f.done:
			if !f.stale {
				return f.data, f.err
			}
		}
	}
	return nil, ErrConflict
}

func (g *readGroup) join(ctx context.Context, key readKey, load func(context.Context) ([]byte, error)) *readFlight {
	g.mu.Lock()
	defer g.mu.Unlock()
	if f := g.active[key]; f != nil {
		f.readers++
		return f
	}
	if g.active == nil {
		g.active = make(map[readKey]*readFlight)
	}
	// A disappearing thumbnail must not cancel another view's request.
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	f := &readFlight{requestID: albumRequest(ctx).id, readers: 1, cancel: cancel, done: make(chan struct{})}
	g.active[key] = f
	go func() {
		defer cancel()
		f.data, f.err = load(work)
		g.mu.Lock()
		if g.active[key] == f {
			delete(g.active, key)
		}
		close(f.done)
		g.mu.Unlock()
	}()
	return f
}

func (g *readGroup) leave(key readKey, f *readFlight) {
	g.mu.Lock()
	defer g.mu.Unlock()
	f.readers--
	if f.readers == 0 && g.active[key] == f {
		delete(g.active, key)
		f.cancel()
	}
}
