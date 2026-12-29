package runtime

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

const (
	liveLockName = "live.lock"
	hostPIDName  = "host.pid"
	// startedSuffix names the file with the start time of that process.
	startedSuffix = ".started"
)

func liveLockPath(runRoot string) string {
	return filepath.Join(runRoot, liveLockName)
}

func hostPIDPath(runRoot string) string {
	return filepath.Join(runRoot, hostPIDName)
}

func writeHostPID(runRoot string, pid int) error {
	if runRoot == "" || pid <= 0 {
		return nil
	}
	return writeProcessFile(hostPIDPath(runRoot), pid)
}

func writeLiveLock(p Prepared) error {
	if err := os.MkdirAll(p.Root, runtimeDirMode); err != nil {
		return err
	}
	return writeProcessFile(liveLockPath(p.Root), os.Getpid())
}

func clearLiveLock(p Prepared) {
	if checkRunDirectory(p) != nil {
		return
	}
	_ = os.Remove(liveLockPath(p.Root))
	_ = os.Remove(liveLockPath(p.Root) + startedSuffix)
}

// writeProcessFile notes a process that the run belongs to. The start time is
// needed because the system uses a number again. It has a file of its own:
// released versions read the other one as a single number, and would take a
// running session for a leftover if they found anything else in it.
func writeProcessFile(path string, pid int) error {
	if err := writeNumber(path+startedSuffix, processStarted(pid)); err != nil {
		return err
	}
	return writeNumber(path, int64(pid))
}

func writeNumber(path string, n int64) error {
	return os.WriteFile(path, []byte(strconv.FormatInt(n, 10)+"\n"), 0o600)
}

// readNumber returns 0 when there is no such file or no number in it.
func readNumber(path string) int64 {
	if fi, err := os.Lstat(path); err != nil || !fi.Mode().IsRegular() || fi.Size() > 32 {
		return 0
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n, err := strconv.ParseInt(string(bytes.TrimSpace(body)), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// runIsLive reports whether this run still has a living Agent2Host process
// or a living Host child. Killing only the parent must not make recovery
// treat the Host session as leftover.
func runIsLive(runRoot string) bool {
	return processFileAlive(liveLockPath(runRoot)) || processFileAlive(hostPIDPath(runRoot))
}

func processFileAlive(path string) bool {
	id := processID{pid: int(readNumber(path)), started: readNumber(path + startedSuffix)}
	if id.pid <= 0 {
		return false
	}
	if id.started == 0 {
		// A released version wrote this file, so there is only the number.
		return pidAlive(id.pid)
	}
	return id.alive()
}

// pidAlive looks for a process of this user. One that may not be signaled
// belongs to somebody else and only got the number later.
func pidAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}
