package platform

import (
	"errors"
	"os/exec"
	"time"

	"github.com/3shu/client-ai/internal/i18n"
)

const waitDelay = 5 * time.Second

// Process is a child started with Start. Its descendants belong to it:
// Terminate ends all of them, and any still running when the child exits
// are ended too, so nothing is left behind.
//
// Not for an interactive Claude Code: on Unix the child gets its own process
// group, which is not the terminal's foreground group. See RunInteractive.
type Process struct {
	cmd  *exec.Cmd
	sys  processSys
	done chan struct{}
	err  error
}

// Start prepares cmd so that it and its descendants can be ended
// together, and starts it.
func Start(cmd *exec.Cmd) (*Process, error) {
	if cmd.Process != nil {
		return nil, errors.New(i18n.T("platform.Start: the command was already started", "platform.Start: el comando ya se había iniciado"))
	}
	prepare(cmd)
	if cmd.WaitDelay == 0 {
		// A descendant that keeps the child's output pipes open must not
		// keep Wait, and with it the cleanup, from returning.
		cmd.WaitDelay = waitDelay
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &Process{cmd: cmd, done: make(chan struct{})}
	if err := p.sys.attach(cmd); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, err
	}
	go func() {
		p.err = cmd.Wait()
		p.sys.release(cmd)
		close(p.done)
	}()
	return p, nil
}

// Pid returns the child's process id.
func (p *Process) Pid() int { return p.cmd.Process.Pid }

// Done is closed when the child has exited.
func (p *Process) Done() <-chan struct{} { return p.done }

// Wait waits for the child to exit and returns its result.
func (p *Process) Wait() error {
	<-p.done
	return p.err
}

// Terminate asks the child to finish (SIGTERM to its group on Unix,
// CTRL_BREAK on Windows), waits up to grace, and then kills it and its
// descendants. It returns once the child has exited.
func (p *Process) Terminate(grace time.Duration) error {
	select {
	case <-p.done:
		return nil
	default:
	}
	if err := p.sys.interrupt(p.cmd); err == nil {
		t := time.NewTimer(grace)
		defer t.Stop()
		select {
		case <-p.done:
			return nil
		case <-t.C:
		}
	}
	if err := p.sys.kill(p.cmd); err != nil {
		select {
		case <-p.done: // it exited in the meantime
		default:
			return err
		}
	}
	<-p.done
	return nil
}
