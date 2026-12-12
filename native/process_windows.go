package native

import "os/exec"

// No native driver toolchains are run on Windows.
func ownProcess(cmd *exec.Cmd) {}
