package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/Quality-Max/9lives-runner/internal/healing"
	"github.com/Quality-Max/9lives-runner/internal/reclaim"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

//go:embed heal-target.cjs
var healTargetPreload []byte

type nativeTargetObservation struct {
	Version                         int
	RunID, JobID, AttemptID, Method string
	Line, Column                    int
	Target                          healing.ObservedTarget
	Geometry                        []float64
}

func prepareTargetReview(ctx context.Context, job *runner.Job, action healing.ActionLocation, visual bool, passEnv []string) *reclaim.Scratch {
	// The pinned hook is qualified for normal, in-process pointer clicks.
	// Preserve explicit caller Node options without injecting our own.
	if (action.Method != "click" && action.Method != "dblclick") ||
		slices.ContainsFunc(passEnv, func(name string) bool { return strings.EqualFold(name, "NODE_OPTIONS") }) {
		return nil
	}
	scratch, err := reclaim.New(ctx, reclaim.Evidence)
	if err != nil {
		return nil
	}
	preload := filepath.Join(scratch.Path, "capture.cjs")
	if err := os.WriteFile(preload, healTargetPreload, 0o600); err != nil {
		scratch.Close()
		return nil
	}
	config, _ := json.Marshal(struct {
		Spec      string                 `json:"spec"`
		Directory string                 `json:"directory"`
		Action    healing.ActionLocation `json:"action"`
		Visual    bool                   `json:"visual"`
	}{job.Spec, scratch.Path, action, visual})
	// NODE_OPTIONS only recognizes double quoting and backslash escaping.
	quoted := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(preload)
	if job.Env == nil {
		job.Env = make(map[string]string)
	}
	job.Env["NODE_OPTIONS"] = `--require="` + quoted + `"`
	job.Env["NINELIVES_HEAL_REVIEW"] = string(config)
	return scratch
}

func targetReview(scratch *reclaim.Scratch, receipt *runner.Receipt, action healing.ActionLocation, visual bool) *healing.TargetReview {
	review := &healing.TargetReview{Version: 1, Action: action, OriginalTarget: "unknown", Status: "unavailable"}
	if receipt == nil {
		return review
	}
	review.RunID, review.JobID, review.AttemptID, review.Receipt = receipt.RunID, receipt.JobID, receipt.AttemptID, receipt.ReceiptPath
	if scratch == nil || !receipt.Validated || !receipt.Executed || receipt.ReceiptPath == "" ||
		(receipt.Status != runner.StatusPassed && receipt.Status != runner.StatusFailed) {
		return review
	}
	observation := readTargetObservation(scratch.Path, *receipt, action)
	if observation == nil {
		return review
	}
	review.Status, review.Target = "observed", &observation.Target
	review.ObservedLine, review.ObservedColumn = observation.Line, observation.Column
	dir := filepath.Dir(receipt.ReceiptPath)
	if visual {
		review.VisualTrace = saveActionVisual(dir, observation.Geometry)
	}
	raw, err := json.MarshalIndent(review, "", "  ")
	if err == nil {
		review.Artifact = writeReviewArtifact(dir, "target-review.json", raw)
	}
	return review
}

func readTargetObservation(dir string, receipt runner.Receipt, action healing.ActionLocation) *nativeTargetObservation {
	if _, err := os.Lstat(filepath.Join(dir, "ambiguous")); !os.IsNotExist(err) {
		return nil
	}
	path := filepath.Join(dir, "observed.json")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, 4097))
	var observed nativeTargetObservation
	if err != nil || len(raw) > 4096 || json.Unmarshal(raw, &observed) != nil ||
		observed.Version != 1 || observed.RunID != receipt.RunID || observed.JobID != receipt.JobID ||
		observed.AttemptID != receipt.AttemptID || observed.Method != action.Method ||
		observed.Line < action.StartLine || observed.Line > action.EndLine || observed.Column < 1 ||
		(observed.Line == action.StartLine && observed.Column < action.StartColumn) ||
		(observed.Line == action.EndLine && observed.Column > action.EndColumn) ||
		!targetVocabulary.MatchString(observed.Target.Tag) {
		return nil
	}
	target := &observed.Target
	if !targetVocabulary.MatchString(target.Role) {
		target.Role = ""
	}
	target.Name = targetText(target.Name)
	target.Key = cleanTargetKey(target.Key)
	target.ContextStatus = "unavailable"
	if region := target.Context; region != nil {
		switch region.Kind {
		case "row", "form", "dialog", "alertdialog":
			region.Key, region.Name = cleanTargetKey(region.Key), targetText(region.Name)
			if region.Key != nil || region.Name != "" {
				target.ContextStatus = "observed"
			}
		default:
			target.Context = nil
		}
	}
	return &observed
}

var targetVocabulary = regexp.MustCompile(`^[a-z][a-z0-9-]{0,47}$`)
var targetKeyVocabulary = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9._:-]{0,79}$`)

func cleanTargetKey(key *healing.TargetKey) *healing.TargetKey {
	if key == nil || (key.Attribute != "id" && key.Attribute != "data-testid") ||
		(key.Scope != "main_document" && key.Scope != "local_root") ||
		!targetKeyVocabulary.MatchString(key.Value) || targetText(key.Value) != key.Value {
		return nil
	}
	return key
}

func targetText(value string) string {
	value = strings.TrimSpace(runner.RedactText(runner.StripTerminalEscapes(value)))
	if len(value) > 240 || strings.ContainsFunc(value, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
		return ""
	}
	return value
}

// saveActionVisual renders only the pre-input box and point into a local
// schematic. All page pixels, DOM, text, URLs and request data are masked by
// construction. The SVG is generated exclusively from bounded numeric values.
func saveActionVisual(dir string, geometry []float64) string {
	if len(geometry) != 6 {
		return ""
	}
	for _, value := range geometry {
		if !(value >= -100000 && value <= 100000) {
			return ""
		}
	}
	x, y, w, h, px, py := geometry[0], geometry[1], geometry[2], geometry[3], geometry[4], geometry[5]
	if w < 0.001 || h < 0.001 || px < x || py < y || px > x+w || py > y+h {
		return ""
	}
	scale := math.Min(288/w, 144/h)
	width, height := w*scale, h*scale
	left, top := (320-width)/2, (176-height)/2
	svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="320" height="176" viewBox="0 0 320 176" role="img"><title>Masked pre-input target box and pointer position</title><rect width="320" height="176" fill="#242424"/><rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" fill="none" stroke="#90d5ff"/><circle cx="%.2f" cy="%.2f" r="4" fill="#ffbf47"/></svg>`+"\n", left, top, width, height, left+(px-x)*scale, top+(py-y)*scale)
	return writeReviewArtifact(dir, "target-action.svg", []byte(svg))
}

func writeReviewArtifact(dir, name string, data []byte) string {
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return ""
	}
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(f.Name())
		return ""
	}
	return f.Name()
}

func printTargetReview(out io.Writer, review *healing.TargetReview) {
	if review == nil {
		return
	}
	fmt.Fprintln(out, "original locator: source intent (see diff); original target:", review.OriginalTarget)
	fmt.Fprintf(out, "candidate target: %s (%s at line %d, run %s, attempt %s)\n", review.Status, review.Action.Method, review.Action.StartLine, review.RunID, review.AttemptID)
	if target := review.Target; target != nil {
		fmt.Fprintf(out, "  input call at %d:%d\n", review.ObservedLine, review.ObservedColumn)
		fmt.Fprintf(out, "  resolved <%s>; role: %q; name: %q", target.Tag, target.Role, target.Name)
		if target.SemanticAncestor {
			fmt.Fprint(out, " (role/name from containing control)")
		}
		fmt.Fprintln(out)
		if target.Key != nil {
			fmt.Fprintf(out, "  resolved element %s=%q (%s)\n", target.Key.Attribute, target.Key.Value, target.Key.Scope)
		}
		fmt.Fprint(out, "  context: ", target.ContextStatus)
		if target.Context != nil {
			fmt.Fprintf(out, " (%s)", target.Context.Kind)
			if target.Context.Key != nil {
				fmt.Fprintf(out, " %s=%q", target.Context.Key.Attribute, target.Context.Key.Value)
			}
			if target.Context.Name != "" {
				fmt.Fprintf(out, " %q", target.Context.Name)
			}
		}
		fmt.Fprintln(out)
	}
	if review.Artifact != "" {
		fmt.Fprintf(out, "  target evidence: %q\n", review.Artifact)
	}
	if review.VisualTrace != "" {
		fmt.Fprintf(out, "  local masked action trace: %q\n", review.VisualTrace)
	}
}
