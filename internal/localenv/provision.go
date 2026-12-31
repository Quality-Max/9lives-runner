package localenv

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Quality-Max/9lives-runner/internal/appenv"
)

// helperImage is Docker's official BusyBox 1.37 for amd64 and arm64. It
// forwards loopback ports into the closed network and holds volumes. It
// receives no secret and no repository content.
const helperImage = "docker.io/library/busybox:1.37@sha256:5b0da975d434fb4475a57a353c505122dffbe8b066b7414a3a4391e20bc41028"

const (
	roleService = "service"
	roleStep    = "step"
	roleForward = "forward"
	roleHolder  = "holder"

	forwardPort     = 8080
	forwardSessions = 128
	processLimit    = 512
	probeTimeout    = 5 * time.Second
	maxSecretBytes  = 32 << 10
)

// session provisions one generation. Its process holds the entry's lease.
type session struct {
	engine      *Engine
	docker      docker
	entry       *entry
	source      captured
	environment appenv.Environment
	images      map[string]string         // service to immutable reference
	secrets     map[string]string         // secret name to value
	inner       string                    // network without a way out
	outer       string                    // network of the forwarders' published ports
	origins     map[string]string         // endpoint to origin
	probes      map[string]netip.AddrPort // service to its loopback health port
	uncertain   bool                      // a create did not answer
}

func (s *session) apply(event appenv.Event) (appenv.Environment, error) {
	next, err := s.engine.record(s.entry, s.source.recipe, event)
	if err == nil {
		s.environment = next
	}
	return next, err
}

func (s *session) name(suffix string) string { return s.environment.Owner() + "-" + suffix }

// create runs one create request to completion and records the result before
// anything uses it.
func (s *session) create(ctx context.Context, kind appenv.ResourceKind, c call) (string, error) {
	if ctx.Err() != nil {
		return "", context.Cause(ctx)
	}
	output, err := s.docker.quickCall(ctx, c)
	if err != nil {
		var answered exitError
		if !errors.As(err, &answered) {
			s.uncertain = true
		}
		return "", failure{appenv.ReasonProvider, "Docker did not create a " + string(kind)}
	}
	found := lines(output)
	if len(found) == 0 {
		return "", failure{appenv.ReasonProvider, "Docker named no " + string(kind)}
	}
	id := strings.TrimSpace(found[len(found)-1])
	if _, err := s.apply(appenv.Event{Type: appenv.EventResource, Resource: &appenv.Resource{Kind: kind, ID: id}}); err != nil {
		return "", err
	}
	return id, nil
}

func (s *session) provision(ctx context.Context) error {
	recipe, progress := s.source.recipe, s.engine.progress
	if _, err := s.docker.published(ctx, helperImage, string(s.source.inputs.Platform)); err != nil {
		return err
	}
	if _, err := s.apply(appenv.Event{Type: appenv.EventProvisioning}); err != nil {
		return err
	}
	order, err := recipe.StartOrder()
	if err != nil {
		return err
	}
	progress("environment %s", s.environment.ID)
	if err := s.networks(ctx); err != nil {
		return err
	}
	if err := s.volumes(ctx); err != nil {
		return err
	}
	for _, forward := range forwards(recipe) {
		if err := s.forward(ctx, forward); err != nil {
			return err
		}
	}
	for _, name := range order {
		if index := slices.IndexFunc(recipe.Services, func(service appenv.Service) bool { return service.Name == name }); index >= 0 {
			progress("start %s", name)
			err = s.service(ctx, recipe.Services[index])
		} else {
			step := recipe.Steps[slices.IndexFunc(recipe.Steps, func(step appenv.Step) bool { return step.Name == name })]
			progress("%s %s", step.Kind, name)
			err = s.step(ctx, step)
		}
		if err != nil {
			return err
		}
	}
	progress("smoke")
	evidence, err := s.runSmoke(ctx)
	if err != nil {
		return err
	}
	if alive, err := s.docker.alive(ctx, s.environment.Owner(), recipe); err != nil || !alive {
		return failure{appenv.ReasonServiceUnhealthy, "a service stopped during the smoke"}
	}
	ready := appenv.Event{Type: appenv.EventReady, Readiness: &appenv.Readiness{Steps: []string{}, Smoke: evidence}}
	for _, service := range recipe.Services {
		ready.Readiness.Services = append(ready.Readiness.Services, service.Name)
	}
	for _, step := range recipe.Steps {
		ready.Readiness.Steps = append(ready.Readiness.Steps, step.Name)
	}
	for _, endpoint := range recipe.Endpoints {
		ready.Endpoints = append(ready.Endpoints, appenv.EndpointOrigin{Name: endpoint.Name, Origin: s.origins[endpoint.Name]})
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	_, err = s.apply(ready)
	return err
}

func (s *session) labels(role string) []string {
	return []string{"--label", environmentLabel + "=" + s.environment.Owner(), "--label", roleLabel + "=" + role}
}

func (s *session) networks(ctx context.Context) error {
	var err error
	// Isolated: the bridge has no address on the host, so workloads reach
	// neither other networks nor services of this machine.
	args := append([]string{"network", "create", "--driver", "bridge", "--internal", "--ipv6=false",
		"--opt", "com.docker.network.bridge.gateway_mode_ipv4=isolated"}, s.labels("network")...)
	if s.inner, err = s.create(ctx, appenv.ResourceNetwork, call{args: append(args, s.name("inner"))}); err != nil {
		return err
	}
	args = append([]string{"network", "create", "--driver", "bridge", "--ipv6=false"}, s.labels("network")...)
	s.outer, err = s.create(ctx, appenv.ResourceNetwork, call{args: append(args, s.name("outer"))})
	return err
}

// storage divides a service's diskMiB. The root file system is read-only and
// every writable mount has a fixed size, so the sum is a hard limit.
type storage struct{ run, temporary, volume int } // KiB, volume is per volume

func divide(service appenv.Service) storage {
	total := service.Resources.DiskMiB << 10
	split := storage{run: min(16<<10, total/8)}
	if len(service.Volumes) == 0 {
		split.temporary = total - split.run
		return split
	}
	split.temporary = min(64<<10, total/8)
	split.volume = (total - split.run - split.temporary) / len(service.Volumes)
	return split
}

func (s *session) volumeName(volume appenv.Volume) string { return s.name("volume-" + volume.Name) }

// volumes creates empty in-memory volumes and one container that keeps them
// mounted: their content lasts only while somebody uses them, and a step can
// end before its service starts.
func (s *session) volumes(ctx context.Context) error {
	var mounts []string
	for _, service := range s.source.recipe.Services {
		size := "o=size=" + strconv.Itoa(divide(service).volume) + "k,nosuid,nodev"
		for _, volume := range service.Volumes {
			args := append([]string{"volume", "create", "--driver", "local", "--opt", "type=tmpfs", "--opt", "device=tmpfs", "--opt", size}, s.labels("volume")...)
			name, err := s.create(ctx, appenv.ResourceVolume, call{args: append(args, s.volumeName(volume))})
			if err != nil {
				return err
			}
			mounts = append(mounts, "--mount", "type=volume,src="+name+",dst=/held/"+volume.Name+",readonly,volume-nocopy")
		}
	}
	if len(mounts) == 0 {
		return nil
	}
	args := append(s.helper(roleHolder, "holder", "none"), mounts...)
	id, err := s.create(ctx, appenv.ResourceContainer, call{args: append(append(args, helperImage), s.untilExpiry("sleep", strconv.Itoa(maxSleep))...)})
	if err != nil {
		return err
	}
	return s.run(ctx, id)
}

const maxSleep = 48 * 3600

// helper is the common part of a helper container's create request. --init
// lets a process that is not PID 1 be ended from inside the container.
func (s *session) helper(role, suffix, network string) []string {
	args := append([]string{"container", "create", "--pull", "never", "--init", "--name", s.name(suffix), "--network", network}, s.labels(role)...)
	return append(append(args, hardening...), "--cap-drop", "ALL", "--user", "65534:65534",
		"--memory", "64m", "--memory-swap", "64m", "--cpus", "0.5")
}

// untilExpiry ends a helper when the environment's lifetime does, whether or
// not anyone cleans up.
func (s *session) untilExpiry(command ...string) []string {
	seconds := max(1, int(s.environment.ExpiresAt.Sub(s.engine.now()).Seconds())+1)
	return append([]string{"timeout", "-s", "KILL", strconv.Itoa(seconds)}, command...)
}

// hardening applies to every container. There are no host mounts, so the
// Docker socket cannot be inside one.
var hardening = []string{
	"--read-only", "--restart", "no", "--no-healthcheck", "--security-opt", "no-new-privileges",
	"--pids-limit", strconv.Itoa(processLimit),
	"--log-driver", "local", "--log-opt", "max-size=1m", "--log-opt", "max-file=1", "--log-opt", "compress=false",
}

// capabilities are those official images need to prepare a data directory
// and give up root.
var capabilities = []string{"CHOWN", "DAC_OVERRIDE", "FOWNER", "KILL", "NET_BIND_SERVICE", "SETGID", "SETUID"}

// forward is one loopback port that leads to a service: an endpoint, or an
// HTTP health check of a port that is not one.
type forward struct {
	name, endpoint, service string
	port                    int
}

func forwards(recipe appenv.Recipe) []forward {
	number := func(service, port string) int {
		for _, candidate := range recipe.Services {
			for _, declared := range candidate.Ports {
				if candidate.Name == service && declared.Name == port {
					return declared.Port
				}
			}
		}
		return 0 // excluded by validation
	}
	var all []forward
	for _, endpoint := range recipe.Endpoints {
		all = append(all, forward{"endpoint-" + endpoint.Name, endpoint.Name, endpoint.Service, number(endpoint.Service, endpoint.Port)})
	}
	for _, service := range recipe.Services {
		if service.Health.HTTP == nil {
			continue
		}
		port := number(service.Name, service.Health.HTTP.Port)
		if !slices.ContainsFunc(all, func(f forward) bool { return f.service == service.Name && f.port == port }) {
			all = append(all, forward{"health-" + service.Name, "", service.Name, port})
		}
	}
	return all
}

// forward starts one forwarder. It exists before its service, because the
// service may need its own origin to start; it connects on each request.
func (s *session) forward(ctx context.Context, f forward) error {
	args := append(s.helper(roleForward, f.name, s.outer), "--publish", "127.0.0.1::"+strconv.Itoa(forwardPort), helperImage)
	id, err := s.create(ctx, appenv.ResourceContainer, call{args: append(args, s.untilExpiry(
		"tcpsvd", "-E", "-c", strconv.Itoa(forwardSessions), "0.0.0.0", strconv.Itoa(forwardPort), "nc", f.service, strconv.Itoa(f.port))...)})
	if err != nil {
		return err
	}
	if _, err := s.docker.quick(ctx, "network", "connect", s.inner, id); err != nil {
		return failure{appenv.ReasonProvider, "a forwarder could not join the environment's network"}
	}
	if err := s.run(ctx, id); err != nil {
		return err
	}
	output, err := s.docker.quick(ctx, "container", "port", id, strconv.Itoa(forwardPort)+"/tcp")
	address, parseErr := netip.ParseAddrPort(output)
	if err != nil || parseErr != nil || !address.Addr().IsLoopback() || address.Port() == 0 {
		return failure{appenv.ReasonProvider, "Docker published no loopback port"}
	}
	origin := "http://" + net.JoinHostPort(address.Addr().String(), strconv.Itoa(int(address.Port())))
	if f.endpoint != "" {
		s.origins[f.endpoint] = origin
	}
	for _, service := range s.source.recipe.Services {
		if service.Name == f.service && service.Health.HTTP != nil && slices.ContainsFunc(service.Ports, func(p appenv.Port) bool {
			return p.Name == service.Health.HTTP.Port && p.Port == f.port
		}) {
			s.probes[f.service] = address
		}
	}
	return nil
}

func (s *session) run(ctx context.Context, id string) error {
	if _, err := s.docker(ctx, call{args: []string{"container", "start", id}}); err != nil {
		return failure{appenv.ReasonProvider, "Docker did not start a container"}
	}
	return nil
}

// values resolves environment entries for one consumer. The recipe's check
// already limits each secret to its declared consumers.
func (s *session) values(entries []appenv.EnvVar) map[string]string {
	values := map[string]string{}
	for _, entry := range entries {
		switch {
		case entry.Value != nil:
			values[entry.Name] = *entry.Value
		case entry.Secret != "":
			values[entry.Name] = s.secrets[entry.Secret]
		default:
			values[entry.Name] = s.origins[entry.Endpoint]
		}
	}
	return values
}

// passable text fits on one line of Docker's environment file format.
func passable(value string) bool {
	return len(value) <= maxSecretBytes && utf8.ValidString(value) && !strings.ContainsFunc(value, unicode.IsControl)
}

func (s *session) secretValues() []string {
	var values []string
	for _, value := range s.secrets {
		values = append(values, value)
	}
	slices.SortFunc(values, func(a, b string) int { return len(b) - len(a) })
	return values
}

// workload creates one container of a service's artifact. Environment values
// go through standard input: they appear in no argument and no file.
func (s *session) workload(ctx context.Context, role, name string, service appenv.Service, entries []appenv.EnvVar, flags, command []string) (string, error) {
	var environment strings.Builder
	for name, value := range s.values(entries) {
		environment.WriteString(name + "=" + value + "\n")
	}
	size, resources := divide(service), service.Resources
	// Storage is memory here, so the two limits are enforced as one sum.
	memory := strconv.Itoa(resources.MemoryMiB+resources.DiskMiB) + "m"
	args := append([]string{"container", "create", "--pull", "never", "--platform", string(s.source.inputs.Platform),
		"--name", s.name(role + "-" + name), "--network", s.inner, "--env-file", "/dev/stdin"}, s.labels(role)...)
	args = append(args, hardening...)
	args = append(args, "--cap-drop", "ALL")
	for _, capability := range capabilities {
		args = append(args, "--cap-add", capability)
	}
	args = append(args, "--memory", memory, "--memory-swap", memory, "--cpus", fmt.Sprintf("%d.%03d", resources.CPUMillis/1000, resources.CPUMillis%1000))
	if !slices.ContainsFunc(service.Volumes, func(v appenv.Volume) bool { return v.Path == "/tmp" }) {
		args = append(args, "--tmpfs", "/tmp:rw,nosuid,nodev,size="+strconv.Itoa(size.temporary)+"k")
	}
	args = append(args, "--tmpfs", "/run:rw,nosuid,nodev,size="+strconv.Itoa(size.run)+"k")
	for _, volume := range service.Volumes {
		args = append(args, "--mount", "type=volume,src="+s.volumeName(volume)+",dst="+volume.Path)
	}
	args = append(append(args, flags...), s.images[service.Name])
	return s.create(ctx, appenv.ResourceContainer, call{args: append(args, command...), stdin: strings.NewReader(environment.String())})
}

func (s *session) service(ctx context.Context, service appenv.Service) error {
	flags, command := []string{"--network-alias", service.Name}, []string(nil)
	if service.Start != nil {
		command = service.Start.Args
		if service.Start.Workdir != "" {
			flags = append(flags, "--workdir", service.Start.Workdir)
		}
	}
	id, err := s.workload(ctx, roleService, service.Name, service, service.Environment, flags, command)
	if err != nil {
		return err
	}
	if err := s.run(ctx, id); err != nil {
		return err
	}
	limit, cancel := context.WithTimeout(ctx, time.Duration(service.Health.TimeoutSeconds)*time.Second)
	defer cancel()
	for {
		running, _, err := s.inspect(ctx, id, service.Name)
		if err != nil {
			return err
		}
		if !running {
			s.logs(ctx, id, service.Name)
			return failure{appenv.ReasonServiceUnhealthy, service.Name + " exited"}
		}
		if s.healthy(limit, id, service) {
			return nil
		}
		select {
		case <-limit.Done():
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			s.logs(ctx, id, service.Name)
			return failure{appenv.ReasonServiceUnhealthy, service.Name + " was not healthy within timeoutSeconds"}
		case <-time.After(time.Duration(service.Health.IntervalSeconds) * time.Second):
		}
	}
}

func (s *session) healthy(ctx context.Context, id string, service appenv.Service) bool {
	health := service.Health
	if health.HTTP != nil {
		return probe(ctx, s.probes[service.Name], health.HTTP.Path, health.HTTP.Status)
	}
	args := []string{"container", "exec"}
	if health.Command.Workdir != "" {
		args = append(args, "--workdir", health.Command.Workdir)
	}
	_, err := s.docker(ctx, call{args: append(append(args, id), health.Command.Args...), output: io.Discard})
	return err == nil
}

// probe asks the loopback forwarder directly, without a proxy or redirect.
// The recipe supplies only a path. Keep it separate from the destination
// even if a future caller omits recipe validation.
func probe(ctx context.Context, address netip.AddrPort, path string, status int) bool {
	if !address.Addr().IsLoopback() || address.Port() == 0 || !strings.HasPrefix(path, "/") ||
		strings.HasPrefix(path, "//") || strings.ContainsAny(path, "?#\\") {
		return false
	}
	relative, err := url.ParseRequestURI(path)
	if err != nil {
		return false
	}
	target := url.URL{Scheme: "http", Host: address.String(), Path: relative.Path, RawPath: relative.RawPath}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return false
	}
	client := http.Client{
		Transport:     &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Do(request)
	if err != nil {
		return false
	}
	_ = response.Body.Close()
	return response.StatusCode == status
}

// inspect reads a container's state. A memory kill is a failure of its own.
func (s *session) inspect(ctx context.Context, id, name string) (running bool, code int, err error) {
	output, err := s.docker.quick(ctx, "container", "inspect", "--format", "{{.State.Running}} {{.State.OOMKilled}} {{.State.ExitCode}}", id)
	fields := strings.Fields(output)
	if err != nil || len(fields) != 3 {
		return false, 0, failure{appenv.ReasonProvider, "the state of " + name + " is unknown"}
	}
	if code, err = strconv.Atoi(fields[2]); err != nil {
		return false, 0, failure{appenv.ReasonProvider, "the state of " + name + " is unknown"}
	}
	if fields[1] == "true" && fields[0] != "true" {
		s.logs(ctx, id, name)
		return false, code, failure{appenv.ReasonResourceLimit, name + " exceeded its memory and storage limit"}
	}
	return fields[0] == "true", code, nil
}

// step runs one command once, as the container's own process: the image's
// entry point does not apply.
func (s *session) step(ctx context.Context, step appenv.Step) error {
	service := s.source.recipe.Services[slices.IndexFunc(s.source.recipe.Services, func(service appenv.Service) bool { return service.Name == step.Service })]
	flags := []string{"--entrypoint", step.Command.Args[0]}
	if step.Command.Workdir != "" {
		flags = append(flags, "--workdir", step.Command.Workdir)
	}
	id, err := s.workload(ctx, roleStep, step.Name, service, step.Environment, flags, step.Command.Args[1:])
	if err != nil {
		return err
	}
	if err := s.run(ctx, id); err != nil {
		return err
	}
	limit, cancel := context.WithTimeout(ctx, time.Duration(step.TimeoutSeconds)*time.Second)
	defer cancel()
	if _, err := s.docker(limit, call{args: []string{"container", "wait", id}}); err != nil {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		s.logs(ctx, id, step.Name)
		if limit.Err() != nil {
			return failure{appenv.ReasonStepFailed, step.Name + " did not finish within timeoutSeconds"}
		}
		return failure{appenv.ReasonProvider, "the result of " + step.Name + " is unknown"}
	}
	running, code, err := s.inspect(ctx, id, step.Name)
	if err != nil {
		return err
	}
	if running || code != 0 {
		s.logs(ctx, id, step.Name)
		return failure{appenv.ReasonStepFailed, fmt.Sprintf("%s exited with status %d", step.Name, code)}
	}
	return nil
}

// logs shows the end of a container's output if the operator asked for it.
func (s *session) logs(ctx context.Context, id, name string) {
	if s.engine.options.Output == nil {
		return
	}
	output := &tail{limit: s.source.recipe.Limits.DiagnosticBytes}
	_, _ = s.docker.quickCall(ctx, call{args: []string{"container", "logs", "--tail", "200", id}, output: output})
	s.engine.show(name, output, s.secretValues())
}
