// Package apkg imports content, never scheduling data, from Anki deck packages.
package apkg

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"strings"

	"github.com/klauspost/compress/zstd"
)

const (
	MaxBytes     = 16 << 20
	maxCards     = 5000
	maxCardBytes = 64 << 10
	maxContent   = 4 << 20
)

type Card struct {
	ID     string   `json:"id"`
	Deck   string   `json:"deck"`
	Front  string   `json:"front"`
	Back   string   `json:"back"`
	Source string   `json:"source"`
	Tags   []string `json:"tags"`
}

// Parse validates the entire deck before returning any cards. Errors are safe
// to display. Treat all returned content as untrusted, including HTML and TeX.
func Parse(data []byte) ([]Card, error) {
	if len(data) > MaxBytes {
		return nil, errSize
	}
	// Bound allocations in archive/zip before it materializes the directory.
	if bytes.Count(data, []byte("PK\x01\x02")) > 16 {
		return nil, errMedia
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, errArchive
	}
	entries := map[string]*zip.File{}
	for _, f := range z.File {
		if entries[f.Name] != nil || !f.Mode().IsRegular() || f.Flags&1 != 0 {
			return nil, errArchive
		}
		switch f.Name {
		case "collection.anki2", "collection.anki21", "collection.anki21b", "media", "meta":
		default:
			if strings.ContainsAny(f.Name, "/\\") {
				return nil, errArchive
			}
			return nil, errMedia
		}
		if f.UncompressedSize64 > MaxBytes {
			return nil, errSize
		}
		entries[f.Name] = f
	}
	// Anki bundles a dummy collection.anki2 with newer packages. Never
	// fall back to it when metadata or the newer collection is invalid.
	name := "collection.anki2"
	version := byte(1)
	if entries["collection.anki21b"] != nil {
		name, version = "collection.anki21b", 3
		if entries["meta"] == nil || entries["collection.anki21"] != nil {
			return nil, errVersion
		}
	} else if entries["collection.anki21"] != nil {
		name, version = "collection.anki21", 2
	}
	if meta := entries["meta"]; meta != nil {
		payload, err := readEntry(meta, 64, false)
		// PackageMetadata.version is protobuf field 1 (varint).
		if err != nil || !bytes.Equal(payload, []byte{8, version}) {
			return nil, errVersion
		}
	}
	modern := version == 3
	if media := entries["media"]; media != nil {
		payload, err := readEntry(media, 1024, modern)
		if err != nil {
			return nil, errMedia
		}
		// Legacy JSON object or modern empty MediaEntries protobuf.
		var names map[string]string
		if modern && len(payload) != 0 || !modern && (json.Unmarshal(payload, &names) != nil || names == nil || len(names) > 0) {
			return nil, errMedia
		}
	}
	if entries[name] == nil {
		return nil, errArchive
	}
	db, err := readEntry(entries[name], MaxBytes, modern)
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(db, []byte("SQLite format 3\x00")) {
		return nil, errArchive
	}
	return parseCollection(db, modern)
}

func readEntry(f *zip.File, limit int, compressed bool) ([]byte, error) {
	if f.UncompressedSize64 > uint64(limit) {
		return nil, errSize
	}
	rc, err := f.Open()
	if err != nil {
		return nil, errArchive
	}
	defer rc.Close()
	var r io.Reader = rc
	size := int(f.UncompressedSize64)
	if compressed {
		decoder, err := zstd.NewReader(rc, zstd.WithDecoderConcurrency(1), zstd.WithDecoderLowmem(true), zstd.WithDecoderMaxMemory(MaxBytes))
		if err != nil {
			return nil, errArchive
		}
		defer decoder.Close()
		r = decoder
		size = limit
	}
	buf := make([]byte, size+1)
	for n := 0; n < len(buf); {
		count, err := r.Read(buf[n:])
		n += count
		if n > size {
			return nil, errSize
		}
		if err == io.EOF {
			return buf[:n], nil
		}
		if err != nil || count == 0 {
			return nil, errArchive
		}
	}
	return nil, errSize
}
