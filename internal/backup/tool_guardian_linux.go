package backup

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func acquireReaper() error { return unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0) }

func observeExit(pid int) error {
	var info unix.Siginfo
	return unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
}

func killAdopted() {
	// Linux exposes direct children per thread. Only this private guardian
	// waits them, and it never waits while walking this list: even a child
	// that exits during the walk stays a zombie and cannot recycle its PID.
	lists, _ := filepath.Glob("/proc/self/task/*/children")
	for _, path := range lists {
		data, err := os.ReadFile(path)
		if err != nil { // a runtime thread may have just exited; rescan after wait4
			continue
		}
		for field := range strings.FieldsSeq(string(data)) {
			pid, err := strconv.Atoi(field)
			if err == nil && pid > 0 {
				_ = unix.Kill(pid, unix.SIGKILL)
			}
		}
	}
}
