package main

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/Quality-Max/9lives-runner/internal/acceptedbaseline"
)

// Accepted baselines are readable as MCP resources. There is no tool or
// resource that writes one: accepting a finding is a person's decision, made
// with `9l baseline`.

const baselineURI = "9lives://baselines/"

// baselineStore is the memory of the directory the server was started in,
// also with NINELIVES_MCP_UNRESTRICTED=1.
func baselineStore() (acceptedbaseline.Store, error) {
	root, err := workingRoot()
	return acceptedbaseline.NewStore(root), err
}

func (s *mcpServer) resourceError(id json.RawMessage, code int, text string) {
	s.send(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": text}})
}

func (s *mcpServer) listResources(id json.RawMessage) {
	store, err := baselineStore()
	var keys []string
	if err == nil {
		keys, err = store.Keys()
	}
	if err != nil {
		s.resourceError(id, -32603, "accepted baselines could not be listed")
		return
	}
	resources := []map[string]any{}
	for _, key := range keys {
		description := "cannot be read"
		if accepted, err := loadAccepted(store, key); err == nil {
			description = describeAccepted(accepted)
		}
		resources = append(resources, map[string]any{"uri": baselineURI + key, "name": key, "description": "Accepted scan findings: " + description, "mimeType": "application/json"})
	}
	s.result(id, map[string]any{"resources": resources})
}

func (s *mcpServer) readResource(id, raw json.RawMessage) {
	var params struct {
		URI string `json:"uri"`
	}
	if json.Unmarshal(raw, &params) != nil || params.URI == "" {
		s.resourceError(id, -32602, "Invalid params")
		return
	}
	key, ok := strings.CutPrefix(params.URI, baselineURI)
	store, err := baselineStore()
	var data []byte
	if err == nil {
		data, err = nil, acceptedbaseline.ErrMissing
		if ok {
			data, err = store.Read(key)
		}
	}
	if errors.Is(err, acceptedbaseline.ErrMissing) {
		s.resourceError(id, -32002, "Resource not found")
		return
	}
	if err == nil {
		_, err = decodeAccepted(key, data)
	}
	if err != nil {
		s.resourceError(id, -32603, err.Error())
		return
	}
	s.result(id, map[string]any{"contents": []map[string]any{{"uri": params.URI, "mimeType": "application/json", "text": string(data)}}})
}
