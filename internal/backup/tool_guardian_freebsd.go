package backup

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

func acquireReaper() error {
	return procctlSelf(2, nil) // sys/procctl.h PROC_REAP_ACQUIRE
}

func procctlSelf(command uintptr, data unsafe.Pointer) error {
	// FreeBSD sys/wait.h P_PID=0, id=0 means the calling process.
	// procctl's id_t argument is 64-bit, including on 32-bit systems.
	var errno unix.Errno
	if runtime.GOARCH == "386" || runtime.GOARCH == "arm" {
		_, _, errno = unix.Syscall6(unix.SYS_PROCCTL, 0, 0, 0, command, uintptr(data), 0)
	} else {
		_, _, errno = unix.Syscall6(unix.SYS_PROCCTL, 0, 0, command, uintptr(data), 0, 0)
	}
	if errno != 0 {
		return errno
	}
	return nil
}

func killAdopted() {
	// sys/procctl.h struct procctl_reaper_kill: rk_sig followed by flags,
	// subtree, results and reserved words. Zero flags select all descendants.
	request := [20]uint32{uint32(unix.SIGKILL)}
	_ = procctlSelf(6, unsafe.Pointer(&request)) // PROC_REAP_KILL
}

func observeExit(pid int) error {
	var status unix.WaitStatus
	_, err := unix.Wait4(pid, &status, unix.WNOWAIT, nil)
	return err
}
