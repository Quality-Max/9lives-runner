package localenv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

const (
	environmentLabel = "io.9lives.environment" // value: Environment.Owner
	preparationLabel = "io.9lives.preparation" // value: preparation ID
	roleLabel        = "io.9lives.role"

	maxOutput = 1 << 20
	// quickCall bounds a request that does no work for the application.
	quickCall = 60 * time.Second
	// Engine 28 is the first with isolated gateways: older internal networks
	// leave the host reachable.
	minimumDocker = 28
)

// call is one Docker CLI invocation: an argument list, never a shell line.
type call struct {
	args  []string
	stdin io.Reader
	// output, when set, receives stdout and stderr instead of the result.
	output io.Writer
}

// docker runs one call and returns its bounded stdout. An exitError is an
// answer; any other error means that the outcome is unknown.
type docker func(ctx context.Context, c call) (string, error)

type exitError struct{ code int }

func (e exitError) Error() string { return "docker exited with status " + strconv.Itoa(e.code) }

// connectDocker finds the local daemon and returns a client that sees none
// of the user's Docker configuration: no registry credentials, no proxy
// settings that Docker would copy into containers, no other builder.
func connectDocker(ctx context.Context, scratch string) (docker, error) {
	binary, err := exec.LookPath("docker")
	if err != nil {
		return nil, problem("docker-unavailable", "the docker command is not installed")
	}
	home, _ := os.UserHomeDir()
	host := os.Getenv("DOCKER_HOST")
	if host == "" {
		environment := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home}
		for _, name := range []string{"DOCKER_CONFIG", "DOCKER_CONTEXT"} {
			if value := os.Getenv(name); value != "" {
				environment = append(environment, name+"="+value)
			}
		}
		output, err := client(binary, environment)(ctx, call{args: []string{"context", "inspect", "--format", "{{.Endpoints.docker.Host}}"}})
		if err != nil {
			return nil, problem("docker-unavailable", "the current Docker context cannot be read")
		}
		host = strings.TrimSpace(output)
	}
	if !strings.HasPrefix(host, "unix:///") {
		return nil, problem("docker-not-local", "the Docker endpoint must be a local Unix socket")
	}
	plugins := filepath.Join(home, ".docker", "cli-plugins")
	if directory := os.Getenv("DOCKER_CONFIG"); directory != "" {
		plugins = filepath.Join(directory, "cli-plugins")
	}
	configuration, err := json.Marshal(map[string]any{"cliPluginsExtraDirs": []string{plugins}})
	if err != nil {
		return nil, err
	}
	directory := filepath.Join(scratch, "docker")
	if os.Mkdir(directory, 0o700) != nil || os.WriteFile(filepath.Join(directory, "config.json"), configuration, 0o600) != nil {
		return nil, problem("state-unavailable", "no scratch directory for the Docker client")
	}
	return client(binary, []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + directory, "DOCKER_CONFIG=" + directory, "DOCKER_HOST=" + host, "DOCKER_CLI_HINTS=false",
	}), nil
}

func client(binary string, environment []string) docker {
	return func(ctx context.Context, c call) (string, error) {
		command := exec.Command(binary, c.args...)
		command.Env, command.Stdin = environment, c.stdin
		out := &boundedBuffer{limit: maxOutput}
		command.Stdout, command.Stderr = out, io.Discard
		if c.output != nil {
			command.Stdout, command.Stderr = c.output, c.output
		}
		err := runner.RunOwnedCommand(ctx, command)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() > 0 {
			return "", exitError{exit.ExitCode()}
		}
		return out.String(), err
	}
}

type boundedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.limit {
		return 0, errors.New("output limit")
	}
	return b.Buffer.Write(p)
}

// quick runs a short request to completion. It ignores the caller's
// cancellation: a create that is cut off can still finish in the daemon, and
// nobody would know its result.
func (d docker) quick(ctx context.Context, args ...string) (string, error) {
	return d.quickCall(ctx, call{args: args})
}

func (d docker) quickCall(ctx context.Context, c call) (string, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), quickCall)
	defer cancel()
	output, err := d(ctx, c)
	return strings.TrimSpace(output), err
}

// host is what the daemon can enforce.
type host struct {
	platform  string
	cpuMillis int
	memoryMiB int
}

func (d docker) inspectHost(ctx context.Context) (host, error) {
	output, err := d.quick(ctx, "info", "--format", "{{.OSType}} {{.Architecture}} {{.NCPU}} {{.MemTotal}} {{.ServerVersion}} {{.MemoryLimit}} {{.SwapLimit}} {{.CPUCfsQuota}} {{.PidsLimit}}")
	fields := strings.Fields(output)
	if err != nil || len(fields) != 9 {
		return host{}, problem("docker-unavailable", "the Docker daemon does not answer")
	}
	architecture := map[string]string{"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"}[fields[1]]
	cpus, cpuErr := strconv.Atoi(fields[2])
	memory, memoryErr := strconv.ParseInt(fields[3], 10, 64)
	major, _, _ := strings.Cut(fields[4], ".")
	version, versionErr := strconv.Atoi(major)
	if fields[0] != "linux" || architecture == "" || cpuErr != nil || memoryErr != nil {
		return host{}, problem("docker-unsupported", "the daemon must run Linux containers on amd64 or arm64")
	}
	if versionErr != nil || version < minimumDocker {
		return host{}, problem("docker-unsupported", "Docker Engine 28 or later is required for isolated networks")
	}
	if slices.Contains(fields[5:], "false") {
		return host{}, problem("docker-unsupported", "the daemon cannot enforce memory, swap, CPU and process limits")
	}
	return host{"linux/" + architecture, cpus * 1000, int(memory >> 20)}, nil
}

// image is what a container needs to know about a local image.
type image struct {
	id, platform string
	volumes      []string
}

// inspectImage reads selected fields only: an image's configuration holds
// environment values.
func (d docker) inspectImage(ctx context.Context, reference string) (image, error) {
	var output string
	var err error
	// Engines that omit empty members make the first form an error for an
	// image without volumes; the second is an error where they do not.
	for _, volumes := range []string{".Config.Volumes", `(index .Config "Volumes")`} {
		if output, err = d.quick(ctx, "image", "inspect", "--format", "{{.Id}} {{.Os}}/{{.Architecture}} {{json "+volumes+"}}", reference); err == nil {
			break
		}
	}
	if err != nil {
		return image{}, err
	}
	fields := strings.SplitN(output, " ", 3)
	var volumes map[string]struct{}
	if len(fields) != 3 || json.Unmarshal([]byte(fields[2]), &volumes) != nil {
		return image{}, errors.New("unexpected image description")
	}
	found := image{id: fields[0], platform: fields[1]}
	for path := range volumes {
		found.volumes = append(found.volumes, filepath.ToSlash(filepath.Clean(path)))
	}
	slices.Sort(found.volumes)
	return found, nil
}

func lines(output string) []string {
	return slices.DeleteFunc(strings.Split(output, "\n"), func(line string) bool { return line == "" })
}

// tail keeps the last bytes of a stream.
type tail struct {
	limit int
	data  []byte
	cut   bool
}

func (t *tail) Write(p []byte) (int, error) {
	t.data = append(t.data, p...)
	if extra := len(t.data) - t.limit; extra > 0 {
		t.data, t.cut = append([]byte(nil), t.data[extra:]...), true
	}
	return len(p), nil
}

// redacted drops a first line that was cut, which could hold the end of a
// secret, then removes the exact secret values and known credential shapes.
func (t *tail) redacted(secrets []string) string {
	data := string(t.data)
	if t.cut {
		_, data, _ = strings.Cut(data, "\n")
	}
	unfinished := !strings.HasSuffix(data, "\n")
	data = runner.StripTerminalEscapes(runner.RedactValues(data, secrets, unfinished))
	return runner.RedactText(runner.RedactValues(data, secrets, unfinished))
}
