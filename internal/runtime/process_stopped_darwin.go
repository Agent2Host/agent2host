package runtime

import "golang.org/x/sys/unix"

// processStopped reports whether the process is suspended.
func processStopped(pid int) bool {
	const stopped = 4 // SSTOP in <sys/proc.h>
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	return err == nil && info.Proc.P_stat == stopped
}
