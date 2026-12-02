//go:build unix

package runner

import "syscall"

// A file replaced by a FIFO between stat and open must not block capture.
const provenanceInputOpenFlags = syscall.O_RDONLY | syscall.O_NONBLOCK
