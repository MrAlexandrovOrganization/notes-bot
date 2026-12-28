package apkg

import (
	"archive/zip"
	"bytes"
	"crypto/sha1"
	"encoding/json"
	"io"
	"path"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
	"google.golang.org/protobuf/encoding/protowire"
)

const (
	maxMediaFiles     = 128
	maxMediaFileBytes = 256 << 10
	maxMediaBytes     = 2 << 20
	maxMediaManifest  = 128 << 10
)

type Attachment struct {
	Side string `json:"side"`
	Alt  string `json:"alt,omitempty"`
	MIME string `json:"mime"`
	Data []byte `json:"data"`
}

type mediaRecord struct {
	name     string
	size     uint64
	checksum []byte
}

func mediaIndex(key string) bool {
	// Legacy exports may have gaps. Only accept canonical decimal uint32.
	n, err := strconv.ParseUint(key, 10, 32)
	return err == nil && strconv.FormatUint(n, 10) == key
}

func validMediaName(name string) bool {
	if len(name) == 0 || len(name) > 255 || name[0] == '.' || name[0] == ' ' ||
		strings.Contains(name, "..") || !utf8.ValidString(name) || !norm.NFC.IsNormalString(name) {
		return false
	}
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) && !strings.ContainsRune(" _-.()", r) {
			return false
		}
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".wav":
		return true
	}
	return false
}

func readMedia(entries map[string]*zip.File, modern bool) (map[string]Attachment, error) {
	fileCount := 0
	for key := range entries {
		if mediaIndex(key) {
			fileCount++
		}
	}
	if fileCount > maxMediaFiles {
		return nil, errMedia
	}
	list := entries["media"]
	if list == nil {
		if fileCount != 0 {
			return nil, errMedia
		}
		return nil, nil
	}
	raw, err := readEntry(list, maxMediaManifest, modern)
	if err != nil {
		return nil, errMedia
	}
	decode := legacyManifest
	if modern {
		decode = modernManifest
	}
	records, err := decode(raw)
	if err != nil || len(records) != fileCount {
		return nil, errMedia
	}
	media := make(map[string]Attachment, fileCount)
	seen := map[string]bool{}
	fold := cases.Fold()
	var input, output, pixels int
	for key, rec := range records {
		file := entries[key]
		if file == nil || !validMediaName(rec.name) {
			return nil, errMedia
		}
		keyName := fold.String(rec.name)
		if seen[keyName] {
			return nil, errMedia
		}
		seen[keyName] = true
		data, err := readEntry(file, maxMediaFileBytes, modern)
		if err != nil || len(data) == 0 {
			return nil, errMedia
		}
		input += len(data)
		if input > maxMediaBytes {
			return nil, errMedia
		}
		if modern {
			// Anki stores a SHA-1 checksum of the original file in MediaEntry.
			sum := sha1.Sum(data)
			if rec.size != uint64(len(data)) || !bytes.Equal(rec.checksum, sum[:]) {
				return nil, errMedia
			}
		}
		item, err := decodeAttachment(rec.name, data, &pixels)
		if err != nil {
			return nil, errMedia
		}
		output += len(item.Data)
		if output > maxMediaBytes {
			return nil, errMedia
		}
		media[rec.name] = item
	}
	return media, nil
}

func legacyManifest(raw []byte) (map[string]mediaRecord, error) {
	// Tokenize instead of unmarshalling into a map, which would mask duplicate keys.
	d := json.NewDecoder(bytes.NewReader(raw))
	if start, err := d.Token(); err != nil || start != json.Delim('{') {
		return nil, errMedia
	}
	records := map[string]mediaRecord{}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		if err != nil || !ok || !mediaIndex(key) || len(records) >= maxMediaFiles {
			return nil, errMedia
		}
		var name string
		if _, exists := records[key]; exists || d.Decode(&name) != nil || name == "" {
			return nil, errMedia
		}
		records[key] = mediaRecord{name: name}
	}
	if end, err := d.Token(); err != nil || end != json.Delim('}') {
		return nil, errMedia
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errMedia
	}
	return records, nil
}

// Anki 25.09.2 proto/anki/import_export.proto, MediaEntries.entries.
// Modern exports use the position in the repeated field as the ZIP name.
func modernManifest(raw []byte) (map[string]mediaRecord, error) {
	records := map[string]mediaRecord{}
	for len(raw) != 0 {
		if raw[0] != 0x0a || len(records) >= maxMediaFiles {
			return nil, errMedia
		}
		payload, n := protowire.ConsumeBytes(raw[1:])
		if n < 0 {
			return nil, errMedia
		}
		rec, err := modernRecord(payload)
		if err != nil {
			return nil, err
		}
		records[strconv.Itoa(len(records))] = rec
		raw = raw[n+1:]
	}
	return records, nil
}

func modernRecord(raw []byte) (mediaRecord, error) {
	var rec mediaRecord
	for len(raw) != 0 {
		var n int
		switch {
		case raw[0] == 0x0a && rec.name == "": // name = 1
			rec.name, n = protowire.ConsumeString(raw[1:])
			if rec.name == "" {
				return mediaRecord{}, errMedia
			}
		case raw[0] == 0x10 && rec.size == 0: // size = 2
			rec.size, n = protowire.ConsumeVarint(raw[1:])
			if rec.size == 0 || rec.size > maxMediaFileBytes {
				return mediaRecord{}, errMedia
			}
		case raw[0] == 0x1a && rec.checksum == nil: // sha1 = 3
			rec.checksum, n = protowire.ConsumeBytes(raw[1:])
			if len(rec.checksum) != sha1.Size {
				return mediaRecord{}, errMedia
			}
		default:
			return mediaRecord{}, errMedia
		}
		if n < 0 {
			return mediaRecord{}, errMedia
		}
		raw = raw[n+1:]
	}
	if rec.name == "" || rec.size == 0 || rec.checksum == nil {
		return mediaRecord{}, errMedia
	}
	return rec, nil
}
