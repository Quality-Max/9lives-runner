package main

import (
	"fmt"
	"slices"

	"github.com/Quality-Max/9lives-runner/internal/adapters/playwrightsdk"
)

// Flag parsing normally prints the value in errors. Defer validation until
// after parsing so an accidentally supplied URL with credentials stays private.
type browserOriginFlags struct {
	origins []string
	invalid bool
}

func (f *browserOriginFlags) String() string { return "" }

func (f *browserOriginFlags) Set(raw string) error {
	origin, err := playwrightsdk.CanonicalOrigin(raw)
	if err != nil {
		f.invalid = true
	} else if !slices.Contains(f.origins, origin) {
		if len(f.origins) == 32 {
			f.invalid = true
		} else {
			f.origins = append(f.origins, origin)
		}
	}
	return nil
}

func (f *browserOriginFlags) validate() error {
	if f.invalid {
		return fmt.Errorf("--allow-origin needs bare http, https, ws or wss origins (up to 32 distinct origins)")
	}
	slices.Sort(f.origins)
	return nil
}
