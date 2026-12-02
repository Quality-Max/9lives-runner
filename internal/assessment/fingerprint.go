package assessment

import (
	"encoding/json"
	"path/filepath"
	"strings"
)

type FindingOrigin struct {
	Path    string `json:"path"`
	Line    int    `json:"line"`
	Column  int    `json:"column"`
	EndLine int    `json:"endLine"`
}

func coordinates(loc Location) Location {
	return Location{Line: loc.Line, Column: loc.Column, Source: loc.Source}
}

func validSpan(loc Location, maxLine int) bool {
	return loc.EndLine == 0 && loc.SpanSHA256 == "" ||
		loc.EndLine >= loc.Line && loc.EndLine <= maxLine && sourceDigest.MatchString(loc.SpanSHA256)
}

// WorkspacePath normalizes path spelling without depending on a Git checkout.
// Relative paths are portable between checkouts run from the same directory.
// Files on another volume retain their absolute paths.
func WorkspacePath(path string) (string, error) {
	cwd, err := filepath.Abs(".")
	if err != nil {
		return "", err
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(filepath.VolumeName(cwd), filepath.VolumeName(absolute)) {
		return filepath.ToSlash(absolute), nil
	}
	relative, err := filepath.Rel(cwd, absolute)
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(relative), nil
}

func fingerprintFindings(report *Report, spec string) error {
	if spec == "" {
		spec = "spec"
	}
	path, err := WorkspacePath(spec)
	if err != nil {
		return diagnostic("invalid-evidence")
	}
	for i := range report.Tests {
		test := &report.Tests[i]
		test.Location = coordinates(test.Location)
		for j := range test.Assertions.Helpers {
			helper := &test.Assertions.Helpers[j]
			helper.Location = coordinates(helper.Location)
			site := coordinates(*helper.Site)
			helper.Site = &site
		}
		for j := range test.Findings {
			finding := &test.Findings[j]
			loc := finding.Location
			if finding.originLocation != nil {
				loc = *finding.originLocation
				finding.originLocation = nil
			}
			if loc.SpanSHA256 == "" {
				return diagnostic("invalid-evidence")
			}
			origin := path
			if loc.Source != "" {
				origin = filepath.ToSlash(filepath.Join(filepath.Dir(path), filepath.FromSlash(loc.Source)))
			}
			finding.Origin = FindingOrigin{Path: origin, Line: loc.Line, Column: loc.Column, EndLine: loc.EndLine}
			// The origin path and span are independent of the spec that
			// reached the code and the line and column where it now resides.
			key, _ := json.Marshal([]string{finding.Rule, finding.Code, origin, loc.SpanSHA256, finding.Requirement, finding.Outcome})
			finding.Fingerprint = digest(key)
			finding.Location = coordinates(finding.Location)
			if finding.Site != nil {
				site := coordinates(*finding.Site)
				finding.Site = &site
			}
		}
	}
	return nil
}
