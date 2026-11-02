//go:build !windows

package codeql

import (
	"os/exec"
	"syscall"
)

// setProcessGroup puts the command in its own process group.
//
// The codeql launcher is a shell script that forks a JVM rather than exec'ing
// it, so the JVM is a grandchild. Killing only the direct child leaves the JVM
// running, still holding the inherited stderr pipe, which both wastes the
// machine and blocks Wait until the JVM finishes on its own. A process group
// lets the whole tree be signalled at once.
func setProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

// killProcessTree signals the command's entire process group.
func killProcessTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	// A negative pid addresses the group whose leader has that pid.
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
		return cmd.Process.Kill() // fall back to the direct child
	}
	return nil
}
