package native

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Tool output can contain local paths, command lines or build diagnostics.
// Only probes capture bounded stdout. Reports use fixed check names and fixes.
type probeOutput struct{ buf bytes.Buffer }

func (b *probeOutput) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > 1<<20 {
		return 0, io.ErrShortBuffer
	}
	return b.buf.Write(p)
}

func tool(ctx context.Context, dir string, stdin io.Reader, path string, args ...string) (string, error) {
	timeout := 15 * time.Second
	if dir != "" {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = dir
	cmd.Stdin = stdin
	cmd.WaitDelay = time.Second
	ownProcess(cmd)
	cmd.Env = []string{}
	for _, name := range []string{"HOME", "USER", "LOGNAME", "PATH", "TMPDIR", "LANG", "LC_ALL", "JAVA_HOME", "ANDROID_HOME", "ANDROID_SDK_ROOT", "ANDROID_AVD_HOME", "ANDROID_USER_HOME", "ANDROID_EMULATOR_HOME", "DEVELOPER_DIR"} {
		if value, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	var output probeOutput
	if dir == "" {
		cmd.Stdout = &output
	}
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return output.buf.String(), nil
}

func checkXcode(ctx context.Context, r *Result, doctor bool) string {
	// A CLI built with an Intel Go toolchain can run under Rosetta.
	supported := false
	if runtime.GOOS == "darwin" {
		arm, _ := tool(ctx, "", nil, "/usr/sbin/sysctl", "-n", "hw.optional.arm64")
		supported = strings.TrimSpace(arm) == "1"
	}
	r.check("host", supported, "Use an Apple silicon Mac for the iOS Simulator driver.")
	if !supported {
		return ""
	}
	version, _ := tool(ctx, "", nil, "/usr/bin/xcodebuild", "-version")
	build := regexp.MustCompile(`(?m)^Build version ([a-zA-Z0-9]+)$`).FindStringSubmatch(version)
	r.check("xcode", len(build) > 0, "Select full Xcode with xcode-select or DEVELOPER_DIR.")
	if len(build) == 0 {
		return ""
	}
	if doctor {
		data, _ := tool(ctx, "", nil, "/usr/bin/xcrun", "simctl", "list", "runtimes", "-j")
		var list struct {
			Runtimes []struct {
				Identifier  string
				IsAvailable bool
			}
		}
		available := false
		if json.Unmarshal([]byte(data), &list) == nil {
			for _, rt := range list.Runtimes {
				if rt.IsAvailable && strings.HasPrefix(rt.Identifier, "com.apple.CoreSimulator.SimRuntime.iOS-") {
					available = true
				}
			}
		}
		r.check("simulator", available, "Install an iOS Simulator runtime in Xcode.")
	}
	return build[1]
}

func buildIOS(ctx context.Context, work, artifact string) string {
	derived := filepath.Join(work, "DerivedData")
	_, err := tool(ctx, work, nil, "/usr/bin/xcodebuild", "build-for-testing", "-project", "NineLives.xcodeproj", "-scheme", "NineLives", "-destination", "generic/platform=iOS Simulator", "-derivedDataPath", derived, "CODE_SIGNING_ALLOWED=NO", "ARCHS=arm64")
	if err != nil {
		return "xcodebuild"
	}
	if os.Rename(filepath.Join(derived, "Build", "Products"), artifact) != nil {
		return "products"
	}
	return ""
}

func androidSDK() string {
	for _, name := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if root := os.Getenv(name); root != "" {
			return root
		}
	}
	home, _ := os.UserHomeDir()
	var roots []string
	for _, prefix := range []string{os.Getenv("HOMEBREW_PREFIX"), "/opt/homebrew", "/usr/local", "/home/linuxbrew/.linuxbrew"} {
		if prefix != "" {
			roots = append(roots, filepath.Join(prefix, "share/android-commandlinetools"))
		}
	}
	if runtime.GOOS == "darwin" {
		roots = append(roots, filepath.Join(home, "Library/Android/sdk"))
	} else {
		roots = append(roots, filepath.Join(home, "Android/Sdk"))
	}
	for _, root := range roots {
		if fi, err := os.Stat(root); err == nil && fi.IsDir() {
			return root
		}
	}
	return ""
}

func jdkTool(name string) string {
	if home := os.Getenv("JAVA_HOME"); home != "" {
		return filepath.Join(home, "bin", name)
	}
	path, _ := exec.LookPath(name)
	return path
}

func executable(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode()&0111 != 0
}

const (
	buildTools  = "build-tools/35.0.0"
	platformJar = "platforms/android-35/android.jar"
)

func checkAndroid(ctx context.Context, r *Result, doctor bool) {
	supported := runtime.GOOS == "linux" || runtime.GOOS == "darwin"
	r.check("host", supported, "Use a Mac or Linux host for the Android emulator driver.")
	if !supported {
		return
	}
	javac := jdkTool("javac")
	major := 0
	if executable(javac) {
		version, _ := tool(ctx, "", nil, javac, "-version")
		if match := regexp.MustCompile(`^javac ([0-9]+)`).FindStringSubmatch(version); len(match) > 0 {
			major, _ = strconv.Atoi(match[1])
		}
	}
	r.check("jdk", major >= 17 && executable(jdkTool("keytool")) && executable(jdkTool("java")), "Set JAVA_HOME to a JDK 17 or newer.")
	sdk := androidSDK()
	jar, err := os.Stat(filepath.Join(sdk, platformJar))
	r.check("android-35", filepath.IsAbs(sdk) && err == nil && jar.Mode().IsRegular(), "Set ANDROID_HOME and install Android SDK Platform 35.")
	ok := true
	for _, name := range []string{"aapt2", "d8", "zipalign", "apksigner"} {
		ok = ok && executable(filepath.Join(sdk, buildTools, name))
	}
	r.check("build-tools", ok, "Install Android SDK Build Tools 35.0.0.")
	r.check("zip", executable("/usr/bin/zip"), "Install zip.")
	if doctor {
		adb, emulator := filepath.Join(sdk, "platform-tools/adb"), filepath.Join(sdk, "emulator/emulator")
		adbVersion := ""
		if executable(adb) {
			adbVersion, _ = tool(ctx, "", nil, adb, "version")
		}
		r.check("adb", strings.HasPrefix(adbVersion, "Android Debug Bridge version "), "Install Android SDK Platform Tools.")
		avds := ""
		if executable(emulator) {
			avds, _ = tool(ctx, "", nil, emulator, "-list-avds")
		}
		r.check("avd", regexp.MustCompile(`(?m)^[a-zA-Z0-9_.-]{1,100}$`).MatchString(avds), "Install Android Emulator and create an AVD.")
	}
}

func buildAndroid(ctx context.Context, work, artifact string) string {
	sdk := androidSDK()
	jar := filepath.Join(sdk, platformJar)
	build := filepath.Join(sdk, buildTools)
	if os.Mkdir(filepath.Join(work, "classes"), 0700) != nil {
		return "classes"
	}
	if _, err := tool(ctx, work, nil, filepath.Join(build, "aapt2"), "link", "-I", jar, "--manifest", "AndroidManifest.xml", "-o", "base.apk"); err != nil {
		return "aapt2"
	}
	if _, err := tool(ctx, work, nil, jdkTool("javac"), "-source", "8", "-target", "8", "-bootclasspath", jar, "-d", "classes", "Agent.java"); err != nil {
		return "javac"
	}
	entries, err := os.ReadDir(filepath.Join(work, "classes/dev/ninelives/agent"))
	if err != nil {
		return "classes"
	}
	args := []string{"--lib", jar, "--output", "."}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".class") {
			args = append(args, filepath.Join("classes/dev/ninelives/agent", entry.Name()))
		}
	}
	if _, err := tool(ctx, work, nil, filepath.Join(build, "d8"), args...); err != nil {
		return "d8"
	}
	if _, err := tool(ctx, work, nil, "/usr/bin/zip", "-q", "base.apk", "classes.dex"); err != nil {
		return "zip"
	}
	if _, err := tool(ctx, work, nil, filepath.Join(build, "zipalign"), "-f", "4", "base.apk", "aligned.apk"); err != nil {
		return "zipalign"
	}
	// The emulator gets a fresh installation. Discard its signing identity
	// with the private workspace and never put credentials in argv or env.
	line := rand.Text() + "\n"
	if _, err := tool(ctx, work, strings.NewReader(line+line), jdkTool("keytool"), "-genkeypair", "-keystore", "local.p12", "-alias", "agent", "-keyalg", "RSA", "-keysize", "2048", "-validity", "365", "-dname", "CN=NineLives", "-storetype", "PKCS12"); err != nil {
		return "keytool"
	}
	signer := filepath.Join(build, "apksigner")
	if _, err := tool(ctx, work, strings.NewReader(line), signer, "sign", "--ks", "local.p12", "--ks-pass", "stdin", "--v4-signing-enabled", "false", "--out", artifact, "aligned.apk"); err != nil {
		return "apksigner"
	}
	if _, err := tool(ctx, work, nil, signer, "verify", artifact); err != nil {
		return "verify"
	}
	return ""
}
