package webapp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"notes-bot/frontends/telegram/clients"
	"notes-bot/internal/diaryreview"
	"notes-bot/internal/galleryreview"
	"notes-bot/internal/personcard"
)

type albumVault struct {
	clients.CoreService
	cards   []personcard.Card
	creates int
	loseAck bool
}

func (v *albumVault) PersonCards(context.Context) ([]personcard.Card, error) {
	return v.cards, nil
}

func (v *albumVault) CreatePersonCard(_ context.Context, name, date, id string) error {
	v.creates++
	v.cards = append(v.cards, personcard.Card{ID: id, Name: name})
	if v.loseAck {
		v.loseAck = false
		return status.Error(codes.Unavailable, "lost after creating card")
	}
	return nil
}

type albumDirectory struct{ diaryReviewStore }

func (albumDirectory) ReadPersonDirectory(ctx context.Context, vault diaryreview.PersonVault) (diaryreview.People, error) {
	cards, err := vault.PersonCards(ctx)
	directory := diaryreview.People{IDs: map[string]string{}}
	for _, card := range cards {
		directory.Names = append(directory.Names, card.Name)
		directory.IDs[card.Name] = card.ID
	}
	return directory, err
}

func TestGalleryAlbumsMobileCreatePerson(t *testing.T) {
	// Stable, independently calculated UUIDv5 and Gallery alias for this
	// request. Neither the UUID nor the service credential may reach mobile.
	const request = "b458ee4b-286b-4452-bfde-65f7b910457d"
	const card = "ec6c21a1-9ac1-5e4c-a413-28e7f04a0afa"
	const alias = "7ce7a687d7b0d43734c3dcfc6e616c4d747dc3494047a6d062a7d274ba8747bb"
	const path = "/mobile/v1/review/gallery/albums/"
	secret := strings.Repeat("x", 48)
	album, oldCard, oldAlias := uuid.NewString(), uuid.NewString(), strings.Repeat("a", 64)
	start := `{"request_id":"` + request + `","albums":[{"id":"` + album + `","revision":"` + strings.Repeat("e", 64) + `"}]`
	replace := `,"replace_person_id":"` + oldAlias + `"`
	create := start + replace + `,"create_person_name":"Лена"}`
	preview := `{"count":12,"existing_count":0,"duplicate_count":0,"confirmed":12}`
	assigned := `{"album_id":"` + album + `","count":12,"confirmed":12}`
	resolved := start + `,"person_id":"` + alias + `"` + replace + `}`
	directory := `{"people":[{"id":"` + oldCard + `","name":"Ира"},{"id":"` + card + `","name":"Лена"}]}`
	type exchange struct {
		route, body string
		code        int
		reply       string
	}
	steps := make(chan exchange, 5)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case e := <-steps:
			raw, err := io.ReadAll(r.Body)
			if err != nil || r.Method != "POST" || r.RequestURI != "/api/notes/"+e.route ||
				string(raw) != e.body || r.Header.Get("Authorization") != "Bearer "+secret {
				t.Error("unexpected private request", r.RequestURI)
				w.WriteHeader(500)
				return
			}
			w.WriteHeader(e.code)
			_, _ = io.WriteString(w, e.reply)
		default:
			t.Error("unexpected side effect", r.RequestURI)
			w.WriteHeader(500)
		}
	}))
	defer server.Close()
	a := testApp(t)
	vault := &albumVault{cards: []personcard.Card{{ID: oldCard, Name: "Ира", Aliases: []string{"Ирина"}}}, loseAck: true}
	a.Core, a.Review = vault, albumDirectory{}
	var err error
	a.Gallery, err = galleryreview.New(strings.TrimPrefix(server.URL, "http://"), "gallery.test", secret)
	require.NoError(t, err)
	router := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	check := func(route, body string, code int, want string) {
		t.Helper()
		w := mobileRequest(router, "POST", path+route, token, body)
		require.Equal(t, code, w.Code)
		require.Empty(t, steps)
		require.NotContains(t, w.Body.String(), secret)
		require.NotContains(t, w.Body.String(), oldCard)
		require.NotContains(t, w.Body.String(), card)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		if want != "" {
			require.JSONEq(t, want, w.Body.String())
		}
	}
	for _, route := range []string{"preview", "assign"} {
		for _, badToken := range []string{"", a.signSession(newSessionID(), time.Now().Add(time.Hour))} {
			require.Equal(t, 401, mobileRequest(router, "POST", path+route, badToken, create).Code)
		}
		for _, bad := range []string{
			strings.Replace(create, request, "bad", 1), strings.Replace(create, "Лена", "../bad", 1),
			strings.Replace(create, "Лена", "", 1), strings.Replace(create, `"Лена"`, "null", 1),
			strings.Replace(create, replace, `,"person_id":"`+oldAlias+`"`, 1),
			strings.Replace(create, replace, `,"label":"Лена"`, 1),
		} {
			check(route, bad, 400, "")
		}
	}
	check("assign", strings.Replace(create, "Лена", "ира", 1), 409, "")
	check("assign", strings.Replace(create, "Лена", "Ирина", 1), 409, "")
	before := exchange{"albums/preview", create, 200, preview}
	steps <- before
	check("preview", create, 200, preview)
	steps <- exchange{"albums/preview", create, 409, secret}
	check("assign", create, 409, "")
	require.Zero(t, vault.creates)

	// A lost Core acknowledgement leaves exactly one card. Subsequent
	// retries must neither repeat creation nor recheck stale album revisions.
	steps <- before
	check("assign", create, 503, "")
	require.Equal(t, 1, vault.creates)
	require.Equal(t, card, vault.cards[1].ID)
	check("assign", strings.Replace(create, "Лена", "Другая", 1), 409, "")
	require.Equal(t, "Лена", vault.cards[1].Name)
	steps <- exchange{"people/directory", directory, 503, secret}
	check("assign", create, 503, "")
	publish := exchange{"people/directory", directory, 200, `{"stored":true}`}
	steps <- publish
	steps <- exchange{"albums/assign", resolved, 503, secret}
	check("assign", create, 503, "")
	// Another album may have acquired this card between creation and
	// assignment. Forward the conflict without inventing a destination,
	// repeating creation, or falling back to quick assignment.
	for range 2 {
		steps <- publish
		steps <- exchange{"albums/assign", resolved, 409, secret}
		check("assign", create, 409, "")
		require.Equal(t, 1, vault.creates)
		require.Len(t, vault.cards, 2)
		require.Equal(t, card, vault.cards[1].ID)
	}
	steps <- publish
	steps <- exchange{"albums/assign", resolved, 200, assigned}
	check("assign", create, 200, assigned)
	require.Equal(t, 1, vault.creates)
	require.Len(t, vault.cards, 2)
}
