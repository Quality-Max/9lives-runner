// Package appenv is the portable application-environment contract: the
// versioned recipe that says how to prepare an application under test, the
// identities an approval binds, and the lifecycle record of one environment.
//
// The package only reads and validates. It never builds an image, starts a
// container, contacts a provider or resolves a secret. The runtime that
// executes tests stays in internal/runner; the only link between the two is
// that a recipe names one ordinary Playwright spec as its smoke.
package appenv

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"reflect"
	"strings"

	"github.com/Quality-Max/9lives-runner/internal/runner"
	"github.com/Quality-Max/9lives-runner/internal/strictjson"
)

// Error is a rejection. Code is a stable token and At locates the problem
// with contract member names, indexes and identifiers or repository paths that
// passed their own check. It never carries other input, which could be a
// credential or text written to mislead whoever reads the error.
type Error struct {
	Code string
	At   string
}

func (e *Error) Error() string {
	if e.At == "" {
		return "app environment: " + e.Code
	}
	return "app environment: " + e.Code + " at " + e.At
}

// reject withholds a location that looks like a credential: a repository path
// or a service name is valid input and can still be one.
func reject(code, at string) error {
	if secretShape.MatchString(at) || runner.RedactText(at) != at {
		at = "a withheld location"
	}
	return &Error{Code: code, At: at}
}

// decodeClosed decodes one bounded JSON document into target. It rejects
// duplicate, unknown, wrongly cased, null and missing members, so a document
// has one reading and a typo never falls back to a default.
func decodeClosed(raw []byte, limit int, version int, target any) error {
	if len(raw) > limit {
		return reject("too-large", "")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if strictjson.Value(d) != nil {
		return reject("invalid-json", "")
	}
	if _, err := d.Token(); err != io.EOF {
		return reject("invalid-json", "")
	}
	var members map[string]json.RawMessage
	if json.Unmarshal(raw, &members) != nil {
		return reject("invalid-json", "")
	}
	// The version decides which schema applies, so it is checked before any
	// other member: a newer document is refused as such, not as malformed.
	var found int
	if value, ok := members["version"]; !ok || json.Unmarshal(value, &found) != nil {
		return reject("invalid-schema", "version")
	}
	if found != version {
		return reject("unsupported-version", "version")
	}
	if at := mismatch(raw, reflect.TypeOf(target).Elem(), ""); at != "" {
		return reject("invalid-schema", strings.TrimPrefix(at, "."))
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(target) != nil {
		return reject("invalid-schema", "")
	}
	return nil
}

// mismatch returns the location of the first member that is not exactly the
// one t declares. encoding/json matches names without regard to case and
// ignores missing members; the published schemas do neither.
func mismatch(raw json.RawMessage, t reflect.Type, at string) string {
	here := at
	if here == "" {
		here = "document"
	}
	switch {
	case t.Kind() == reflect.Pointer:
		return mismatch(raw, t.Elem(), at)
	case t.Kind() == reflect.Slice:
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) != nil {
			return here
		}
		for index, item := range items {
			if found := mismatch(item, t.Elem(), indexed(at, index)); found != "" {
				return found
			}
		}
	case t.Kind() == reflect.Struct && !reflect.PointerTo(t).Implements(reflect.TypeFor[json.Unmarshaler]()):
		var members map[string]json.RawMessage
		if json.Unmarshal(raw, &members) != nil {
			return here
		}
		for i := range t.NumField() {
			field := t.Field(i)
			if !field.IsExported() {
				continue
			}
			name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
			value, ok := members[name]
			delete(members, name)
			if !ok {
				if options != "omitempty" {
					return at + "." + name
				}
				continue
			}
			if found := mismatch(value, field.Type, at+"."+name); found != "" {
				return found
			}
		}
		if len(members) > 0 {
			return here
		}
	default:
		if json.Unmarshal(raw, reflect.New(t).Interface()) != nil {
			return here
		}
	}
	return ""
}

// digest binds a record to its contract. The canonical form is compact JSON
// with sorted member names and unescaped UTF-8, prefixed by a domain line, so
// another implementation can reproduce it from the parsed document alone.
func digest(domain string, value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		panic("app environment: unencodable record")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var generic any
	if err := d.Decode(&generic); err != nil {
		panic("app environment: unencodable record")
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(generic); err != nil {
		panic("app environment: unencodable record")
	}
	return sha256Of([]byte(domain + "\n" + strings.TrimSuffix(out.String(), "\n")))
}

func sha256Of(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
