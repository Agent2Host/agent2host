package runtime

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// The system uses a process number again. A lock with the number of another
// program kept a dead session's files, and the secret in them, for good.
func TestLockIsOnlyLiveForItsOwnProcess(t *testing.T) {
	other := exec.Command("sleep", "30")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = other.Process.Kill()
		_, _ = other.Process.Wait()
	})
	pid := other.Process.Pid
	started := processStarted(pid)
	if started == 0 {
		t.Fatal("no start time for a running process")
	}
	for _, tc := range []struct {
		name    string
		pid     int
		started int64
		live    bool
	}{
		{"its own process", pid, started, true},
		{"the number belongs to a later process", pid, started - 1, false},
		{"no such process", 999999, started, false},
		{"written by a released version", pid, 0, true},
		{"written by a released version, process gone", 999999, 0, false},
		{"no number", 0, started, false},
	} {
		for _, name := range []string{liveLockName, hostPIDName} {
			root := t.TempDir()
			path := filepath.Join(root, name)
			if err := writeNumber(path, int64(tc.pid)); err != nil {
				t.Fatal(err)
			}
			if tc.started != 0 {
				if err := writeNumber(path+startedSuffix, tc.started); err != nil {
					t.Fatal(err)
				}
			}
			if got := runIsLive(root); got != tc.live {
				t.Errorf("%s, %s: live %v, want %v", tc.name, name, got, tc.live)
			}
		}
	}
}

// Process 1 belongs to the system. It is no session of this user, even though
// it runs and this user may not signal it.
func TestLockIsNotLiveForAProcessOfAnotherUser(t *testing.T) {
	if syscall.Kill(1, 0) == nil {
		t.Skip("this user may signal process 1: root, or a container of this user")
	}
	home := t.TempDir()
	p := runWithSecret(t, home)
	clearLiveLock(p)
	if err := writeNumber(liveLockPath(p.Root), 1); err != nil {
		t.Fatal(err)
	}
	if rep, err := RecoverLeftovers(home); err != nil || len(rep.Recovered) != 1 {
		t.Fatalf("a dead session whose number the system uses again: %+v %v", rep, err)
	}
}

// Released versions share the same home and read the lock as one number. With
// anything else in it they would delete the files of a running session.
func TestLockStaysReadableForReleasedVersions(t *testing.T) {
	p, err := Prepare(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := writeHostPID(p.Root, os.Getpid()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{liveLockName, hostPIDName} {
		body, err := os.ReadFile(filepath.Join(p.Root, name))
		if err != nil {
			t.Fatal(err)
		}
		if pid, err := strconv.Atoi(strings.TrimSpace(string(body))); err != nil || pid != os.Getpid() {
			t.Errorf("%s holds %q, want only the process number", name, body)
		}
		if got := readNumber(filepath.Join(p.Root, name+startedSuffix)); got != processStarted(os.Getpid()) {
			t.Errorf("%s: start time %d, want %d", name, got, processStarted(os.Getpid()))
		}
	}
	clearLiveLock(p)
	for _, name := range []string{liveLockName, liveLockName + startedSuffix} {
		if _, err := os.Stat(filepath.Join(p.Root, name)); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", name, err)
		}
	}
}
