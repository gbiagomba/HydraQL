//go:build windows

package codeql

import "os/exec"

// setProcessGroup is a no-op on Windows, which has no process groups in the
// POSIX sense. WaitDelay still bounds how long Wait blocks on a grandchild
// holding an inherited pipe.
func setProcessGroup(cmd *exec.Cmd) {}

// killProcessTree kills the direct child. A surviving grandchild is handled by
// WaitDelay rather than by signalling a group.
func killProcessTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}
