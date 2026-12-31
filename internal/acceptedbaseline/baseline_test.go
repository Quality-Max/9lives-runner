package acceptedbaseline

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/report/scanresult"
)

var today = time.Date(2030, 1, 15, 12, 0, 0, 0, time.UTC)

func finding(instance, rule string) Finding {
	return Finding{Instance: strings.Repeat("0", 14) + instance, ID: "ab12", Rule: rule, Severity: "low"}
}

func sample() Baseline {
	return Baseline{
		Context: scanresult.ComparisonContext{Version: 1, Rules: 1, Scanner: "1.0.0", Project: "shop", Route: "/orders", Mapped: []string{"shop"}, Scheme: "https",
			Auth: scanresult.AuthContext{State: "anonymous"}, Viewport: scanresult.Viewport{Width: 1366, Height: 900}},
		Page:     Page{NetworkIdle: true},
		Checks:   []Check{{Check: "seo"}, {Check: "console"}},
		Findings: []Finding{finding("b2", "seo/title"), finding("a1", "console/error")},
		Debt:     []Debt{{Finding: finding("c3", "network/request-failed"), Reason: "Waiting for the vendor", Expires: "2030-02-01"}},
	}
}

func encode(t *testing.T, b Baseline) []byte {
	t.Helper()
	data, err := b.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestFileIsStableAndReadsBack(t *testing.T) {
	first := sample()
	again := sample()
	slices.Reverse(again.Findings)
	slices.Reverse(again.Checks)
	data := encode(t, first)
	if !bytes.Equal(data, encode(t, again)) {
		t.Fatal("the order of the input changes the file")
	}
	decoded, err := Decode(Key(first.Context), data, 1, today)
	if err != nil || len(decoded.Findings) != 2 || decoded.Findings[0].Rule != "console/error" || !bytes.Equal(encode(t, decoded), data) {
		t.Fatalf("%v: %+v", err, decoded)
	}
	// Git may check the file out with other line endings.
	if _, err := Decode(Key(first.Context), bytes.ReplaceAll(data, []byte("\n"), []byte("\r\n")), 1, today); err != nil {
		t.Fatal(err)
	}
}

func TestChangedFilesAreRefused(t *testing.T) {
	key, data := Key(sample().Context), string(encode(t, sample()))
	for name, edit := range map[string][2]string{
		"another route":              {`"route": "/orders"`, `"route": "/cart"`},
		"unknown member":             {`"checks": [`, `"note": "x", "checks": [`},
		"repeated member":            {`"checks": [`, `"checks": [], "checks": [`},
		"member in another case":     {`"findings": [`, `"Findings": [`},
		"no debt":                    {`"debt": [`, `"findings_": [`},
		"null":                       {`"networkIdle": true`, `"networkIdle": null`},
		"debt that is also accepted": {`000000c3"`, `000000a1"`},
		"debt without a reason":      {`"Waiting for the vendor"`, `""`},
		"reason with a line break":   {`Waiting for`, `Waiting\nfor`},
		"reason with a credential":   {`Waiting for the vendor`, `Bearer abcdefghijklmnopqrstuvwxyz0123456789`},
		"debt without a date":        {`"2030-02-01"`, `"never"`},
		"impossible date":            {`"2030-02-01"`, `"2030-02-31"`},
		"debt for good":              {`"2030-02-01"`, `"2099-01-01"`},
		"unknown severity":           {`"severity": "low"`, `"severity": "none"`},
		"page text as an id":         {`"id": "ab12"`, `"id": "Order 7"`},
		"finding of no check":        {`"seo/title"`, `"weight/large-image"`},
		"metrics of nobody":          {`"debt": [`, `"measurements": {"lcpMs": 1}, "debt": [`},
		"trailing data":              {"\n}\n", "\n}\n{}"},
	} {
		changed := strings.Replace(data, edit[0], edit[1], 1)
		if changed == data {
			t.Fatalf("%s: %q is not in %s", name, edit[0], data)
		}
		if _, err := Decode(key, []byte(changed), 1, today); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Decode(key, []byte(strings.Replace(data, `"version": 1`, `"version": 2`, 1)), 1, today); !errors.Is(err, ErrUnsupported) {
		t.Errorf("file version: %v", err)
	}
	// Another comparison version is left to the comparison, without its content.
	foreign, err := Decode(key, []byte(data), 2, today)
	if err != nil || foreign.Context.Version != 1 || foreign.Context.Project != "" || len(foreign.Findings)+len(foreign.Debt) != 0 {
		t.Errorf("%v: %+v", err, foreign)
	}
}

func TestDebtAppliesThroughItsLastDayInUTC(t *testing.T) {
	debt := Debt{Expires: "2030-01-15"}
	behind, ahead := time.FixedZone("behind", -10*3600), time.FixedZone("ahead", 10*3600)
	for _, tc := range []struct {
		now     time.Time
		expired bool
	}{
		{time.Date(2030, 1, 15, 23, 59, 59, 0, time.UTC), false},
		{time.Date(2030, 1, 16, 0, 0, 0, 0, time.UTC), true},
		{time.Date(2030, 1, 15, 20, 0, 0, 0, behind), true},
		{time.Date(2030, 1, 16, 5, 0, 0, 0, ahead), false},
	} {
		if debt.Expired(tc.now) != tc.expired {
			t.Errorf("%v: expired %v", tc.now, !tc.expired)
		}
	}
	if CheckExpiry("2031-01-15", today) != nil || CheckExpiry("2031-01-16", today) == nil {
		t.Error("the limit is not 365 days")
	}
}

func contents(t *testing.T, root string) []string {
	t.Helper()
	var found []string
	_ = filepath.WalkDir(root, func(path string, _ os.DirEntry, err error) error {
		if relative, _ := filepath.Rel(root, path); err == nil && relative != "." {
			found = append(found, filepath.ToSlash(relative))
		}
		return err
	})
	return found
}

func TestStoreWritesOnlyItsFileAndCleansUp(t *testing.T) {
	root := t.TempDir()
	store, key := NewStore(root), Key(sample().Context)
	put := func(content string) func([]byte) ([]byte, error) {
		return func([]byte) ([]byte, error) { return []byte(content), nil }
	}
	if _, err := store.Read(key); !errors.Is(err, ErrMissing) || len(contents(t, root)) != 0 {
		t.Fatalf("reading: %v, %v", err, contents(t, root))
	}
	refused := errors.New("refused")
	if err := store.Change(key, func([]byte) ([]byte, error) { return nil, refused }); !errors.Is(err, refused) || len(contents(t, root)) != 0 {
		t.Fatalf("a refused change: %v, %v", err, contents(t, root))
	}
	if err := store.Change(key, put("one")); err != nil {
		t.Fatal(err)
	}
	// A temporary file of a 9l that was killed goes with the next change.
	if err := os.WriteFile(filepath.Join(root, Directory, temporaryName), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.Change(key, func(present []byte) ([]byte, error) {
		if string(present) != "one" {
			t.Errorf("present %q", present)
		}
		return nil, refused
	}); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	want := []string{".9lives", ".9lives/memory", Directory, Directory + "/" + key + extension}
	if got := contents(t, root); !slices.Equal(got, want) {
		t.Fatalf("%v", got)
	}
	info, err := os.Stat(filepath.Join(root, Directory, key+extension))
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("%v %v", info.Mode(), err)
	}
	// Two changes never overlap.
	if err := store.Change(key, func([]byte) ([]byte, error) {
		if err := store.Change(key, put("two")); !errors.Is(err, errBusy) {
			t.Errorf("overlapping change: %v", err)
		}
		return []byte("three"), nil
	}); err != nil {
		t.Fatal(err)
	}
	if data, err := store.Read(key); err != nil || string(data) != "three" {
		t.Fatalf("%q %v", data, err)
	}
	if err := store.Change(key, func([]byte) ([]byte, error) { return nil, nil }); err != nil || !slices.Equal(contents(t, root), want[:3]) {
		t.Fatalf("removal: %v, %v", err, contents(t, root))
	}
}

// Whatever a change does, it removes only what it made itself.
func TestStoreLeavesUnrelatedFilesAndDirectories(t *testing.T) {
	key, refused := Key(sample().Context), errors.New("refused")
	outcomes := map[string]func([]byte) ([]byte, error){
		"refused": func([]byte) ([]byte, error) { return nil, refused },
		"nothing": func([]byte) ([]byte, error) { return nil, nil },
	}
	for name, change := range outcomes {
		// Any part of the directories can exist already, also empty.
		for depth := range parents() {
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, parents()[depth]), 0o700); err != nil {
				t.Fatal(err)
			}
			before := contents(t, root)
			_ = NewStore(root).Change(key, change)
			if after := contents(t, root); !slices.Equal(after, before) {
				t.Errorf("%s with %s: %v became %v", name, parents()[depth], before, after)
			}
		}
	}

	root := t.TempDir()
	directory := filepath.Join(root, Directory)
	if err := os.MkdirAll(filepath.Join(directory, temporaryName+".d"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".tmp-notes", ".tmp-0123456789abcdef", temporaryName + "~", "notes.json"} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte("mine"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	before := contents(t, root)
	changes := []func([]byte) ([]byte, error){outcomes["refused"], func([]byte) ([]byte, error) { return []byte("one"), nil }, outcomes["nothing"]}
	for _, change := range changes {
		_ = NewStore(root).Change(key, change)
	}
	if after := contents(t, root); !slices.Equal(after, before) {
		t.Errorf("%v became %v", before, after)
	}
	// Something else at the temporary name is not the store's to remove.
	if err := os.Mkdir(filepath.Join(directory, temporaryName), 0o700); err != nil {
		t.Fatal(err)
	}
	before = contents(t, root)
	if err := NewStore(root).Change(key, changes[1]); err == nil || !slices.Equal(contents(t, root), before) {
		t.Errorf("%v: %v", err, contents(t, root))
	}
}

func TestListingIsBounded(t *testing.T) {
	root := t.TempDir()
	store, key := NewStore(root), Key(sample().Context)
	put := func([]byte) ([]byte, error) { return []byte("one"), nil }
	if err := store.Change(key, put); err != nil {
		t.Fatal(err)
	}
	for index := range maxEntries {
		if err := os.WriteFile(filepath.Join(root, Directory, "note-"+strconv.Itoa(index)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.Keys(); !errors.Is(err, errCrowded) {
		t.Errorf("listing: %v", err)
	}
	other := sample().Context
	other.Route = "/cart"
	if err := store.Change(Key(other), put); !errors.Is(err, errCrowded) {
		t.Errorf("a new file: %v", err)
	}
	// What is accepted already needs no listing.
	if _, err := store.Read(key); err != nil {
		t.Error(err)
	}
	if err := store.Change(key, put); err != nil {
		t.Error(err)
	}
	if entries, _ := os.ReadDir(filepath.Join(root, Directory)); len(entries) != maxEntries+1 {
		t.Errorf("%d entries", len(entries))
	}
}

func TestStoreStaysInsideTheProject(t *testing.T) {
	key := Key(sample().Context)
	for _, name := range []string{"../" + key, "/etc/passwd", "shop", "", strings.ToUpper(key), key + "/x"} {
		if _, err := NewStore(t.TempDir()).Read(name); !errors.Is(err, ErrMissing) {
			t.Errorf("%q: %v", name, err)
		}
	}
	for _, linked := range append(parents(), file(key)) {
		root, outside := t.TempDir(), t.TempDir()
		target := outside
		if linked == file(key) {
			target = filepath.Join(outside, "victim")
			if err := os.WriteFile(target, []byte("victim"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.MkdirAll(filepath.Join(root, filepath.Dir(linked)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(root, linked)); err != nil {
			t.Skip("symlinks unavailable")
		}
		before := contents(t, outside)
		if _, err := NewStore(root).Read(key); err == nil || errors.Is(err, ErrMissing) {
			t.Errorf("%s: read through a link: %v", linked, err)
		}
		err := NewStore(root).Change(key, func([]byte) ([]byte, error) { return []byte("mine"), nil })
		if linked != file(key) && err == nil {
			t.Errorf("%s: wrote through a link", linked)
		}
		if !slices.Equal(contents(t, outside), before) {
			t.Errorf("%s: changed %v", linked, contents(t, outside))
		}
		if linked == file(key) {
			if data, _ := os.ReadFile(target); string(data) != "victim" {
				t.Errorf("the link's target was changed to %q", data)
			}
		}
	}
}
