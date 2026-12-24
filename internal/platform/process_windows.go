//go:build windows

package platform

import (
	"fmt"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/3shu/client-ai/internal/i18n"
)

// processSys holds a job object that contains the child and everything it
// starts. Closing the job ends them all.
type processSys struct {
	mu  sync.Mutex
	job windows.Handle
}

// prepare starts the child in a new process group so that CTRL_BREAK can
// be sent to it alone.
func prepare(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NEW_PROCESS_GROUP
}

// attach puts the started child in a job that kills its members when the
// last handle closes. A process the child starts before this call is not
// in the job; os/exec cannot start it suspended.
func (s *processSys) attach(cmd *exec.Cmd) error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return fmt.Errorf(i18n.T("create job object: %w", "no se pudo crear el grupo de procesos (job object): %w"), err)
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return fmt.Errorf(i18n.T("configure job object: %w", "no se pudo configurar el grupo de procesos (job object): %w"), err)
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		windows.CloseHandle(job)
		return fmt.Errorf(i18n.T("open process %d: %w", "no se pudo abrir el proceso %d: %w"), cmd.Process.Pid, err)
	}
	defer windows.CloseHandle(h)
	if err := windows.AssignProcessToJobObject(job, h); err != nil {
		windows.CloseHandle(job)
		return fmt.Errorf(i18n.T("assign process %d to job object: %w", "no se pudo añadir el proceso %d al grupo de procesos (job object): %w"), cmd.Process.Pid, err)
	}
	s.mu.Lock()
	s.job = job
	s.mu.Unlock()
	return nil
}

// release closes the job, which ends any descendant still running.
func (s *processSys) release(*exec.Cmd) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job != 0 {
		windows.CloseHandle(s.job)
		s.job = 0
	}
}

func (s *processSys) interrupt(cmd *exec.Cmd) error {
	return windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(cmd.Process.Pid))
}

func (s *processSys) kill(cmd *exec.Cmd) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job == 0 {
		return nil // already released: the child exited
	}
	return windows.TerminateJobObject(s.job, 1)
}
