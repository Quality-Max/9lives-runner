package assessment

import (
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/Quality-Max/9lives-runner/internal/reclaim"
)

const parserVersion = "5.9.3"

//go:embed parser/typescript.js.gz
var parserArchive []byte

//go:embed parser/LICENSE.txt
var parserLicense []byte

//go:embed parser/manifest.json
var parserManifest []byte

// bundledParser verifies and decompresses the embedded archive once per process.
// Its input is immutable, so repeating the work for every assessment proves
// nothing more. Callers must not modify the returned bytes.
var bundledParser = sync.OnceValues(func() ([]byte, error) {
	return verifiedParser(parserManifest, parserArchive, parserLicense)
})

// verifiedParser returns the decompressed parser only when the manifest names
// this version and all three recorded digests match.
func verifiedParser(rawManifest, archive, license []byte) ([]byte, error) {
	var manifest struct {
		Version          string `json:"version"`
		SourceSHA256     string `json:"sourceSHA256"`
		CompressedSHA256 string `json:"compressedSHA256"`
		LicenseSHA256    string `json:"licenseSHA256"`
	}
	if json.Unmarshal(rawManifest, &manifest) != nil || manifest.Version != parserVersion || digest(archive) != manifest.CompressedSHA256 || digest(license) != manifest.LicenseSHA256 {
		return nil, errors.New("invalid bundled parser")
	}
	reader, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	parser, err := io.ReadAll(io.LimitReader(reader, 10<<20))
	if err != nil || digest(parser) != manifest.SourceSHA256 {
		return nil, errors.New("invalid bundled parser content")
	}
	return parser, nil
}

// Materialize only trusted, embedded code in an owned private directory. The
// consumer's cwd, node_modules, NODE_PATH and NODE_OPTIONS never select code.
// Every call writes its own copy, so changing one copy cannot affect another.
func materializeParser(ctx context.Context) (string, func(), error) {
	parser, err := bundledParser()
	if err != nil {
		return "", nil, err
	}
	scratch, err := reclaim.New(ctx, reclaim.Parser)
	if err != nil {
		return "", nil, err
	}
	dir, cleanup := scratch.Path, scratch.Close
	path := filepath.Join(dir, "typescript.cjs")
	if err := os.WriteFile(path, parser, 0600); err != nil {
		cleanup()
		return "", nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "LICENSE.txt"), parserLicense, 0600); err != nil {
		cleanup()
		return "", nil, err
	}
	return path, cleanup, nil
}
