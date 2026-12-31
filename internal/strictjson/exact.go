package strictjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

var errExact = errors.New("the document does not have the documented members")

// Exact decodes the one document in data into target, a pointer to a struct,
// and refuses what encoding/json would let pass: an unknown member, a required
// member that is missing, null or spelled in another case, and trailing data.
// A member is required when its field has no omitempty. A slice or map may
// still be null; the caller decides whether that is valid.
func Exact(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(target) != nil {
		return errExact
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errExact
	}
	again, err := json.Marshal(target)
	if err != nil {
		return errExact
	}
	var given, documented any
	if json.Unmarshal(data, &given) != nil || json.Unmarshal(again, &documented) != nil || !holds(given, documented) {
		return errExact
	}
	return nil
}

// holds reports whether given has every documented member with its value.
// Members that only given has are empty optional ones, or ones a type with its
// own decoder dropped; the decoder has refused all others.
func holds(given, documented any) bool {
	switch want := documented.(type) {
	case map[string]any:
		got, ok := given.(map[string]any)
		if !ok {
			return false
		}
		for name, value := range want {
			member, present := got[name]
			if !present || !holds(member, value) {
				return false
			}
		}
		return true
	case []any:
		got, ok := given.([]any)
		if !ok || len(got) != len(want) {
			return false
		}
		for index, value := range want {
			if !holds(got[index], value) {
				return false
			}
		}
		return true
	}
	// A container never equals a scalar, and comparing one would panic.
	switch given.(type) {
	case map[string]any, []any:
		return false
	}
	return given == documented
}
