package assessment

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"os"
	"sync"
	"testing"
)

// The embedded parser is verified and decompressed once per process, while
// every assessment still gets its own private copy: changing or removing one
// copy cannot affect another.
func TestMaterializedParsersAreIndependentCopiesOfOneVerifiedParser(t *testing.T) {
	want, err := bundledParser()
	if err != nil {
		t.Fatal(err)
	}
	if again, err := bundledParser(); err != nil || &again[0] != &want[0] {
		t.Fatalf("the immutable parser was decompressed again: %v", err)
	}
	first, cleanFirst, err := materializeParser(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer cleanFirst()
	if err := os.WriteFile(first, []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			path, clean, err := materializeParser(context.Background())
			if err != nil {
				t.Error(err)
				return
			}
			defer clean()
			if got, err := os.ReadFile(path); err != nil || path == first || !bytes.Equal(got, want) {
				t.Errorf("a new copy is not the verified parser: %v", err)
			}
		})
	}
	wg.Wait()
	cleanFirst()
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Fatal("private parser copy leaked")
	}
}

func TestVerifiedParserRejectsAnythingTheManifestDoesNotName(t *testing.T) {
	archive := func(text string) []byte {
		var out bytes.Buffer
		w := gzip.NewWriter(&out)
		_, _ = w.Write([]byte(text))
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	manifest := func(version string, archive, license, source []byte) []byte {
		raw, err := json.Marshal(map[string]string{"version": version, "sourceSHA256": digest(source), "compressedSHA256": digest(archive), "licenseSHA256": digest(license)})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	source, license := []byte("fixture parser"), []byte("fixture license")
	good, notGzip := archive(string(source)), []byte("not gzip")
	valid := manifest(parserVersion, good, license, source)
	if got, err := verifiedParser(valid, good, license); err != nil || !bytes.Equal(got, source) {
		t.Fatalf("valid parser rejected: %v", err)
	}
	for name, test := range map[string]struct{ manifest, archive, license []byte }{
		"manifest":  {[]byte("{"), good, license},
		"version":   {manifest("0.0.0", good, license, source), good, license},
		"archive":   {valid, archive("other parser"), license},
		"license":   {valid, good, []byte("other license")},
		"not gzip":  {manifest(parserVersion, notGzip, license, source), notGzip, license},
		"truncated": {manifest(parserVersion, good[:len(good)-6], license, source), good[:len(good)-6], license},
		"source":    {manifest(parserVersion, good, license, []byte("other")), good, license},
	} {
		if got, err := verifiedParser(test.manifest, test.archive, test.license); err == nil || got != nil {
			t.Errorf("%s: accepted an unverified parser", name)
		}
	}
}
