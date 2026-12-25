package main

import (
	"encoding/json"
	"strings"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

// Only expose the server's own completed calls. Never interpret a run ID
// as a path or reopen project-controlled reports or attachments.
const recentRuns = 8

type failureIndex struct {
	Version      int            `json:"version"`
	RunID        string         `json:"runId"`
	Status       string         `json:"status"`
	FailureCount int            `json:"failureCount"`
	Truncated    bool           `json:"truncated"`
	Failures     []failureEntry `json:"failures"`
}

type failureEntry struct {
	ID       int    `json:"id"`
	Class    string `json:"class,omitempty"`
	Title    string `json:"title,omitempty"`
	Location string `json:"location,omitempty"`
	detail   any
}

func (s *mcpServer) rememberFailures(r mcpRunResult) {
	if r.RunID == "" {
		return
	}
	index := failureIndex{Version: MCPToolResultVersion, RunID: r.RunID, Status: r.Status, FailureCount: r.FailureCount, Failures: []failureEntry{}}
	if r.mcpTargetResult != nil && r.FailureSummary != nil {
		index.Truncated = r.FailureSummary.TestsTruncated
		for i, t := range r.FailureSummary.Tests {
			index.Failures = append(index.Failures, failureEntry{ID: i + 1, Class: t.Class, Title: t.Test, detail: t})
		}
	} else {
		for i, f := range r.Failures {
			if i >= runner.MaxReportedFailures {
				index.Truncated = true
				break
			}
			f.Title = strings.Clone(boundedTo(f.Title, 512))
			f.Location = strings.Clone(boundedTo(f.Location, 512))
			f.TestID = ""
			f.Attachments = nil
			index.Failures = append(index.Failures, failureEntry{ID: i + 1, Class: f.Class, Title: f.Title, Location: f.Location, detail: f})
		}
	}
	index.Truncated = index.Truncated || r.FailureCount > len(index.Failures)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recent[s.nextRun] = index
	s.nextRun = (s.nextRun + 1) % recentRuns
}

func (s *mcpServer) lookupFailure(name string, raw json.RawMessage) (any, error) {
	var args struct {
		RunID string          `json:"runId"`
		ID    json.RawMessage `json:"id"`
	}
	if err := decodeArguments(name, raw, &args); err != nil {
		return nil, err
	}
	var id int
	if args.RunID == "" || (name == "list_failures" && args.ID != nil) || (name == "get_failure" && (json.Unmarshal(args.ID, &id) != nil || id < 1)) {
		return nil, toolError{"invalid arguments for " + name}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, index := range s.recent {
		if index.RunID != args.RunID {
			continue
		}
		if name == "list_failures" {
			return index, nil
		}
		if id > len(index.Failures) {
			return nil, toolError{"unknown failure id for this run"}
		}
		return map[string]any{"version": MCPToolResultVersion, "runId": index.RunID, "status": index.Status, "id": id, "failure": index.Failures[id-1].detail}, nil
	}
	return nil, toolError{"runId unavailable in this session"}
}
