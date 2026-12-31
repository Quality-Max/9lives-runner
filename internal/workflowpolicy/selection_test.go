package workflowpolicy

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const requireBrowser = "NINELIVES_REQUIRE_BROWSER"

// Tests that main already left unselected when this check was added. They run
// only where the workspace happens to be installed. Do not add to this list;
// remove a name once a step selects it.
var knownUnselected = []string{
	"./cmd/9l TestDiagnoseRealFailuresKeepTheirResult",
	"./cmd/9l TestDoctorAndroidExitCodesFollowMissingPrerequisites",
	"./cmd/9l TestGroupConfigAcceptsRepeatedTests",
	"./cmd/9l TestGroupConfigIsIncompleteWhenTestsOfAFailedSpecNeverRan",
	"./cmd/9l TestGroupConfigKeepsConfigsAndProjectsApart",
	"./cmd/9l TestGroupConfigListsUnselectedChangedSpecs",
	"./cmd/9l TestGroupConfigNeverPassesASpecWithoutAnOutcome",
	"./cmd/9l TestGroupConfigRunsGlobalSetupOnceAndNamesEverySpec",
	"./cmd/9l TestGroupConfigTimeoutBoundsTheWholeGroup",
	"./cmd/9l TestGroupedFailureHeadingsNameTheirSpec",
	"./cmd/9l TestHealJevGroundsThenVerifiesInIsolation",
	"./cmd/9l TestIsolationCheckPairsRealPlaywrightOutcomes",
	"./cmd/9l TestRunSDKGoalWithJevKeepsIndependentAssertions",
}

var (
	goTestRun = regexp.MustCompile(`(?m)^\s*(?:run:\s*)?go test ([^\n]*)-run '([^']+)'`)
	exactList = regexp.MustCompile(`^\^\(?(Test\w+(?:\|Test\w+)*)\)?\$$`)
	goPackage = regexp.MustCompile(`\./\S+`)
)

// packageTests maps each test in a package to whether it needs a browser: it,
// or a function of the package it uses, reads NINELIVES_REQUIRE_BROWSER.
func packageTests(sources map[string]string) (map[string]bool, error) {
	uses := map[string][]string{}
	needs := map[string]bool{}
	for name, source := range sources {
		file, err := parser.ParseFile(token.NewFileSet(), name, source, 0)
		if err != nil {
			return nil, err
		}
		for _, declaration := range file.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || function.Recv != nil || function.Body == nil {
				continue
			}
			name := function.Name.Name
			uses[name] = nil
			ast.Inspect(function.Body, func(node ast.Node) bool {
				switch node := node.(type) {
				case *ast.Ident:
					uses[name] = append(uses[name], node.Name)
				case *ast.BasicLit:
					if node.Value == `"`+requireBrowser+`"` {
						needs[name] = true
					}
				}
				return true
			})
		}
	}
	for changed := true; changed; {
		changed = false
		for name, used := range uses {
			if !needs[name] && slices.ContainsFunc(used, func(other string) bool { return needs[other] }) {
				needs[name], changed = true, true
			}
		}
	}
	tests := map[string]bool{}
	for name := range uses {
		if strings.HasPrefix(name, "Test") && name != "TestMain" {
			tests[name] = needs[name]
		}
	}
	return tests, nil
}

// selectionProblems reports selected tests that do not exist, which go test
// accepts silently, and browser tests that no step runs with a browser.
func selectionProblems(texts map[string]string, packages map[string]map[string]bool) ([]string, error) {
	var found []string
	covered := map[string]bool{}
	for file, text := range texts {
		var parsed workflow
		if err := yaml.Unmarshal([]byte(text), &parsed); err != nil {
			return nil, err
		}
		for _, job := range parsed.Jobs {
			for _, step := range job.Steps {
				for _, command := range goTestRun.FindAllStringSubmatch(step.Run, -1) {
					list := exactList.FindStringSubmatch(command[2])
					if list == nil {
						continue // A pattern, not a list of names.
					}
					selected := goPackage.FindAllString(command[1], -1)
					for _, test := range strings.Split(list[1], "|") {
						exists := false
						for _, name := range selected {
							if _, ok := packages[name][test]; ok {
								exists = true
								if step.Env[requireBrowser] == "1" {
									covered[name+" "+test] = true
								}
							}
						}
						if !exists {
							found = append(found, file+" selects "+test+", which does not exist in "+strings.Join(selected, " "))
						}
					}
				}
			}
		}
	}
	for name, tests := range packages {
		for test, needsBrowser := range tests {
			if needsBrowser && !covered[name+" "+test] && !slices.Contains(knownUnselected, name+" "+test) {
				found = append(found, name+" "+test+" needs a browser and no step selects it with "+requireBrowser+"=1, so it can skip unnoticed")
			}
		}
	}
	slices.Sort(found)
	return slices.Compact(found), nil
}

func repositoryTests(t *testing.T) map[string]map[string]bool {
	t.Helper()
	sources := map[string]map[string]string{}
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join("../..", top), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, "_test.go") {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			relative, err := filepath.Rel("../..", filepath.Dir(path))
			if err != nil {
				return err
			}
			name := "./" + filepath.ToSlash(relative)
			if name == "./internal/workflowpolicy" {
				return nil // These tests name the variable without using a browser.
			}
			if sources[name] == nil {
				sources[name] = map[string]string{}
			}
			sources[name][path] = string(data)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	packages := map[string]map[string]bool{}
	for name, files := range sources {
		tests, err := packageTests(files)
		if err != nil {
			t.Fatal(err)
		}
		packages[name] = tests
	}
	return packages
}

func TestNoBrowserTestIsSilentlyOmitted(t *testing.T) {
	found, err := selectionProblems(workflows(t), repositoryTests(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, problem := range found {
		t.Error(problem)
	}
}

func TestSelectionProblemsAreFound(t *testing.T) {
	tests, err := packageTests(map[string]string{"a_test.go": `package a
func project() { os.Getenv("NINELIVES_REQUIRE_BROWSER") }
func helper() { project() }
func TestDirect(t *testing.T) { project() }
func TestThroughHelper(t *testing.T) { t.Run("x", func(t *testing.T) { helper() }) }
func TestPlain(t *testing.T) {}
`})
	if err != nil {
		t.Fatal(err)
	}
	const step = "jobs:\n  a:\n    steps:\n      - env: {NINELIVES_REQUIRE_BROWSER: '1'}\n        run: go test ./a -run '^(TestDirect|TestThroughHelper)$' -count=1\n"
	for _, test := range []struct{ name, old, new, want string }{
		{"complete", "", "", ""},
		{"dropped name", "|TestThroughHelper", "", "TestThroughHelper needs a browser"},
		{"renamed test", "TestDirect|", "TestDirect|TestGone|", "selects TestGone, which does not exist"},
		{"other package", "./a ", "./b ", "TestDirect needs a browser"},
		{"browser not required", "'1'", "'0'", "TestDirect needs a browser"},
	} {
		t.Run(test.name, func(t *testing.T) {
			found, err := selectionProblems(map[string]string{"ci.yml": strings.Replace(step, test.old, test.new, 1)}, map[string]map[string]bool{"./a": tests})
			if err != nil {
				t.Fatal(err)
			}
			all := strings.Join(found, "\n")
			if (test.want == "") != (all == "") || !strings.Contains(all, test.want) {
				t.Fatalf("got %q, want %q", all, test.want)
			}
		})
	}
}

// npm test names each script test, so a new file runs only once it is listed.
func TestEveryScriptTestIsListed(t *testing.T) {
	data, err := os.ReadFile("../../package.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Scripts map[string]string `json:"scripts"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob("../../scripts/*.test.cjs")
	if err != nil || len(files) == 0 {
		t.Fatalf("no script tests found: %v", err)
	}
	listed := strings.Fields(manifest.Scripts["test"])
	for _, file := range files {
		if name := "scripts/" + filepath.Base(file); !slices.Contains(listed, name) {
			t.Errorf("npm test does not run %s", name)
		}
	}
}
