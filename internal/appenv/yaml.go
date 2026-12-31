package appenv

import (
	"bytes"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

const (
	maxYAMLDepth = 32
	maxYAMLNodes = 20000
)

// yamlDocument is the JSON form of one YAML file plus the line of every
// member, so a finding can name where it comes from.
type yamlDocument struct {
	value any
	lines map[string]int
	nodes int
	path  string
}

func yamlKey(parts ...string) string { return strings.Join(parts, "\x00") }

// line is the closest known line of a member.
func (d *yamlDocument) line(parts ...string) int {
	for n := len(parts); n >= 0; n-- {
		if line := d.lines[yamlKey(parts[:n]...)]; line > 0 {
			return line
		}
	}
	return 1
}

// readYAML reads the plain subset of YAML that has exactly one JSON reading.
// Anchors, aliases, merge keys, tags, duplicate or non-string keys, several
// documents and numbers with a surprising value are refused: each can make a
// reviewer and a program see different content. Parser text never leaves this
// function, because it quotes the file.
func readYAML(raw []byte, path string) (*yamlDocument, error) {
	if len(raw) > MaxRecipeBytes {
		return nil, reject("too-large", path)
	}
	if !utf8.Valid(raw) {
		return nil, reject("invalid-yaml", path)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	var node, second yaml.Node
	if err := decoder.Decode(&node); err != nil || node.Kind != yaml.DocumentNode || len(node.Content) != 1 {
		return nil, reject("invalid-yaml", path)
	}
	if err := decoder.Decode(&second); err != io.EOF {
		return nil, reject("yaml-unsupported", path)
	}
	d := &yamlDocument{lines: map[string]int{}, path: path}
	var err error
	d.value, err = d.convert(node.Content[0], "", 0)
	return d, err
}

func (d *yamlDocument) convert(node *yaml.Node, key string, depth int) (any, error) {
	refuse := func() (any, error) {
		return nil, reject("yaml-unsupported", d.path+":"+strconv.Itoa(node.Line))
	}
	if d.nodes++; d.nodes > maxYAMLNodes || depth > maxYAMLDepth {
		return nil, reject("too-large", d.path)
	}
	if node.Kind == yaml.AliasNode || node.Anchor != "" || node.Style&yaml.TaggedStyle != 0 {
		return refuse()
	}
	d.lines[key] = max(d.lines[key], node.Line)
	child := func(name string) string {
		if key == "" {
			return name
		}
		return yamlKey(key, name)
	}
	switch node.Kind {
	case yaml.MappingNode:
		object := map[string]any{}
		for i := 0; i+1 < len(node.Content); i += 2 {
			name, value := node.Content[i], node.Content[i+1]
			if name.Kind != yaml.ScalarNode || name.Anchor != "" || name.Style&yaml.TaggedStyle != 0 || name.ShortTag() != "!!str" {
				node = name
				return refuse()
			}
			if _, ok := object[name.Value]; ok {
				node = name
				return refuse()
			}
			item, err := d.convert(value, child(name.Value), depth+1)
			if err != nil {
				return nil, err
			}
			object[name.Value] = item
			d.lines[child(name.Value)] = name.Line
		}
		return object, nil
	case yaml.SequenceNode:
		items := []any{}
		for i, value := range node.Content {
			item, err := d.convert(value, child(strconv.Itoa(i)), depth+1)
			if err != nil {
				return nil, err
			}
			items = append(items, item)
		}
		return items, nil
	case yaml.ScalarNode:
		switch node.ShortTag() {
		case "!!str", "!!timestamp":
			return node.Value, nil
		case "!!null":
			return nil, nil
		case "!!bool":
			if node.Value == "true" || node.Value == "false" {
				return node.Value == "true", nil
			}
		case "!!int", "!!float":
			// Octal, hexadecimal, "1_000", "1.10" and exponents print as
			// something other than what the file shows.
			number, err := strconv.ParseFloat(node.Value, 64)
			if err == nil && !math.IsInf(number, 0) && !math.IsNaN(number) && strconv.FormatFloat(number, 'f', -1, 64) == node.Value {
				return number, nil
			}
		}
	}
	return refuse()
}
