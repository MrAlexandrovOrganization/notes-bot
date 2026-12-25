package apkg

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name + ".apkg")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestBasic(t *testing.T) {
	cards, err := Parse(fixture(t, "basic"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cards) != 4 || cards[0].ID != "notesQC000" ||
		cards[0].Deck != "Квантовые вычисления::Кубит" ||
		cards[2].Deck != "Квантовые вычисления::Гейты" ||
		!strings.Contains(cards[2].Back, `\begin{pmatrix}`) || !reflect.DeepEqual(cards[0].Tags, []string{"qc::01", "физика"}) {
		t.Fatalf("cards = %+v", cards)
	}
	legacy, err := Parse(fixture(t, "basic-legacy"))
	if err != nil || !reflect.DeepEqual(legacy, cards) {
		t.Fatalf("legacy = %+v, %v", legacy, err)
	}
	update, err := Parse(fixture(t, "update"))
	if err != nil || len(update) != 1 || update[0].ID != cards[0].ID ||
		update[0].Front != cards[0].Front ||
		update[0].Back != "Обновлённое объяснение" || update[0].Source != "Глава 1" {
		t.Fatalf("update = %+v, %v", update, err)
	}
}

func archive(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	for _, item := range entries {
		file, err := writer.Create(item.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(item.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type entry struct {
	name string
	data []byte
}

func legacyDB(t *testing.T) []byte {
	t.Helper()
	data := fixture(t, "basic-legacy")
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	db, err := fs.ReadFile(z, "collection.anki21")
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestRejectPackage(t *testing.T) {
	db := entry{"collection.anki2", legacyDB(t)}
	for name, tc := range map[string]struct {
		data []byte
		want error
	}{
		"not zip":                       {[]byte("test"), errArchive},
		"not SQLite":                    {archive(t, entry{"collection.anki2", []byte("text")}), errArchive},
		"unsafe path":                   {archive(t, db, entry{"../collection.anki2", nil}), errArchive},
		"windows path":                  {archive(t, db, entry{`..\collection.anki2`, nil}), errArchive},
		"duplicate name":                {archive(t, db, db), errArchive},
		"media file":                    {archive(t, db, entry{"0", []byte("test")}), errMedia},
		"media map":                     {archive(t, db, entry{"media", []byte(`{"0":"test.jpg"}`)}), errMedia},
		"unknown version":               {archive(t, db, entry{"meta", []byte{8, 4}}), errVersion},
		"corrupt modern, usable legacy": {archive(t, db, entry{"collection.anki21b", []byte("bad")}, entry{"meta", []byte{8, 3}}), errArchive},
		"input limit":                   {make([]byte, MaxBytes+1), errSize},
		"zip limit":                     {archive(t, entry{"collection.anki2", make([]byte, MaxBytes+1)}), errSize},
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := Parse(tc.data); got != nil || err != tc.want {
				t.Fatalf("cards %d, err %v, want %v", len(got), err, tc.want)
			}
		})
	}
}

// Replace equal-length substrings of the exported SQLite records, preserving
// their offsets. Every invalid note must reject the entire deck.
func TestRejectUnsupportedContent(t *testing.T) {
	db := legacyDB(t)
	for name, tc := range map[string]struct {
		from, to string
		want     error
	}{
		"duplicate GUID":     {"notesQC003", "notesQC000", errDuplicate},
		"Cloze":              {`"type":0`, `"type":1`, errBasic},
		"unknown field":      {`"name":"Front"`, `"name":"Other"`, errBasic},
		"reversed":           {`"qfmt":"{{Front}}"`, `"qfmt":"{{Back}} "`, errBasic},
		"omitted image":      {"<pre>", "<img>", errMedia},
		"script":             {"<b>Ноль", "<script>   ", errMedia},
		"non-NFC GUID":       {"notesQC003", "notesQCe\u0301", errArchive},
		"multiple templates": {`"bqfmt":"","bafmt":""`, `"bqfmt":""},{ "a":1  `, errBasic},
	} {
		t.Run(name, func(t *testing.T) {
			if len(tc.from) != len(tc.to) || !bytes.Contains(db, []byte(tc.from)) {
				t.Fatal("invalid fixture replacement")
			}
			raw := bytes.ReplaceAll(db, []byte(tc.from), []byte(tc.to))
			got, err := Parse(archive(t, entry{"collection.anki2", raw}))
			if got != nil || err != tc.want {
				t.Fatalf("cards %d, err %v, want %v", len(got), err, tc.want)
			}
		})
	}
}

func TestZstdLimit(t *testing.T) {
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	data := encoder.EncodeAll(make([]byte, MaxBytes+1), nil)
	got, err := Parse(archive(t, entry{"meta", []byte{8, 3}}, entry{"collection.anki21b", data}))
	if got != nil || err != errSize {
		t.Fatalf("cards %d, err %v", len(got), err)
	}
}
