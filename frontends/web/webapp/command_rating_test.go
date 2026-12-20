package webapp

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"notes-bot/internal/commanddraft"
	pb "notes-bot/proto/notes"
)

type ratingCore struct {
	*fakeCore
	calls int
	req   *pb.SetCheckedRatingRequest
	stale bool
}

func (c *ratingCore) SetCheckedRating(_ context.Context, r *pb.SetCheckedRatingRequest) (bool, error) {
	c.calls++
	c.req = r
	if c.stale {
		return false, status.Error(codes.FailedPrecondition, "changed")
	}
	return true, nil
}
func TestRatingBoundary(t *testing.T) {
	a := testApp(t)
	a.Cfg.DayStartHour = 7
	a.Core = newFakeCore()
	for _, tc := range []struct {
		hour, minute     int
		today, yesterday string
	}{
		{4, 16, "2026-12-31", "2026-12-30"},
		{6, 59, "2026-12-31", "2026-12-30"},
		{7, 0, "2027-01-01", "2026-12-31"},
	} {
		now := time.Date(2027, 1, 1, tc.hour, tc.minute, 0, 0, time.FixedZone("MSK", 10800))
		for phrase, date := range map[string]string{"Оценка за сегодня 7": tc.today, "Удали оценку за вчера": tc.yesterday} {
			d := commanddraft.Parse(phrase, now, a.Cfg.DayStartHour)
			require.NoError(t, a.previewRating(t.Context(), &d))
			require.Equal(t, date, d.Date)
		}
	}
}
func TestReviewRating(t *testing.T) {
	for _, scenario := range []string{"create", "replace", "remove", "absent", "stale", "reject"} {
		t.Run(scenario, func(t *testing.T) {
			a := testApp(t)
			c := &ratingCore{fakeCore: newFakeCore(), stale: scenario == "stale"}
			store := new(fakeCommandStore)
			a.Core, a.Commands = c, store
			c.ratings = map[string]int{}
			c.hasRating = map[string]bool{}
			for i := -2; i <= 1; i++ {
				day := time.Now().UTC().AddDate(0, 0, i).Format("02-Jan-2006")
				c.hasRating[day] = scenario != "create" && scenario != "absent"
			}
			h := a.NewMobileRouter()
			token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
			text := "Поставь сегодняшнему дню оценку 7."
			if scenario == "remove" || scenario == "absent" {
				text = "Убери оценку за сегодня"
			}
			w := mobileRequest(h, "POST", "/mobile/v1/commands/preview", token, `{"text":"`+text+`"}`)
			require.Equal(t, 200, w.Code)
			require.Zero(t, c.calls)
			d := store.proposed
			require.Equal(t, scenario != "create" && scenario != "absent", d.PreviousRating != nil)
			d.PreviousRating = nil
			path := "/mobile/v1/commands/" + store.id + "/decision"
			if scenario == "reject" {
				require.Equal(t, 200, mobileRequest(h, "POST", path, token, `{"accept":false}`).Code)
				require.Zero(t, c.calls)
				return
			}
			send := func(d commanddraft.Draft) int {
				b, _ := json.Marshal(map[string]any{"accept": true, "draft": d})
				return mobileRequest(h, "POST", path, token, string(b)).Code
			}
			tampered := d
			tampered.Date = "1990-01-01"
			require.Equal(t, 400, send(tampered))
			if scenario == "absent" {
				require.Equal(t, 400, send(d))
				require.Zero(t, c.calls)
				return
			}
			if d.Kind == "set_rating" {
				score := 8
				d.Rating = &score
			}
			if scenario == "stale" {
				require.Equal(t, 409, send(d))
				return
			}
			require.Equal(t, 200, send(d))
			require.Equal(t, 200, send(d))
			require.Equal(t, 1, c.calls)
			require.Equal(t, scenario == "remove", c.req.Rating == nil)
			require.Equal(t, scenario == "create", c.req.ExpectedRating == nil)
			if d.Kind == "set_rating" {
				require.EqualValues(t, 8, c.req.GetRating())
			}
		})
	}
}
