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
	return os.WriteFile(hostPIDPath(runRoot), []byte(strconv.Itoa(pid)+"\n"), 0o600)
}

func writeLiveLock(p Prepared) error {
	if err := os.MkdirAll(p.Root, runtimeDirMode); err != nil {
		return err
	}
	return os.WriteFile(liveLockPath(p.Root), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600)
}

func clearLiveLock(p Prepared) {
	_ = os.Remove(liveLockPath(p.Root))
}

// runIsLive reports whether this run still has a living Agent2Host process
// or a living Host child. Killing only the parent must not make recovery
// treat the Host session as leftover.
func runIsLive(runRoot string) bool {
	return pidFileAlive(liveLockPath(runRoot)) || pidFileAlive(hostPIDPath(runRoot))
}

func pidFileAlive(path string) bool {
	body, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(string(bytes.TrimSpace(body)))
	if err != nil || pid <= 0 {
		return false
	}
	return pidAlive(pid)
}

func pidAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	if err == nil {
		return true
	}
	return err == syscall.EPERM
}
