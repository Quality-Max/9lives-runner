package assessment

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

var newHunkRange = regexp.MustCompile(`^@@ -[0-9]+(?:,[0-9]+)? \+([0-9]+)(?:,([0-9]+))? @@(?: |$)`)

const assessmentGitOutputLimit = 32 << 20

type lineRange struct{ first, last int }

// ChangedOrigins reads new-side Git ranges relative to a commit, including
// staged and unstaged edits and unignored new files. Paths outside the
// worktree or absent from Git's inventory cannot be scoped reliably.
func ChangedOrigins(ctx context.Context, ref string, origins []string) (func(FindingOrigin) bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rawRoot, err := assessmentGit(ctx, "", "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, errors.New("--since requires a readable Git worktree")
	}
	root, err := filepath.EvalSymlinks(strings.TrimSuffix(string(rawRoot), "\n"))
	if err != nil {
		return nil, errors.New("--since cannot resolve the Git worktree")
	}
	commit, err := assessmentGit(ctx, root, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return nil, errors.New("--since could not resolve the Git ref to a commit")
	}
	paths := map[string]string{}
	wanted := map[string]bool{}
	for _, origin := range origins {
		absolute, err := filepath.Abs(filepath.FromSlash(origin))
		if err != nil {
			return nil, errors.New("--since cannot resolve a finding origin")
		}
		absolute, err = filepath.EvalSymlinks(absolute)
		if err != nil {
			return nil, errors.New("--since cannot resolve a finding origin")
		}
		relative, err := filepath.Rel(root, absolute)
		if err != nil || !sourceWithinRoot(root, absolute) {
			return nil, errors.New("--since requires finding origins inside the Git worktree")
		}
		path := filepath.ToSlash(relative)
		paths[origin] = path
		if wanted[path] {
			continue
		}
		if err := checkGitSourceLines(absolute); err != nil {
			return nil, err
		}
		wanted[path] = true
	}

	known := map[string]bool{}
	untracked := map[string]bool{}
	for _, inventory := range []struct {
		args    []string
		to      map[string]bool
		tracked bool
	}{
		{[]string{"ls-files", "-v", "-z", "--cached"}, known, true},
		{[]string{"ls-files", "-z", "--others", "--exclude-standard"}, untracked, false},
	} {
		raw, err := assessmentGit(ctx, root, inventory.args...)
		if err != nil {
			return nil, errors.New("--since could not read the Git file inventory")
		}
		for name := range strings.SplitSeq(string(raw), "\x00") {
			if len(name) == 0 {
				continue
			}
			if inventory.tracked {
				tag, path, ok := strings.Cut(name, " ")
				if len(tag) != 1 || !ok {
					return nil, errors.New("--since received an unrecognized Git file inventory")
				}
				if wanted[path] && tag != "H" {
					return nil, errors.New("--since requires tracked finding origins without Git index exclusions or conflicts")
				}
				name = path
			}
			if wanted[name] {
				inventory.to[name] = true
			}
		}
	}
	for path := range wanted {
		if !known[path] && !untracked[path] {
			return nil, errors.New("--since cannot scope a finding in an ignored or unlisted file")
		}
	}
	ranges, err := trackedChangedRanges(ctx, root, strings.TrimSuffix(string(commit), "\n"), known)
	if err != nil {
		return nil, err
	}
	return func(origin FindingOrigin) bool {
		path := paths[origin.Path]
		_, found := slices.BinarySearchFunc(ranges[path], origin, func(r lineRange, o FindingOrigin) int {
			switch {
			case r.last < o.Line:
				return -1
			case r.first > o.EndLine:
				return 1
			default:
				return 0
			}
		})
		return untracked[path] || found
	}, nil
}

func trackedChangedRanges(ctx context.Context, root, commit string, tracked map[string]bool) (map[string][]lineRange, error) {
	paths := make([]string, 0, len(tracked))
	for path := range tracked {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	ranges := map[string][]lineRange{}
	budget := assessmentGitOutputLimit
	for len(paths) > 0 {
		// Each byte can expand to at most two characters when Go quotes Windows
		// arguments. Leave room for the fixed arguments and executable path.
		size, end := len(paths[0])+3, 1
		for end < len(paths) && size+len(paths[end])+3 <= 8<<10 {
			size += len(paths[end]) + 3
			end++
		}
		args := []string{"--literal-pathspecs", "-c", "core.fsmonitor=false", "diff",
			"--no-ext-diff", "--no-textconv", "--no-color", "--no-renames",
			"--no-relative", "--text", "--unified=0", "--inter-hunk-context=0", "--src-prefix=a/", "--dst-prefix=b/",
			"--output-indicator-new=+", "--output-indicator-old=-", "--output-indicator-context= ", commit, "--"}
		patch, err := assessmentGit(ctx, root, append(args, paths[:end]...)...)
		if err != nil || len(patch) > budget {
			return nil, errors.New("--since could not read the Git diff")
		}
		budget -= len(patch)
		batch, err := changedLineRanges(patch, tracked)
		if err != nil {
			return nil, err
		}
		for path, changes := range batch {
			ranges[path] = changes
		}
		paths = paths[end:]
	}
	return ranges, nil
}

// Git counts LF-delimited lines. The analyzer also recognizes JavaScript's
// other line separators, so those sources cannot be scoped by Git coordinates.
func checkGitSourceLines(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return errors.New("--since cannot read a finding origin")
	}
	defer file.Close()
	source, err := io.ReadAll(io.LimitReader(file, MaxSource+1))
	if err != nil || len(source) > MaxSource {
		return errors.New("--since cannot read a finding origin within the source limit")
	}
	if bytes.ContainsAny(bytes.ReplaceAll(source, []byte("\r\n"), []byte("\n")), "\r\u2028\u2029") {
		return errors.New("--since requires LF or CRLF line endings in finding origins")
	}
	return nil
}

func changedLineRanges(patch []byte, wanted map[string]bool) (map[string][]lineRange, error) {
	ranges := map[string][]lineRange{}
	path := ""
	header := false
	badPatch := errors.New("--since received an unrecognized Git diff")
	for raw := range bytes.SplitSeq(patch, []byte{'\n'}) {
		switch {
		case bytes.HasPrefix(raw, []byte("diff --git ")):
			header, path = true, ""
		case header && bytes.HasPrefix(raw, []byte("+++ ")):
			header = false
			name := strings.TrimSuffix(string(raw[4:]), "\t")
			if name == "/dev/null" {
				continue
			}
			if strings.HasPrefix(name, "\"") {
				var err error
				if name, err = strconv.Unquote(name); err != nil {
					return nil, badPatch
				}
			}
			name, hasPrefix := strings.CutPrefix(name, "b/")
			if !hasPrefix {
				return nil, badPatch
			}
			if wanted[name] {
				path = name
			}
		case path != "" && bytes.HasPrefix(raw, []byte("@@")):
			match := newHunkRange.FindSubmatch(raw)
			if match == nil {
				return nil, badPatch
			}
			start, startErr := strconv.Atoi(string(match[1]))
			count := 1
			var countErr error
			if len(match[2]) != 0 {
				count, countErr = strconv.Atoi(string(match[2]))
			}
			if startErr != nil || countErr != nil || (count > 0 && (start < 1 || start+count-1 < start)) {
				return nil, badPatch
			}
			if count > 0 {
				ranges[path] = append(ranges[path], lineRange{start, start + count - 1})
			}
		}
	}
	return ranges, nil
}

func assessmentGit(parent context.Context, root string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	output := &boundedOutput{limit: assessmentGitOutputLimit, cancel: cancel}
	cmd.Stdout = output
	if err := runner.RunOwnedCommand(ctx, cmd); err != nil || output.overflow || ctx.Err() != nil {
		return nil, errors.New("Git command failed or exceeded its output limit")
	}
	return output.Bytes(), nil
}
