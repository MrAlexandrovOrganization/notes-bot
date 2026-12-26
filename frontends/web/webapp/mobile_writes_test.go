package webapp

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestMobileRatingPrecondition(t *testing.T) {
	a := testApp(t)
	c := &ratingCore{fakeCore: newFakeCore()}
	a.Core = c
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	h := a.NewMobileRouter()
	post := func(fields string) int {
		return mobileRequest(h, "POST", "/mobile/v1/rating", token, `{"date":"17-Nov-2026"`+fields+`}`).Code
	}
	for _, fields := range []string{"", `,"rating":null`, `,"rating":11`, `,"rating":-1`, `,"rating":0,"expected_rating":11`, `,"rating":1,"expected_rating":-1`, `,"rating":1,"expected_rating":"8"`} {
		require.Equal(t, 400, post(fields), fields)
	}
	require.Empty(t, c.ensuredNote)
	require.Zero(t, c.calls)
	require.Equal(t, 200, post(`,"rating":0,"expected_rating":null`))
	require.NotNil(t, c.req.Rating)
	require.Zero(t, *c.req.Rating)
	require.Nil(t, c.req.ExpectedRating)
	require.Equal(t, 200, post(`,"rating":9,"expected_rating":0`))
	require.NotNil(t, c.req.ExpectedRating)
	require.Zero(t, *c.req.ExpectedRating)
	c.stale = true
	require.Equal(t, 409, post(`,"rating":5,"expected_rating":8`))
	require.Equal(t, int32(8), *c.req.ExpectedRating)
	require.Equal(t, int32(5), *c.req.Rating)
	require.Equal(t, 3, c.calls)
	require.Empty(t, c.ensuredNote)
	require.Empty(t, c.ratings)
	// An older app omits the precondition entirely.
	require.Equal(t, 200, post(`,"rating":8`))
	require.Equal(t, 8, c.updatedRating)
	require.Equal(t, 3, c.calls)
}

func TestMobileTaskRequiresExplicitState(t *testing.T) {
	a := testApp(t)
	c := &completionCore{fakeCore: newFakeCore()}
	a.Core = c
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	h := a.NewMobileRouter()
	post := func(field string) int {
		return mobileRequest(h, "POST", "/mobile/v1/task", token, `{"date":"18-Nov-2026","task_id":"known","index":0,"text":"Task"`+field+`}`).Code
	}
	for _, field := range []string{"", `,"state":null`, `,"state":3`, `,"state":-1`} {
		require.Equal(t, 400, post(field), field)
	}
	require.Zero(t, c.calls)
	require.Equal(t, 200, post(`,"state":0`))
	require.Equal(t, 1, c.calls)
	require.Zero(t, c.snapshot.State)
}

type rejectingTaskCore struct{ *mobileCore }

func (c *rejectingTaskCore) AddTaskOnce(context.Context, string, string, string, string) (bool, error) {
	return false, status.Error(codes.InvalidArgument, "invalid title")
}

func TestMobileRejectedWritesDoNotEnsureDay(t *testing.T) {
	a := testApp(t)
	c := &rejectingTaskCore{&mobileCore{fakeCore: newFakeCore(), seen: map[string]string{}}}
	a.Core = c
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	h := a.NewMobileRouter()
	post := func(path, date, title string) int {
		return mobileRequest(h, "POST", "/mobile/v1/"+path, token, `{"date":"`+date+`","id":"11111111-2222-4333-8444-555555555555","text":"`+title+`"}`).Code
	}
	require.Equal(t, 200, post("append", "20-Nov-2026", "First"))
	c.ensuredNote = ""
	require.Equal(t, 409, post("append", "21-Nov-2026", "First"))
	require.Empty(t, c.ensuredNote)
	require.Equal(t, 400, post("task/add", "22-Nov-2026", "bad---title"))
	require.Empty(t, c.ensuredNote)
}
