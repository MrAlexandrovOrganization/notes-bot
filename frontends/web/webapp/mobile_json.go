package webapp

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"unicode/utf8"
)

// Callers bound the request with MaxBytesReader. encoding/json otherwise
// silently turns malformed UTF-8 and unpaired UTF-16 escapes into U+FFFD.
func decodeMobileJSON(body io.Reader, value any) error {
	data, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	if !utf8.Valid(data) || !validMobileEscapes(data) {
		return errors.New("invalid Unicode in JSON")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	if len(bytes.Trim(data[decoder.InputOffset():], " \n\r\t")) != 0 {
		return errors.New("expected a single JSON value")
	}
	return nil
}

// An escaped backslash quotes itself, so "\\ud800" is ordinary text.
func validMobileEscapes(data []byte) bool {
	high := false
	for len(data) > 0 {
		if len(data) < 2 || data[0] != '\\' || data[1] != 'u' {
			if high {
				return false
			}
			if len(data) >= 2 && data[0] == '\\' {
				data = data[1:]
			}
			data = data[1:]
			continue
		}
		if len(data) < 6 {
			return false
		}
		code, err := strconv.ParseUint(string(data[2:6]), 16, 16)
		if err != nil || high != (code >= 0xdc00 && code <= 0xdfff) {
			return false
		}
		high = code >= 0xd800 && code <= 0xdbff
		data = data[6:]
	}
	return !high
}

var errMobileObject = errors.New("invalid JSON object")

// encoding/json alone accepts duplicate and case-insensitive keys, and null
// can silently turn into a zero value. Match every object member exactly once.
func decodeMobileObject(data []byte, fields map[string]any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return errMobileObject
	}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		if err != nil || !ok || fields[key] == nil {
			return errMobileObject
		}
		var value json.RawMessage
		if d.Decode(&value) != nil || string(value) == "null" || json.Unmarshal(value, fields[key]) != nil {
			return errMobileObject
		}
		delete(fields, key)
	}
	if token, err := d.Token(); err != nil || token != json.Delim('}') {
		return errMobileObject
	}
	if _, err := d.Token(); err != io.EOF {
		return errMobileObject
	}
	return nil
}
