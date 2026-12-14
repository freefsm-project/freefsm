//go:build linux || freebsd

package backup

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

// A separate process owns exactly one tool tree; wait4(-1) here cannot
// consume the exit status of any other application subprocess. No installed
// helper, new PATH rule, or operator-facing command is required.
const toolGuardian = "freefsm-internal-postgres-tool-guardian"

func init() {
	if os.Args[0] == toolGuardian {
		os.Exit(guardTool())
	}
}

func (m *Manager) runTool(ctx context.Context, cmd *exec.Cmd) error {
	if cmd.Err != nil { // preserve the result of resolving the actual tool on PATH
		return cmd.Err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	lease, err := m.toolLease()
	if err != nil {
		return err
	}
	defer lease.Close()
	lifetime, owner, err := os.Pipe()
	if err != nil {
		return err
	}
	defer lifetime.Close()
	defer owner.Close()
	cmd.Args = append([]string{toolGuardian, cmd.Path}, cmd.Args...)
	cmd.Path = executable
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.ExtraFiles = []*os.File{lifetime, lease}
	cmd.Cancel = owner.Close // cancellation and abrupt owner death both produce EOF
	return cmd.Run()
}

func guardTool() int {
	if len(os.Args) < 3 || acquireReaper() != nil {
		return 125
	}
	// Never inherit SIG_IGN/automatic reaping for SIGCHLD: the direct child
	// must retain its process group identifier until we explicitly wait.
	childSignals := make(chan os.Signal, 1)
	signal.Notify(childSignals, syscall.SIGCHLD)
	defer signal.Stop(childSignals)
	parent := os.NewFile(3, "service-lifetime")
	lease := os.NewFile(4, "tool-lease")
	// On a normal exit the owner still holds its writer until cmd.Wait.
	// os.Exit closes fd 3; synchronously closing it while the reader goroutine
	// is in a blocking read would create a cycle with the owner's wait.
	defer lease.Close()
	// Only the guardian observes EOF. The actual tool and any wrappers do
	// not depend on inheriting a particular descriptor to receive a kill.
	syscall.CloseOnExec(3)
	syscall.CloseOnExec(4)
	child := &exec.Cmd{Path: os.Args[1], Args: os.Args[2:],
		Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
		SysProcAttr: &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}, ExtraFiles: []*os.File{lease}}
	if err := child.Start(); err != nil {
		return 125
	}
	pid := child.Process.Pid
	parentGone := make(chan struct{})
	go func() {
		var unused [1]byte
		_, _ = parent.Read(unused[:])
		close(parentGone)
	}()
	exited := make(chan error, 1)
	go func() {
		for {
			err := observeExit(pid)
			if !errors.Is(err, syscall.EINTR) {
				exited <- err
				return
			}
		}
	}()
	var observeErr error
	select {
	case <-parentGone:
	case observeErr = <-exited:
	}
	// WNOWAIT retains the direct child (and thus its PID/PGID) until this
	// signal has been sent. Even an early-exiting wrapper cannot cause a
	// recycled identifier to target a different process group.
	groupErr := syscall.Kill(-pid, syscall.SIGKILL)
	// The wrapper could have changed its own group. It is still our
	// unreaped direct child; don't wait forever for it to exit voluntarily.
	_ = child.Process.Kill()
	_ = child.Wait()
	// Orphaned grandchildren are adopted here, not by host init. Keep the
	// restart fence until every tool descendant has been waited for.
	descendantsSucceeded := true
	for {
		var status syscall.WaitStatus
		reaped, err := syscall.Wait4(-1, &status, syscall.WNOHANG, nil)
		if errors.Is(err, syscall.ECHILD) {
			break
		}
		if err != nil && !errors.Is(err, syscall.EINTR) {
			return 125
		}
		// A child already killed with its process group may be a zombie at
		// the first wait. Also remember live children requiring a separate
		// kill. Neither outcome permits a successful wrapper to certify SQL.
		if err == nil && (reaped == 0 || !status.Exited() || status.ExitStatus() != 0) {
			descendantsSucceeded = false
		}
		if err == nil && reaped == 0 {
			// A wrapper can put a child into another process group. The
			// reaper owns that subtree too. Don't block waiting for it to
			// exit voluntarily, and don't release the fence on a lookup race.
			killAdopted()
			time.Sleep(10 * time.Millisecond)
		}
	}
	if (groupErr != nil && !errors.Is(groupErr, syscall.ESRCH)) || observeErr != nil || child.ProcessState == nil || child.ProcessState.ExitCode() < 0 {
		return 125
	}
	code := child.ProcessState.ExitCode()
	if code == 0 && !descendantsSucceeded {
		return 125
	}
	return code
}
