// Package reclaim owns the private scratch namespace and its on-disk leases.
package reclaim

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"
)

const (
	StaleAfter          = 10 * time.Second
	ScreenshotRetention = 7 * 24 * time.Hour
	MaxEntries          = 4096
)

type Kind string

const (
	Parser     Kind = "assessment-parser"
	Analyzer   Kind = "assessment-helper"
	Browser    Kind = "browser-helper"
	Screenshot Kind = "scan-screenshot"
	Proof      Kind = "proof"
	Evidence   Kind = "attempt-evidence"
	GoalSocket Kind = "goal-socket"
	// NativeSocket holds a native driver's sockets, such as the Android
	// emulator's console socket, apart from the deeper attempt scratch.
	NativeSocket Kind = "native-socket"
	Provider     Kind = "provider"
	Decision     Kind = "decision"
	// Environment holds a build context and the Docker client's own
	// configuration while a local application environment is worked on.
	Environment Kind = "environment"
)

func (kind Kind) valid() bool {
	switch kind {
	case Parser, Analyzer, Browser, Screenshot, Proof, Evidence, GoalSocket, NativeSocket, Provider, Decision, Environment:
		return true
	}
	return false
}

type runKey struct{}

func WithRunID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, runKey{}, id)
}

func New(ctx context.Context, kind Kind) (*Scratch, error) {
	if !kind.valid() {
		return nil, fmt.Errorf("unknown scratch kind")
	}
	id, _ := ctx.Value(runKey{}).(string)
	return newScratch(kind, id)
}

type Scratch struct {
	Path    string
	release func(retain bool) error
}

func (s *Scratch) Close() { _ = s.release(false) }

// Retain releases the lease but keeps the screenshot for ScreenshotRetention.
func (s *Scratch) Retain() error { return s.release(true) }

type Action struct {
	Path      string
	Operation string
}

type Report struct {
	Actions []Action
	Skipped int
	Limited bool
}

func fallbackScratch(kind Kind) (*Scratch, error) {
	path, err := os.MkdirTemp("", "9lives-"+string(kind)+"-")
	if err != nil {
		return nil, err
	}
	var once sync.Once
	return &Scratch{Path: path, release: func(retain bool) error {
		once.Do(func() {
			if retain {
				return
			}
			// Windows refuses to remove a file until the last handle to it
			// closes, which can be shortly after its process was stopped.
			for deadline := time.Now().Add(3 * time.Second); os.RemoveAll(path) != nil && time.Now().Before(deadline); {
				time.Sleep(50 * time.Millisecond)
			}
		})
		return nil
	}}, nil
}
