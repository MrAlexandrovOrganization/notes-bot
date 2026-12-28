package galleryreview

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"
)

type testTransport func(*http.Request) (*http.Response, error)

func (f testTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAlbumReadsSeparateSessionsAndWriters(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, err := New("127.0.0.1:8080", "gallery.test", strings.Repeat("x", 48))
		require.NoError(t, err)
		var total atomic.Int32
		var version atomic.Int32
		c.http.Transport = testTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method == "POST" {
				version.Add(1)
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}"))}, nil
			}
			n := version.Load()
			total.Add(1)
			if n == 0 {
				<-r.Context().Done()
				return nil, r.Context().Err()
			}
			data := fmt.Sprintf(`{"albums":[],"scope":"archive","scanned":%d}`, n)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
		})
		ctx := WithReadSession(t.Context(), "one")
		results := make(chan int, 5)
		read := func(ctx context.Context, offset int) {
			list, err := c.Albums(ctx, offset)
			if err != nil {
				t.Error(err)
			}
			results <- list.Scanned
		}
		go read(ctx, 0)
		go read(ctx, 0)
		go read(ctx, 60)
		go read(WithReadSession(t.Context(), "two"), 0)
		synctest.Wait()
		require.EqualValues(t, 3, total.Load())
		require.NoError(t, c.json(ctx, "albums/marks", []byte("{}"), &struct{}{}))
		read(ctx, 0)
		for range 5 {
			require.Equal(t, 1, <-results)
		}
		before := total.Load()
		read(ctx, 0)
		require.Equal(t, 1, <-results)
		require.Equal(t, before+1, total.Load(), "completed requests must not be cached")
	})
}

func TestPreviewQueuesAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, err := New("127.0.0.1:8080", "gallery.test", strings.Repeat("x", 48))
		require.NoError(t, err)
		var img bytes.Buffer
		require.NoError(t, jpeg.Encode(&img, image.NewGray(image.Rect(0, 0, 1, 1)), nil))
		var started, canceled atomic.Int32
		release := make(chan struct{})
		c.http.Transport = testTransport(func(r *http.Request) (*http.Response, error) {
			started.Add(1)
			select {
			case <-r.Context().Done():
				canceled.Add(1)
				return nil, r.Context().Err()
			case <-release:
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(img.Bytes()))}, nil
			}
		})
		ctx := WithReadSession(t.Context(), "session")
		first, cancelFirst := context.WithCancel(ctx)
		second, cancelSecond := context.WithCancel(ctx)
		queued, cancelQueued := context.WithCancel(ctx)
		errs := make(chan error, 12)
		read := func(ctx context.Context, id int, size string) {
			_, err := c.Preview(ctx, fmt.Sprintf("%064x", id), size)
			errs <- err
		}
		go read(first, 1, "")
		go read(second, 1, "")
		synctest.Wait()
		go read(queued, 2, "")
		for i := range 6 {
			go read(ctx, i+1, "small")
		}
		synctest.Wait()
		require.EqualValues(t, 7, started.Load(), "one full view plus six distinct thumbnails")
		cancelFirst()
		cancelQueued()
		synctest.Wait()
		require.ErrorIs(t, <-errs, ErrUnavailable)
		require.ErrorIs(t, <-errs, ErrUnavailable)
		require.Zero(t, canceled.Load(), "a second view still needs the full image")
		cancelSecond()
		synctest.Wait()
		require.ErrorIs(t, <-errs, ErrUnavailable)
		require.EqualValues(t, 1, canceled.Load())
		require.EqualValues(t, 7, started.Load(), "abandoned queue items must never reach Gallery")
		go read(ctx, 1, "")
		synctest.Wait()
		require.EqualValues(t, 8, started.Load(), "the released slot must be reusable")
		close(release)
		for range 7 {
			require.NoError(t, <-errs)
		}
	})
}

func TestTimelineReadKeys(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, err := New("127.0.0.1:8080", "gallery.test", strings.Repeat("x", 48))
		require.NoError(t, err)
		release := make(chan struct{})
		var calls atomic.Int32
		c.http.Transport = testTransport(func(r *http.Request) (*http.Response, error) {
			calls.Add(1)
			<-release
			return &http.Response{StatusCode: http.StatusConflict, Body: http.NoBody}, nil
		})
		ctx := WithReadSession(t.Context(), "owner")
		revision := strings.Repeat("a", 64)
		queries := []AlbumQuery{
			{Order: "timeline"},
			{Order: "timeline", Section: "all"},
			{Order: "timeline", Section: "pending"},
			{Order: "timeline", Section: "confirmed"},
			{Order: "timeline", Offset: 12},
			{Order: "timeline", Revision: revision},
			{Order: "timeline", TimelineRevision: revision},
			{Order: "timeline", Revision: revision, TimelineRevision: revision},
			{Pending: true},
			{},
		}
		results := make(chan error, len(queries))
		for _, q := range queries {
			go func() {
				_, err := c.ReadAlbum(ctx, "307dfb20-3970-4847-bd2f-97cdf0b77641", q)
				results <- err
			}()
		}
		synctest.Wait()
		close(release)
		require.EqualValues(t, len(queries)-1, calls.Load(), "only the default and explicit all section share an upstream read")
		for range queries {
			require.ErrorIs(t, <-results, ErrConflict)
		}
	})
}

func TestAlbumSharedCorrelation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := WithReadSession(t.Context(), "one")
		var group readGroup
		release := make(chan struct{})
		seen := make(chan string, 2)
		read := func(ctx context.Context) {
			_, _ = group.read(ctx, "albums?offset=0", func(ctx context.Context) ([]byte, error) {
				seen <- albumRequest(ctx).id
				<-release
				return nil, nil
			})
		}
		const first = "dc6f0b20-0956-453f-a5ed-4c7fe7ae9286"
		go read(WithAlbumRequest(ctx, first, nil))
		synctest.Wait()
		var upstream string
		go read(WithAlbumRequest(ctx, "bf035cf7-33ae-42be-8fbd-59fbf590d40f", func(id string) { upstream = id }))
		synctest.Wait()
		close(release)
		synctest.Wait()
		require.Equal(t, first, upstream)
		require.Len(t, seen, 1)
		require.Equal(t, first, <-seen)
	})
}
