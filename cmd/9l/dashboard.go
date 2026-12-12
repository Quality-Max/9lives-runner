package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Quality-Max/9lives-runner/internal/report/view"
	"github.com/Quality-Max/9lives-runner/internal/runner"
)

// The dashboard lists at most this many runs, the most recently changed.
const dashboardMaxRuns = 200

// Seconds after which a page of unfinished work reloads itself.
const (
	dashboardRunRefresh   = 2
	dashboardIndexRefresh = 5
)

// dashboardCommand is `9l dashboard`: a read-only web view of the runs saved
// in a receipt directory, served on this machine's loopback interface until
// the command is interrupted.
func dashboardCommand(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("dashboard", flag.ContinueOnError)
	fs.SetOutput(errOut)
	receiptDir := fs.String("receipt-dir", defaultReceipts, "directory containing run state")
	port := fs.Int("port", 0, "loopback port to listen on; 0 lets the system choose a free one")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(errOut, "9l: dashboard takes no arguments; choose the runs with --receipt-dir")
		return exitUsage
	}
	if *port < 0 || *port > 65535 {
		fmt.Fprintln(errOut, "9l: --port must be between 0 and 65535")
		return exitUsage
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(*port)))
	if err != nil {
		fmt.Fprintf(errOut, "9l: dashboard: cannot listen on 127.0.0.1:%d: %v\n", *port, err)
		return exitUsage
	}
	token, err := newDashboardToken()
	if err != nil {
		_ = listener.Close()
		fmt.Fprintln(errOut, "9l: dashboard: no random source for the page address")
		return exitIncomplete
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	address := listener.Addr().(*net.TCPAddr)
	fmt.Fprintf(out, "9l dashboard: http://127.0.0.1:%d/%s/\n", address.Port, token)
	fmt.Fprintf(out, "  showing runs in %s, read-only, on this machine only; the address works until this command stops (Ctrl-C)\n", shownPath(*receiptDir))
	if err := serveDashboard(ctx, listener, newDashboardHandler(*receiptDir, token, address.Port)); err != nil {
		fmt.Fprintf(errOut, "9l: dashboard: %v\n", err)
		return exitIncomplete
	}
	return exitPassed
}

// newDashboardToken is the unguessable first path segment of every dashboard
// address, new on every start, so another local user or page that finds the
// port still cannot read the runs.
func newDashboardToken() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// serveDashboard serves until the context ends, then lets open requests
// finish for a moment.
func serveDashboard(ctx context.Context, listener net.Listener, handler http.Handler) error {
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10}
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(listener) }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	closing, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := server.Shutdown(closing); err != nil {
		_ = server.Close()
	}
	return nil
}

// newDashboardHandler serves the list of runs at /<token>/, one run at
// /<token>/run/<run-id>, and the copies its receipts list as kept
// attachments at /<token>/run/<run-id>/attachment/<attempt-id>/<n>, and
// nothing else. A request is answered only when
// it is a GET or HEAD, names this listener as its host (so a page on another
// site cannot reach it through a DNS name it controls) and carries the
// token. Every response forbids scripts, framing, caching and referrers.
func newDashboardHandler(receiptDir, token string, port int) http.Handler {
	hosts := map[string]bool{"127.0.0.1:" + strconv.Itoa(port): true, "localhost:" + strconv.Itoa(port): true}
	prefix := "/" + token + "/"
	renderSlots := make(chan struct{}, 2)
	index := dashboardRunIndex{receiptDir: receiptDir}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("X-Frame-Options", "DENY")
		header.Set("Referrer-Policy", "no-referrer")
		header.Set("Cache-Control", "no-store")
		header.Set("Cross-Origin-Resource-Policy", "same-origin")
		refuse := func(code int) { http.Error(w, http.StatusText(code), code) }
		switch {
		case !hosts[r.Host]:
			refuse(http.StatusForbidden)
			return
		case r.Method != http.MethodGet && r.Method != http.MethodHead:
			header.Set("Allow", "GET, HEAD")
			refuse(http.StatusMethodNotAllowed)
			return
		case len(r.URL.Path) < len(prefix) || subtle.ConstantTimeCompare([]byte(r.URL.Path[:len(prefix)]), []byte(prefix)) != 1:
			refuse(http.StatusNotFound)
			return
		}
		select {
		case renderSlots <- struct{}{}:
			defer func() { <-renderSlots }()
		default:
			refuse(http.StatusServiceUnavailable)
			return
		}
		autoRefresh := r.URL.Query().Get("refresh") != "off"
		var content []byte
		var err error
		rest := r.URL.Path[len(prefix):]
		if parts := strings.Split(rest, "/"); len(parts) == 5 && parts[0] == "run" && parts[2] == "attachment" {
			serveKeptAttachment(w, r, receiptDir, parts[1], parts[3], parts[4])
			return
		}
		switch {
		case rest == "":
			content, err = index.render(autoRefresh)
		case strings.HasPrefix(rest, "run/") && !strings.Contains(rest[len("run/"):], "/"):
			content, err = dashboardRun(receiptDir, rest[len("run/"):], autoRefresh)
		default:
			err = runner.ErrRunNotFound
		}
		if err != nil {
			// Whatever is wrong with a run's files, the answer names nothing.
			refuse(http.StatusNotFound)
			return
		}
		header.Set("Content-Type", "text/html; charset=utf-8")
		header.Set("Content-Length", strconv.Itoa(len(content)))
		if r.Method == http.MethodGet {
			_, _ = w.Write(content)
		}
	})
}

// serveKeptAttachment answers /<token>/run/<run-id>/attachment/<attempt-id>/<n>
// with the n-th attachment of that attempt's failed tests, only when its
// receipt says 9l kept a copy and the copy still has the recorded size and
// SHA-256. It is always a download, never a page: the browser neither shows
// nor runs it.
func serveKeptAttachment(w http.ResponseWriter, r *http.Request, receiptDir, runID, attemptID, position string) {
	index, err := strconv.Atoi(position)
	if err != nil || index < 0 || strconv.Itoa(index) != position {
		http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
		return
	}
	file, attachment, err := runner.OpenKeptAttachment(receiptDir, runID, attemptID, index)
	if err != nil {
		// Whatever is wrong, the answer names nothing.
		http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
		return
	}
	defer file.Close()
	// OpenKeptAttachment accepted this base name: digits, a dash and safe
	// characters only.
	name := path.Base(filepath.ToSlash(attachment.Path))
	header := w.Header()
	header.Set("Content-Type", "application/octet-stream")
	header.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	header.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	http.ServeContent(w, r, "", time.Time{}, file)
}

type dashboardRunIndex struct {
	receiptDir string
	mu         sync.Mutex
	previous   map[string]runner.DashboardIndexRun
}

// render lists the runs of the receipt directory, newest first. The
// directory is untrusted: only real directories whose names are run IDs with
// a readable plan are listed, and the rest are counted.
func (index *dashboardRunIndex) render(autoRefresh bool) ([]byte, error) {
	index.mu.Lock()
	defer index.mu.Unlock()
	page := view.Index{ReceiptDir: shownPath(index.receiptDir), CLIVersion: version}
	if autoRefresh {
		page.Refresh = dashboardIndexRefresh
	}
	entries, err := os.ReadDir(index.receiptDir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	type candidate struct {
		name    string
		changed time.Time
	}
	var candidates []candidate
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "run-") {
			continue
		}
		if info, err := entry.Info(); err == nil {
			candidates = append(candidates, candidate{entry.Name(), info.ModTime()})
		}
	}
	sort.Slice(candidates, func(a, b int) bool {
		if !candidates[a].changed.Equal(candidates[b].changed) {
			return candidates[a].changed.After(candidates[b].changed)
		}
		return candidates[a].name > candidates[b].name
	})
	if len(candidates) > dashboardMaxRuns {
		page.Omitted, candidates = len(candidates)-dashboardMaxRuns, candidates[:dashboardMaxRuns]
	}
	next := make(map[string]runner.DashboardIndexRun, len(candidates))
	for _, item := range candidates {
		row, err := runner.LoadDashboardIndexRun(index.receiptDir, item.name, index.previous[item.name])
		if err != nil {
			page.Unreadable++
			continue
		}
		next[item.name] = row
		page.Runs = append(page.Runs, view.IndexRun{RunID: row.RunID, State: row.State,
			PlannedJobs: row.PlannedJobs, CreatedAt: row.CreatedAt, Result: row.Result})
	}
	index.previous = next
	sort.SliceStable(page.Runs, func(a, b int) bool { return page.Runs[a].CreatedAt.After(page.Runs[b].CreatedAt) })
	return view.RenderIndex(page)
}

// dashboardRun draws one run. A run with a result gets the page `--view`
// writes; one without gets its plan and events so far, and reloads.
func dashboardRun(receiptDir, runID string, autoRefresh bool) ([]byte, error) {
	status, events, err := runner.LoadDashboardRun(receiptDir, runID)
	if err != nil {
		return nil, err
	}
	summary := runner.RunSummary{
		RunID: status.RunID, StartedAt: status.Plan.CreatedAt, Outcome: runner.OutcomeIncomplete,
		PlannedJobs: len(status.Plan.Jobs), SkippedInputs: len(status.Plan.Skipped), Skipped: status.Plan.Skipped,
	}
	if status.Result != nil {
		summary = *status.Result
	}
	live := status.Result == nil && (status.State == view.StateRunning || status.State == view.StateCanceling)
	input, err := runViewInput(summary, receiptDir, status.Plan, events, !live, dashboardAttachmentLink(runID))
	if err != nil {
		return nil, err
	}
	input.Index = "../"
	if !autoRefresh {
		input.Index += "?refresh=off"
	}
	if live {
		input.State = status.State
		if autoRefresh {
			input.Refresh = dashboardRunRefresh
		}
	} else if status.State == "interrupted" {
		input.State = status.State
		input.Sentence = "The run stopped before saving a final result."
	}
	return view.Render(input)
}
