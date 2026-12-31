package main

import (
	"encoding/json"

	"github.com/Quality-Max/9lives-runner/internal/browsercheck"
	"github.com/Quality-Max/9lives-runner/internal/report/inspectresult"
	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
)

// The helper returns what it observed. The engine adds what was asked for and
// what produced the document, and returns nothing that does not have the
// published shape. The CLI and the MCP tools share these documents.

func producedBy() scanresult.Tool {
	return scanresult.Tool{Name: "9l", Version: version, BrowserCheckProtocol: browsercheck.ProtocolVersion}
}

// withHeader puts the engine's members before those of a helper result, which
// must not bring its own.
func withHeader(header any, result json.RawMessage) (json.RawMessage, bool) {
	var own map[string]json.RawMessage
	if json.Unmarshal(result, &own) != nil {
		return nil, false
	}
	for _, name := range scanHeaderFields {
		if _, ok := own[name]; ok {
			return nil, false
		}
	}
	joined, err := joinObjects(header, result)
	return joined, err == nil
}

// scope states what an inspection was asked for, with the helper's defaults.
func (a inspectArguments) scope() inspectresult.PageScope {
	scope := inspectresult.PageScope{
		Viewport:             scanresult.Viewport{Width: defaultViewportWidth, Height: defaultViewportHeight},
		Forms:                a.IncludeForms == nil || *a.IncludeForms,
		AccessibilityTree:    a.IncludeAccessibilityTree == nil || *a.IncludeAccessibilityTree,
		StorageStateProvided: a.StorageStatePath != "",
	}
	if a.Viewport != nil {
		scope.Viewport = scanresult.Viewport{Width: a.Viewport.Width, Height: a.Viewport.Height}
	}
	return scope
}

// document turns the helper's page inspection into the published document.
func (a inspectArguments) document(response browsercheck.Response) (browsercheck.Response, error) {
	joined, ok := withHeader(inspectresult.PageHeader{Version: inspectresult.PageVersion, Tool: producedBy(), Scope: a.scope()}, response.Result)
	if ok {
		_, err := inspectresult.DecodePage(joined)
		ok = err == nil
	}
	return published(response, joined, ok, "the inspection result is malformed or contradicts itself")
}

// document turns the helper's screen inspection into the published document.
func (a screenArguments) document(response browsercheck.Response) (browsercheck.Response, error) {
	joined, ok := withHeader(inspectresult.ScreenHeader{Version: inspectresult.ScreenVersion, Tool: producedBy(), Scope: inspectresult.ScreenScope{Package: a.Package}}, response.Result)
	if ok {
		screen, err := inspectresult.DecodeScreen(joined)
		ok = err == nil && string(screen.Platform) == a.Platform
	}
	return published(response, joined, ok, "the inspection result is malformed or contradicts itself")
}

// scanObservation turns the helper's scan into the scan_url document. It
// reads the evidence as `9l scan` does, but judges nothing.
func scanObservation(response browsercheck.Response) (browsercheck.Response, error) {
	_, err := unambiguousJSON(response.Result)
	if err == nil {
		_, err = readScanEvidence(response.Result)
	}
	joined, ok := withHeader(struct {
		Version int             `json:"version"`
		Tool    scanresult.Tool `json:"tool"`
	}{scanresult.ObservationVersion, producedBy()}, response.Result)
	if ok && err == nil {
		_, err = scanresult.DecodeObservation(joined)
	}
	return published(response, joined, ok && err == nil, errScanEvidence.Error())
}

// published is the response with its document, or an error that quotes none of it.
func published(response browsercheck.Response, document json.RawMessage, ok bool, refusal string) (browsercheck.Response, error) {
	if !ok {
		return browsercheck.Response{}, browsercheck.CheckError{Message: refusal}
	}
	response.Result = document
	return response, nil
}
