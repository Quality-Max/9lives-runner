// Package native builds the device agents shipped with 9l. Only the explicit
// source inputs below are embedded. No checkout or package manager is needed.
package native

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const Protocol = "9l.device/1"

//go:embed android/Agent.java android/AndroidManifest.xml ios/Agent.swift ios/NineLives.xcodeproj/project.pbxproj
var sources embed.FS

type Check struct {
	Name string `json:"name"`
	OK   bool   `json:"ok"`
	Fix  string `json:"fix,omitempty"`
}

type Result struct {
	Platform string  `json:"platform"`
	Status   string  `json:"status"`
	SHA256   string  `json:"sha256,omitempty"`
	Path     string  `json:"path,omitempty"`
	Checks   []Check `json:"checks,omitempty"`
}

func (r *Result) check(name string, ok bool, fix string) {
	if ok {
		fix = ""
	}
	r.Checks = append(r.Checks, Check{name, ok, fix})
}

func (r Result) OK() bool {
	for _, c := range r.Checks {
		if !c.OK {
			return false
		}
	}
	return true
}

// A small manifest selects an immutable generation. Publishing by rename
// keeps old readers safe during a repair or concurrent install.
type manifest struct {
	Version  int    `json:"version"`
	Platform string `json:"platform"`
	CLI      string `json:"cliVersion"`
	Protocol string `json:"deviceProtocol"`
	Source   string `json:"sourceSHA256"`
	Xcode    string `json:"xcodeBuild,omitempty"`
	Build    string `json:"build"`
	Digest   string `json:"sha256"`
}

var validBuild = regexp.MustCompile(`^build-[0-9]{1,10}$`)
var validXcode = regexp.MustCompile(`^[a-zA-Z0-9]+$`)
var validVersion = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.+_-]{0,80}$`)

func cacheDir(platform, version string, create bool) (string, error) {
	dir := os.Getenv("NINELIVES_DRIVER_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".9lives", "drivers")
	}
	if !filepath.IsAbs(dir) || !validVersion.MatchString(version) || (platform != "android" && platform != "ios") {
		return "", fs.ErrInvalid
	}
	if create {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return "", err
		}
	}
	for _, part := range []string{"", platform, version} {
		dir = filepath.Join(dir, part)
		if create && part != "" {
			if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
				return "", err
			}
		}
		info, err := os.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) && !create {
			continue
		}
		if err != nil || !info.IsDir() {
			return "", fs.ErrInvalid
		}
	}
	return dir, nil
}

// Use the same embedded inputs for the cache identity and the build.
func materialize(platform, dir string) (string, error) {
	hash := sha256.New()
	err := fs.WalkDir(sources, platform, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := sources.ReadFile(path)
		if err != nil {
			return err
		}
		fmt.Fprintf(hash, "%s %x\n", path, sha256.Sum256(data))
		if dir == "" {
			return nil
		}
		dst := filepath.Join(dir, strings.TrimPrefix(path, platform+"/"))
		if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0600)
	})
	return hex.EncodeToString(hash.Sum(nil)), err
}

func (m manifest) artifact(dir string) string {
	name := "agent.apk"
	if m.Platform == "ios" {
		name = "Products"
	}
	return filepath.Join(dir, m.Build, name)
}

// encoding/json accepts case-insensitive struct keys. The SDK reads exact
// names, so a misspelled field must trigger repair even if Go decoded it.
func validManifestKeys(data []byte, platform string) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return false
	}
	names := []string{"version", "platform", "cliVersion", "deviceProtocol", "sourceSHA256", "build", "sha256"}
	if platform == "ios" {
		names = append(names, "xcodeBuild")
	}
	if len(fields) != len(names) {
		return false
	}
	for _, name := range names {
		if fields[name] == nil {
			return false
		}
	}
	return true
}

func inspect(dir string, want manifest) (manifest, string) {
	path := filepath.Join(dir, "manifest.json")
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return manifest{}, "missing"
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return manifest{}, "corrupt"
	}
	data, err := os.ReadFile(path)
	var got manifest
	if err != nil || json.Unmarshal(data, &got) != nil || !validBuild.MatchString(got.Build) {
		return manifest{}, "corrupt"
	}
	if got.Version != want.Version || got.CLI != want.CLI || got.Protocol != Protocol ||
		got.Platform != want.Platform || got.Source != want.Source || (want.Xcode != "" && got.Xcode != want.Xcode) {
		return manifest{}, "incompatible"
	}
	if !validManifestKeys(data, got.Platform) || (got.Platform == "ios" && !validXcode.MatchString(got.Xcode)) {
		return manifest{}, "corrupt"
	}
	if info, err := os.Lstat(filepath.Join(dir, got.Build)); err != nil || !info.IsDir() {
		return manifest{}, "corrupt"
	}
	if digest, err := digestArtifact(got.artifact(dir), got.Platform); err != nil || digest != got.Digest {
		return manifest{}, "corrupt"
	}
	return got, "installed"
}

// Match the SDK's mode-bound tree digest for the entire XCTest product,
// including its launch plan. Never follow links or read special files.
func digestArtifact(path, platform string) (string, error) {
	h := sha256.New()
	remaining := int64(256 << 20)
	if platform == "android" {
		remaining = 8 << 20
	}
	entries, plans := 0, 0
	err := filepath.WalkDir(path, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		entries++
		if entries > 4096 || (file == path && d.IsDir() != (platform == "ios")) {
			return fs.ErrInvalid
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > remaining || (platform == "android" && info.Size() == 0) {
			return fs.ErrInvalid
		}
		remaining -= info.Size()
		if platform == "ios" {
			rel, err := filepath.Rel(path, file)
			if err != nil || len(rel) > 512 {
				return fs.ErrInvalid
			}
			if !strings.Contains(rel, string(filepath.Separator)) && strings.HasSuffix(rel, ".xctestrun") {
				if !strings.HasPrefix(rel, "NineLives_") {
					return fs.ErrInvalid
				}
				plans++
			}
			header, _ := json.Marshal([]any{filepath.ToSlash(rel), info.Mode() & 0111, info.Size()})
			h.Write(header)
			h.Write([]byte{'\n'})
		}
		f, err := os.Open(file)
		if err != nil {
			return err
		}
		defer f.Close()
		n, err := io.Copy(h, io.LimitReader(f, info.Size()+1))
		if err != nil || n != info.Size() {
			return fs.ErrInvalid
		}
		return nil
	})
	if err == nil && platform == "ios" {
		plugin := filepath.Join(path, "Debug-iphonesimulator/NineLives-Runner.app/PlugIns/NineLives.xctest/NineLives")
		if info, e := os.Stat(plugin); e != nil || !info.Mode().IsRegular() || plans != 1 {
			err = fs.ErrInvalid
		}
	}
	return hex.EncodeToString(h.Sum(nil)), err
}

func publish(dir string, m manifest) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, m.Build, "manifest.tmp")
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "manifest.json"))
}

// Manage performs one platform operation. List is strictly offline and
// read-only, including on hosts that cannot build the selected platform.
func Manage(ctx context.Context, command, platform, version string, paths bool) Result {
	r := Result{Platform: platform, Status: "unavailable"}
	dir, err := cacheDir(platform, version, command == "install")
	if err != nil {
		r.check("cache", false, "Use a private, absolute NINELIVES_DRIVER_DIR without symlinks.")
		return r
	}
	source, _ := materialize(platform, "")
	want := manifest{Version: 1, Platform: platform, CLI: version, Protocol: Protocol, Source: source}
	if command != "list" && platform == "ios" {
		want.Xcode = checkXcode(ctx, &r, command == "doctor")
	}
	current, status := inspect(dir, want)
	r.Status = status
	if platform == "android" && (command == "doctor" || command == "install" && status != "installed") {
		checkAndroid(ctx, &r, command == "doctor")
	}
	if command == "install" && status != "installed" && r.OK() {
		installed, failed := install(ctx, dir, want)
		if failed != "" {
			r.check(failed, false, "Check the local build tools and cache permissions, then rerun 9l driver install "+platform+".")
			return r
		}
		current = installed
		r.Status = "installed"
	}
	if command == "doctor" {
		r.check("installation", status == "installed", "Run 9l driver install "+platform+".")
	}
	if r.Status == "installed" {
		r.SHA256 = current.Digest
		if paths {
			r.Path = current.artifact(dir)
		}
	}
	return r
}

func install(ctx context.Context, dir string, m manifest) (manifest, string) {
	build, err := os.MkdirTemp(dir, "build-")
	if err != nil {
		return m, "cache"
	}
	published := false
	defer func() {
		if !published {
			os.RemoveAll(build)
		}
	}()
	work, err := os.MkdirTemp(dir, ".work-")
	if err != nil {
		return m, "workspace"
	}
	defer os.RemoveAll(work)
	m.Build = filepath.Base(build)
	if _, err := materialize(m.Platform, work); err != nil {
		return m, "sources"
	}
	var failed string
	if m.Platform == "android" {
		failed = buildAndroid(ctx, work, m.artifact(dir))
	} else {
		failed = buildIOS(ctx, work, m.artifact(dir))
	}
	if failed != "" {
		return m, failed
	}
	m.Digest, err = digestArtifact(m.artifact(dir), m.Platform)
	if err != nil {
		return m, "integrity"
	}
	if ctx.Err() != nil || publish(dir, m) != nil {
		return m, "publish"
	}
	published = true
	return m, ""
}
