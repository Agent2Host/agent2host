package runtime

import (
	"os"

	"golang.org/x/sys/unix"
)

// Values of P_stat in <sys/proc.h>.
const (
	processIsStopped = 4 // SSTOP
	processIsZombie  = 5 // SZOMB
)

// processStopped reports whether the process is suspended.
func processStopped(pid int) bool {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	return err == nil && info.Proc.P_stat == processIsStopped
}

// processStarted returns when a running process was started, or 0.
func processStarted(pid int) int64 {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || info.Proc.P_stat == processIsZombie {
		return 0
	}
	return info.Proc.P_starttime.Nano()
}

// processTable lists the user's processes.
func processTable() []processInfo {
	all, err := unix.SysctlKinfoProcSlice("kern.proc.uid", os.Getuid())
	if err != nil {
		return nil
	}
	table := make([]processInfo, 0, len(all))
	for _, p := range all {
		table = append(table, processInfo{
			processID: processID{pid: int(p.Proc.P_pid), started: p.Proc.P_starttime.Nano()},
			parent:    int(p.Eproc.Ppid),
			name:      unix.ByteSliceToString(p.Proc.P_comm[:]),
		})
	}
	return table
}
