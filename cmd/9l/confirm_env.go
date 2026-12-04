package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"

	"github.com/Quality-Max/9lives-runner/internal/confirm"
)

const maxConfirmEnvFileBytes = 256 << 10

// All three inputs track argument presence, even for an explicitly empty value.
func validateConfirmMode(unfixed, unfixedEnv, fixedEnv, revisionArgs bool) error {
	if unfixedEnv || fixedEnv {
		if !unfixedEnv || !fixedEnv || revisionArgs {
			return errors.New("supply both environment variants without revision arguments")
		}
		return nil
	}
	if !unfixed {
		return errors.New("unfixed is required in revision mode")
	}
	return nil
}

func loadConfirmEnv(path string, passEnv []string) (mcpCallEnv, error) {
	// Reject named pipes and devices before opening user-selected input.
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return mcpCallEnv{}, errors.New("environment input must be a readable regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return mcpCallEnv{}, errors.New("environment file could not be opened")
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxConfirmEnvFileBytes+1))
	if err != nil || len(raw) > maxConfirmEnvFileBytes || !json.Valid(raw) {
		return mcpCallEnv{}, errors.New("environment file must contain one JSON object within 256 KiB")
	}
	return resolveEnvironment(raw, passEnv, func(string) bool { return true })
}

type confirmEnvironments struct {
	unfixed mcpCallEnv
	fixed   mcpCallEnv
}

// Fresh per comparison. Identical sets in one report have identical digests,
// but an observer cannot test guesses offline or correlate values across reports.
func environmentEvidence(pair confirmEnvironments) (*confirm.Environment, *confirm.Environment, error) {
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return nil, nil, errors.New("environment digest key could not be generated")
	}
	describe := func(env mcpCallEnv) *confirm.Environment {
		mac := hmac.New(sha256.New, key[:])
		names := slices.Compact(append([]string{}, env.Names...))
		// JSON preserves presence (a missing entry versus an empty string)
		// and encodes map keys in sorted order.
		_ = json.NewEncoder(mac).Encode([]any{names, env.Values})
		return &confirm.Environment{
			Names: names, Digest: hex.EncodeToString(mac.Sum(nil)),
		}
	}
	return describe(pair.unfixed), describe(pair.fixed), nil
}
