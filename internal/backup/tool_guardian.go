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

	"golang.org/x/sys/unix"
)

// A separate process owns exactly one tool tree; wait4(-1) here cannot
// consume the exit status of any other application subprocess. No installed
// helper, new PATH rule, or operator-facing command is required.
const toolGuardian = "--freefsm-internal-postgres-tool-guardian-v1"
const guardianHello = "freefsm-guardian:1\n"

func init() {
	if len(os.Args) > 1 && os.Args[1] == toolGuardian {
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
	// FreeBSD may substitute the executable path for a longer argv[0].
	// Only the first argument selects the protocol. Keep the target's path
	// separate from its original argv, as exec.Cmd does.
	if _, err := owner.WriteString(guardianHello); err != nil {
		return err
	}
	cmd.Args = append([]string{executable, toolGuardian, cmd.Path}, cmd.Args...)
	cmd.Path = executable
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.ExtraFiles = []*os.File{lifetime, lease}
	cmd.Cancel = owner.Close // cancellation and abrupt owner death both produce EOF
	return cmd.Run()
}

func validGuardianDescriptors() bool {
	var lifetime, lease unix.Stat_t
	if unix.Fstat(3, &lifetime) != nil || lifetime.Mode&unix.S_IFMT != unix.S_IFIFO ||
		unix.Fstat(4, &lease) != nil || lease.Mode&unix.S_IFMT != unix.S_IFREG {
		return false
	}
	flags, err := unix.FcntlInt(4, unix.F_GETFL, 0)
	if err != nil || flags&unix.O_ACCMODE != unix.O_RDWR {
		return false
	}
	// The owner writes the entire greeting before exec. A stray invocation,
	// including one with unrelated open descriptors, must not wait for input
	// or start a child. Status flags belong to the shared open file
	// description: restore O_NONBLOCK only if this probe changed it.
	lifetimeFlags, err := unix.FcntlInt(3, unix.F_GETFL, 0)
	if err != nil {
		return false
	}
	wasBlocking := lifetimeFlags&unix.O_NONBLOCK == 0
	if wasBlocking && unix.SetNonblock(3, true) != nil {
		return false
	}
	var message [len(guardianHello) + 1]byte
	var n int
	for {
		n, err = unix.Read(3, message[:])
		if !errors.Is(err, unix.EINTR) {
			break
		}
	}
	if wasBlocking && unix.SetNonblock(3, false) != nil {
		return false
	}
	return err == nil && n == len(guardianHello) && string(message[:n]) == guardianHello
}

func guardTool() int {
	if len(os.Args) < 4 || os.Args[2] == "" || os.Args[3] == "" || !validGuardianDescriptors() || acquireReaper() != nil {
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
	child := &exec.Cmd{Path: os.Args[2], Args: os.Args[3:],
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
