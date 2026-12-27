package apkg

import (
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestMixedTemplatesMatchAnki(t *testing.T) {
	// Compare against the actual Python Anki rendering, except for Anki's
	// styling, internal data attributes and our local emphasis on solutions.
	data, err := os.ReadFile("testdata/compatibility.json")
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		Mixed []struct {
			GUID, Question, Answer string
			Ord                    int
		}
	}
	if err = json.Unmarshal(data, &reference); err != nil || len(reference.Mixed) != 8 {
		t.Fatalf("Anki reference: %v, %d cards", err, len(reference.Mixed))
	}
	modern, err := Parse(fixture(t, "mixed"))
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := Parse(fixture(t, "mixed-legacy"))
	if err != nil {
		t.Fatal(err)
	}
	index := func(cards []Card) map[string]Card {
		t.Helper()
		byID := map[string]Card{}
		for _, c := range cards {
			byID[c.ID] = c
		}
		if len(cards) != len(reference.Mixed) || len(byID) != len(cards) {
			t.Fatalf("unexpected card IDs: %+v", cards)
		}
		return byID
	}
	got := index(modern)
	if !reflect.DeepEqual(got, index(legacy)) {
		t.Fatal("modern and legacy renderings differ")
	}
	clean := regexp.MustCompile(`</?span[^>]*>|</?b>`)
	normalize := func(text string) string {
		return strings.ReplaceAll(clean.ReplaceAllString(text, ""), "<hr id=answer>", "<hr>")
	}
	for _, want := range reference.Mixed {
		id := want.GUID
		if want.Ord != 0 {
			id = "anki " + strconv.Itoa(want.Ord) + " " + id
		}
		c, ok := got[id]
		if !ok || normalize(c.Front) != normalize(want.Question) || normalize(c.Back) != normalize(want.Answer) {
			t.Errorf("%s: got %+v; reference %+v", id, c, want)
		}
	}
	if got["notesClz01"].Front != "[capital] is in France. Visit [...]." ||
		got["anki 1 notesClz01"].Front != "Paris is in [...]. Visit Paris." {
		t.Fatal("cloze leaked an answer or failed to hide a repeated deletion")
	}
}

func TestConditionalTemplates(t *testing.T) {
	m := model{Fields: []field{{"Вопрос", 0}, {"Ответ", 1}, {"Заметка", 2}}, Templates: []template{{
		Front: "<b>{{Вопрос}}</b>{{#Заметка}} ({{Заметка}}){{/Заметка}}{{^Заметка}}{{#Вопрос}}?{{/Вопрос}}{{/Заметка}}",
		Back:  "{{FrontSide}}<hr id='answer'>{{ Ответ }}",
	}}}
	if err := m.compile(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ extra, want string }{
		{"", "<b>два</b>?"}, {"{{Ответ}}", "<b>два</b> ({{Ответ}})"},
	} {
		n := note{model: &m, guid: "test", fields: []string{"два", "2", tc.extra}}
		c, err := n.render(0)
		if err != nil || c.Front != tc.want || c.Back != tc.want+"<hr>2" {
			t.Fatalf("got %+v, %v", c, err)
		}
	}
}

func TestRejectUnsafeTemplates(t *testing.T) {
	for _, raw := range []string{
		"{{Unknown}}", "{{FrontSide}}", "{{type:X}}", "{{text:X}}", "{{cloze:X}}", "{{#X}}{{X}}", "{{/X}}{{X}}",
		"{{#X}}{{X}}{{/Y}}", "{{X}}}}", "{{X", "{{X}}<style>p{color:red}</style>", "<script>{{X}}</script>",
		"<b onclick='alert()'>{{X}}</b>", "<span style='display:none'>{{X}}</span>", "<img src='{{X}}'>", "{{X}}<a href='https://invalid'>X</a>",
		"{{X}}{{#Y}}<iframe>{{/Y}}", "{{X}}\x00", "no fields",
	} {
		m := model{Fields: []field{{"X", 0}, {"Y", 1}}, Templates: []template{{Front: raw, Back: "{{Y}}"}}}
		if err := m.compile(); err != errBasic {
			t.Errorf("accepted %q or wrong rejection: %v", raw, err)
		}
	}
}

func TestTemplateLimits(t *testing.T) {
	for _, raw := range []string{
		strings.Repeat("x", maxCardBytes) + "{{X}}",
		strings.Repeat("{{X}}", 257),
		strings.Repeat("{{#X}}", 9) + "{{X}}" + strings.Repeat("{{/X}}", 9),
	} {
		if _, err := compileSide(raw, map[string]int{"X": 0}, false); err != errSize {
			t.Fatalf("expected size error, got %v", err)
		}
	}
	s, err := compileSide("{{X}}{{X}}", map[string]int{"X": 0}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.render([]string{strings.Repeat("x", maxCardBytes/2+1)}, "", ""); err != errSize {
		t.Fatalf("expanded size: %v", err)
	}
}

func TestClozeRejections(t *testing.T) {
	for _, text := range []string{
		"plain", "{{c0::X}}", "{{c2::missing c1}}", "{{c01::X}}", "{{c+1::X}}", "{{c1::}}", "{{c1:: ::hint}}",
		"{{c1::X", "{{c1::a {{c2::b}}}}", "{{c1::a::b::c}}", "{{c1::ok}} {{oops}}", "{{c1::ok}} }}",
		"{{c1::ok}} {{c9999999999999999999999999::bad}}",
	} {
		if _, _, err := renderCloze(text, 0); err != errBasic {
			t.Fatalf("invalid cloze %q: %v", text, err)
		}
	}
	for _, tc := range []template{
		{Front: "{{cloze:X}}", Back: "{{cloze:Y}}"},
		{Front: "{{cloze:X}}{{X}}", Back: "{{cloze:X}}"},
		{Front: "{{cloze:X}}", Back: "{{Y}}"},
		{Front: "{{X}}", Back: "{{Y}}"},
	} {
		m := model{Kind: 1, Fields: []field{{"X", 0}, {"Y", 1}}, Templates: []template{tc}}
		if err := m.compile(); err != errBasic {
			t.Errorf("invalid cloze format %+v: %v", tc, err)
		}
	}
}
