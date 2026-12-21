//go:build !windows

package platform

import (
	"errors"
	"os/exec"
	"syscall"
)

type processSys struct{}

// prepare puts the child in a new process group whose id is its pid, so a
// signal to -pid reaches it and every descendant that did not leave.
func prepare(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	cmd.SysProcAttr.Pgid = 0
}

func (processSys) attach(*exec.Cmd) error { return nil }

// release ends what is left of the group once the child has exited. The
// group id cannot be reused while any member is alive.
func (processSys) release(cmd *exec.Cmd) {
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}

func (processSys) interrupt(cmd *exec.Cmd) error {
	return signalGroup(cmd, syscall.SIGTERM)
}

func (processSys) kill(cmd *exec.Cmd) error {
	return signalGroup(cmd, syscall.SIGKILL)
}

func signalGroup(cmd *exec.Cmd, sig syscall.Signal) error {
	err := syscall.Kill(-cmd.Process.Pid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}
