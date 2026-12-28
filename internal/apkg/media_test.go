package apkg

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
	"google.golang.org/protobuf/encoding/protowire"
)

func mediaEntries(t *testing.T, data []byte) map[string]*zip.File {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]*zip.File{}
	for _, file := range z.File {
		files[file.Name] = file
	}
	return files
}

func TestMediaAnkiExports(t *testing.T) {
	for _, tc := range []struct{ fixture, name, mime string }{
		{"image", "square.png", "image/png"},
		{"audio", "tone.wav", "audio/wav"},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			modern, err := readMedia(mediaEntries(t, fixture(t, tc.fixture)), true)
			if err != nil || len(modern) != 1 || modern[tc.name].MIME != tc.mime || len(modern[tc.name].Data) == 0 {
				t.Fatalf("modern export: %d files, error %v", len(modern), err)
			}
			legacy, err := readMedia(mediaEntries(t, fixture(t, tc.fixture+"-legacy")), false)
			if err != nil || !reflect.DeepEqual(modern, legacy) {
				t.Fatalf("legacy export differs: %d files, error %v", len(legacy), err)
			}
		})
	}
}

func TestMediaNames(t *testing.T) {
	for _, name := range []string{"a.jpg", "Пример (1).JPEG", "_片.png", "tone-a_1.wav"} {
		if !validMediaName(name) {
			t.Errorf("rejected %q", name)
		}
	}
	for _, name := range []string{"", ".png", " x.wav", "a..jpg", "x .png ", "a.mp3", "x.svg", "x.png.exe", "data:x.png", "a%00.png",
		"/x.png", `C:\x.jpg`, "../x.jpg", "a\x00.png", "a\n.wav", "a\u202e.png", "a\u0301.jpg", "x].wav", "x\".png", strings.Repeat("x", 252) + ".png"} {
		if validMediaName(name) {
			t.Errorf("accepted %q", name)
		}
	}
}

func TestMediaManifests(t *testing.T) {
	for _, raw := range []string{`null`, `[]`, `{} {}`, `{"0":""}`, `{"0":null}`, `{"0":"x.png","\u0030":"y.png"}`,
		`{"00":"x.png"}`, `{"+1":"x.png"}`, `{"-1":"x.png"}`, `{"4294967296":"x.png"}`, `{"1":"x.png"`} {
		if _, err := legacyManifest([]byte(raw)); err != errMedia {
			t.Errorf("accepted %s", raw)
		}
	}
	files := mediaEntries(t, fixture(t, "audio"))
	raw, err := readEntry(files["media"], maxMediaManifest, true)
	if err != nil {
		t.Fatal(err)
	}
	record, n := protowire.ConsumeBytes(raw[1:])
	if n < 0 || n+1 != len(raw) {
		t.Fatal("expected one record")
	}
	corrupt := bytes.Clone(raw)
	corrupt[len(corrupt)-1] ^= 1
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	for _, bad := range [][]byte{{0x0a}, {0x0a, 0}, raw[:len(raw)-1], corrupt,
		protowire.AppendBytes([]byte{0x0a}, append(bytes.Clone(record), record...)),
		protowire.AppendBytes([]byte{0x0a}, append(bytes.Clone(record), 0x20, 1))} {
		data := archive(t, entry{"media", enc.EncodeAll(bad, nil)})
		files["media"] = mediaEntries(t, data)["media"]
		if got, err := readMedia(files, true); got != nil || err != errMedia {
			t.Errorf("accepted invalid protobuf %x", bad)
		}
	}
}

func TestMediaMatchingAndLimits(t *testing.T) {
	files := mediaEntries(t, fixture(t, "audio-legacy"))
	wav, err := readEntry(files["0"], maxMediaFileBytes, false)
	if err != nil {
		t.Fatal(err)
	}
	read := func(manifest string, entries ...entry) (map[string]Attachment, error) {
		data := archive(t, append(entries, entry{"media", []byte(manifest)})...)
		return readMedia(mediaEntries(t, data), false)
	}
	if got, err := read(`{"9":"tone.wav"}`, entry{"9", wav}); err != nil || len(got) != 1 {
		t.Fatal("gaps in legacy indices should be accepted")
	}
	for _, raw := range []string{`{"0":"a.wav"}`, `{"0":"a.wav","2":"b.wav"}`, `{"0":"a.wav","1":"A.WAV"}`, `{"0":"a.wav","1":"../b.wav"}`} {
		if got, err := read(raw, entry{"0", wav}, entry{"1", wav}); got != nil || err != errMedia {
			t.Errorf("accepted mismatched entries %s", raw)
		}
	}
	for _, tc := range []struct{ count, size int }{{1, maxMediaFileBytes + 2}, {9, maxMediaFileBytes}, {maxMediaFiles + 1, 48}} {
		data := make([]byte, tc.size)
		copy(data, wav)
		binary.LittleEndian.PutUint32(data[4:], uint32(tc.size-8))
		binary.LittleEndian.PutUint32(data[40:], uint32(tc.size-44))
		manifest := map[string]string{}
		var entries []entry
		for i := 0; i < tc.count; i++ {
			key := strconv.Itoa(i)
			manifest[key] = key + ".wav"
			entries = append(entries, entry{key, data})
		}
		raw, _ := json.Marshal(manifest)
		if got, err := read(string(raw), entries...); got != nil || err != errMedia {
			t.Errorf("accepted %d files of %d bytes", tc.count, tc.size)
		}
	}
}

func TestMediaFormatValidation(t *testing.T) {
	files := mediaEntries(t, fixture(t, "audio-legacy"))
	wav, err := readEntry(files["0"], maxMediaFileBytes, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, pos := range []int{0, 4, 8, 12, 16, 20, 22, 24, 28, 32, 34, 36, 40} {
		bad := bytes.Clone(wav)
		bad[pos] ^= 1
		if validPCM16(bad) {
			t.Errorf("invalid WAV header at byte %d", pos)
		}
	}
	wav[22], wav[32] = 2, 4
	binary.LittleEndian.PutUint32(wav[28:], 32000)
	if !validPCM16(wav) {
		t.Fatal("stereo PCM16 should be accepted")
	}
	var jpg, wide, big bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewGray(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&wide, image.NewGray(image.Rect(0, 0, maxMediaAxis+1, 1))); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&big, image.NewGray(image.Rect(0, 0, maxMediaAxis, 1025))); err != nil {
		t.Fatal(err)
	}
	// Inject a COM marker. Only pixels must survive re-encoding.
	original := append([]byte{0xff, 0xd8, 0xff, 0xfe, 0, 8, 's', 'e', 'c', 'r', 'e', 't'}, jpg.Bytes()[2:]...)
	pixels := 0
	item, err := decodeAttachment("photo.jpeg", original, &pixels)
	if err != nil || item.MIME != "image/jpeg" || bytes.Contains(item.Data, []byte("secret")) || pixels != 64 {
		t.Fatal("failed to sanitize JPEG")
	}
	for _, tc := range []entry{{"x.png", wide.Bytes()}, {"x.png", big.Bytes()}, {"x.png", jpg.Bytes()}, {"x.png", []byte("<svg/>")},
		{"x.jpg", original[:len(original)-2]}, {"x.jpg", bytes.Repeat(original, 2)}, {"x.wav", wav[:45]}, {"x.wav", jpg.Bytes()}, {"x.svg", []byte("<svg/>")}} {
		if _, err := decodeAttachment(tc.name, tc.data, &pixels); err != errMedia {
			t.Errorf("accepted invalid %s, %d bytes", tc.name, len(tc.data))
		}
	}
	pixels = maxMediaPixels - 63
	if _, err := decodeAttachment("photo.jpg", original, &pixels); err != errMedia {
		t.Fatal("accepted excessive aggregate pixels")
	}
}

func TestMediaReencodingLimit(t *testing.T) {
	var out mediaBuffer
	if n, err := out.Write(make([]byte, maxMediaFileBytes)); err != nil || n != maxMediaFileBytes {
		t.Fatal("expected to fit exactly")
	}
	if n, err := out.Write([]byte{1}); n != 0 || err != errMedia {
		t.Fatal("expected output to stop at the byte limit")
	}
}
