package webapp

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMobileNoteEditorRejectsCorruptUnicode(t *testing.T) {
	a := testApp(t)
	core := &noteEditingCore{fakeCore: newFakeCore(), content: "original", revision: "first"}
	a.Core = core
	router := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	save := func(text string) int {
		body := `{"revision":"first","content":"` + text + `"}`
		return mobileRequest(router, "PUT", "/mobile/v1/note/edit?path=Lab.md", token, body).Code
	}
	for _, raw := range []string{"before\xffafter", `\ud800`, `\uDFFF`, `\ud83c\u0020`, `\ud83c_\udf0d`, `\ud83c\\udf0d`, `\ud80`} {
		require.Equal(t, 400, save(raw), "%q", raw)
		require.Equal(t, "original", core.content)
		require.Equal(t, "first", core.revision)
	}
	require.Equal(t, 200, save(`\uD83C\udf0d � \uFFFD \\ud800 世界`))
	require.Equal(t, `🌍 � � \ud800 世界`, core.content)
}

func TestMobileDecodeSingleObject(t *testing.T) {
	for _, raw := range []string{`{"x":"1","unknown":2}`, `{"x":"1"}{}`, `{"x":"1"}garbage`} {
		var result struct{ X string }
		require.Error(t, decodeMobileJSON(strings.NewReader(raw), &result))
	}
}
