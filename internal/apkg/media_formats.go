package apkg

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"path"
	"strings"
)

const (
	maxMediaAxis   = 2048
	maxImagePixels = 2 << 20
	maxMediaPixels = 8 << 20
)

// Check the named format before decoding. Re-encode pixels so clients never
// receive source metadata or ancillary chunks from an untrusted image.
func decodeAttachment(name string, data []byte, pixels *int) (Attachment, error) {
	var item Attachment
	r := bytes.NewReader(data)
	var cfg image.Config
	var err error
	switch strings.ToLower(path.Ext(name)) {
	case ".png":
		item.MIME = "image/png"
		cfg, err = png.DecodeConfig(r)
	case ".jpg", ".jpeg":
		if !bytes.HasSuffix(data, []byte{0xff, 0xd9}) {
			return Attachment{}, errMedia
		}
		item.MIME = "image/jpeg"
		cfg, err = jpeg.DecodeConfig(r)
	case ".wav":
		if !validPCM16(data) {
			return Attachment{}, errMedia
		}
		// Avoid retaining the maximum-sized zstd buffer for every short clip.
		return Attachment{MIME: "audio/wav", Data: bytes.Clone(data)}, nil
	default:
		return Attachment{}, errMedia
	}
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxMediaAxis || cfg.Height > maxMediaAxis {
		return Attachment{}, errMedia
	}
	count := cfg.Width * cfg.Height
	if count > maxImagePixels || *pixels+count > maxMediaPixels {
		return Attachment{}, errMedia
	}
	*pixels += count
	var img image.Image
	if item.MIME == "image/png" {
		r.Reset(data)
		img, err = png.Decode(r)
	} else {
		// Isolate the last EOI marker. Otherwise JPEG read-ahead can consume
		// trailing data (including another image) without decoding it.
		r.Reset(data[len(data)-2:])
		img, err = jpeg.Decode(io.MultiReader(bytes.NewReader(data[:len(data)-2]), r))
	}
	if err != nil || r.Len() != 0 || img.Bounds().Size() != image.Pt(cfg.Width, cfg.Height) {
		return Attachment{}, errMedia
	}
	var out mediaBuffer
	if item.MIME == "image/png" {
		err = png.Encode(&out, img)
	} else {
		err = jpeg.Encode(&out, img, &jpeg.Options{Quality: 90})
	}
	if err != nil {
		return Attachment{}, errMedia
	}
	item.Data = out.buf.Bytes()
	return item, nil
}

type mediaBuffer struct{ buf bytes.Buffer }

func (b *mediaBuffer) Write(data []byte) (int, error) {
	if b.buf.Len()+len(data) > maxMediaFileBytes {
		return 0, errMedia
	}
	return b.buf.Write(data)
}

// Accept only a canonical RIFF/WAVE PCM header followed by complete frames.
// Reject auxiliary chunks, encoded audio and trailing bytes.
func validPCM16(data []byte) bool {
	if len(data) <= 44 || string(data[:4]) != "RIFF" || string(data[8:16]) != "WAVEfmt " || string(data[36:40]) != "data" {
		return false
	}
	le := binary.LittleEndian
	channels := le.Uint16(data[22:])
	rate := le.Uint32(data[24:])
	align := 2 * channels
	return le.Uint32(data[4:]) == uint32(len(data)-8) &&
		le.Uint32(data[16:]) == 16 && le.Uint16(data[20:]) == 1 &&
		(channels == 1 || channels == 2) && rate >= 8000 && rate <= 48000 &&
		le.Uint32(data[28:]) == rate*uint32(align) && le.Uint16(data[32:]) == align &&
		le.Uint16(data[34:]) == 16 && le.Uint32(data[40:]) == uint32(len(data)-44) &&
		(len(data)-44)%int(align) == 0
}
