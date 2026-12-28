package apkg

import (
	"reflect"
	"strings"
	"testing"
)

func TestAttachmentBinding(t *testing.T) {
	for _, tc := range []struct{ fixture, text, mime, alt string }{
		{"image", "[Изображение]", "image/png", "Blue square"},
		{"audio", "[Аудио]", "audio/wav", ""},
	} {
		cards, err := Parse(fixture(t, tc.fixture))
		if err != nil || len(cards) != 1 || cards[0].Front != tc.text || len(cards[0].Media) != 1 {
			t.Fatalf("binding %s: %v", tc.fixture, err)
		}
		item := cards[0].Media[0]
		if item.Side != "front" || item.Alt != tc.alt || item.MIME != tc.mime || len(item.Data) == 0 {
			t.Fatal("mismatched media")
		}
		legacy, err := Parse(fixture(t, tc.fixture+"-legacy"))
		if err != nil || !reflect.DeepEqual(cards, legacy) {
			t.Fatalf("legacy binding differs: %v", err)
		}
	}
}

func TestRejectInvalidReference(t *testing.T) {
	items := map[string]Attachment{"x.png": {MIME: "image/png"}, "a.wav": {MIME: "audio/wav"}}
	for _, raw := range []string{
		"<img>", "<img src=absent.jpg>", "<img src=x.png src=x.png>", "<img src=x.png onerror=alert()>",
		"<img src=x.png srcset=y.png>", "<img src=//host/a.png>", "<img src=https://go.dev/x.png>",
		"<img src='data:image/png;base64,abc'>", "<img src=../x.png>", "<img src=a.wav>",
		"[sound:x.png]", "[sound:a.wav", "[sound:file:///a.wav]", "[SOUND:a.wav]",
		"<audio src=a.wav>", "<svg>", "<script>", "![x](https://go.dev/a.png)", strings.Repeat("[sound:a.wav]", 9),
	} {
		if _, _, err := prepareField(raw, "front", items); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	text, files, err := prepareField(`<b>Answer</b>[sound:a.wav]<img src="x.png" alt="x &amp; y">`, "back", items)
	if err != nil || text != "<b>Answer</b>[Аудио][Изображение]" || len(files) != 2 || files[0].Side != "back" || files[1].Alt != "x & y" {
		t.Fatal("binding order or entity decoding")
	}
}
