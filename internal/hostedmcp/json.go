package hostedmcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"
)

// maxDepth bounds nesting in requests and responses. Published tool schemas
// nest deeper than the runner's own protocols, and unlike those they and tool
// results may hold null, so strictjson does not fit here.
const maxDepth = 100

var errAmbiguous = errors.New("invalid or ambiguous JSON")

// parse reads exactly one JSON value. It refuses a repeated member name at any
// level, which encoding/json would settle silently in favor of the last one.
// Numbers keep their spelling.
func parse(raw []byte) (any, error) {
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return nil, errAmbiguous
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	return parseValue(decoder, 0)
}

func parseValue(decoder *json.Decoder, depth int) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, errAmbiguous
	}
	delim, container := token.(json.Delim)
	if !container {
		return token, nil
	}
	if depth == maxDepth {
		return nil, errAmbiguous
	}
	var value any
	if delim == '{' {
		object := map[string]any{}
		for decoder.More() {
			token, err := decoder.Token()
			name, ok := token.(string)
			if err != nil || !ok {
				return nil, errAmbiguous
			}
			if _, repeated := object[name]; repeated {
				return nil, errAmbiguous
			}
			if object[name], err = parseValue(decoder, depth+1); err != nil {
				return nil, err
			}
		}
		value = object
	} else {
		list := []any{}
		for decoder.More() {
			item, err := parseValue(decoder, depth+1)
			if err != nil {
				return nil, err
			}
			list = append(list, item)
		}
		value = list
	}
	if _, err := decoder.Token(); err != nil {
		return nil, errAmbiguous
	}
	return value, nil
}

// protocolObject returns value as an object in which no member spells one of
// names in another case. Such a member is neither the field nor clearly
// something else, so a reader must not pick a side. Other members are allowed,
// as MCP requires.
func protocolObject(value any, names ...string) (map[string]any, bool) {
	object, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	for member := range object {
		for _, name := range names {
			if member != name && strings.EqualFold(member, name) {
				return nil, false
			}
		}
	}
	return object, true
}

// optional reads a member that may be absent but not of another type; null is
// another type.
func optional[T any](object map[string]any, name string) (value T, present, valid bool) {
	member, present := object[name]
	if !present {
		return value, false, true
	}
	value, valid = member.(T)
	return value, true, valid
}

func encode(value any) (json.RawMessage, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buffer.Bytes(), []byte("\n")), nil
}

// CheckRequest refuses a tools/call message for a hosted tool that two readers
// could understand differently: what a person approved in the client must be
// what is sent. Local tools do not go through it.
func CheckRequest(line []byte) error {
	ambiguous := &Error{"the hosted call has repeated, differently cased or too deeply nested members; nothing was sent"}
	tree, err := parse(line)
	if err != nil {
		return ambiguous
	}
	message, ok := protocolObject(tree, "jsonrpc", "id", "method", "params")
	if !ok {
		return ambiguous
	}
	params, ok := protocolObject(message["params"], "name", "arguments")
	if !ok {
		return ambiguous
	}
	if arguments, present := params["arguments"]; present && arguments != nil {
		if _, ok := protocolObject(arguments, "tool", "arguments"); !ok {
			return ambiguous
		}
	}
	return nil
}

const redacted = "[REDACTED]"

// redact replaces the credential in every string, number and member name, in
// case the service echoes a request. It fails when two member names become one.
func (c *Client) redact(value any) (any, bool) {
	switch value := value.(type) {
	case string:
		return strings.ReplaceAll(value, c.key, redacted), true
	case json.Number:
		if strings.Contains(value.String(), c.key) || sameNumber(value.String(), c.key) {
			return redacted, true
		}
	case []any:
		clean := make([]any, len(value))
		for i := range value {
			var ok bool
			if clean[i], ok = c.redact(value[i]); !ok {
				return nil, false
			}
		}
		return clean, true
	case map[string]any:
		clean := make(map[string]any, len(value))
		for name, member := range value {
			name = strings.ReplaceAll(name, c.key, redacted)
			if _, repeated := clean[name]; repeated {
				return nil, false
			}
			var ok bool
			if clean[name], ok = c.redact(member); !ok {
				return nil, false
			}
		}
		return clean, true
	}
	return value, true
}

// sameNumber reports whether a JSON number is the value of a key made only of
// digits in another spelling, such as 1.23456789e8.
func sameNumber(number, key string) bool {
	if strings.Trim(key, "0123456789") != "" {
		return false
	}
	digits, exponent, ok := decimal(strings.TrimPrefix(number, "-"))
	keyDigits, keyExponent, _ := decimal(key)
	return ok && digits == keyDigits && exponent == keyExponent
}

// decimal returns the significant digits and the power of ten of a number.
func decimal(number string) (digits string, exponent int, ok bool) {
	if at := strings.IndexAny(number, "eE"); at >= 0 {
		var err error
		if exponent, err = strconv.Atoi(number[at+1:]); err != nil {
			return "", 0, false
		}
		number = number[:at]
	}
	whole, fraction, _ := strings.Cut(number, ".")
	digits = strings.TrimLeft(whole+fraction, "0")
	exponent -= len(fraction)
	significant := strings.TrimRight(digits, "0")
	return significant, exponent + len(digits) - len(significant), true
}
