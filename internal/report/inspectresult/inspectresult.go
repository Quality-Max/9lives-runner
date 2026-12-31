// Package inspectresult is the contract of an inspection: the JSON documents
// `9l inspect --format json` and the inspect_page and inspect_screen MCP tools
// return for a page and for a device screen. It states their shape and refuses
// a document that does not have it or that contradicts itself.
package inspectresult

import (
	"errors"
	"slices"

	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
	"github.com/Quality-Max/9lives-runner/internal/strictjson"
)

const (
	// PageVersion is the version of the page inspection document.
	PageVersion = 1
	// ScreenVersion is the version of the screen inspection document.
	ScreenVersion = 1
)

// PageHeader is what the engine adds to the helper's page inspection.
type PageHeader struct {
	Version int             `json:"version"`
	Tool    scanresult.Tool `json:"tool"`
	Scope   PageScope       `json:"scope"`
}

// PageScope is what the caller asked for, with the defaults filled in.
type PageScope struct {
	Viewport          scanresult.Viewport `json:"viewport"`
	Forms             bool                `json:"forms"`
	AccessibilityTree bool                `json:"accessibilityTree"`
	// StorageStateProvided says a storage state was given, not that the page accepted it.
	StorageStateProvided bool `json:"storageStateProvided"`
}

// Page is one page inspection.
type Page struct {
	PageHeader
	// URL is the inspected page without credentials, query or fragment. It is
	// the page the address led to.
	URL      string   `json:"url"`
	Title    string   `json:"title"`
	Coverage Coverage `json:"coverage"`
	// Testability counts the listed controls by how durable their handle is.
	Testability PageTestability `json:"testability"`
	Headings    []Heading       `json:"headings"`
	Interactive []Control       `json:"interactive"`
	Forms       []Form          `json:"forms"`
	// AccessibilityTree is absent when it was not requested or not readable.
	AccessibilityTree *[]TreeNode `json:"accessibilityTree,omitempty"`
	Diagnostics       Diagnostics `json:"diagnostics"`
	Warnings          []string    `json:"warnings,omitempty"`
	SelectorGuidance  []string    `json:"selectorGuidance"`
}

// Coverage says what became of each part of a page inspection.
type Coverage struct {
	// Complete is false when a requested part is incomplete.
	Complete bool `json:"complete"`
	// DOMSettled says the number of elements stopped changing before the
	// page was read. Otherwise it was read while it still changed.
	DOMSettled bool   `json:"domSettled"`
	Parts      []Part `json:"parts"`
}

// PartName names one part of a page inspection.
type PartName string

// PartNames lists every part. A document accounts for each once, in this order.
var PartNames = []PartName{"headings", "controls", "forms", "accessibility_tree"}

type Part struct {
	Part   PartName               `json:"part"`
	Status scanresult.CheckStatus `json:"status"`
	// Reason says why the part is incomplete.
	Reason string `json:"reason,omitempty"`
	// Total and Examined count a bounded list on the page and in the document.
	Total    *int `json:"total,omitempty"`
	Examined *int `json:"examined,omitempty"`
}

// Stability says how durable a page control's locator is.
type Stability string

// Stabilities lists every value, the most durable first.
var Stabilities = []Stability{"stable", "acceptable", "fragile", "none"}

type PageTestability struct {
	Controls   int `json:"controls"`
	Stable     int `json:"stable"`
	Acceptable int `json:"acceptable"`
	Fragile    int `json:"fragile"`
	None       int `json:"none"`
	// Score is the share of stable controls in percent, 100 without controls.
	Score int    `json:"score"`
	Note  string `json:"note,omitempty"`
}

type Heading struct {
	Level int    `json:"level"`
	Text  string `json:"text"`
}

type Control struct {
	Tag  string `json:"tag"`
	Role string `json:"role"`
	// Name is what the control was found by, which NameSource explains.
	// AccessibleName is what assistive technology announces; it can be empty.
	Name           string    `json:"name"`
	NameSource     string    `json:"nameSource,omitempty"`
	AccessibleName string    `json:"accessibleName"`
	Stability      Stability `json:"stability"`
	Href           string    `json:"href,omitempty"`
	Type           string    `json:"type,omitempty"`
	Selector       string    `json:"selector"`
	// RecommendedLocator is a Playwright expression.
	RecommendedLocator string `json:"recommendedLocator,omitempty"`
	LocatorNote        string `json:"locatorNote,omitempty"`
	// TestID is null for a control without one.
	TestID *string `json:"testId"`
	Text   string  `json:"text"`
}

type Form struct {
	Index  int     `json:"index"`
	Action string  `json:"action"`
	Method string  `json:"method"`
	Fields []Field `json:"fields"`
}

type Field struct {
	Tag         string `json:"tag"`
	Name        string `json:"name,omitempty"`
	Type        string `json:"type,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
	Selector    string `json:"selector"`
}

// TreeNode is one node of the browser's accessibility tree, in document order.
type TreeNode struct {
	Role       string `json:"role"`
	Name       string `json:"name"`
	NameSource string `json:"nameSource,omitempty"`
	// Unnamed marks a control that needs a name and has none.
	Unnamed  bool   `json:"unnamed,omitempty"`
	Depth    int    `json:"depth"`
	Tag      string `json:"tag,omitempty"`
	Level    *int   `json:"level,omitempty"`
	Checked  string `json:"checked,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
	Expanded *bool  `json:"expanded,omitempty"`
}

type Diagnostics struct {
	DOMNodeCount int    `json:"domNodeCount"`
	ReadyState   string `json:"readyState"`
}

// ScreenHeader is what the engine adds to the helper's screen inspection.
type ScreenHeader struct {
	Version int             `json:"version"`
	Tool    scanresult.Tool `json:"tool"`
	Scope   ScreenScope     `json:"scope"`
}

// ScreenScope is what the caller asked for. It names no device.
type ScreenScope struct {
	// Package restricts an Android inspection to one package's controls.
	Package string `json:"package,omitempty"`
}

// Platform is the kind of device a screen was read from.
type Platform string

const (
	Android Platform = "android"
	IOS     Platform = "ios"
)

// Screen is one device screen inspection.
type Screen struct {
	ScreenHeader
	Platform Platform `json:"platform"`
	// Apps are the Android packages, or the iOS application's name, on the screen.
	Apps []string `json:"apps"`
	// NodeCount is the size of an Android window, ElementCount of an iOS screen.
	NodeCount    *int            `json:"nodeCount,omitempty"`
	ElementCount *int            `json:"elementCount,omitempty"`
	Controls     []ScreenControl `json:"controls"`
	// Truncated counts the controls beyond the listed ones.
	Truncated   int               `json:"truncated,omitempty"`
	Testability ScreenTestability `json:"testability"`
	// TestIDs counts the elements that carry each test ID, also those that are
	// no controls. TestIDsTruncated says there were more than are kept.
	TestIDs          map[string]int `json:"testIds"`
	TestIDsTruncated bool           `json:"testIdsTruncated,omitempty"`
	Warnings         []string       `json:"warnings"`
}

// ScreenStability says which handle a 9lives driver has for a screen control.
type ScreenStability string

// ScreenStabilities lists every value, the best handle first.
var ScreenStabilities = []ScreenStability{"stable", "repeated", "copy", "none"}

type ScreenControl struct {
	ClassName string          `json:"className"`
	Label     string          `json:"label"`
	Bounds    string          `json:"bounds"`
	Stability ScreenStability `json:"stability"`
	Locator   string          `json:"locator,omitempty"`
	Note      string          `json:"note,omitempty"`
	// Package and ResourceID are of an Android control, Identifier of an iOS one.
	Package    string `json:"package,omitempty"`
	ResourceID string `json:"resourceId,omitempty"`
	Identifier string `json:"identifier,omitempty"`
}

type ScreenTestability struct {
	Controls int `json:"controls"`
	Stable   int `json:"stable"`
	Repeated int `json:"repeated"`
	Copy     int `json:"copy"`
	None     int `json:"none"`
	// Score is the share of stable controls in percent, 100 without controls.
	Score int    `json:"score"`
	Note  string `json:"note,omitempty"`
}

var errDocument = errors.New("the inspection result is malformed or contradicts itself")

// DecodePage reads a page inspection and refuses one of another version, with
// an unknown or missing member, or whose counts disagree.
func DecodePage(data []byte) (Page, error) {
	var page Page
	if strictjson.Exact(data, &page) != nil || !page.valid() {
		return Page{}, errDocument
	}
	return page, nil
}

// DecodeScreen reads a screen inspection and refuses one like DecodePage does.
func DecodeScreen(data []byte) (Screen, error) {
	var screen Screen
	if strictjson.Exact(data, &screen) != nil || !screen.valid() {
		return Screen{}, errDocument
	}
	return screen, nil
}

func (p Page) valid() bool {
	if p.Version != PageVersion || p.Tool.Name == "" || p.Tool.Version == "" || p.URL == "" ||
		p.Headings == nil || p.Interactive == nil || p.Forms == nil || p.SelectorGuidance == nil {
		return false
	}
	for _, form := range p.Forms {
		if form.Fields == nil {
			return false
		}
	}
	counts := map[Stability]int{}
	for _, control := range p.Interactive {
		if !slices.Contains(Stabilities, control.Stability) {
			return false
		}
		counts[control.Stability]++
	}
	t := p.Testability
	if t.Controls != len(p.Interactive) || t.Stable != counts["stable"] || t.Acceptable != counts["acceptable"] ||
		t.Fragile != counts["fragile"] || t.None != counts["none"] || !share(t.Score) {
		return false
	}
	return p.covered()
}

// covered reports whether the coverage accounts for every part and agrees
// with what was requested and what the document lists.
func (p Page) covered() bool {
	if len(p.Coverage.Parts) != len(PartNames) {
		return false
	}
	complete := true
	for index, part := range p.Coverage.Parts {
		if part.Part != PartNames[index] || (part.Status == scanresult.Unfinished) != (part.Reason != "") {
			return false
		}
		requested, listed := true, -1 // -1 is a list without a bound
		switch part.Part {
		case "controls":
			listed = len(p.Interactive)
		case "forms":
			requested = p.Scope.Forms
			if !requested && len(p.Forms) > 0 {
				return false
			}
		case "accessibility_tree":
			requested = p.Scope.AccessibilityTree
			if (p.AccessibilityTree != nil) != (part.Status == scanresult.Completed) {
				return false
			}
			if p.AccessibilityTree != nil {
				listed = len(*p.AccessibilityTree)
			}
		}
		switch part.Status {
		case scanresult.Completed:
		case scanresult.Unfinished:
			complete = false
		case scanresult.NotRun:
		default:
			return false
		}
		if requested == (part.Status == scanresult.NotRun) || (part.Total != nil) != (listed >= 0) || (part.Examined != nil) != (listed >= 0) {
			return false
		}
		if listed >= 0 && (*part.Examined != listed || *part.Total < listed) {
			return false
		}
	}
	return complete == p.Coverage.Complete
}

func (s Screen) valid() bool {
	if s.Version != ScreenVersion || s.Tool.Name == "" || s.Tool.Version == "" ||
		s.Apps == nil || s.Controls == nil || s.TestIDs == nil || s.Warnings == nil || s.Truncated < 0 {
		return false
	}
	switch s.Platform {
	case Android:
		if s.NodeCount == nil || s.ElementCount != nil {
			return false
		}
	case IOS:
		if s.ElementCount == nil || s.NodeCount != nil || s.Scope.Package != "" {
			return false
		}
	default:
		return false
	}
	counts := map[ScreenStability]int{}
	for _, control := range s.Controls {
		if !slices.Contains(ScreenStabilities, control.Stability) ||
			(s.Platform == Android && control.Identifier != "") || (s.Platform == IOS && control.Package+control.ResourceID != "") {
			return false
		}
		counts[control.Stability]++
	}
	for _, count := range s.TestIDs {
		if count < 1 {
			return false
		}
	}
	t := s.Testability
	return t.Controls == t.Stable+t.Repeated+t.Copy+t.None && t.Controls == len(s.Controls)+s.Truncated && share(t.Score) &&
		t.Stable >= counts["stable"] && t.Repeated >= counts["repeated"] && t.Copy >= counts["copy"] && t.None >= counts["none"]
}

func share(score int) bool { return score >= 0 && score <= 100 }
