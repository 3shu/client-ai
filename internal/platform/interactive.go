package platform

import (
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

// RunInteractive runs cmd with this process's terminal and returns its exit
// code. The child stays in the same process group, so the terminal gives it
// the keyboard, Ctrl+C and Ctrl+Z as if the user had started it. Ctrl+C is
// for the child: this process ignores it and waits. A request to finish is
// passed on.
//
// On Unix the processes that the child leaves behind are not ended; on
// Windows its job object ends them.
func RunInteractive(cmd *exec.Cmd) (int, error) {
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	sig := make(chan os.Signal, 4)
	// Before starting: a signal in between would end only this process.
	signal.Notify(sig, append([]os.Signal{os.Interrupt}, forwarded...)...)
	defer signal.Stop(sig)

	if err := cmd.Start(); err != nil {
		return 0, err
	}
	var sys processSys
	if err := sys.attach(cmd); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return 0, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	for {
		select {
		case s := <-sig:
			if s != os.Interrupt {
				_ = cmd.Process.Signal(s)
			}
		case err := <-done:
			finishInteractive(&sys, cmd)
			if _, isExit := err.(*exec.ExitError); err != nil && !isExit {
				return 0, err
			}
			if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
				return 128 + int(ws.Signal()), nil // as shells do
			}
			return cmd.ProcessState.ExitCode(), nil
		}
	}
}
