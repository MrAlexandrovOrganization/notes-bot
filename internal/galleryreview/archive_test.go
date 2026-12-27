package galleryreview

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestArchiveAssignmentState(t *testing.T) {
	revision := strings.Repeat("a", 64)
	empty := `"values":[],"ids":[]`
	selected := `"values":["Ира"],"ids":[""]`
	for _, test := range []struct {
		state  string
		values string
		ok     bool
	}{
		{"", empty, true}, {"", selected, true}, // Before Gallery sent state.
		{`"empty"`, empty, true}, {`"selected"`, selected, true},
		{`"none"`, empty, true}, {`"unknown"`, empty, true},
		{`"inapplicable"`, empty, true}, {`"later"`, empty, true},
		{`"selected"`, empty, false}, {`"none"`, selected, false},
		{`"empty"`, selected, false}, {`"unknown"`, selected, false},
		{`"later"`, selected, false}, {`"inapplicable"`, selected, false},
		{`""`, empty, false}, {`null`, empty, false}, {`"answered"`, empty, false},
		{`"none"`, `"values":[],"ids":null`, false},
	} {
		raw := `{"revision":"` + revision + `",` + test.values
		if test.state != "" {
			raw += `,"state":` + test.state
		}
		raw += "}"
		var field Assignment
		err := json.Unmarshal([]byte(raw), &field)
		photo := Photo{ID: revision, Tags: []string{"Фото"}, People: field, Places: field}
		require.Equal(t, test.ok, err == nil && photo.valid(), raw)
		if test.ok {
			data, err := json.Marshal(field)
			require.NoError(t, err)
			require.JSONEq(t, raw, string(data))
		}
	}
}

func TestSkipFlagIsOnlySentWhenSet(t *testing.T) {
	for _, raw := range []string{`{"skipped":false}`, `{"skipped":null}`, `{"skipped":1}`, `{"skipped":"true"}`, `{"state":"skip"}`} {
		var field Assignment
		require.Error(t, json.Unmarshal([]byte(raw), &field), raw)
	}
}

func TestUnansweredPeopleFilter(t *testing.T) {
	for _, state := range []AssignmentState{"empty", "later", "unknown", "none", "inapplicable", "selected", ""} {
		a := Assignment{State: state}
		require.Equal(t, matchesPeopleFilter("pending", a) || matchesPeopleFilter("unknown", a),
			matchesPeopleFilter("unanswered", a), state)
	}
	skipped := Assignment{State: "inapplicable", Skipped: true}
	require.False(t, matchesPeopleFilter("unanswered", skipped))
	require.True(t, matchesPeopleFilter("unmarked", skipped))
}
