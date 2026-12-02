//go:build !unix

package runner

import "os"

const provenanceInputOpenFlags = os.O_RDONLY
